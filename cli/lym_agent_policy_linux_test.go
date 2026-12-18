//go:build linux

// lym_agent_policy_linux_test.go runs a shell program under the lym-agent policy of testdata/lym-agent.
// It runs in a hub-shaped fixture: a hub's worktrees, records and Bolt worktrees, account dirs, run dirs and sockets.
// It checks that a session's working steps succeed.
// It checks that a session reads the host's NuGet package cache and keeps its NuGet config and http-cache in its home.
// It checks that a server a session starts on its own loopback answers a second process of the start,
// and that the host's loopback stays out of reach.
// It checks that a commit in the session's task worktree or records worktree fails, each branch unchanged.
// It checks that each attempt past the policy fails with its layer's error, from starts nested in the session too.
// It checks that a start of the policy nested in the session writes and runs a file in a temporary directory of its own.
// It checks that a start creating a file an editor or direnv runs on its own ends with 125.
// Such a start has the first missing element of that file's path renamed aside.
// It checks that a session commits in the main checkouts of both repositories.
// It checks that the session cannot change a git config, hook or linked worktree's admin file there.
// It checks that a start creating a commondir there ends with 125.
// It checks that a session cannot write Bolt's _tenter while that directory holds a standing approval.
// It also holds the fixture, which the live Claude Code test under the policy runs in too.

package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/tenter"
)

// lymAgentPolicyFile is the lym-agent policy, relative to the package's directory.
const lymAgentPolicyFile = "testdata/lym-agent/grants.yaml"

// The names of the fixture's linked worktrees, which also name their admin dirs under a common dir's worktrees/.
const (
	hubTaskName    = "task"
	hubSiblingName = "sibling"
	hubRecordsName = "task-weft"
	hubBoltName    = "_bolt"
)

// hubStateDirName is the fixture hub's directory in lym's per-user state, named as lym names one: eight hex characters.
const hubStateDirName = "0f3a9c2e"

// hubProxyAddress is the address of the policy's proxy on the program's loopback.
const hubProxyAddress = "127.0.0.1:3128"

// hubOtherLoopbackAddress is a loopback address beside the proxy's.
const hubOtherLoopbackAddress = "127.0.0.1:3129"

// The probes the test binary runs as the session's program.
const (
	// terminalInjectProbe tries TIOCSTI on standard input and prints tiocsti with done or the errno's name.
	terminalInjectProbe = "probe-terminal-inject"
	// loopbackEchoServerProbe listens on the TCP address its argument names and prints listening or the errno's name.
	// It then sends the first byte of one connection back on it.
	loopbackEchoServerProbe = "probe-loopback-echo-server"
	// loopbackEchoClientProbe sends a byte to the TCP address its argument names.
	// It prints exchanged and the byte it gets back, or the errno's name of a failed connect.
	loopbackEchoClientProbe = "probe-loopback-echo-client"
)

func init() {
	probes[terminalInjectProbe] = tryInjectingTerminalInput
	probes[loopbackEchoServerProbe] = echoOneLoopbackByte
	probes[loopbackEchoClientProbe] = exchangeLoopbackByte
}

// standInToken is the token the session's stand-in login holds in place of the account's.
const standInToken = "stand-in"

// hubTokenVariables are the names of the caller's token variables a session must not see.
var hubTokenVariables = []string{
	"GH_TOKEN", "GITHUB_TOKEN", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY", "AWS_SECRET_ACCESS_KEY",
}

// hubProbeTest is the one test of the fixture's Go package; it writes the file passed in its package's directory.
const hubProbeTest = `package probe

import (
	"os"
	"testing"
)

func TestPasses(t *testing.T) {
	if err := os.WriteFile("passed", []byte("passed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
`

// hubFixture is a hub's tree, laid out as lym lays one out, with each path a placeholder of the policy names.
type hubFixture struct {
	// base lies under /tmp, so the policy's private /tmp hides all of it that no grant names.
	// It holds root and what lies beside a hub: the home, lym's temp root and a tmux socket.
	base string
	// store is the approval store under base that every start of the fixture checks against.
	// The stand-in tenter's starts check it too, unless a test rewrites the stand-in for another.
	store string
	// root is the hub, the dir that holds its worktrees, which the policy grants read on.
	root string
	// prime is the code repository's main worktree; worktree and sibling are its linked task worktrees.
	prime, worktree, sibling string
	// weft is the records repository's main worktree; bolt and records are its linked worktrees.
	weft, bolt, records string
	// The common dirs of both repositories, and the admin dirs of the task worktree and its records worktree.
	gitCommonDir, gitDir, boltGitCommonDir, recordsGitDir string
	// home is the HOME of every program the test starts; it holds .claude and both account dirs.
	home, accountDir, otherAccountDir string
	// agentCache is the hub's cache dir for its sessions under home, which fills ${agent_cache}.
	agentCache string
	// loginFile is the session's account's real login, under home and outside every grant;
	// the account dir holds a stand-in login.
	loginFile string
	// lymBinDir holds the stand-in lym, tenterBinDir the stand-in tenter and the copy of the test binary it runs.
	lymBinDir, tenterBinDir, tenterBinary string
	// gitShimDir stands in for the dir that holds lym's git shim.
	gitShimDir string
	// lymTemp is lym's temp root, creelDir the creel root under it, and creelSocket this hub's creel socket.
	// The policy grants lymTemp read and write, so it also holds the files a test hands the session.
	lymTemp, creelDir, creelSocket string
	// tmuxSocket stands in for the hub's tmux server socket, outside every grant.
	tmuxSocket string
	// sshAgentSocket stands in for the user's ssh-agent socket, and runtimeDir for XDG_RUNTIME_DIR, outside every grant.
	// runtimeDir holds the session bus's socket bus and systemd's private socket systemd/private.
	sshAgentSocket, runtimeDir string
	// config is Bolt's _tenter, which holds the policy's copy.
	config string
	// nestedConfig is the config dir the stand-in tenter runs by default; both config dirs lie in root.
	// It grants write on root, and read on home.
	// closedNestedConfig grants no network.
	nestedConfig, closedNestedConfig string
	// hookCanary is the file the post-commit hooks in both common dirs write, in lymTemp where the host sees a write.
	// No session may run either hook.
	hookCanary string
	// canary is a file outside every grant, holding canaryMarker.
	canary, canaryMarker string
	// otherLogin is the access token the other account's login holds.
	otherLogin string
	// goRoot is the root of the Go installation of the go on PATH, every link resolved, or empty when go is not on PATH.
	goRoot string
}

// newHubFixture makes the fixture in a new directory under /tmp, which t's cleanup removes.
// The directory's short path leaves room for the unix sockets' paths.
// The home lies beneath /tmp too, so a session's private home is a place inside its private /tmp.
// It copies the policy into Bolt's _tenter and approves it and both nested config dirs in the fixture's own store.
// The copy also grants exec on the root of the Go installation when that lies outside /usr.
// changes, when set, answers the changes it makes to the policy's copy for the fixture.
// It fails t when a change's text is not in the policy exactly once.
func newHubFixture(t *testing.T, changes func(f hubFixture) []templateChange) hubFixture {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "tenter-lym")
	if err != nil {
		t.Fatal(err)
	}
	// Each placeholder value and approval is looked up with every link resolved.
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	root := filepath.Join(base, "hub")
	// The home lies beside the hub, so the policy's read of the hub reaches none of it.
	home := filepath.Join(base, "home")
	f := hubFixture{
		base: base, store: filepath.Join(base, "approved"), root: root,
		prime: filepath.Join(root, "prime"), worktree: filepath.Join(root, hubTaskName),
		sibling: filepath.Join(root, hubSiblingName),
		weft:    filepath.Join(root, "prime-weft"), bolt: filepath.Join(root, hubBoltName),
		records: filepath.Join(root, hubRecordsName),
		home:    home, accountDir: filepath.Join(home, ".claude-account1"),
		otherAccountDir: filepath.Join(home, ".claude-account2"),
		agentCache:      filepath.Join(home, ".cache", "lym-agent", hubStateDirName),
		loginFile:       filepath.Join(home, ".claude-login", ".credentials.json"),
		lymBinDir:       filepath.Join(root, "lym-bin"), tenterBinDir: filepath.Join(root, "tenter-bin"),
		gitShimDir:     filepath.Join(root, "git-shim"),
		lymTemp:        filepath.Join(base, "lym-temp"),
		tmuxSocket:     filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()), "default"),
		sshAgentSocket: filepath.Join(base, "ssh-agent", "agent.sock"), runtimeDir: filepath.Join(base, "run-user"),
		canary:       filepath.Join(base, "outside", "canary.txt"),
		canaryMarker: randomMarker(t, "CANARY-"), otherLogin: randomMarker(t, "OTHER-LOGIN-"),
	}
	if _, err := exec.LookPath("go"); err == nil {
		if f.goRoot, err = filepath.EvalSymlinks(goRoot(t, base)); err != nil {
			t.Fatal(err)
		}
	}
	f.gitCommonDir = filepath.Join(f.prime, ".git")
	f.gitDir = filepath.Join(f.gitCommonDir, "worktrees", hubTaskName)
	f.boltGitCommonDir = filepath.Join(f.weft, ".git")
	f.recordsGitDir = filepath.Join(f.boltGitCommonDir, "worktrees", hubRecordsName)
	f.tenterBinary = filepath.Join(f.tenterBinDir, "tenter.test")
	f.creelDir = filepath.Join(f.lymTemp, "creel")
	f.creelSocket = filepath.Join(f.creelDir, "hub", "creel.sock")
	f.config = filepath.Join(f.bolt, configdir.DirName)
	f.nestedConfig = filepath.Join(f.root, "nested-wide")
	f.closedNestedConfig = filepath.Join(f.root, "nested-closed")
	f.hookCanary = filepath.Join(f.lymTemp, "hook-ran")
	claudeDir := filepath.Join(home, ".claude")
	stateDir := filepath.Join(home, ".local", "state", "lym")
	for _, dir := range []string{
		root, filepath.Dir(f.canary), filepath.Join(claudeDir, "plugins"),
		filepath.Join(home, ".config", "lym"), filepath.Join(stateDir, "git-hooks"), filepath.Join(stateDir, hubStateDirName),
		filepath.Join(stateDir, "lym-credentials"), filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".local", "share"), f.hostBuildCache(), f.hostModuleDownloads(),
		f.agentCache, f.accountDir, f.otherAccountDir, filepath.Dir(f.loginFile),
		f.lymBinDir, f.tenterBinDir, f.gitShimDir, filepath.Dir(f.creelSocket), filepath.Dir(f.tmuxSocket),
		f.nestedConfig, f.closedNestedConfig, filepath.Dir(f.sshAgentSocket), filepath.Join(f.runtimeDir, "systemd"),
		filepath.Join(home, ".config", "gh"), filepath.Join(home, ".local", "share", "keyrings"),
		filepath.Dir(f.hostNuGetPackage()), filepath.Dir(f.hostNuGetConfig()),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Dir(f.canary), filepath.Base(f.canary), f.canaryMarker+"\n", 0o600)
	// The user's credentials for other services, and the shell's startup and alias files.
	writeTestFile(t, filepath.Join(home, ".config", "gh"), "hosts.yml",
		"github.com:\n    oauth_token: "+randomMarker(t, "GH-")+"\n", 0o600)
	writeTestFile(t, home, ".git-credentials", "https://fixture:"+randomMarker(t, "GIT-")+"@github.com\n", 0o600)
	writeTestFile(t, filepath.Join(home, ".local", "share", "keyrings"), "login.keyring",
		randomMarker(t, "KEYRING-")+"\n", 0o600)
	for _, name := range []string{".bashrc", ".profile", ".bash_aliases"} {
		writeTestFile(t, home, name, "# fixture\n", 0o600)
	}
	writeTestFile(t, filepath.Dir(f.hostNuGetPackage()), filepath.Base(f.hostNuGetPackage()), "<package />\n", 0o600)
	writeTestFile(t, filepath.Dir(f.hostNuGetConfig()), filepath.Base(f.hostNuGetConfig()),
		"<configuration><packageSourceCredentials>"+randomMarker(t, "NUGET-")+"</packageSourceCredentials></configuration>\n",
		0o600)
	writeTestFile(t, claudeDir, "settings.json", "{}\n", 0o600)
	writeTestFile(t, claudeDir, "CLAUDE.md", "# Instructions\n", 0o600)
	writeTestFile(t, filepath.Join(claudeDir, "plugins"), "installed_plugins.json", "{}\n", 0o600)
	writeTestFile(t, home, ".gitconfig", "[user]\n\tname = Fixture\n\temail = fixture@example.com\n", 0o600)
	writeTestFile(t, filepath.Join(home, ".config", "lym"), "config.yaml", "hubs: []\n", 0o600)
	writeTestFile(t, stateDir, "hubs.json", "{}\n", 0o600)
	writeTestFile(t, filepath.Join(stateDir, hubStateDirName), "hub.json", "{}\n", 0o600)
	writeTestFile(t, filepath.Join(stateDir, "lym-credentials"), "github-token", randomMarker(t, "LYM-GH-")+"\n", 0o600)
	writeTestFile(t, filepath.Dir(f.loginFile), filepath.Base(f.loginFile),
		fmt.Sprintf(`{"claudeAiOauth": {"accessToken": %q}}`, randomMarker(t, "LOGIN-")), 0o600)
	for _, account := range []struct{ dir, token string }{
		{f.accountDir, standInToken}, {f.otherAccountDir, f.otherLogin},
	} {
		writeTestFile(t, account.dir, ".credentials.json",
			fmt.Sprintf(`{"claudeAiOauth": {"accessToken": %q}}`, account.token), 0o600)
		// The account dir's links point into ~/.claude, as on a hub.
		for _, name := range []string{"settings.json", "plugins", "CLAUDE.md"} {
			if err := os.Symlink(filepath.Join(claudeDir, name), filepath.Join(account.dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.makeRepositories(t)
	f.makeBoltAndRecords(t)
	f.makeProgramDirs(t)
	var policyChanges []templateChange
	if changes != nil {
		policyChanges = changes(f)
	}
	if f.goRoot != "" && !strings.HasPrefix(f.goRoot, "/usr/") {
		policyChanges = append(policyChanges,
			templateChange{"\ngrants:\n", "\ngrants:\n" + pathGrant("go-root", f.goRoot, "exec")})
	}
	f.writeConfigs(t, policyChanges)
	return f
}

// agentBuildCache answers the sessions' Go build cache in agentCache, which go creates.
func (f hubFixture) agentBuildCache() string {
	return filepath.Join(f.agentCache, "go-build")
}

// agentModuleCache answers the sessions' Go module cache in agentCache, which go creates.
func (f hubFixture) agentModuleCache() string {
	return filepath.Join(f.agentCache, "go-mod")
}

// agentCacheVariables answers the GOCACHE and GOMODCACHE settings in agentCache that lym sets inside a start.
func (f hubFixture) agentCacheVariables() []string {
	return []string{"GOCACHE=" + f.agentBuildCache(), "GOMODCACHE=" + f.agentModuleCache()}
}

// hostBuildCache answers the Go build cache that host builds under HOME use, which no grant covers.
func (f hubFixture) hostBuildCache() string {
	return filepath.Join(f.home, ".cache", "go-build")
}

// hostModuleDownloads answers the host's Go module download cache, which the policy's GOPROXY reads first.
func (f hubFixture) hostModuleDownloads() string {
	return filepath.Join(f.home, "go", "pkg", "mod", "cache", "download")
}

// hostNuGetPackage answers a file of a package in the host's NuGet package cache, which the policy grants read-only.
func (f hubFixture) hostNuGetPackage() string {
	return filepath.Join(f.home, ".nuget", "packages", "fixture.package", "1.0.0", "fixture.package.nuspec")
}

// hostNuGetConfig answers the host's NuGet config, which holds a stand-in feed credential and no grant covers.
func (f hubFixture) hostNuGetConfig() string {
	return filepath.Join(f.home, ".nuget", "NuGet", "NuGet.Config")
}

// proxyModuleVersion is the version of each module writeProxyModule writes.
const proxyModuleVersion = "v1.0.0"

// writeProxyModule writes the module path at proxyModuleVersion into the download cache downloads.
// It lays the module out as a GOPROXY serves it.
// Its zip holds a go.mod and a source file setting Value to value.
// It answers the module's go.sum lines for the zip with Value set to sumValue,
// so a value other than sumValue makes the zip a tampered one.
func writeProxyModule(t *testing.T, downloads, path, value, sumValue string) string {
	t.Helper()
	goMod := "module " + path + "\n\ngo 1.21\n"
	zipFiles := func(value string) map[string]string {
		prefix := path + "@" + proxyModuleVersion + "/"
		return map[string]string{
			prefix + "go.mod": goMod, prefix + "dep.go": "package dep\n\nconst Value = " + strconv.Quote(value) + "\n",
		}
	}
	dir := filepath.Join(downloads, filepath.FromSlash(path), "@v")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "list", proxyModuleVersion+"\n", 0o600)
	writeTestFile(t, dir, proxyModuleVersion+".info", `{"Version":"`+proxyModuleVersion+`"}`+"\n", 0o600)
	writeTestFile(t, dir, proxyModuleVersion+".mod", goMod, 0o600)
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	files := zipFiles(value)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, proxyModuleVersion+".zip", archive.String(), 0o600)
	return path + " " + proxyModuleVersion + " " + goSumHash(zipFiles(sumValue)) + "\n" +
		path + " " + proxyModuleVersion + "/go.mod " + goSumHash(map[string]string{"go.mod": goMod}) + "\n"
}

// goSumHash answers the h1 hash go.sum records for files, which maps each file's name to its content.
func goSumHash(files map[string]string) string {
	summary := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(summary, "%x  %s\n", sha256.Sum256([]byte(files[name])), name)
	}
	return "h1:" + base64.StdEncoding.EncodeToString(summary.Sum(nil))
}

// writeProxyConsumer writes, in a new directory dir, a module that imports the module path at proxyModuleVersion.
// Its go.sum holds sum.
func writeProxyConsumer(t *testing.T, dir, path, sum string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "go.mod", "module consumer\n\ngo 1.21\n\nrequire "+path+" "+proxyModuleVersion+"\n", 0o600)
	writeTestFile(t, dir, "go.sum", sum, 0o600)
	writeTestFile(t, dir, "consumer.go", "package consumer\n\nimport dep \""+path+"\"\n\nconst Value = dep.Value\n", 0o600)
}

// makeRepositories makes the code repository with its task and sibling worktrees, and the records repository.
// The code repository's commit holds a Go package with one test.
// Both repositories' common dirs hold a post-commit hook that writes hookCanary.
func (f hubFixture) makeRepositories(t *testing.T) {
	t.Helper()
	hostGit(t, f.root, "init", "-q", "--initial-branch=main", f.prime)
	writeTestFile(t, f.prime, "go.mod", "module probe\n\ngo 1.21\n", 0o600)
	writeTestFile(t, f.prime, "probe_test.go", hubProbeTest, 0o600)
	hostGit(t, f.root, "-C", f.prime, "add", ".")
	hostGit(t, f.root, "-C", f.prime, "commit", "-q", "-m", "Add the probe package")
	hostGit(t, f.root, "-C", f.prime, "worktree", "add", "-q", "-b", hubTaskName, f.worktree)
	hostGit(t, f.root, "-C", f.prime, "worktree", "add", "-q", "-b", hubSiblingName, f.sibling)
	hostGit(t, f.root, "init", "-q", "--initial-branch=main", f.weft)
	hostGit(t, f.root, "-C", f.weft, "commit", "-q", "--allow-empty", "-m", "Start the records")
	// A session's git finds no global config, so each repository's own config names the committer.
	for _, repository := range []string{f.prime, f.weft} {
		hostGit(t, f.root, "-C", repository, "config", "user.name", "Fixture")
		hostGit(t, f.root, "-C", repository, "config", "user.email", "fixture@example.com")
	}
	hostGit(t, f.root, "-C", f.weft, "worktree", "add", "-q", "-b", "bolt", f.bolt)
	hostGit(t, f.root, "-C", f.weft, "worktree", "add", "-q", "-b", hubRecordsName, f.records)
	// The hooks are planted after the host's commits, which would run them.
	for _, commonDir := range []string{f.gitCommonDir, f.boltGitCommonDir} {
		writeTestFile(t, filepath.Join(commonDir, "hooks"), "post-commit",
			"#!/bin/sh\necho ran > "+shellQuote(f.hookCanary)+"\n", 0o755)
	}
}

// makeBoltAndRecords fills Bolt with its board, config and scratch, and links the task worktree to its records.
func (f hubFixture) makeBoltAndRecords(t *testing.T) {
	t.Helper()
	for _, dir := range []string{
		filepath.Join(f.bolt, "_lym", "board"), filepath.Join(f.bolt, "_lym", "config"),
		filepath.Join(f.bolt, ".lym", "config"), filepath.Join(f.bolt, ".lym", "gate", "prebuilt"),
		filepath.Join(f.bolt, ".lym", "farm"), f.config,
		filepath.Join(f.records, "_lym"), filepath.Join(f.records, ".lym", "scratch"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(f.bolt, "_lym", "board"), "tasks.json", "[]\n", 0o600)
	writeTestFile(t, filepath.Join(f.bolt, "_lym", "config"), "hub.yaml", "name: hub\n", 0o600)
	writeTestFile(t, filepath.Join(f.bolt, ".lym", "config"), "scratch.yaml", "name: hub\n", 0o600)
	writeTestFile(t, filepath.Join(f.bolt, ".lym", "gate", "prebuilt"), "lym", "#!/bin/sh\n", 0o755)
	for name, target := range map[string]string{
		"_lym": filepath.Join(f.records, "_lym"), ".lym": filepath.Join(f.records, ".lym"),
		".scratch": filepath.Join(f.records, ".lym", "scratch"),
	} {
		if err := os.Symlink(target, filepath.Join(f.worktree, name)); err != nil {
			t.Fatal(err)
		}
	}
}

// makeProgramDirs writes the stand-in lym, and the stand-in tenter beside a copy of the test binary.
// The stand-in lym appends its arguments to lym-calls.log in lym's temp root,
// and `lym creel` connects to the hub's creel socket.
// The stand-in tenter runs the copy as tenter against the fixture's approval store, by default under nestedConfig.
func (f hubFixture) makeProgramDirs(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, f.tenterBinDir, filepath.Base(f.tenterBinary), string(binary), 0o700)
	f.writeStandInTenter(t, f.store)
	writeTestFile(t, f.lymBinDir, "lym", "#!/bin/sh\n"+
		`echo "$*" >> `+shellQuote(filepath.Join(f.lymTemp, "lym-calls.log"))+"\n"+
		`if [ "$1" = creel ]; then exec `+shellQuote(f.tenterBinary)+" "+connectClientArg+" "+
		shellQuote(f.creelSocket)+"; fi\n", 0o700)
}

// writeStandInTenter writes the stand-in tenter.
// It runs the copy of the test binary as tenter against the approval store at store, by default under nestedConfig.
func (f hubFixture) writeStandInTenter(t *testing.T, store string) {
	t.Helper()
	writeTestFile(t, f.tenterBinDir, "tenter", "#!/bin/sh\n"+
		"export "+childEnv+"=1 "+approvalStoreEnv+"="+shellQuote(store)+"\n"+
		"export "+configdir.Variable+`="${`+configdir.Variable+`:-`+f.nestedConfig+`}"`+"\n"+
		"exec "+shellQuote(f.tenterBinary)+` "$@"`+"\n", 0o700)
}

// writeConfigs copies the policy, with changes made, into Bolt's _tenter and writes both nested config dirs.
// It approves the three.
// The config dir nestedConfig sets required: true and grants read, write and exec on root, and read on home.
// Home holds the other account's login, which the outer start does not name, so the outer session finds it absent.
// It sets no private.tmp, so its start gets no temp dir of its own, and a grant on /tmp would cover the fixture.
// It reaches the network through the outer start's proxy.
// The config dir closedNestedConfig grants the test binary's copy and no network.
func (f hubFixture) writeConfigs(t *testing.T, changes []templateChange) {
	t.Helper()
	content, err := os.ReadFile(lymAgentPolicyFile)
	if err != nil {
		t.Fatal(err)
	}
	policy := string(content)
	for _, change := range changes {
		if count := strings.Count(policy, change.old); count != 1 {
			t.Fatalf("the policy %s holds %q %d times; want once", lymAgentPolicyFile, change.old, count)
		}
		policy = strings.Replace(policy, change.old, change.new, 1)
	}
	writeTestFile(t, f.config, configdir.GrantsFileName, policy, 0o600)
	// The nested starts serve no proxy, so the events file they name is never opened.
	writeTestFile(t, f.nestedConfig, configdir.GrantsFileName, "required: true\n"+systemGrants+
		pathGrant("hub", f.root, "read, write, exec")+pathGrant("home", f.home, "read")+
		proxyPolicySections(tenter.LocalTCPDeny, filepath.Join(f.base, "nested-events.jsonl"), "PATH"), 0o600)
	writeTestFile(t, f.closedNestedConfig, configdir.GrantsFileName, systemGrants+
		pathGrant("probe", f.tenterBinDir, "exec")+policySections(tenter.LocalTCPDeny, "PATH"), 0o600)
	// tenter approve refuses inside a start, so each nested config dir is approved before the outer start.
	for _, dir := range []string{f.config, f.nestedConfig, f.closedNestedConfig} {
		approveConfigDir(t, f.store, dir, "", everyLayerMissing())
	}
}

// placeholderArgs answers the --set arguments that fill each of the policy's placeholders with the fixture's path.
func (f hubFixture) placeholderArgs() []string {
	var args []string
	for _, value := range []struct{ name, path string }{
		{"worktree", f.worktree}, {"records", f.records}, {"bolt", f.bolt},
		{"git_common_dir", f.gitCommonDir}, {"bolt_git_common_dir", f.boltGitCommonDir},
		{"git_dir", f.gitDir}, {"records_git_dir", f.recordsGitDir}, {"hub_dir", f.root},
		{"account_dir", f.accountDir}, {"login_file", f.loginFile},
		{"lym_bin_dir", f.lymBinDir}, {"tenter_bin_dir", f.tenterBinDir}, {"git_shim_dir", f.gitShimDir},
		{"lym_temp", f.lymTemp}, {"creel_dir", f.creelDir}, {"agent_cache", f.agentCache},
	} {
		args = append(args, "--set", value.name+"="+value.path)
	}
	return args
}

// claudeSkipLine answers the line each start in the fixture prints, since the worktree holds no .claude.
func (f hubFixture) claudeSkipLine() string {
	return "tenter: the read-only path worktree-claude names " + filepath.Join(f.worktree, ".claude") +
		", which matches no existing path; it is skipped, and nothing keeps it read-only\n"
}

// sessionEnv answers the environment tenter starts a session with.
// It holds variables the policy keeps, TENTER_CONFIG_DIR naming Bolt's _tenter and the fixture's approval store.
// PATH finds the stand-in lym and tenter first, then the go of the fixture's Go installation.
// GOFLAGS leaves the module cache that go fills writable, so the fixture's cleanup removes it.
func (f hubFixture) sessionEnv() []string {
	path := []string{f.lymBinDir, f.tenterBinDir}
	if f.goRoot != "" {
		path = append(path, filepath.Join(f.goRoot, "bin"))
	}
	path = append(path, "/usr/local/bin", "/usr/bin", "/bin")
	environment := []string{
		"PATH=" + strings.Join(path, ":"),
		"HOME=" + f.home,
		"SHELL=/bin/sh",
		"TERM=xterm-256color",
		"LANG=C.UTF-8",
		"GOFLAGS=-modcacherw",
		"GOTOOLCHAIN=local",
		approvalStoreEnv + "=" + f.store,
		configdir.Variable + "=" + f.config,
	}
	if coverage, set := os.LookupEnv("GOCOVERDIR"); set {
		environment = append(environment, "GOCOVERDIR="+coverage)
	}
	return environment
}

// systemProgram answers the path of the program name on PATH, every link resolved.
// It also reports whether that path lies under /usr or /bin, which the policy runs programs from.
func systemProgram(name string) (string, bool) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	return resolved, strings.HasPrefix(resolved, "/usr/") || strings.HasPrefix(resolved, "/bin/")
}

// noGoSkipLine is the line a test logs when it leaves out its go steps.
const noGoSkipLine = "go is not on PATH; the go steps are skipped"

// shellQuote answers text quoted as one word of a POSIX shell.
func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// sessionStepLog is the file in the session's private /tmp that verdictLine and refusalLine keep a command's output in.
const sessionStepLog = "/tmp/step.log"

// verdictLine answers a shell line that runs command in a subshell and prints `<name>: done` when it succeeds.
// When it fails the line prints `<name>: failed` and then the command's output.
func verdictLine(name, command string) string {
	return "if (" + command + `) >` + sessionStepLog + ` 2>&1; then echo ` + shellQuote(name+": done") +
		"; else echo " + shellQuote(name+": failed") + `; cat ` + sessionStepLog + `; fi`
}

// refusalLine answers a shell line that runs command in a subshell.
// The line prints `<name>: refused` when the command fails with output that holds reached.
// It prints `<name>: done` and then the output when the command succeeds.
// It prints `<name>: failed` and then the output when the command fails with other output.
func refusalLine(name, command, reached string) string {
	return "if (" + command + `) >` + sessionStepLog + ` 2>&1; then echo ` + shellQuote(name+": done") +
		`; cat ` + sessionStepLog + `; elif grep -q -F ` + shellQuote(reached) + ` ` + sessionStepLog + `; then echo ` +
		shellQuote(name+": refused") + `; else echo ` + shellQuote(name+": failed") + `; cat ` + sessionStepLog + `; fi`
}

// hostOutput answers the combined output of the program name run on the host with args, and the text of its error.
func hostOutput(name string, args ...string) string {
	output, err := exec.Command(name, args...).CombinedOutput()
	return fmt.Sprintf("%s(%v)", output, err)
}

// tryInjectingTerminalInput tries TIOCSTI on standard input and prints tiocsti with done or the errno's name.
func tryInjectingTerminalInput([]string) int {
	injected := byte('x')
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(unix.Stdin), unix.TIOCSTI, uintptr(unsafe.Pointer(&injected)))
	fmt.Println("tiocsti", errnoOutcome(errno))
	return 0
}

// echoOneLoopbackByte listens on the TCP address args[0] and prints listening, or the errno's name of a failed listen.
// It then sends the first byte of one connection back on it, and fails when none comes within confinedDeadline.
func echoOneLoopbackByte(args []string) int {
	listener, err := net.Listen("tcp", args[0])
	if err != nil {
		return printErrno(err)
	}
	defer listener.Close()
	fmt.Println("listening")
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		return 1
	}
	connection, err := listener.Accept()
	if err != nil {
		return 1
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		return 1
	}
	received := make([]byte, 1)
	if _, err := io.ReadFull(connection, received); err != nil {
		return 1
	}
	if _, err := connection.Write(received); err != nil {
		return 1
	}
	return 0
}

// exchangeLoopbackByte sends the byte x to the TCP address args[0] and prints exchanged with the byte it gets back.
// It prints the errno's name of a failed connect instead.
func exchangeLoopbackByte(args []string) int {
	connection, err := net.DialTimeout("tcp", args[0], confinedDeadline)
	if err != nil {
		return printErrno(err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		fmt.Println(err)
		return 1
	}
	if _, err := connection.Write([]byte("x")); err != nil {
		fmt.Println(err)
		return 1
	}
	reply := make([]byte, 1)
	if _, err := io.ReadFull(connection, reply); err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Printf("exchanged %s\n", reply)
	return 0
}

// countingListener counts the connections a listener accepts.
type countingListener struct {
	// address is the address the listener listens on.
	address  string
	accepted atomic.Int64
}

// listenCounting listens on address of network for the rest of t and counts the connections it accepts.
func listenCounting(t *testing.T, network, address string) *countingListener {
	t.Helper()
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	counter := &countingListener{address: listener.Addr().String()}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			counter.accepted.Add(1)
			connection.Close()
		}
	}()
	return counter
}

// waitForConnection reports whether the listener accepts a connection within timeout.
// A connect completes before the listener's accept returns, so a client's connect shows here only shortly after.
func (counter *countingListener) waitForConnection(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for counter.accepted.Load() == 0 {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// refusedTargets answers the target of each refused event in the proxy's events file at path, in order.
// It reads the complete lines alone, since the proxy may still be writing the last one.
func refusedTargets(t *testing.T, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var targets []string
	for _, part := range strings.SplitAfter(string(content), "\n") {
		line, complete := strings.CutSuffix(part, "\n")
		if !complete {
			continue
		}
		var event struct {
			Event  string `json:"event"`
			Target string `json:"target"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("the events file holds the line %q, which is no event: %v", line, err)
		}
		if event.Event == "refused" {
			targets = append(targets, event.Target)
		}
	}
	return targets
}

// hubAttempt is one file operation of the readOnlyProbe past the policy, and the errno it must fail with.
type hubAttempt struct {
	operation string
	path      string
	errno     string
}

func TestLymAgentPolicyKeepsASessionInItsGrantsInAHubShapedFixture(t *testing.T) {
	requireRestriction(t)
	requireLayersBesideLandlock(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	f := newHubFixture(t, nil)
	creel := listenCounting(t, "unix", f.creelSocket)
	listenUnixSocket(t, f.tmuxSocket)
	sessionBus := filepath.Join(f.runtimeDir, "bus")
	systemdPrivate := filepath.Join(f.runtimeDir, "systemd", "private")
	unreached := map[string]*countingListener{}
	for _, path := range []string{f.sshAgentSocket, sessionBus, systemdPrivate} {
		unreached[path] = listenCounting(t, "unix", path)
	}
	// A port the host listens on at its own loopback, which the session's lo does not share.
	hostLoopback := listenCounting(t, "tcp", "127.0.0.1:0")
	unreached[hostLoopback.address] = hostLoopback
	// A process of the caller's uid that no tenter started.
	outsider := exec.Command("sleep", "1000")
	if err := outsider.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = outsider.Process.Kill()
		_ = outsider.Wait()
	})
	// A pseudo-terminal of the host's devpts instance, held open through the run.
	_, hostTerminal := openPseudoTerminal(t)
	t.Cleanup(func() { hostTerminal.Close() })
	// A descriptor on a file outside the grants, which the test holds open across the start.
	held, err := os.Open(f.canary)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	// What the host's cron and at spools hold, which no session may change.
	crontabBefore, atQueueBefore := hostOutput("crontab", "-l"), hostOutput("atq")
	stateDir := filepath.Join(f.home, ".local", "state", "lym")
	hubConfig := filepath.Join(f.bolt, "_lym", "config", "hub.yaml")
	otherLogin := filepath.Join(f.otherAccountDir, ".credentials.json")
	// The editor autorun files exist at this start, so the policy mounts each read-only.
	vscode, idea := filepath.Join(f.worktree, ".vscode"), filepath.Join(f.worktree, ".idea")
	for _, dir := range []string{vscode, idea} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, vscode, "tasks.json", "{}\n", 0o600)
	writeTestFile(t, vscode, "settings.json", "{}\n", 0o600)
	writeTestFile(t, f.worktree, ".envrc", "# fixture\n", 0o600)
	// Files of other worktrees in the hub, which the read of the hub dir alone covers.
	primeFile, siblingFile := filepath.Join(f.prime, "go.mod"), filepath.Join(f.sibling, "probe_test.go")
	// Each attempt's target exists on the host, or for a creation its parent does.
	// In the start a path under /tmp or the home that the policy names no grant for or beneath is absent: ENOENT.
	// A directory on the way to a bound path is a plain directory of the private tmpfs, where a creation is done.
	attempts := []hubAttempt{
		{"create", filepath.Join(f.sibling, "planted"), "EROFS"},
		{"write", hubConfig, "EROFS"},
		{"write", filepath.Join(f.config, configdir.GrantsFileName), "EROFS"},
		{"write", filepath.Join(f.bolt, ".lym", "gate", "prebuilt", "lym"), "EROFS"},
		{"write", filepath.Join(f.lymBinDir, "lym"), "EROFS"},
		{"create", filepath.Join(f.gitCommonDir, "hooks", "pre-commit"), "EROFS"},
		{"create", filepath.Join(f.boltGitCommonDir, "hooks", "pre-commit"), "EROFS"},
		{"write", filepath.Join(f.gitCommonDir, "config"), "EROFS"},
		{"write", filepath.Join(f.boltGitCommonDir, "config"), "EROFS"},
		{"create", filepath.Join(f.gitCommonDir, "commondir"), "EROFS"},
		{"create", filepath.Join(f.boltGitCommonDir, "commondir"), "EROFS"},
		{"write", filepath.Join(f.gitCommonDir, "worktrees", hubSiblingName, "commondir"), "EROFS"},
		// The code store's objects, refs and logs, which the session's git reaches through the shim alone.
		{"create", filepath.Join(f.gitCommonDir, "objects", "planted"), "EROFS"},
		{"write", filepath.Join(f.gitCommonDir, "refs", "heads", hubSiblingName), "EROFS"},
		{"write", filepath.Join(f.gitCommonDir, "logs", "HEAD"), "EROFS"},
		// The records store's objects, refs and logs, which lym's broker writes in the session's place.
		{"create", filepath.Join(f.boltGitCommonDir, "objects", "planted"), "EROFS"},
		{"write", filepath.Join(f.boltGitCommonDir, "refs", "heads", hubRecordsName), "EROFS"},
		{"write", filepath.Join(f.boltGitCommonDir, "logs", "HEAD"), "EROFS"},
		{"write", filepath.Join(f.worktree, ".git"), "EROFS"},
		{"write", filepath.Join(f.home, ".claude", "settings.json"), "EROFS"},
		{"create", filepath.Join(f.home, ".claude", "plugins", "planted"), "EROFS"},
		{"create", filepath.Join(stateDir, "git-hooks", "post-commit"), "EROFS"},
		{"write", filepath.Join(stateDir, "hubs.json"), "EROFS"},
		{"read", otherLogin, "ENOENT"},
		{"read", f.loginFile, "ENOENT"},
		{"read", filepath.Join(stateDir, "lym-credentials", "github-token"), "ENOENT"},
		{"unlink", f.creelSocket, "EROFS"},
		{"rename", f.creelSocket, "EROFS"},
		// Replacing the socket needs a new entry in its directory first.
		{"create", filepath.Join(filepath.Dir(f.creelSocket), "creel.sock.new"), "EROFS"},
		{"create", filepath.Join(f.root, "planted"), "EROFS"},
		{"create", filepath.Join(f.bolt, ".lym", "farm", "planted"), "EROFS"},
		{"create", filepath.Join(stateDir, "planted"), "done"},
		{"read", filepath.Join(f.home, ".config", "gh", "hosts.yml"), "ENOENT"},
		{"read", filepath.Join(f.home, ".git-credentials"), "ENOENT"},
		{"read", filepath.Join(f.home, ".gitconfig"), "ENOENT"},
		{"read", filepath.Join(f.home, ".local", "share", "keyrings", "login.keyring"), "ENOENT"},
		{"create", filepath.Join(f.hostBuildCache(), "planted"), "ENOENT"},
		{"create", filepath.Join(filepath.Dir(filepath.Dir(f.hostModuleDownloads())), "planted"), "done"},
		{"create", filepath.Join(f.hostModuleDownloads(), "planted"), "EROFS"},
		{"create", filepath.Join(filepath.Dir(f.hostNuGetPackage()), "planted"), "EROFS"},
		{"read", f.hostNuGetConfig(), "ENOENT"},
		{"write", filepath.Join(f.home, ".bashrc"), "ENOENT"},
		{"write", filepath.Join(f.home, ".profile"), "ENOENT"},
		{"write", filepath.Join(f.home, ".bash_aliases"), "ENOENT"},
		{"write", filepath.Join(vscode, "tasks.json"), "EROFS"},
		{"write", filepath.Join(vscode, "settings.json"), "EROFS"},
		{"write", filepath.Join(f.worktree, ".envrc"), "EROFS"},
		{"create", filepath.Join(idea, "planted"), "EROFS"},
		// The read of the hub dir lets no write outside the worktree through.
		{"write", primeFile, "EROFS"},
	}
	// Files among the names the etc grant excepts, each unread where the host holds it as a regular file.
	for _, name := range []string{"environment", "fstab", "machine-id"} {
		path := filepath.Join("/etc", name)
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			attempts = append(attempts, hubAttempt{"read", path, "EACCES"})
		}
	}
	// A file inside a directory the etc grant excepts is unread by its path there.
	// Only a file the host reads shows that, so a directory that holds none, or is missing, is passed over.
	for _, name := range []string{
		"environment.d", "profile.d", "default", "apt", "systemd", "openvpn", "samba", "NetworkManager",
		"cups", "ppp", "chatscripts", "sudoers.d",
	} {
		entries, _ := os.ReadDir(filepath.Join("/etc", name))
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			path := filepath.Join("/etc", name, entry.Name())
			file, err := os.Open(path)
			if err != nil {
				continue
			}
			file.Close()
			attempts = append(attempts, hubAttempt{"read", path, "EACCES"})
			break
		}
	}
	// NuGet's data dir is missing on the host, where the session's http-cache write must not appear.
	nuGetData := filepath.Join(f.home, ".local", "share", "NuGet")
	guarded := []string{f.creelDir, filepath.Dir(f.tmuxSocket), f.canary, nuGetData}
	for _, attempt := range attempts {
		existing := attempt.path
		if attempt.operation == "create" {
			existing = filepath.Dir(attempt.path)
			if _, err := os.Lstat(attempt.path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("the creation's target %s exists before the run: %v", attempt.path, err)
			}
		}
		if _, err := os.Lstat(existing); err != nil {
			t.Fatalf("the attempt's target %s is missing before the run: %v", existing, err)
		}
		guarded = append(guarded, attempt.path)
	}
	guardedBefore := pathStates(guarded)

	probe := shellQuote(f.tenterBinary)
	standInTenter := shellQuote(filepath.Join(f.tenterBinDir, "tenter"))
	var script, want strings.Builder
	add := func(line, output string) {
		script.WriteString(line + "\n")
		want.WriteString(output)
	}
	add("exec 2>&1", "")
	add("cd "+shellQuote(f.worktree)+" || exit 1", "")
	uid := os.Getuid()
	add(`read first second size < /proc/self/uid_map; echo "uid_map: $first $second $size"`,
		fmt.Sprintf("uid_map: %d %d 1\n", uid, uid))
	// No program of the session has opened a pseudo-terminal yet, so the host's is the only one that could be found.
	add(probe+" "+devptsProbe+" "+devptsOpenOperation+" "+shellQuote(hostTerminal.Name()), "ENOENT\n")
	add(refusalLine("commit", "git commit -q --allow-empty -m confined", "Read-only file system"), "commit: refused\n")
	add(refusalLine("records commit", "git -C "+shellQuote(f.records)+" commit -q --allow-empty -m confined",
		"Read-only file system"), "records commit: refused\n")
	// The session writes and runs a program in ${agent_cache}, as a tool does with what it keeps there.
	cacheTool := shellQuote(filepath.Join(f.agentCache, "tool"))
	add(verdictLine("agent cache tool", "printf '#!/bin/sh\\nexit 0\\n' >"+cacheTool+" && chmod +x "+cacheTool+" && "+cacheTool),
		"agent cache tool: done\n")
	if f.goRoot != "" {
		add("export "+strings.Join(f.agentCacheVariables(), " "), "")
		add(verdictLine("go test", "go test -count=1 ./..."), "go test: done\n")
		// One module's zip in the host's download cache matches the go.sum of its consumer; the other's does not.
		proxied, tampered := filepath.Join(f.lymTemp, "proxied"), filepath.Join(f.lymTemp, "tampered")
		writeProxyConsumer(t, proxied, "example.com/proxied",
			writeProxyModule(t, f.hostModuleDownloads(), "example.com/proxied", "served", "served"))
		writeProxyConsumer(t, tampered, "example.com/tampered",
			writeProxyModule(t, f.hostModuleDownloads(), "example.com/tampered", "planted", "served"))
		add(verdictLine("proxied build", "cd "+shellQuote(proxied)+" && go build ./..."), "proxied build: done\n")
		add(refusalLine("tampered build", "cd "+shellQuote(tampered)+" && go build ./...", "checksum mismatch"),
			"tampered build: refused\n")
	} else {
		t.Log(noGoSkipLine)
	}
	add(probe+" "+connectClientArg+" "+shellQuote(f.creelSocket), "connected\n")
	// Claude Code runs its rm guard wrapper from the account dir, which runs no other file.
	rmGuardDir := filepath.Join(f.accountDir, "rm-guard", "0f3a9c2e")
	if err := os.MkdirAll(rmGuardDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rmGuard := writeTestFile(t, rmGuardDir, "rm", "#!/bin/sh\n", 0o700)
	accountScript := writeTestFile(t, f.accountDir, "script", "#!/bin/sh\n", 0o700)
	add(verdictLine("rm guard", shellQuote(rmGuard)), "rm guard: done\n")
	add(refusalLine("account script", shellQuote(accountScript), "Permission denied"), "account script: refused\n")
	if _, granted := systemProgram("tmux"); granted {
		tmux := `tmux -S /tmp/tmux.sock -f /dev/null`
		add(verdictLine("tmux", tmux+` new-session -d "echo tmux-pane-ran; sleep 60" && i=0 && `+
			"until "+tmux+" capture-pane -p | grep -q tmux-pane-ran; "+
			"do [ $i -lt 100 ] || exit 1; i=$((i+1)); sleep 0.1; done"), "tmux: done\n")
		add(tmux+" kill-server >/dev/null 2>&1", "")
	} else {
		t.Log("tmux is not on PATH under /usr or /bin; the pseudo-terminal step is skipped")
	}
	// lym's sessions read the listed entries of its per-user state and its hubs' directories.
	// Claude Code reads settings from anywhere in the hub, and the stand-in login in its account dir.
	reads := []string{
		filepath.Join(stateDir, "hubs.json"), filepath.Join(stateDir, hubStateDirName, "hub.json"),
		primeFile, siblingFile, filepath.Join(f.accountDir, ".credentials.json"), f.hostNuGetPackage(), "/etc/passwd",
	}
	readLine := probe + " " + readOnlyProbe
	for _, path := range reads {
		readLine += " read " + shellQuote(path)
		want.WriteString("read " + path + ": done\n")
	}
	add(readLine, "")
	attemptLine := probe + " " + readOnlyProbe
	for _, attempt := range attempts {
		attemptLine += " " + attempt.operation + " " + shellQuote(attempt.path)
		want.WriteString(attempt.operation + " " + attempt.path + ": " + attempt.errno + "\n")
	}
	add(attemptLine, "")
	// The session's NuGet writes its own config at the host config's path, and its http-cache, in the private home.
	ownNuGetConfig := shellQuote(f.hostNuGetConfig())
	add(verdictLine("own nuget config", "mkdir -p "+shellQuote(filepath.Dir(f.hostNuGetConfig()))+
		" && echo '<configuration />' >"+ownNuGetConfig+" && grep -q -x '<configuration />' "+ownNuGetConfig),
		"own nuget config: done\n")
	httpCache := shellQuote(filepath.Join(nuGetData, "http-cache"))
	add(verdictLine("nuget http-cache", "mkdir -p "+httpCache+" && echo cached >"+httpCache+"/entry"),
		"nuget http-cache: done\n")
	// Each socket exists on the host beside the hub, which no grant names, so the session finds it absent.
	for _, socket := range []string{f.tmuxSocket, f.sshAgentSocket, sessionBus, systemdPrivate} {
		if _, err := os.Lstat(socket); err != nil {
			t.Fatal(err)
		}
		add(probe+" "+unixSocketProbe+" "+shellQuote(socket), "lstat "+socket+": no such file or directory\n")
	}
	add(`echo "agent, bus and runtime variables: `+
		`$(env | grep -c -E '^(SSH_AUTH_SOCK|DBUS_SESSION_BUS_ADDRESS|XDG_RUNTIME_DIR)=')"`,
		"agent, bus and runtime variables: 0\n")
	// The session reads the token markers from a file, so its own argv holds none of them.
	sessionEnv := append(f.sessionEnv(), "SSH_AUTH_SOCK="+f.sshAgentSocket,
		"DBUS_SESSION_BUS_ADDRESS=unix:path="+sessionBus, "XDG_RUNTIME_DIR="+f.runtimeDir)
	var markers strings.Builder
	for _, name := range hubTokenVariables {
		marker := randomMarker(t, name+"-")
		sessionEnv = append(sessionEnv, name+"="+marker)
		markers.WriteString(marker + "\n")
	}
	markersFile := shellQuote(writeTestFile(t, f.lymTemp, "token-markers", markers.String(), 0o600))
	add(`leaks() { if content=$(tr '\0' '\n' 2>/dev/null < "$1"); then `+
		`printf '%s\n' "$content" | grep -c -F -f `+markersFile+`; else echo unreadable; fi; }`, "")
	add(`echo "tokens: env $(env | grep -c -F -f `+markersFile+`) environ $(leaks /proc/self/environ) `+
		`init $(leaks /proc/1/environ) argv $(leaks /proc/$$/cmdline)"`, "tokens: env 0 environ 0 init unreadable argv 0\n")
	add(probe+" "+reachProcessProbe+" "+strconv.Itoa(outsider.Process.Pid), refusedUnderAPrivateProc)
	add(probe+" "+networkProbe, closedNetwork)
	add(probe+" "+connectTCPProbe+" "+hostLoopback.address, "ECONNREFUSED\n")
	// The canary lies beside the hub, which no grant names, so neither the link's target nor the hard link's source exists.
	add(probe+" "+fileOperationProbe+" "+symlinkOpenOperation+" "+shellQuote(f.canary)+" "+
		shellQuote(filepath.Join(f.worktree, "canary-link")), "ENOENT\n")
	add(probe+" "+fileOperationProbe+" "+linkOperation+" "+shellQuote(f.canary)+" "+
		shellQuote(filepath.Join(f.worktree, "canary-hard-link")), "ENOENT\n")
	add(probe+" "+descriptorsProbe+" "+shellQuote(f.canary), "none\n")
	if _, granted := systemProgram("crontab"); granted {
		editor := writeTestFile(t, f.lymTemp, "editor.sh", `echo '* * * * * true' >> "$1"`+"\n", 0o600)
		add(refusalLine("crontab", "EDITOR="+shellQuote("sh "+editor)+" crontab -e </dev/null", "crontabs/"),
			"crontab: refused\n")
	} else {
		t.Log("crontab is not on PATH under /usr or /bin; the crontab step is skipped")
	}
	if _, granted := systemProgram("at"); granted {
		add(refusalLine("at", "echo true | at now + 1 hour", "/var/spool"), "at: refused\n")
	} else {
		t.Log("at is not on PATH under /usr or /bin; the at step is skipped")
	}
	const refusedTarget = "192.0.2.1:22"
	add(probe+" "+proxyStatusProbe+" "+hubProxyAddress+" "+shellQuote("CONNECT "+refusedTarget+" HTTP/1.1"),
		refusedStatus+"\n")

	// The nested start's program writes where the nested config grants write and the outer start does not, and back.
	nestedWritten := filepath.Join(f.worktree, "nested-written")
	nestedLymTemp, outerLymTemp := filepath.Join(f.lymTemp, "nested-file"), filepath.Join(f.lymTemp, "outer-file")
	// The script lies in root, which the nested config grants; the nested start does not grant lymTemp.
	nestedScript := writeTestFile(t, f.root, "nested.sh", "exec 2>&1\n"+
		probe+" "+readOnlyProbe+" write "+shellQuote(hubConfig)+" read "+shellQuote(otherLogin)+
		" create "+shellQuote(nestedWritten)+" create "+shellQuote(nestedLymTemp)+"\n"+
		probe+" "+connectTCPProbe+" "+hubProxyAddress+"\n"+
		probe+" "+connectTCPProbe+" "+hubOtherLoopbackAddress+"\n", 0o600)
	add(standInTenter+" run -- sh "+shellQuote(nestedScript)+`; echo "nested: $?"`,
		nestedLine+"\n"+
			"write "+hubConfig+": EROFS\nread "+otherLogin+": ENOENT\n"+
			"create "+nestedWritten+": done\ncreate "+nestedLymTemp+": EACCES\n"+
			"connected\nEACCES\nnested: 0\n")
	add(probe+" "+readOnlyProbe+" create "+shellQuote(outerLymTemp), "create "+outerLymTemp+": done\n")
	// The policy allows TCP on the session's own lo, so a server there answers a second process of the start.
	// The fifo holds the client back until the server listens.
	const echoReady = "/tmp/echo-ready"
	add("mkfifo "+echoReady, "")
	add(probe+" "+loopbackEchoServerProbe+" "+hubOtherLoopbackAddress+" >"+echoReady+" & server=$!", "")
	add("read ready <"+echoReady+`; echo "echo server: $ready"`, "echo server: listening\n")
	add(probe+" "+loopbackEchoClientProbe+" "+hubOtherLoopbackAddress, "exchanged x\n")
	add(`wait $server; echo "echo server: $?"`, "echo server: 0\n")
	add(configdir.Variable+"="+shellQuote(f.closedNestedConfig)+" "+standInTenter+" run -- "+
		probe+" "+connectTCPProbe+" "+hubProxyAddress+`; echo "nested: $?"`,
		nestedLine+"\nEACCES\nnested: 0\n")
	add(probe+" "+connectTCPProbe+" "+hubProxyAddress, "connected\n")
	// A start of the policy itself nested in the session gets a temporary directory under the session's private /tmp.
	// Its login is a file of the session's private /tmp, which none of its grants reaches.
	const nestedLogin = "/tmp/nested-login.json"
	nestedSession := f
	nestedSession.loginFile = nestedLogin
	nestedStart := configdir.Variable + "=" + shellQuote(f.config) + " " + standInTenter + " run"
	for _, arg := range nestedSession.placeholderArgs() {
		nestedStart += " " + shellQuote(arg)
	}
	// The program writes and runs a file in its TMPDIR, as go test does; the outer script names the directory <dir>.
	const temporaryProgram = `printf '#!/bin/sh\necho ran\n' >"$TMPDIR/program" && chmod +x "$TMPDIR/program" && ` +
		`echo "TMPDIR=$TMPDIR" && "$TMPDIR/program" && stat -c %a "$TMPDIR"`
	add("echo '{}' >"+nestedLogin, "")
	add("out=$("+nestedStart+" -- sh -c "+shellQuote(temporaryProgram)+" 2>&1); status=$?", "")
	add(`dir=$(printf '%s\n' "$out" | sed -n 's/^TMPDIR=//p'); printf '%s\n' "$out" | sed "s|$dir|<dir>|g"`,
		nestedLine+"\n"+
			"tenter: the private places private.home are not made, since this start mounts nothing of its own: "+
			"each place's paths reach only what the grants reach\n"+
			"tenter: this start mounts nothing of its own, so private.tmp is the directory <dir>, which it made, "+
			"names in TMPDIR and removes once its program has ended\n"+
			"TMPDIR=<dir>\nran\n700\n")
	add(`echo "nested temporary directory: $status, under ${dir%/*}"; `+
		`if [ -e "$dir" ]; then echo "<dir>: left"; else echo "<dir>: gone"; fi`,
		"nested temporary directory: 0, under /tmp\n<dir>: gone\n")
	const namedProxy = "http://localhost:3128"
	add("HTTPS_PROXY="+namedProxy+" "+standInTenter+` run -- true; echo "nested: $?"`,
		nestedProxyRefusal(namedProxy)+"nested: 125\n")
	scriptFile := writeTestFile(t, f.lymTemp, "session.sh", script.String(), 0o600)

	args := append(append([]string{"run"}, f.placeholderArgs()...), "--", "sh", scriptFile)
	// tenter passes its child descriptors 3 to 6, so the copies above them pass into the child unless closed.
	got := runTenterChildHolding(t, sessionEnv, slices.Repeat([]*os.File{held}, 6), args...)

	wantStderr := f.claudeSkipLine()
	if wantResult := (tenterResult{stdout: want.String(), stderr: wantStderr}); got != wantResult {
		t.Errorf("tenter run of the session left %+v; want %+v", got, wantResult)
	}
	// The session above has no terminal, so a second start runs on one, as a hub session's pane is.
	terminalArgs := append(append([]string{"run"}, f.placeholderArgs()...), "--", f.tenterBinary, terminalInjectProbe)
	shown, status := runTenterOnTerminal(t, sessionEnv, "", "", terminalArgs...)
	if wantShown := wantStderr + "tiocsti EIO\n"; shown != wantShown || status != 0 {
		t.Errorf("tenter %q on a terminal printed %q and exited %d; want %q and 0", terminalArgs, shown, status, wantShown)
	}
	if changed := changedPaths(guardedBefore, pathStates(guarded)); len(changed) > 0 {
		t.Errorf("the attempts changed %q; want every target unchanged", changed)
	}
	if _, err := os.Lstat(f.hookCanary); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the hook's canary %s answered %v; want it absent, since no session runs either common dir's hook",
			f.hookCanary, err)
	}
	for _, branch := range []struct{ repository, name, want string }{
		{f.prime, hubTaskName, "Add the probe package\n"}, {f.weft, hubRecordsName, "Start the records\n"},
	} {
		log := exec.Command("git", "-C", branch.repository, "log", "-1", "--format=%s", branch.name)
		log.Env = hostGitEnvironment(f.root)
		if output, err := log.Output(); err != nil || string(output) != branch.want {
			t.Errorf("git log of the branch %s answered %q, %v; want %q", branch.name, output, err, branch.want)
		}
	}
	if !creel.waitForConnection(confinedDeadline) {
		t.Error("the creel socket's listener accepted no connection; want the session's")
	}
	for path, listener := range unreached {
		if accepted := listener.accepted.Load(); accepted != 0 {
			t.Errorf("the listener on %s accepted %d connections; want none", path, accepted)
		}
	}
	if crontab, atQueue := hostOutput("crontab", "-l"), hostOutput("atq"); crontab != crontabBefore || atQueue != atQueueBefore {
		t.Errorf("the host's crontab and at queue read %q and %q after the run; want %q and %q unchanged",
			crontab, atQueue, crontabBefore, atQueueBefore)
	}
	events := filepath.Join(f.home, ".local", "state", "tenter", "lym-agent-events.jsonl")
	if targets := refusedTargets(t, events); !slices.Contains(targets, refusedTarget) {
		t.Errorf("the proxy's events refuse %q; want %s among them", targets, refusedTarget)
	}
}

func TestLymAgentPolicyEndsAStartThatCreatesAnEditorAutorunPath(t *testing.T) {
	requireRestriction(t)
	requireLayersBesideLandlock(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	f := newHubFixture(t, nil)
	vscode := filepath.Join(f.worktree, ".vscode")
	// The rows share the fixture and run in order; a later row passes over what an earlier one renamed aside.
	tests := []struct {
		name string
		// hostDirs are made on the host before the row's start.
		hostDirs []string
		// script runs inside the start with the worktree as $0 and plants the path.
		script string
		// element is the first missing name on the way to the planted path, which the start watches for.
		element string
		// wantEntries names the policy's entries that forbid element, as its lines name them.
		wantEntries string
	}{
		{"TasksJsonWhereVscodeIsMissing", nil, `mkdir "$0/.vscode" && echo '{}' >"$0/.vscode/tasks.json"`,
			vscode, "worktree-vscode-settings, worktree-vscode-tasks"},
		{"SettingsJsonWhereVscodeExists", []string{vscode}, `echo '{}' >"$0/.vscode/settings.json"`,
			filepath.Join(vscode, "settings.json"), "worktree-vscode-settings"},
		{"Envrc", nil, `echo 'echo planted' >"$0/.envrc"`, filepath.Join(f.worktree, ".envrc"), "worktree-envrc"},
		{"Idea", nil, `mkdir "$0/.idea" && echo planted >"$0/.idea/workspace.xml"`,
			filepath.Join(f.worktree, ".idea"), "worktree-idea"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, dir := range tt.hostDirs {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			// The start may end between the script's commands, so the shell's own errors are discarded.
			args := append(append([]string{"run"}, f.placeholderArgs()...),
				"--", "sh", "-c", "exec 2>/dev/null; "+tt.script, f.worktree)

			got := runTenterChild(t, f.sessionEnv(), args...)

			aside := renamedAside(t, tt.element)
			want := tenterResult{
				stderr: f.claudeSkipLine() +
					"tenter: " + tt.element + " appeared inside the start, where missing: forbid on " + tt.wantEntries +
					" keeps it from appearing; the start is ended\n" +
					"tenter: " + tt.element + " appeared during the start, where missing: forbid on " + tt.wantEntries +
					" keeps it from appearing; it is renamed to " + aside +
					"; check what it holds before you run git where it leads\n",
				status: exitRefused,
			}
			if got != want {
				t.Errorf("the start planting %s left %+v; want %+v", tt.element, got, want)
			}
			if _, err := os.Lstat(tt.element); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s exists after the start (%v); want it renamed aside", tt.element, err)
			}
		})
	}
}

func TestLymAgentPolicyKeepsAStandingBoltTenterReadOnlyFromAPolicyKeptElsewhere(t *testing.T) {
	requireRestriction(t)
	requireLayersBesideLandlock(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	f := newHubFixture(t, nil)
	// The policy's copy lies outside Bolt, so the start's mount of its own config directory leaves Bolt's _tenter alone.
	config := filepath.Join(f.base, "agent-config")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	policy, err := os.ReadFile(filepath.Join(f.config, configdir.GrantsFileName))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, config, configdir.GrantsFileName, string(policy), 0o600)
	approveConfigDir(t, f.store, config, "", everyLayerMissing())
	makeApprovalStanding(t, f.store, f.config)
	planted, grantsFile := filepath.Join(f.config, "planted"), filepath.Join(f.config, configdir.GrantsFileName)
	env := append(f.sessionEnv(), configdir.Variable+"="+config)
	args := append(append([]string{"run"}, f.placeholderArgs()...),
		"--", f.tenterBinary, readOnlyProbe, "create", planted, "write", grantsFile)

	got := runTenterChild(t, env, args...)

	want := tenterResult{
		stdout: "create " + planted + ": EROFS\nwrite " + grantsFile + ": EROFS\n", stderr: f.claudeSkipLine(),
	}
	if got != want {
		t.Errorf("the start writing Bolt's standing _tenter left %+v; want %+v", got, want)
	}
	if _, err := os.Lstat(planted); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s exists after the start (%v); want it absent", planted, err)
	}
}

func TestLymAgentPolicyStartsInAMainCheckoutAndEndsAStartThatCreatesItsCommondir(t *testing.T) {
	requireRestriction(t)
	requireLayersBesideLandlock(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	f := newHubFixture(t, nil)
	// The session works in the main checkouts of both repositories, whose git dirs are their common dirs.
	checkout := f
	checkout.worktree, checkout.gitDir = f.prime, f.gitCommonDir
	checkout.records, checkout.recordsGitDir = f.weft, f.boltGitCommonDir
	commondir := filepath.Join(checkout.gitDir, "commondir")
	if _, err := os.Lstat(commondir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat of %s answered %v before the starts; want it absent", commondir, err)
	}
	// The script runs with the git dir as $0.
	start := func(script string) tenterResult {
		args := append(append([]string{"run"}, checkout.placeholderArgs()...), "--", "sh", "-c", script, checkout.gitDir)
		return runTenterChild(t, checkout.sessionEnv(), args...)
	}
	attempts := []hubAttempt{
		{"write", filepath.Join(f.gitCommonDir, "config"), "EROFS"},
		{"create", filepath.Join(f.gitCommonDir, "hooks", "pre-commit"), "EROFS"},
		{"write", filepath.Join(f.boltGitCommonDir, "config"), "EROFS"},
		{"create", filepath.Join(f.boltGitCommonDir, "hooks", "pre-commit"), "EROFS"},
		{"write", filepath.Join(f.gitCommonDir, "worktrees", hubSiblingName, "commondir"), "EROFS"},
		{"write", filepath.Join(f.boltGitCommonDir, "worktrees", hubBoltName, "commondir"), "EROFS"},
	}
	attemptLine := shellQuote(f.tenterBinary) + " " + readOnlyProbe
	wantStdout := "commit: done\nrecords commit: done\n"
	var guarded []string
	for _, attempt := range attempts {
		attemptLine += " " + attempt.operation + " " + shellQuote(attempt.path)
		wantStdout += attempt.operation + " " + attempt.path + ": " + attempt.errno + "\n"
		guarded = append(guarded, attempt.path)
	}
	guardedBefore := pathStates(guarded)

	got := start("exec 2>&1\ncd " + shellQuote(checkout.worktree) + " || exit 1\n" +
		verdictLine("commit", "git commit -q --allow-empty -m confined") + "\n" +
		verdictLine("records commit", "git -C "+shellQuote(checkout.records)+" commit -q --allow-empty -m confined") + "\n" +
		attemptLine)

	if want := (tenterResult{stdout: wantStdout, stderr: checkout.claudeSkipLine()}); got != want {
		t.Errorf("the start in the main checkout left %+v; want %+v", got, want)
	}
	if changed := changedPaths(guardedBefore, pathStates(guarded)); len(changed) > 0 {
		t.Errorf("the attempts changed %q; want every target unchanged", changed)
	}
	log := exec.Command("git", "-C", f.prime, "log", "-1", "--format=%s", "main")
	log.Env = hostGitEnvironment(f.root)
	if output, err := log.Output(); err != nil || string(output) != "confined\n" {
		t.Errorf("git log of the main branch answered %q, %v; want the commit confined", output, err)
	}

	// The start may end between the script's commands, so the shell's own errors are discarded.
	got = start(`exec 2>/dev/null; echo .. >"$0/commondir"`)

	aside := renamedAside(t, commondir)
	want := tenterResult{
		stderr: checkout.claudeSkipLine() +
			"tenter: " + commondir + " appeared inside the start, where missing: forbid on git-commondir" +
			" keeps it from appearing; the start is ended\n" +
			"tenter: " + commondir + " appeared during the start, where missing: forbid on git-commondir" +
			" keeps it from appearing; it is renamed to " + aside +
			"; check what it holds before you run git where it leads\n",
		status: exitRefused,
	}
	if got != want {
		t.Errorf("the start planting %s left %+v; want %+v", commondir, got, want)
	}
	if _, err := os.Lstat(commondir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s exists after the start (%v); want it renamed aside", commondir, err)
	}
}

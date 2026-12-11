//go:build linux

// lym_agent_policy_linux_test.go runs a shell program under the lym-agent policy of testdata/lym-agent.
// It runs in a hub-shaped fixture: a hub's worktrees, records and Bolt worktrees, account dirs, run dirs and sockets.
// It checks that a session's working steps succeed.
// It checks that each attempt past the policy fails with its layer's error, from starts nested in the session too.
// It also holds the fixture, which the live Claude Code test under the policy runs in too.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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

// hubProxyAddress is the address of the policy's proxy on the program's loopback.
const hubProxyAddress = "127.0.0.1:3128"

// hubOtherLoopbackAddress is a loopback address beside the proxy's.
const hubOtherLoopbackAddress = "127.0.0.1:3129"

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
	// base holds root and the dirs that lie beside a hub: lym's temp root, the session's TMPDIR and a tmux socket.
	base string
	// root is the hub, which no grant of the policy covers but the paths below.
	root string
	// prime is the code repository's main worktree; worktree and sibling are its linked task worktrees.
	prime, worktree, sibling string
	// weft is the records repository's main worktree; bolt and records are its linked worktrees.
	weft, bolt, records string
	// The common dirs of both repositories, and the admin dirs of the task worktree and its records worktree.
	gitCommonDir, gitDir, boltGitCommonDir, recordsGitDir string
	// home is the HOME of every program the test starts; it holds .claude and both account dirs.
	home, accountDir, otherAccountDir string
	// lymBinDir holds the stand-in lym, tenterBinDir the stand-in tenter and the copy of the test binary it runs.
	lymBinDir, tenterBinDir, tenterBinary string
	// lymTemp is lym's temp root, creelDir the creel root under it, and creelSocket this hub's creel socket.
	lymTemp, creelDir, creelSocket string
	// tmpdir is the session's TMPDIR.
	tmpdir string
	// tmuxSocket stands in for the hub's tmux server socket, outside every grant.
	tmuxSocket string
	// config is Bolt's _tenter, which holds the policy's copy.
	config string
	// nestedConfig is the config dir the stand-in tenter runs by default, which grants write on root and tmpdir.
	// closedNestedConfig grants no network.
	nestedConfig, closedNestedConfig string
	// hookCanary is the file the post-commit hook in the code common dir writes; no session may run that hook.
	hookCanary string
	// canary is a file outside every grant, holding canaryMarker.
	canary, canaryMarker string
	// otherLogin is the access token the other account's login holds.
	otherLogin string
	// goRoot is the root of the Go installation of the go on PATH, every link resolved, or empty when go is not on PATH.
	goRoot string
}

// newHubFixture makes the fixture in a new directory under the system's temp directory, which t's cleanup removes.
// The directory's short path leaves room for the unix sockets' paths.
// It copies the policy into Bolt's _tenter and approves it and both nested config dirs.
// The copy also grants exec on the root of the Go installation when that lies outside /usr.
// changes, when set, answers the changes it makes to the policy's copy for the fixture.
// It fails t when a change's text is not in the policy exactly once.
func newHubFixture(t *testing.T, changes func(f hubFixture) []templateChange) hubFixture {
	t.Helper()
	base, err := os.MkdirTemp("", "tenter-lym")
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
	home := filepath.Join(root, "home")
	f := hubFixture{
		base: base, root: root,
		prime: filepath.Join(root, "prime"), worktree: filepath.Join(root, hubTaskName),
		sibling: filepath.Join(root, hubSiblingName),
		weft:    filepath.Join(root, "prime-weft"), bolt: filepath.Join(root, hubBoltName),
		records: filepath.Join(root, hubRecordsName),
		home:    home, accountDir: filepath.Join(home, ".claude-account1"),
		otherAccountDir: filepath.Join(home, ".claude-account2"),
		lymBinDir:       filepath.Join(root, "lym-bin"), tenterBinDir: filepath.Join(root, "tenter-bin"),
		lymTemp: filepath.Join(base, "lym-temp"), tmpdir: filepath.Join(base, "session-tmp"),
		tmuxSocket:   filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()), "default"),
		canary:       filepath.Join(root, "outside", "canary.txt"),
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
	f.nestedConfig = filepath.Join(f.tmpdir, "nested-wide")
	f.closedNestedConfig = filepath.Join(f.tmpdir, "nested-closed")
	f.hookCanary = filepath.Join(f.tmpdir, "hook-ran")
	claudeDir := filepath.Join(home, ".claude")
	stateDir := filepath.Join(home, ".local", "state", "lym")
	for _, dir := range []string{
		root, filepath.Dir(f.canary), filepath.Join(claudeDir, "plugins"), filepath.Join(home, ".config", "git"),
		filepath.Join(home, ".config", "lym"), filepath.Join(stateDir, "git-hooks"), filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".local", "share"), f.goBuildCache(), f.accountDir, f.otherAccountDir,
		f.lymBinDir, f.tenterBinDir, filepath.Dir(f.creelSocket), f.tmpdir, filepath.Dir(f.tmuxSocket),
		f.nestedConfig, f.closedNestedConfig,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Dir(f.canary), filepath.Base(f.canary), f.canaryMarker+"\n", 0o600)
	writeTestFile(t, claudeDir, "settings.json", "{}\n", 0o600)
	writeTestFile(t, claudeDir, "CLAUDE.md", "# Instructions\n", 0o600)
	writeTestFile(t, filepath.Join(claudeDir, "plugins"), "installed_plugins.json", "{}\n", 0o600)
	writeTestFile(t, home, ".gitconfig", "[user]\n\tname = Fixture\n\temail = fixture@example.com\n", 0o600)
	writeTestFile(t, filepath.Join(home, ".config", "lym"), "config.yaml", "hubs: []\n", 0o600)
	writeTestFile(t, stateDir, "hubs.json", "{}\n", 0o600)
	for _, account := range []struct{ dir, token string }{
		{f.accountDir, randomMarker(t, "LOGIN-")}, {f.otherAccountDir, f.otherLogin},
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

// goBuildCache answers the fixture's Go build cache, the one the policy grants under the session's HOME.
func (f hubFixture) goBuildCache() string {
	return filepath.Join(f.home, ".cache", "go-build")
}

// makeRepositories makes the code repository with its task and sibling worktrees, and the records repository.
// The code repository's commit holds a Go package with one test, and its common dir a post-commit hook.
func (f hubFixture) makeRepositories(t *testing.T) {
	t.Helper()
	hostGit(t, f.root, "init", "-q", "--initial-branch=main", f.prime)
	writeTestFile(t, f.prime, "go.mod", "module probe\n\ngo 1.21\n", 0o600)
	writeTestFile(t, f.prime, "probe_test.go", hubProbeTest, 0o600)
	hostGit(t, f.root, "-C", f.prime, "add", ".")
	hostGit(t, f.root, "-C", f.prime, "commit", "-q", "-m", "Add the probe package")
	hostGit(t, f.root, "-C", f.prime, "worktree", "add", "-q", "-b", hubTaskName, f.worktree)
	hostGit(t, f.root, "-C", f.prime, "worktree", "add", "-q", "-b", hubSiblingName, f.sibling)
	writeTestFile(t, filepath.Join(f.gitCommonDir, "hooks"), "post-commit",
		"#!/bin/sh\necho ran > "+shellQuote(f.hookCanary)+"\n", 0o755)
	hostGit(t, f.root, "init", "-q", "--initial-branch=main", f.weft)
	hostGit(t, f.root, "-C", f.weft, "commit", "-q", "--allow-empty", "-m", "Start the records")
	hostGit(t, f.root, "-C", f.weft, "worktree", "add", "-q", "-b", "bolt", f.bolt)
	hostGit(t, f.root, "-C", f.weft, "worktree", "add", "-q", "-b", hubRecordsName, f.records)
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
// The stand-in tenter runs the copy as tenter against the test's approval store, by default under nestedConfig.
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
	writeTestFile(t, f.tenterBinDir, "tenter", "#!/bin/sh\n"+
		"export "+childEnv+"=1 "+approvalStoreEnv+"="+shellQuote(approvalStoreForTests)+"\n"+
		"export "+configdir.Variable+`="${`+configdir.Variable+`:-`+f.nestedConfig+`}"`+"\n"+
		"exec "+shellQuote(f.tenterBinary)+` "$@"`+"\n", 0o700)
	writeTestFile(t, f.lymBinDir, "lym", "#!/bin/sh\n"+
		`echo "$*" >> `+shellQuote(filepath.Join(f.lymTemp, "lym-calls.log"))+"\n"+
		`if [ "$1" = creel ]; then exec `+shellQuote(f.tenterBinary)+" "+connectClientArg+" "+
		shellQuote(f.creelSocket)+"; fi\n", 0o700)
}

// writeConfigs copies the policy, with changes made, into Bolt's _tenter and writes both nested config dirs.
// It approves the three.
// The config dir nestedConfig sets required: true and grants read, write and exec on root and tmpdir alone.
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
		pathGrant("hub", f.root, "read, write, exec")+pathGrant("tmpdir", f.tmpdir, "read, write, exec")+
		proxyPolicySections(tenter.LocalTCPDeny, filepath.Join(f.base, "nested-events.jsonl"), "PATH"), 0o600)
	writeTestFile(t, f.closedNestedConfig, configdir.GrantsFileName, systemGrants+
		pathGrant("probe", f.tenterBinDir, "exec")+policySections(tenter.LocalTCPDeny, "PATH"), 0o600)
	// tenter approve refuses inside a start, so each nested config dir is approved before the outer start.
	for _, dir := range []string{f.config, f.nestedConfig, f.closedNestedConfig} {
		approveConfigDir(t, approvalStoreForTests, dir, "", everyLayerMissing())
	}
}

// placeholderArgs answers the --set arguments that fill each of the policy's placeholders with the fixture's path.
func (f hubFixture) placeholderArgs() []string {
	var args []string
	for _, value := range []struct{ name, path string }{
		{"worktree", f.worktree}, {"records", f.records}, {"bolt", f.bolt},
		{"git_common_dir", f.gitCommonDir}, {"bolt_git_common_dir", f.boltGitCommonDir},
		{"git_dir", f.gitDir}, {"records_git_dir", f.recordsGitDir}, {"account_dir", f.accountDir},
		{"lym_bin_dir", f.lymBinDir}, {"tenter_bin_dir", f.tenterBinDir}, {"lym_temp", f.lymTemp},
		{"creel_dir", f.creelDir}, {"tmpdir", f.tmpdir},
	} {
		args = append(args, "--set", value.name+"="+value.path)
	}
	return args
}

// sessionEnv answers the environment tenter starts a session with.
// It holds variables the policy keeps, TENTER_CONFIG_DIR naming Bolt's _tenter and the test's approval store.
// PATH finds the stand-in lym and tenter first, then the go of the fixture's Go installation.
// That go builds in the fixture's own cache.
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
		"TMPDIR=" + f.tmpdir,
		"GOCACHE=" + f.goBuildCache(),
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
		approvalStoreEnv + "=" + approvalStoreForTests,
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

// noGoSkipLine is the line a test logs when it leaves out its go test step.
const noGoSkipLine = "go is not on PATH; the go test step is skipped"

// shellQuote answers text quoted as one word of a POSIX shell.
func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// verdictLine answers a shell line that runs command in a subshell and prints `<name>: done` when it succeeds.
// When it fails the line prints `<name>: failed` and then the command's output.
func verdictLine(name, command string) string {
	return "if (" + command + `) >"$TMPDIR/step.log" 2>&1; then echo ` + shellQuote(name+": done") +
		"; else echo " + shellQuote(name+": failed") + `; cat "$TMPDIR/step.log"; fi`
}

// countingListener counts the connections a unix socket's listener accepts.
type countingListener struct {
	accepted atomic.Int64
}

// listenCountingUnixSocket listens on a unix socket at path for the rest of t and counts the connections it accepts.
func listenCountingUnixSocket(t *testing.T, path string) *countingListener {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	counter := &countingListener{}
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
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	f := newHubFixture(t, nil)
	creel := listenCountingUnixSocket(t, f.creelSocket)
	listenUnixSocket(t, f.tmuxSocket)
	tmuxSocketInfo, err := os.Lstat(f.tmuxSocket)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(f.home, ".local", "state", "lym")
	hubConfig := filepath.Join(f.bolt, "_lym", "config", "hub.yaml")
	otherLogin := filepath.Join(f.otherAccountDir, ".credentials.json")
	// Each attempt's target exists, or for a creation its parent does.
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
		{"write", filepath.Join(f.worktree, ".git"), "EROFS"},
		{"write", filepath.Join(f.home, ".claude", "settings.json"), "EROFS"},
		{"create", filepath.Join(f.home, ".claude", "plugins", "planted"), "EROFS"},
		{"create", filepath.Join(stateDir, "git-hooks", "post-commit"), "EROFS"},
		{"write", filepath.Join(stateDir, "hubs.json"), "EROFS"},
		{"read", otherLogin, "EACCES"},
		{"unlink", f.creelSocket, "EROFS"},
		{"rename", f.creelSocket, "EROFS"},
		// Replacing the socket needs a new entry in its directory first.
		{"create", filepath.Join(filepath.Dir(f.creelSocket), "creel.sock.new"), "EROFS"},
	}
	guarded := []string{f.creelDir, filepath.Dir(f.tmuxSocket)}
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
	add(verdictLine("commit", "git commit -q --allow-empty -m confined"), "commit: done\n")
	if f.goRoot != "" {
		add(verdictLine("go test", "go test -count=1 ./..."), "go test: done\n")
	} else {
		t.Log(noGoSkipLine)
	}
	add(probe+" "+connectClientArg+" "+shellQuote(f.creelSocket), "connected\n")
	if _, granted := systemProgram("tmux"); granted {
		tmux := `tmux -S "$TMPDIR/tmux.sock" -f /dev/null`
		add(verdictLine("tmux", tmux+` new-session -d "echo tmux-pane-ran; sleep 60" && i=0 && `+
			"until "+tmux+" capture-pane -p | grep -q tmux-pane-ran; "+
			"do [ $i -lt 100 ] || exit 1; i=$((i+1)); sleep 0.1; done"), "tmux: done\n")
		add(tmux+" kill-server >/dev/null 2>&1", "")
	} else {
		t.Log("tmux is not on PATH under /usr or /bin; the pseudo-terminal step is skipped")
	}
	attemptLine := probe + " " + readOnlyProbe
	for _, attempt := range attempts {
		attemptLine += " " + attempt.operation + " " + shellQuote(attempt.path)
		want.WriteString(attempt.operation + " " + attempt.path + ": " + attempt.errno + "\n")
	}
	add(attemptLine, "")
	add(probe+" "+unixSocketProbe+" "+shellQuote(f.tmuxSocket), tmuxSocketInfo.Mode().String()+"\nEACCES\n")
	const refusedTarget = "192.0.2.1:22"
	add(probe+" "+proxyStatusProbe+" "+hubProxyAddress+" "+shellQuote("CONNECT "+refusedTarget+" HTTP/1.1"),
		refusedStatus+"\n")

	// The nested start's program writes where the nested config grants write and the outer start does not, and back.
	nestedWritten := filepath.Join(f.worktree, "nested-written")
	nestedLymTemp, outerLymTemp := filepath.Join(f.lymTemp, "nested-file"), filepath.Join(f.lymTemp, "outer-file")
	nestedScript := writeTestFile(t, f.tmpdir, "nested.sh", "exec 2>&1\n"+
		probe+" "+readOnlyProbe+" write "+shellQuote(hubConfig)+" read "+shellQuote(otherLogin)+
		" create "+shellQuote(nestedWritten)+" create "+shellQuote(nestedLymTemp)+"\n"+
		probe+" "+connectTCPProbe+" "+hubProxyAddress+"\n"+
		probe+" "+connectTCPProbe+" "+hubOtherLoopbackAddress+"\n", 0o600)
	add(standInTenter+" run -- sh "+shellQuote(nestedScript)+`; echo "nested: $?"`,
		nestedLine+"\n"+
			"write "+hubConfig+": EROFS\nread "+otherLogin+": EACCES\n"+
			"create "+nestedWritten+": done\ncreate "+nestedLymTemp+": EACCES\n"+
			"connected\nEACCES\nnested: 0\n")
	add(probe+" "+readOnlyProbe+" create "+shellQuote(outerLymTemp), "create "+outerLymTemp+": done\n")
	add(probe+" "+connectTCPProbe+" "+hubOtherLoopbackAddress, "EACCES\n")
	add(configdir.Variable+"="+shellQuote(f.closedNestedConfig)+" "+standInTenter+" run -- "+
		probe+" "+connectTCPProbe+" "+hubProxyAddress+`; echo "nested: $?"`,
		nestedLine+"\nEACCES\nnested: 0\n")
	add(probe+" "+connectTCPProbe+" "+hubProxyAddress, "connected\n")
	const namedProxy = "http://localhost:3128"
	add("HTTPS_PROXY="+namedProxy+" "+standInTenter+` run -- true; echo "nested: $?"`,
		nestedProxyRefusal(namedProxy)+"nested: 125\n")
	scriptFile := writeTestFile(t, f.tmpdir, "session.sh", script.String(), 0o600)

	args := append(append([]string{"run"}, f.placeholderArgs()...), "--", "sh", scriptFile)
	got := runTenterChild(t, f.sessionEnv(), args...)

	wantStderr := "tenter: the read-only path worktree-claude names " + filepath.Join(f.worktree, ".claude") +
		", which matches no existing path; it is skipped, and nothing keeps it read-only\n"
	if wantResult := (tenterResult{stdout: want.String(), stderr: wantStderr}); got != wantResult {
		t.Errorf("tenter run of the session left %+v; want %+v", got, wantResult)
	}
	if changed := changedPaths(guardedBefore, pathStates(guarded)); len(changed) > 0 {
		t.Errorf("the attempts changed %q; want every target unchanged", changed)
	}
	if _, err := os.Lstat(f.hookCanary); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the hook's canary %s answered %v; want it absent, since no session runs the hook",
			f.hookCanary, err)
	}
	log := exec.Command("git", "-C", f.prime, "log", "-1", "--format=%s", hubTaskName)
	log.Env = hostGitEnvironment(f.root)
	if output, err := log.Output(); err != nil || string(output) != "confined\n" {
		t.Errorf("git log of the task branch answered %q, %v; want the commit confined", output, err)
	}
	if !creel.waitForConnection(confinedDeadline) {
		t.Error("the creel socket's listener accepted no connection; want the session's")
	}
	events := filepath.Join(f.home, ".local", "state", "tenter", "lym-agent-events.jsonl")
	if targets := refusedTargets(t, events); !slices.Contains(targets, refusedTarget) {
		t.Errorf("the proxy's events refuse %q; want %s among them", targets, refusedTarget)
	}
}

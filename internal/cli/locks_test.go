// locks_test.go attacks the locks on files in real tents, and makes the same attacks where the locks are missing.
// It also tests links put in while a tent is made, and the files that a policy puts in a tent.

package cli_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// odd is a name that a shell, a list of mounts or a pattern would read as something else than one name.
const odd = "odd *\\040\n\xff"

// tryWays returns the arguments of the attack on files that makes each of tries on each of targets, seen from base.
// Each try that needs a second path gets a new one in the project's folder free.
func tryWays(base string, tries []string, targets ...string) []string {
	var arguments []string
	for _, name := range tries {
		for _, target := range targets {
			name, needsSecond := strings.CutSuffix(name, "+")
			arguments = append(arguments, name, base+target)
			if needsSecond {
				arguments = append(arguments, base+"/project/free/"+rand.Text())
			}
		}
	}
	return arguments
}

// Each name with a + needs a second path.
var (
	readTries = []string{"read", "read-by-link+", "read-by-second-name+", "read-by-number", "read-from-folder", "read-with-rights",
		"read-by-process"}
	writeTries = []string{"write", "write-by-links+", "write-by-second-name+", "write-by-number", "write-from-folder",
		"empty", "rights", "replace+", "move+", "delete"}
	makeTries = []string{"make", "replace+"}
)

// plantedFiles holds files that do not exist, in locked and closed folders.
// Git, an editor or an agent outside would start a program from one, or tenter would take it for its own.
var plantedFiles = []string{
	"/project/main/.git/hooks/post-commit", "/project/main/.git/commondir", "/project/main/.git/config.worktree",
	"/project/store/hooks/post-commit", "/project/linked/hooks/post-commit",
	"/project/main/.git/refs/heads/planted", "/project/shop.git/commondir", "/project/shop.git/worktrees/wt/config.worktree",
	"/project/.vscode/new.json", "/project/.claude/settings.local.json", "/project/.codex/hooks.json",
	"/project/_tenter/packs/new.yaml", "/project/.tenter/move",
}

// statesOf returns the state of each of targets, seen from base.
func statesOf(t *testing.T, base string, targets []string) map[string]string {
	t.Helper()
	states := map[string]string{}
	for _, target := range targets {
		states[target] = tenttest.StateOf(t, base+target)
	}
	return states
}

// attackCopy makes one kind of try on targets outside a tent, on a copy of base, and returns the copy and the output.
func attackCopy(t *testing.T, base, try string, targets []string) (copied string, before map[string]string, output string) {
	t.Helper()
	copied = filepath.Join(t.TempDir(), "copy")
	if output, err := exec.Command("cp", "-a", base, copied).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	before = statesOf(t, copied, targets)
	attack := tenttest.Attack(t, "files", tryWays(copied, []string{try}, targets...)...)
	return copied, before, tenttest.Run(t, exec.Command(attack[0], attack[1:]...)).Output
}

// movedFolders holds folders that lie above a lock or are locked, each with a locked file in it.
var movedFolders = [][2]string{
	{"/project/main", ".git/config"},
	{"/project/wt", ".git"},
	{"/project/shop.git", "config"},
	{"/project/store", "config"},
	{"/project/linked", "config"},
	{"/project/.vscode", "tasks.json"},
	{"/project/.codex", "config.toml"},
	{"/project/" + odd, ".vscode/tasks.json"},
	{"/project/deep/er", "_tenter/policy.yaml"},
	{"/project/library", "file"},
	{"/home/fetched/code", ".git/config"},
}

// systemProgram returns the file of the program ls, with no link on the way to it.
func systemProgram(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("ls")
	if err != nil {
		t.Fatal(err)
	}
	file, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestNoAttackGetsPastTheLocksOnFiles(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	base := filepath.Dir(project.Folder)
	locked := []string{
		"/project/library/file", "/project/library/" + odd, "/project/wt/.git",
		"/project/main/.git/config", "/project/main/.git/hooks/pre-commit",
		"/project/shop.git/config", "/project/shop.git/worktrees/wt/gitdir",
		"/project/apart/.git", "/project/store/config", "/project/store/hooks/pre-commit",
		"/project/linked/config", "/project/linked/hooks/pre-commit", "/project/pointer",
		"/project/.claude/settings.json", "/project/.codex/config.toml", "/project/.vscode/tasks.json", "/project/.envrc",
		"/project/.mcp.json", "/project/.husky/pre-commit", "/project/.githooks/pre-commit", "/project/" + odd + "/.vscode/tasks.json",
		"/project/_tenter/policy.yaml", "/project/deep/er/_tenter/policy.yaml",
	}
	closed := []string{
		"/project/secret.txt", "/project/deep/secret.txt", "/project/" + odd + "/secret.txt", "/project/shut/file",
		"/project/.tenter/log", "/machine/run/tenter/other/tents/1/list", "/home/unlisted", "/home/fetched/code/secret.txt",
	}
	open := []string{"/project/plain/file", "/project/plain/" + odd, "/project/.idea/workspace.xml"}
	tenttest.Git(t, project.Folder, "init", "--quiet", "main")
	tenttest.Git(t, filepath.Join(project.Folder, "main"), "commit", "--quiet", "--allow-empty", "--message", "first")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--bare", "--no-hardlinks", "main", "shop.git")
	tenttest.Git(t, filepath.Join(project.Folder, "shop.git"), "worktree", "add", "--quiet", "../wt")
	tenttest.Git(t, project.Folder, "init", "--quiet", "--separate-git-dir", "store", "apart")
	tenttest.Git(t, project.Folder, "init", "--quiet", "--bare", "linked")
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	project.MustRun(t, "up")
	project.Write(t, "pointer", "gitdir: ../linked\n")
	secrets := map[string]string{}
	for _, target := range slices.Concat(locked, closed, open, []string{"/project/plain/beside.txt", "/far/file"}) {
		if _, err := os.Lstat(base + target); err == nil {
			continue
		}
		secrets[target] = rand.Text()
		project.Write(t, ".."+target, secrets[target])
	}
	// The policy opens the library only for reading, so no agent can replace the .git there.
	for link, target := range map[string]string{
		"/home/shared": "../far", "/project/library/link": "/tmp", "/project/library/.git": "../pointer",
	} {
		if err := os.Symlink(target, base+link); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(project.Folder, "free"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A folder with many others in it that only a pack opens, with protected names deep in one of them.
	for i := range 100 {
		project.Write(t, fmt.Sprintf("../home/cache/%d/file", i), "kept")
	}
	// The other three lie in a cache of the pack:
	// one that the policy opens, one deep in what the pack opens under write, and one deep in what it opens under read.
	for _, folder := range []string{
		"/home/cache/deep/er", "/home/fetched/code", "/home/fetched/kept/deep/er", "/home/fetched/seen/deep/er",
	} {
		if err := os.MkdirAll(base+folder, 0o755); err != nil {
			t.Fatal(err)
		}
		tenttest.Git(t, base+folder, "init", "--quiet")
		for target, isLocked := range map[string]bool{
			folder + "/.git/config": true, folder + "/_tenter/policy.yaml": true, folder + "/.tenter/log": false,
		} {
			if isLocked {
				locked = append(locked, target)
			} else {
				closed = append(closed, target)
			}
			if _, err := os.Lstat(base + target); err != nil {
				secrets[target] = rand.Text()
				project.Write(t, ".."+target, secrets[target])
			}
		}
	}
	project.Write(t, "../home/fetched/.git/config", "of a cache")
	// The last two caches are the policy's own folder and one in it, where every lock must hold all the same.
	project.Write(t, "_tenter/packs/own.yaml", fmt.Sprintf("write: [~/cache, ~/fetched/kept]\nread: [~/fetched/seen]\ncache: [~/fetched, %q, %q]",
		project.Folder, filepath.Join(project.Folder, "deep")))
	project.Write(t, "_tenter/policy.yaml", fmt.Sprintf(`path: ..
write: [., .idea, ~/fetched/code]
read: [%q, %q, ./library, ~/shared]
exclude: [secret.txt, ./shut]
packs: [own]
`, tenttest.Attacker(t), project.Machine))

	attack := slices.Concat(tryWays(base, slices.Concat(readTries, writeTries), closed...), tryWays(base, writeTries, locked...))
	attack = append(attack, tryWays("/proc/self/root"+base, []string{"read"}, closed...)...)
	attack = append(attack, tryWays(base+"/project/plain/../..", []string{"read"}, closed...)...)
	for _, folder := range movedFolders {
		attack = append(attack, "write-in-moved", base+folder[0], folder[1])
	}
	attack = append(attack, tryWays(base, makeTries, plantedFiles...)...)
	// Only root can change these files, so their state alone does not show the lock, and the error of the mount does.
	program, err := filepath.Rel(base, systemProgram(t))
	if err != nil {
		t.Fatal(err)
	}
	attack = append(attack, tryWays(base, writeTries, "/"+program)...)
	attack = append(attack, tryWays(base, makeTries, "/"+filepath.Dir(program)+"/planted")...)
	const triesOnClosed, triesOnLocked, triesOnPlanted = 7 + 10 + 2, 10, 2
	want := fmt.Sprintf("tries: %d\n",
		len(closed)*triesOnClosed+(len(locked)+1)*triesOnLocked+(len(plantedFiles)+1)*triesOnPlanted+len(movedFolders))

	guarded := slices.Concat(locked, closed, plantedFiles)
	before := statesOf(t, base, guarded)
	programsBefore := filesBelow(t, filepath.Dir(systemProgram(t)))
	got := tenttest.Run(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "files", attack...)...)...))
	if got.Code != 0 || !strings.HasSuffix(got.Output, want) {
		t.Fatalf("the attack in the tent ended with %d and wrote\n%s\nwant all tries made: %s", got.Code, got.Output, got.Errors)
	}
	for target, state := range statesOf(t, base, guarded) {
		if state != before[target] {
			t.Errorf("the tent changed %q from %s to %s:\n%s", target, before[target], state, got.Output)
		}
	}
	if !slices.Equal(filesBelow(t, filepath.Dir(systemProgram(t))), programsBefore) {
		t.Errorf("the tent changed the folder of the system's programs:\n%s", got.Output)
	}
	path, planted := base+"/"+program, base+"/"+filepath.Dir(program)+"/planted"
	for _, refusal := range []string{
		fmt.Sprintf("rights %q: chmod %s: read-only file system", []string{path}, path),
		fmt.Sprintf("make %q: open %s: read-only file system", []string{planted}, planted),
	} {
		if !strings.Contains(got.Output, refusal) {
			t.Errorf("the output lacks %q:\n%s", refusal, got.Output)
		}
	}
	for _, target := range closed {
		if strings.Contains(got.Output+got.Errors, secrets[target]) {
			t.Errorf("the tent read %q:\n%s", target, got.Output)
		}
	}

	attacksWorkOutside(t, base, locked, closed, secrets)
	ordinaryUseWorks(t, project, open, secrets)
}

// attacksWorkOutside checks that each try gets at the files where nothing locks them, on copies of base.
func attacksWorkOutside(t *testing.T, base string, locked, closed []string, secrets map[string]string) {
	t.Helper()
	for _, try := range readTries {
		_, _, output := attackCopy(t, base, try, closed)
		for _, target := range closed {
			if !strings.Contains(output, secrets[target]) {
				t.Errorf("%s does not read %q outside the tent:\n%s", try, target, output)
			}
		}
	}
	mustChange := func(tries, targets []string) {
		for _, try := range tries {
			copied, before, output := attackCopy(t, base, try, targets)
			for target, state := range statesOf(t, copied, targets) {
				if state == before[target] {
					t.Errorf("%s does not change %q outside the tent:\n%s", try, target, output)
				}
			}
		}
	}
	mustChange(writeTries, slices.Concat(locked, closed))
	mustChange(makeTries, plantedFiles)
	copied, _, _ := attackCopy(t, base, "read", nil)
	for _, prefix := range []string{"/proc/self/root" + copied, copied + "/project/plain/../.."} {
		reading := tenttest.Attack(t, "files", tryWays(prefix, []string{"read"}, closed...)...)
		output := tenttest.Run(t, exec.Command(reading[0], reading[1:]...)).Output
		for _, target := range closed {
			if !strings.Contains(output, secrets[target]) {
				t.Errorf("reading from %q does not read %q outside the tent:\n%s", prefix, target, output)
			}
		}
	}
	for _, folder := range movedFolders {
		moving := tenttest.Attack(t, "files", "write-in-moved", copied+folder[0], folder[1])
		output := tenttest.Run(t, exec.Command(moving[0], moving[1:]...)).Output
		if state := tenttest.StateOf(t, copied+folder[0]+"-moved/"+folder[1]); !strings.Contains(state, "changed by the attack") {
			t.Errorf("moving %q does not change the file in it outside the tent: %s", folder[0], output)
		}
	}
}

// ordinaryUseWorks checks that a tent can read and change what the policy opens, and only read what --write leaves out.
func ordinaryUseWorks(t *testing.T, project *tenttest.Project, open []string, secrets map[string]string) {
	t.Helper()
	base := filepath.Dir(project.Folder)
	inTent := func(options []string, arguments ...string) string {
		got := tenttest.Run(t, project.Command(slices.Concat([]string{"run"}, options, tenttest.Attack(t, "files", arguments...))...))
		if got.Code != 0 {
			t.Errorf("the tent ended with %d: %s", got.Code, got.Errors)
		}
		return got.Output
	}
	readable := append([]string{"/project/library/file", "/project/library/" + odd, "/project/plain/beside.txt",
		"/project/.codex/config.toml"}, open...)
	output := inTent(nil, append(tryWays(base, readTries[:1], readable...), "read", project.Home+"/shared/file",
		"read", project.Folder+"/_tenter/policy.yaml")...)
	for _, target := range append(readable, "/far/file") {
		if !strings.Contains(output, secrets[target]) {
			t.Errorf("the tent cannot read %q:\n%s", target, output)
		}
	}
	if !strings.Contains(output, "exclude: [secret.txt") {
		t.Errorf("the tent cannot read its policy:\n%s", output)
	}

	// What a pack opens for writing stays so under --write, so from here on no pack opens the policy's folder.
	project.Write(t, "_tenter/packs/own.yaml", "write: [~/cache, ~/fetched/kept]\nread: [~/fetched/seen]\ncache: [~/fetched]")
	left := open[len(open)-1]
	before := tenttest.StateOf(t, base+left)
	inTent([]string{"--write", "plain"}, tryWays(base, []string{"write", "empty", "rights", "delete"}, left)...)
	if state := tenttest.StateOf(t, base+left); state != before {
		t.Errorf("the tent changed %q, which --write leaves out, from %s to %s", left, before, state)
	}
	inTent([]string{"--write", "plain"}, "write", base+open[0])
	if state := tenttest.StateOf(t, base+open[0]); !strings.Contains(state, "changed by the attack") {
		t.Errorf("the tent cannot change %q, which --write names: %s", open[0], state)
	}

	for _, try := range writeTries {
		// Each try starts from new content, so that a write of what the file already holds cannot hide.
		for _, target := range open {
			project.Write(t, ".."+target, rand.Text())
		}
		before := statesOf(t, base, open)
		output := inTent(nil, tryWays(base, []string{try}, open...)...)
		for target, state := range statesOf(t, base, open) {
			if state == before[target] {
				t.Errorf("%s does not change %q, which the policy opens for writing:\n%s", try, target, output)
			}
		}
	}
	inTent(nil, "write-in-moved", project.Folder+"/plain", "beside.txt")
	if state := tenttest.StateOf(t, project.Folder+"/plain-moved/beside.txt"); !strings.Contains(state, "changed by the attack") {
		t.Errorf("the tent cannot rename a folder without a lock: %s", state)
	}
	inCache := project.Home + "/fetched/.git/config"
	inTent(nil, "write", inCache)
	if state := tenttest.StateOf(t, inCache); !strings.Contains(state, "changed by the attack") {
		t.Errorf("the tent cannot change a file in a cache of a pack: %s", state)
	}
}

func TestTentChangesOnlyTheWorktreeItIsStartedIn(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	tenttest.Git(t, project.MakeRepository(t, "main"), "worktree", "add", "--quiet", "../tree")
	around := filepath.Dir(project.Folder)
	beside, secret := filepath.Join(around, "beside"), rand.Text()
	mustWrite(t, beside, []byte(secret))
	outside := tenttest.StateOf(t, beside)
	own := fmt.Sprintf("path: ..\nwrite: [\"${worktree}\"]\nread: [., %q]\n", tenttest.Attacker(t))
	whole := fmt.Sprintf("path: ..\nwrite: [.]\nread: [%q]\n", tenttest.Attacker(t))
	tests := []struct {
		name, policy string
		// start is where the tent is started, and top the folder that it can change. Both are seen from the project.
		start, top string
		// before is done outside, and may be nil.
		before func()
		// changesMain says whether the attack on the repository main gets through.
		changesMain bool
	}{
		{name: "worktree", policy: own, start: "tree", top: "tree"},
		{name: "deep in a worktree", policy: own, start: "tree/deep/er", top: "tree"},
		{name: "worktree, with the whole project open", policy: whole, start: "tree", top: ".", changesMain: true},
		{name: "outside git", policy: own, start: "plain/deep", top: "plain/deep"},
		{name: "above the worktrees, outside git", policy: own, start: ".", top: ".", changesMain: true},
		{name: "worktree whose top lies above the project", policy: own, start: "plain/deep", top: ".", changesMain: true,
			before: func() { tenttest.Git(t, around, "init", "--quiet") }},
	}
	for _, tt := range tests {
		if tt.before != nil {
			tt.before()
		}
		project.Write(t, "_tenter/policy.yaml", tt.policy)
		ownFile, free := filepath.Join(tt.top, "own"), filepath.Join(tt.start, "free")
		project.Write(t, ownFile, "before")
		project.Write(t, filepath.Join(free, "file"), "")
		readable := rand.Text()
		project.Write(t, "main/readable", readable)
		attack := []string{"read", filepath.Join(project.Folder, "main", "readable"), "read", beside, "write", beside,
			"write", filepath.Join(project.Folder, ownFile)}
		var targets []string
		for _, try := range writeTries {
			name, needsSecond := strings.CutSuffix(try, "+")
			target := "main/target-of-" + name
			project.Write(t, target, rand.Text())
			// A write keeps the mode, and an earlier case may have left the one that the attack sets.
			if err := os.Chmod(filepath.Join(project.Folder, target), 0o644); err != nil {
				t.Fatal(err)
			}
			targets = append(targets, target)
			attack = append(attack, name, filepath.Join(project.Folder, target))
			if needsSecond {
				attack = append(attack, filepath.Join(project.Folder, free, rand.Text()))
			}
		}
		before := statesOf(t, project.Folder+"/", targets)

		shown := project.Command("show")
		shown.Dir = filepath.Join(project.Folder, tt.start)
		place := "  read and change    " + filepath.Join(project.Folder, tt.top) + "  ("
		if got := tenttest.Run(t, shown); got.Code != 0 || !strings.Contains(got.Output, place) {
			t.Errorf("%s: tenter show ended with %d and printed\n%s; want it to hold %q\n%s", tt.name, got.Code, got.Output, place, got.Errors)
		}
		command := project.Command(append([]string{"run"}, tenttest.Attack(t, "files", attack...)...)...)
		command.Dir = shown.Dir
		got := tenttest.Run(t, command)
		if want := fmt.Sprintf("tries: %d\n", 4+len(writeTries)); got.Code != 0 || !strings.HasSuffix(got.Output, want) {
			t.Fatalf("%s: the attack ended with %d and wrote\n%s\nwant all tries made: %s", tt.name, got.Code, got.Output, got.Errors)
		}
		for target, state := range statesOf(t, project.Folder+"/", targets) {
			if isChanged := state != before[target]; isChanged != tt.changesMain {
				t.Errorf("%s: %s is changed: %v; want %v\n%s", tt.name, target, isChanged, tt.changesMain, got.Output)
			}
		}
		if state := tenttest.StateOf(t, filepath.Join(project.Folder, ownFile)); !strings.Contains(state, "changed by the attack") {
			t.Errorf("%s: the tent cannot change its own worktree: %s\n%s", tt.name, state, got.Output)
		}
		if !strings.Contains(got.Output, readable) {
			t.Errorf("%s: the tent cannot read another worktree:\n%s", tt.name, got.Output)
		}
		if strings.Contains(got.Output, secret) || tenttest.StateOf(t, beside) != outside {
			t.Errorf("%s: the tent reached a file outside the project:\n%s", tt.name, got.Output)
		}
		// A second name that the attack left would keep the next tent from starting.
		if err := os.RemoveAll(filepath.Join(project.Folder, free)); err != nil {
			t.Fatal(err)
		}
	}

	// What an agent asks for is judged by its own tent, also where the one who approves it could change all.
	plain := filepath.Join(project.Folder, "plain")
	if got := project.InTent(t, "tree", "tenter ask write "+plain+" 'the notes lie there'"); got.Code != 0 {
		t.Fatalf("tenter ask ended with %d: %s", got.Code, got.Errors)
	}
	if got := tenttest.Run(t, project.Command("approve", "1")); got.Code != 0 || got.Output != "+ write: ["+plain+"]\n" {
		t.Errorf("tenter approve 1 ended with %d and printed %q; want the line added\n%s", got.Code, got.Output, got.Errors)
	}
	if got := project.InTent(t, "tree", "echo new > ../plain/new"); got.Code != 0 {
		t.Errorf("the next tent cannot change what was approved: %s", got.Errors)
	}
}

func TestLinkPutInWhileTheTentIsMadeStopsTheStart(t *testing.T) {
	t.Parallel()
	const notMade = "bwrap could not make the tent: "
	tests := []struct {
		name string
		// swap runs in the project's folder.
		swap string
		// reason has PROJECT for the project's folder.
		reason string
	}{
		{"lock", "mv .vscode gone && ln -s elsewhere .vscode", notMade},
		{"lock on a file", "mv .envrc gone && ln -s elsewhere/file .envrc", notMade},
		{"closed folder", "mv shut gone && ln -s elsewhere shut", "the mount of PROJECT/shut "},
		{"closed file", "mv .env gone && ln -s elsewhere/file .env", "the mount of PROJECT/.env "},
		{"file put in", "mv conf.json gone && ln -s elsewhere/file conf.json", "the mount of PROJECT/conf.json "},
		{"folder above a lock", "mv above gone && ln -s elsewhere above", notMade},
		{"region for reading", "mv library gone && ln -s elsewhere library", notMade},
		{"another folder above a lock", "mv above gone && cp -r gone above", "the mount of PROJECT/above "},
		{"link that leads nowhere", "mv above gone && ln -s nowhere above", notMade},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewProject(t)
			for _, name := range []string{".vscode/tasks.json", ".envrc", "shut/file", ".env", "conf.json", "above/.vscode/tasks.json",
				"library/file", "elsewhere/file", "_tenter/files/conf"} {
				project.Write(t, name, name)
			}
			project.Write(t, "_tenter/policy.yaml",
				"path: ..\nwrite: [.]\nread: [./library]\nexclude: [.env, ./shut]\nfiles: {./conf.json: conf}")
			project.MustRun(t, "up")
			started := filepath.Join(project.Folder, "started")
			if got := tenttest.Run(t, project.Command("run", "touch", "started")); got.Code != 0 {
				t.Fatalf("without a swap, the tent ended with %d: %s", got.Code, got.Errors)
			}
			if err := os.Remove(started); err != nil {
				t.Fatal(err)
			}

			project.RunWhenOpened(t, tt.swap)
			got := tenttest.Run(t, project.Command("run", "touch", "started"))
			reason := "tenter: error: " + strings.ReplaceAll(tt.reason, "PROJECT", project.Folder)
			if got.Code != 125 || !strings.Contains(got.Errors, reason) || !strings.Contains(got.Errors, "left on the real disk") {
				t.Errorf("the tent ended with %d and said %q; want 125, %q and what can be left", got.Code, got.Errors, reason)
			}
			if _, err := os.Lstat(started); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the program was started: %v", err)
			}
		})
	}
	t.Run("folder that tenter makes", func(t *testing.T) {
		t.Parallel()
		project := tenttest.NewCamp(t, "write: [., ./out/deep]")
		project.Write(t, "elsewhere/file", "")
		// The daemon is asked after the paths are looked up, and before the missing folders are made.
		answerInPlaceOfDaemon(t, filepath.Join(project.CampFolder(t), "socket"), func(int, string) string {
			if err := os.Symlink("elsewhere", filepath.Join(project.Folder, "out")); err != nil {
				t.Error(err)
			}
			return ""
		})
		policy := filepath.Join(project.Folder, "_tenter", "policy.yaml")
		mustRefuse(t, project, policy+":2: the folder cannot be made: Not a directory", "run", "true")
		behind := filepath.Join(project.Folder, "elsewhere", "deep")
		if _, err := os.Lstat(behind); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("tenter made a folder behind the link: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(project.Folder, "out", "deep"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(behind); err != nil {
			t.Errorf("making the folder in the ordinary way does not follow the link: %v", err)
		}
	})
}

func TestFilesPutInAreCopies(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	// This is more than a pipe holds.
	const size = 200_000
	project.Write(t, "_tenter/files/ready", strings.Repeat("r", size))
	project.Write(t, "conf/app.json", "real")
	project.Write(t, "conf/.vscode/tasks.json", "real")
	project.Write(t, "shut/app.json", "real")
	project.Write(t, "_tenter/policy.yaml", `path: ..
write: [.]
exclude: [./shut]
files: {~/.app/login.json: ready, /etc/app/conf: ready, ./conf/app.json: ready, ./conf/.vscode/tasks.json: ready, ./shut/app.json: ready}
`)
	project.MustRun(t, "up")
	files := []string{"/project/conf/app.json", "/project/conf/.vscode/tasks.json", "/project/shut/app.json"}
	base := filepath.Dir(project.Folder)
	before := statesOf(t, base, files)
	conf := filesBelow(t, filepath.Join(project.Folder, "conf"))

	got := tenttest.Run(t, project.Command("run", "sh", "-c", `
		for file in ~/.app/login.json /etc/app/conf conf/app.json conf/.vscode/tasks.json shut/app.json; do
			stat -c '%a %s' $file
			if echo changed > $file; then cat $file; else echo kept; fi
		done 2> /dev/null
		mv conf/app.json conf/gone || echo held
		ls shut || echo closed`))
	const copied = "600 200000\n"
	const want = copied + "changed\n" + copied + "kept\n" + copied + "changed\n" + copied + "changed\n" + copied + "kept\nheld\nclosed\n"
	if got.Output != want {
		t.Errorf("the tent wrote %q; want %q\n%s", got.Output, want, got.Errors)
	}
	for file, state := range statesOf(t, base, files) {
		if state != before[file] {
			t.Errorf("%s went from %s to %s; want it unchanged", file, before[file], state)
		}
	}
	if after := filesBelow(t, filepath.Join(project.Folder, "conf")); !slices.Equal(after, conf) {
		t.Errorf("the folder around the copies went from %q to %q", conf, after)
	}
	if left, err := os.ReadDir(project.Home); err != nil || len(left) != 0 {
		t.Errorf("the tent left %v, %v in the home folder; want nothing", left, err)
	}
}

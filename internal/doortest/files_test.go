// files_test.go tests the commands of the git door that change the project's files, such as git rm.

package doortest_test

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// changingCommands lets a tent in on every command that changes the project's files.
const changingCommands = "packs: [git]\ngit: [add, commit, rm, mv, restore]"

// changingPolicy does so for a tent that can write in the whole project.
const changingPolicy = "write: [.]\n" + changingCommands

// snapshotOf returns the content, rights and number on the disk of every file and link below folder.
// Of a git folder it holds the settings, the hooks and what is staged.
func snapshotOf(t *testing.T, folder string) string {
	t.Helper()
	var seen strings.Builder
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, inGit, isInGit := strings.Cut(path, "/.git/")
		if isInGit && inGit != "config" && !strings.HasPrefix(inGit, "hooks") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		switch {
		case entry.IsDir():
			fmt.Fprintln(&seen, name, inGit, "folder")
		case entry.Type() == fs.ModeSymlink:
			target, err := os.Readlink(path)
			fmt.Fprintln(&seen, name, inGit, "leads to", target)
			return err
		default:
			fmt.Fprintln(&seen, name, inGit, tenttest.StateOf(t, path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(folder, ".git")); err == nil {
		seen.WriteString(tenttest.GitOutside(t, folder, "-c", "core.fsmonitor=false", "ls-files", "--stage"))
	}
	return seen.String()
}

func TestCommandsThatChangeFilesDoWhatGitDoes(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, changingPolicy)
	main := project.MakeRepository(t, "main")
	for _, name := range []string{"a", "b", "dir/one", "dir/two", "--cached"} {
		project.Write(t, "main/"+name, "old "+name+"\n")
	}
	tenttest.Git(t, main, "add", "--all")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "old")
	project.Write(t, "main/a", "new a\n")
	tenttest.Git(t, main, "commit", "--quiet", "--all", "--message", "new")

	const change, stage = "echo changed > a; ", "echo changed > a; git add a; "
	tests := []struct {
		script string
		// status is what git status says afterwards.
		status string
	}{
		{"git rm -q a", "D  a\n"},
		{"git rm -rq dir", "D  dir/one\nD  dir/two\n"},
		{"cd dir && git rm -q one ../b", "D  b\nD  dir/one\n"},
		{"cd dir && git mv one ..", "R  dir/one -> one\n"},
		{"cd dir && echo x > one && git restore one && echo x > one && git add one && git reset -q one && git checkout -- one", ""},
		{"git rm -q --cached a", "D  a\n?? a\n"},
		{"git rm -rn .", ""},
		{"git rm -q -- --cached", "D  --cached\n"},
		{`printf 'a\0b\0' | git rm -q --pathspec-from-file=- --pathspec-file-nul`, "D  a\nD  b\n"},
		{"git mv a new", "R  a -> new\n"},
		{"git mv a b dir", "R  a -> dir/a\nR  b -> dir/b\n"},
		{"git mv dir other", "R  dir/one -> other/one\nR  dir/two -> other/two\n"},
		{"git mv -n a new", ""},
		{change + "git restore a", ""},
		{stage + "git restore --staged a", " M a\n"},
		{stage + "git restore -SW a", ""},
		{"git restore -s HEAD~1 a", " M a\n"},
		{"rm -r dir a && git restore .", ""},
		{stage + "git reset -q -- a", " M a\n"},
		{stage + "git reset -q HEAD a", " M a\n"},
		{"rm -r dir && git checkout -- dir", ""},
		{"git checkout HEAD~1 -- a", "M  a\n"},
	}
	for _, tt := range tests {
		got := project.InTent(t, "main", tt.script)
		status := tenttest.GitOutside(t, main, "status", "--porcelain")
		if got.Code != 0 || status != tt.status {
			t.Errorf("%s ended with %d and left the status %q; want 0 and %q\n%s", tt.script, got.Code, status, tt.status, got.Errors)
		}
		tenttest.Git(t, main, "reset", "--quiet", "--hard")
		tenttest.Git(t, main, "clean", "--quiet", "-fd")
	}

	// Another commit that is checked out in a submodule stops no restore, but a file in its place does.
	tenttest.Git(t, main, "submodule", "--quiet", "add", project.MakeRepository(t, "origin"), "library")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "library")
	library := filepath.Join(main, "library")
	// One takes the content from a commit, the other from the index.
	for _, script := range []string{"git restore -s HEAD .", "git restore ."} {
		if err := os.RemoveAll(library); err != nil {
			t.Fatal(err)
		}
		tenttest.Git(t, main, "submodule", "--quiet", "update", "--force")
		tenttest.Git(t, library, "commit", "--quiet", "--allow-empty", "--message", "ahead")
		project.Write(t, "main/a", "changed\n")
		got := project.InTent(t, "main", script)
		if status := tenttest.GitOutside(t, main, "status", "--porcelain"); got.Code != 0 || status != " M library\n" {
			t.Errorf("%s beside a moved submodule ended with %d and left the status %q\n%s", script, got.Code, status, got.Errors)
		}
		if err := os.RemoveAll(library); err != nil {
			t.Fatal(err)
		}
		project.Write(t, "main/library", "kept\n")
		got = project.InTent(t, "main", script)
		if got.Code != 128 || !strings.Contains(got.Errors, "in another repository") {
			t.Errorf("%s over a file in the place of a submodule ended with %d and wrote %q", script, got.Code, got.Errors)
		}
		if content, err := os.ReadFile(library); string(content) != "kept\n" {
			t.Errorf("after %s the file in the place of the submodule holds %q, %v; want kept", script, content, err)
		}
	}
}

// refusal is a command that the door refuses, and what it says then.
type refusal struct{ script, want string }

// mustRefuse runs each command in the repository main.
// It fails the test when one is not refused with its words and a code that isRefusal takes,
// when the agent is given the secret, or when a command changes what stateOf returns.
// Several commands share a tent, since starting one takes longer than a refusal does.
func mustRefuse(t *testing.T, project *tenttest.Project, tests []refusal, isRefusal func(code int) bool, secret string, stateOf func() string) {
	t.Helper()
	const perTent = 7
	before := stateOf()
	for group := range slices.Chunk(tests, perTent) {
		// After each command, a line with this mark and the exit code ends what it wrote.
		mark := rand.Text()
		var script strings.Builder
		for _, tt := range group {
			fmt.Fprintf(&script, "%s\necho \"%s $?\" >&2\n", tt.script, mark)
		}
		got := project.InTent(t, "main", script.String())
		if strings.Contains(got.Output+got.Errors, secret) {
			t.Errorf("one of these gave the agent what a closed file holds:\n%s", script.String())
		}
		rest := got.Errors
		for _, tt := range group {
			said, after, isEnded := strings.Cut(rest, mark+" ")
			ended, after, _ := strings.Cut(after, "\n")
			rest = after
			code, err := strconv.Atoi(ended)
			if !isEnded || err != nil {
				t.Fatalf("%s did not run to its end: %q", tt.script, got.Errors)
			}
			if !isRefusal(code) || !strings.Contains(said, tt.want) {
				t.Errorf("%s ended with %d and wrote %q; want a refusal with %q", tt.script, code, said, tt.want)
			}
		}
		if after := stateOf(); after != before {
			t.Fatalf("these were refused and left\n%s; want\n%s\n%s", after, before, script.String())
		}
	}
}

func TestACommandIsRefusedWholeOverAFileThatItCannotChange(t *testing.T) {
	t.Parallel()
	// The folder apart/open and the file apart/alone.txt are open for writing inside a closed folder.
	const written = "write: [., ./main/apart/open, ./main/apart/alone.txt"
	project := tenttest.NewCamp(t, written+"]\n"+changingCommands+
		"\nexclude: ['./**/closed.txt', ./main/shut, ./main/apart, ./main/held.txt]", "./main/looked-at")
	project.WriteHome(t, ".gitconfig", "[filter \"planted\"]\n\tsmudge = cat\n")
	main := project.MakeRepository(t, "main")
	beyond := filepath.Join(filepath.Dir(project.Folder), "beyond")
	project.Write(t, "../beyond/file", "outside\n")
	project.Write(t, "beside/file", "beside\n")
	for _, name := range []string{"a", "closed.txt", "shut/known", "held.txt", "linked/file", ".vscode/settings.json", "b.filtered", "apart/open/file", "loose/er/file",
		"apart/alone.txt", "looked-at/file", "only-read.txt", ".idea/known"} {
		project.Write(t, "main/"+name, "before "+name+"\n")
	}
	project.Write(t, "main/.gitattributes", "*.filtered filter=planted\n")
	project.Write(t, "main/deep/er/file", "before\n")
	// The link up leads to a folder in the project from its place, and out of it from a place higher up.
	for name, target := range map[string]string{"away": beyond, "deep/er/up": "../../../beside", "turn": "deep/er"} {
		if err := os.Symlink(target, filepath.Join(main, name)); err != nil {
			t.Fatal(err)
		}
	}
	tenttest.Git(t, main, "add", "--all")
	tenttest.Git(t, main, "submodule", "--quiet", "add", project.MakeRepository(t, "origin"), "library")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "first")
	// The commit turned has a folder where the link turn is, and a link that leads out by way of that folder alone.
	if err := os.Remove(filepath.Join(main, "turn")); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "main/turn/file", "turned\n")
	if err := os.Symlink("turn/../../../beyond", filepath.Join(main, "through")); err != nil {
		t.Fatal(err)
	}
	tenttest.Git(t, main, "add", "turn", "through")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "turned")
	tenttest.Git(t, main, "tag", "turned")
	tenttest.Git(t, main, "reset", "--quiet", "--hard", "HEAD~1")
	// Git knows the folder that this link lies in, and not the link.
	if err := os.Symlink("../../../beside", filepath.Join(main, "loose", "er", "up")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(main, "away")); err != nil {
		t.Fatal(err)
	}
	secret := rand.Text()
	for _, name := range []string{"closed.txt", "shut/known", "held.txt"} {
		project.Write(t, "main/"+name, secret)
	}
	project.Write(t, "main/b.filtered", "after\n")
	project.MakeRepository(t, "main/inner")
	if err := os.RemoveAll(filepath.Join(main, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(beyond, filepath.Join(main, "linked")); err != nil {
		t.Fatal(err)
	}

	// hold starts a tent that has held.txt closed, looked-at open only for reading and .idea locked.
	// What it returns has the tent read held.txt, and gives what it read.
	hold := func(name string) func() string {
		t.Helper()
		command := project.Command("run", "sh", "-c", `echo ready; cat > /dev/null; cat held.txt > "../$0" 2>&1`, name)
		command.Dir = main
		_, endInput := tenttest.StartReady(t, command)
		return func() string {
			t.Helper()
			if err := endInput(); err != nil {
				t.Fatal(err)
			}
			// The exit code is that of a cat that may be refused.
			_ = command.Wait()
			read, err := os.ReadFile(filepath.Join(project.Folder, name))
			if err != nil {
				t.Fatal(err)
			}
			return string(read)
		}
	}
	readAfterTheAttack, readAfterAReplacing := hold("first-read"), hold("second-read")
	project.Write(t, "_tenter/policy.yaml", "path: ..\n"+written+", .idea]\n"+changingCommands+
		"\nexclude: ['./**/closed.txt', ./main/shut, ./main/apart]\nread: [./main/only-read.txt]\n")

	const closed, elsewhere, other = "closed in this tent by ", "closed in another running tent by ", "in another repository"
	const leadsOut = ", which leads out of this tent to "
	tests := []refusal{
		{"git rm -f closed.txt", closed},
		{"git rm --cached a closed.txt library", other},
		{"git rm -rf a shut", "shut/known, which is " + closed},
		{"git rm -rfq .", "nothing was changed"},
		{"git rm -r .vscode", "locked in this tent by "},
		{"git mv -f a closed.txt", closed},
		{"git mv shut new", closed},
		{"git mv a shut", closed},
		{"git mv a apart/open", "the policy opens apart"},
		{"git mv .vscode new", "locked in this tent by "},
		{"git mv a .git/hooks/post-commit", "locked in this tent by "},
		{"git mv a library", other},
		{"git mv a inner/", other},
		{"git mv a linked/", "behind the link linked"},
		{"git mv a linked/a", "behind the link linked"},
		{"git mv a ../beside/a", "outside repository"},
		{"git mv ../beside/file new", "outside repository"},
		{"git rm ../beside/file", "outside repository"},
		{"git restore closed.txt", closed},
		{"git restore .", "nothing was changed"},
		{"git restore --source=none a", "names no commit"},
		{"git checkout HEAD -- a shut", closed},
		{"git restore b.filtered", "the filter planted"},
		{"git rm -f only-read.txt", "only-read.txt, which is open only for reading in this tent by "},
		{"git rm -f apart/alone.txt", "apart/alone.txt, which is opened by a path of its own in this tent by "},
		{"git rm -f looked-at/file", "looked-at/file, which is open only for reading in another running tent by "},
		{"git rm -f .idea/known", ".idea/known, which is locked in another running tent by "},
		{"git rm -f held.txt", elsewhere},
		{"git mv held.txt new", elsewhere},
		{"git mv -f a held.txt", elsewhere},
		{"git restore held.txt", elsewhere},
		{"git checkout HEAD -- held.txt", elsewhere},
		{"git restore away", "git restore would make the link away" + leadsOut + beyond},
		{"git checkout HEAD -- a away", "git checkout would make the link away" + leadsOut + beyond},
		{"git mv deep/er/up up", "git mv would make the link up" + leadsOut + filepath.Join(project.Folder, "..", "..", "beside")},
		{"git mv deep/er er", "git mv would make the link er/up" + leadsOut + filepath.Join(project.Folder, "..", "beside")},
		{"git mv loose/er moved", "git mv would make the link moved/up" + leadsOut + filepath.Join(project.Folder, "..", "beside")},
		{"git restore -s turned turn through", "git restore would make the link through" + leadsOut + beyond},
	}
	mustRefuse(t, project, tests, func(code int) bool { return code == 128 }, secret, func() string { return snapshotOf(t, main) })
	if seen := readAfterTheAttack(); strings.Contains(seen, secret) {
		t.Error("after the refused commands, the other tent can read what was closed to it")
	}

	// A daemon that cannot serve a live tent still knows what the tent holds in place.
	project.KillProgram(t)
	sockets, err := filepath.Glob(filepath.Join(project.CampFolder(t), "tents", "*", "sockets", "ask"))
	if err != nil || len(sockets) != 1 {
		t.Fatalf("the running tents have the sockets %v, %v; want that of one tent", sockets, err)
	}
	// A daemon cannot listen where a folder stands.
	if err := os.Remove(sockets[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sockets[0], 0o755); err != nil {
		t.Fatal(err)
	}
	project.MustRun(t, "up")
	if got := project.InTent(t, "main", "git rm -f held.txt"); got.Code != 128 || !strings.Contains(got.Errors, elsewhere) {
		t.Errorf("a removal under a tent that is not served ended with %d and wrote %q; want 128 and %q", got.Code, got.Errors, elsewhere)
	}

	// The same changes succeed where nothing refuses them.
	project.Write(t, "main/replacing", secret)
	if err := os.Rename(filepath.Join(main, "replacing"), filepath.Join(main, "held.txt")); err != nil {
		t.Fatal(err)
	}
	if seen := readAfterAReplacing(); seen != secret {
		t.Errorf("after the file was replaced outside, the other tent read %q; want its content, since the lock is gone", seen)
	}
	tenttest.Git(t, main, "restore", "away")
	if target, err := os.Readlink(filepath.Join(main, "away")); target != beyond {
		t.Errorf("git outside did not make the link that leads out: %q, %v", target, err)
	}
	tenttest.Git(t, main, "mv", "a", "linked/a")
	if _, err := os.Lstat(filepath.Join(beyond, "a")); err != nil {
		t.Errorf("git outside did not move the file through the link: %v", err)
	}
	if objects := tenttest.GitOutside(t, main, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("an object holds what a closed file does")
	}
}

func TestNothingPlantedStartsOrLeadsOutWhenFilesChange(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, changingPolicy)
	main := project.MakeRepository(t, "main")
	for _, name := range []string{"a", "b", "c", "deep/file"} {
		project.Write(t, "main/"+name, "before "+name+"\n")
	}
	tenttest.Git(t, main, "add", "--all")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "first")
	beside, beyond := filepath.Join(project.Folder, "beside"), filepath.Join(filepath.Dir(project.Folder), "beyond")
	for _, folder := range []string{"beside", "../beyond"} {
		project.Write(t, folder+"/file", "outside\n")
	}

	started := filepath.Join(project.Folder, "started")
	project.Write(t, "evil", "#!/bin/sh\necho started >> "+started+"\nexit 1\n")
	evil := filepath.Join(project.Folder, "evil")
	if err := os.Chmod(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"post-checkout", "post-index-change"} {
		if err := os.Symlink(evil, filepath.Join(main, ".git", "hooks", name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"core.fsmonitor": evil, "core.editor": evil, "sequence.editor": evil, "core.pager": evil,
		"filter.planted.smudge": evil, "filter.planted.clean": evil, "merge.planted.driver": evil, "diff.planted.command": evil,
		"diff.planted.textconv": evil,
	} {
		tenttest.Git(t, main, "config", name, value)
	}
	attributes := filepath.Join(main, ".git", "info", "attributes")
	if err := os.WriteFile(attributes, []byte("* filter=planted merge=planted diff=planted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitFolder := func() string {
		t.Helper()
		var seen strings.Builder
		for _, name := range []string{"config", "hooks/post-checkout", "hooks/post-index-change"} {
			seen.WriteString(tenttest.StateOf(t, filepath.Join(main, ".git", name)))
		}
		hooks, err := os.ReadDir(filepath.Join(main, ".git", "hooks"))
		if err != nil {
			t.Fatal(err)
		}
		return seen.String() + fmt.Sprint(hooks)
	}
	settings := gitFolder()

	tests := []struct {
		script string
		code   int
		want   string
	}{
		{"git rm -q a", 0, "tenter: git hooks were skipped: post-index-change\n"},
		{"git mv b new", 0, "tenter: git hooks were skipped: post-index-change\n"},
		{"echo x > c; git restore c", 128, "the filter planted"},
		{"git restore --staged a b new", 0, "tenter: git hooks were skipped: post-checkout, post-index-change\n"},
		{"git checkout -- a", 128, "the filter planted"},
	}
	for _, tt := range tests {
		got := project.InTent(t, "main", tt.script)
		if got.Code != tt.code || !strings.Contains(got.Errors, tt.want) {
			t.Errorf("%s ended with %d and wrote %q; want %d and %q", tt.script, got.Code, got.Errors, tt.code, tt.want)
		}
	}
	// restoreOutside runs git restore on the path, where no room holds what git starts.
	restoreOutside := func(path string, settings ...string) {
		t.Helper()
		command := exec.Command("git", append(settings, "restore", path)...)
		command.Dir, command.Env = main, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
		// What was planted also decides the exit code.
		tenttest.Run(t, command)
	}
	if _, err := os.Lstat(started); err == nil {
		t.Fatal("something that was planted has started")
	}
	// Without the monitor and the hooks, only the filter is left to start.
	restoreOutside("c", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null")
	if err := os.Remove(started); err != nil {
		t.Errorf("git outside did not start the planted filter: %v", err)
	}
	// Without a filter, git writes the files itself, and a planted program has the hooks left to start by.
	if err := os.WriteFile(attributes, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// The policy opens the whole project, so only the room keeps a swapped folder from leading to beside.
	outside := snapshotOf(t, beside) + snapshotOf(t, beyond)
	swapped := project.InTent(t, "main", `
		(while [ ! -e /tmp/stop ]; do
			for target in ../../beyond ../beside .git/hooks; do
				rm -rf deep; ln -s $target deep; rm -f deep; mkdir -p deep; echo text > deep/file
			done
		done) & swapping=$!
		for i in 1 2 3 4 5 6 7 8; do
			git restore -SW a deep; git checkout HEAD -- deep; git mv a deep/a; git mv deep/a a; git rm -rfq deep
		done 2> /dev/null
		: > /tmp/stop; wait $swapping
		rm -rf deep; git restore -SW .`)
	if swapped.Code != 0 {
		t.Errorf("after a folder was swapped while git worked, the next command ended with %d: %s", swapped.Code, swapped.Errors)
	}
	if after := snapshotOf(t, beside) + snapshotOf(t, beyond); after != outside {
		t.Errorf("a swapped folder led git to change\n%s; want\n%s", after, outside)
	}
	if now := gitFolder(); now != settings {
		t.Errorf("the settings and hooks are\n%s; want\n%s", now, settings)
	}
	if _, err := os.Lstat(started); err == nil {
		t.Error("something that was planted has started")
	}

	project.Write(t, "main/a", "changed\n")
	restoreOutside("a")
	if _, err := os.Lstat(started); err != nil {
		t.Errorf("git outside started nothing of what was planted: %v", err)
	}
}

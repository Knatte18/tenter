// history_test.go tests the commands of the git door that work with branches, tags and commits, such as git switch.

package doortest_test

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// historyCommands lets a tent in on every command that the door takes.
const historyCommands = "packs: [git]\n" +
	"git: [add, commit, rm, mv, restore, reset, checkout, switch, branch, tag, revert, cherry-pick, clean, merge]"

// yourName is the settings file of a user whose commits have a name.
const yourName = "[user]\n\tname = You\n\temail = you@example.com\n"

// commitFiles makes a commit with the subject in the repository, in which each file holds the subject.
func commitFiles(t *testing.T, folder, subject string, files ...string) {
	t.Helper()
	for _, name := range files {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(subject+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		tenttest.Git(t, folder, "add", "--force", name)
	}
	tenttest.Git(t, folder, "commit", "--quiet", "--message", subject)
}

// settingsOf returns what a git outside a tent would follow in the repository: its settings and its hooks.
func settingsOf(t *testing.T, folder string) string {
	t.Helper()
	hooks, err := os.ReadDir(filepath.Join(folder, ".git", "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	seen := tenttest.StateOf(t, filepath.Join(folder, ".git", "config"))
	for _, hook := range hooks {
		seen += tenttest.StateOf(t, filepath.Join(folder, ".git", "hooks", hook.Name()))
	}
	return seen
}

func TestCommandsOnBranchesAndCommitsDoWhatGitDoes(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\n"+historyCommands)
	project.WriteHome(t, ".gitconfig", yourName)
	main := project.MakeRepository(t, "main")
	start := tenttest.GitOutside(t, main, "branch", "--show-current")
	start = strings.TrimSpace(start)
	commitFiles(t, main, "first", "a", "dir/b")
	tenttest.Git(t, main, "branch", "topic")
	tenttest.Git(t, main, "branch", "clash")
	commitFiles(t, main, "second", "a")
	tenttest.Git(t, main, "tag", "start")
	tenttest.Git(t, main, "checkout", "--quiet", "-b", "ahead")
	commitFiles(t, main, "ahead", "c")
	tenttest.Git(t, main, "checkout", "--quiet", "topic")
	commitFiles(t, main, "on topic", "t")
	tenttest.Git(t, main, "checkout", "--quiet", "clash")
	commitFiles(t, main, "clashing", "a")
	tenttest.Git(t, main, "checkout", "--quiet", start)
	tenttest.Git(t, main, "config", "remote.origin.url", project.Folder)
	tenttest.Git(t, main, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	tenttest.Git(t, main, "update-ref", "refs/remotes/origin/far", "topic")
	tree := filepath.Join(project.Folder, "tree")
	tenttest.Git(t, main, "worktree", "add", "--quiet", "-b", "of-tree", tree)
	settings := settingsOf(t, main)

	const picked = "git cherry-pick clash; "
	tests := []struct {
		folder, script string
		// branch is empty when a commit is checked out, and status is what git status says afterwards.
		branch, subject, status string
		said                    string
	}{
		{"main", "git switch topic", "topic", "on topic", "", ""},
		{"main", "git checkout topic && git checkout -", start, "second", "", ""},
		{"main", "git checkout -q topic && git switch -q -", start, "second", "", ""},
		{"main", "echo x > a && git switch -f topic", "topic", "on topic", "", ""},
		{"main", "git switch -c new-1", "new-1", "second", "", ""},
		{"main", "echo x > a && git switch -f -c new-6", "new-6", "second", " M a\n", ""},
		{"main", "git checkout -q -b new-2 origin/far", "new-2", "on topic", "", ""},
		{"main", "git switch far", "far", "on topic", "", ""},
		{"main", "git branch new-3 origin/far && git switch new-3", "new-3", "on topic", "", ""},
		{"main", "git switch --detach topic", "", "on topic", "", ""},
		{"main", "git checkout HEAD~1", "", "first", "", ""},
		{"main", "echo x > a && git checkout HEAD", start, "second", " M a\n", ""},
		{"main", "git tag v1 && git tag -a v2 -m text HEAD~1 && git checkout -q v2", "", "first", "", ""},
		{"main", "git reset --soft HEAD~1", start, "first", "M  a\n", ""},
		{"main", "git reset -q HEAD~1", start, "first", " M a\n", ""},
		{"main", "echo x > dir/b && git reset --hard HEAD~1", start, "first", "", ""},
		{"main", "git merge --ff-only ahead", start, "ahead", "", ""},
		{"main", "git merge --ff-only HEAD~1", start, "second", "", ""},
		{"main", "git cherry-pick topic", start, "on topic", "", ""},
		{"main", "cd dir && git cherry-pick -n topic", start, "second", "A  t\n", ""},
		{"main", "git revert HEAD", start, `Revert "second"`, "", ""},
		{"main", picked + "echo both > a; git add a && git commit -qm solved", start, "solved", "", "go on with git commit -m"},
		{"main", picked + "git reset -q --hard", start, "second", "", "give it up with git reset --hard"},
		{"main", picked + "git checkout -b new-5", "new-5", "second", "UU a\n", ""},
		{"main", "echo x > new; echo x > dir/new; git clean -qn && git clean -f", start, "second", "", ""},
		{"main", "mkdir made; echo x > new; echo x > made/new; git clean -f made", start, "second", "?? new\n", ""},
		{"main", "git branch --merged && git branch -a && git tag -l && git branch --contains HEAD", start, "second", "", ""},
		{"tree", "git switch -c new-4 && git reset --hard topic", "new-4", "on topic", "", ""},
		{"tree", "git cherry-pick topic && git revert --no-edit HEAD", "of-tree", `Revert "on topic"`, "", ""},
	}
	for _, tt := range tests {
		folder := filepath.Join(project.Folder, tt.folder)
		got := project.InTent(t, tt.folder, tt.script)
		branch := strings.TrimSpace(tenttest.GitOutside(t, folder, "branch", "--show-current"))
		subject := strings.TrimSpace(tenttest.GitOutside(t, folder, "log", "-1", "--format=%s"))
		status := tenttest.GitOutside(t, folder, "status", "--porcelain")
		if got.Code != 0 || branch != tt.branch || subject != tt.subject || status != tt.status || !strings.Contains(got.Errors, tt.said) {
			t.Errorf("%s ended with %d on the branch %q at %q with the status %q; want 0, %q, %q, %q and the words %q\n%s",
				tt.script, got.Code, branch, subject, status, tt.branch, tt.subject, tt.status, tt.said, got.Errors)
		}
		if strings.Contains(got.Output+got.Errors, "/run/tenter/") {
			t.Errorf("%s told a path that only the room has:\n%s\n%s", tt.script, got.Output, got.Errors)
		}
		own := start
		if tt.folder == "tree" {
			own = "of-tree"
		}
		tenttest.Git(t, folder, "checkout", "--quiet", "--force", own)
		tenttest.Git(t, folder, "reset", "--quiet", "--hard", "start")
		tenttest.Git(t, folder, "clean", "--quiet", "-fd")
	}
	if now := settingsOf(t, main); now != settings {
		t.Errorf("the settings and hooks are\n%s; want\n%s", now, settings)
	}

	// Without reset, the way on names no command that the tent lacks.
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]\ngit: [add, commit, cherry-pick]\n")
	got := project.InTent(t, "main", "git cherry-pick clash")
	if got.Code != 1 || !strings.Contains(got.Errors, "go on with git commit -m") || strings.Contains(got.Errors, "git reset") {
		t.Errorf("a conflict without git reset ended with %d and wrote %q; want 1 and git commit -m alone", got.Code, got.Errors)
	}
}

func TestACommandOnBranchesIsRefusedWholeWhenItCannotDoItAll(t *testing.T) {
	t.Parallel()
	const policy = "write: [.]\n" + historyCommands + "\nexclude: ['./**/closed.txt', ./main/shelf/shut, ./main/loose/closed.txt"
	project := tenttest.NewCamp(t, policy+", ./main/held.txt]")
	project.WriteHome(t, ".gitconfig", yourName+"[filter \"planted\"]\n\tsmudge = cat\n")
	main := project.MakeRepository(t, "main")
	project.Write(t, "main/.gitattributes", "*.filtered filter=planted\n")
	project.Write(t, "main/.gitignore", "closed.txt\n")
	tenttest.Git(t, main, "add", "--all")
	commitFiles(t, main, "first", "a", "held.txt", ".vscode/settings.json")
	start := strings.TrimSpace(tenttest.GitOutside(t, main, "branch", "--show-current"))
	origin := project.MakeRepository(t, "origin")
	commitFiles(t, origin, "first", "file")
	// Each branch changes the file a, and one that the tent cannot change.
	for branch, file := range map[string]string{
		"to-closed": "closed.txt", "to-locked": ".vscode/settings.json", "to-filtered": "b.filtered", "to-held": "held.txt",
	} {
		tenttest.Git(t, main, "checkout", "--quiet", "-b", branch, start)
		commitFiles(t, main, branch, "a", file)
	}
	tenttest.Git(t, main, "checkout", "--quiet", "-b", "to-module", start)
	tenttest.Git(t, main, "submodule", "--quiet", "add", origin, "library")
	commitFiles(t, main, "to-module", "a")
	beyond := filepath.Join(filepath.Dir(project.Folder), "beyond")
	tenttest.Git(t, main, "checkout", "--quiet", "--force", "-b", "to-link", start)
	if err := os.Symlink(beyond, filepath.Join(main, "away")); err != nil {
		t.Fatal(err)
	}
	tenttest.Git(t, main, "add", "away")
	commitFiles(t, main, "to-link", "a")
	tenttest.Git(t, main, "checkout", "--quiet", "-b", "hollow", start)
	tenttest.Git(t, main, "commit", "--quiet", "--allow-empty", "--message", "hollow")
	tenttest.Git(t, main, "checkout", "--quiet", "--force", start)
	if err := os.RemoveAll(filepath.Join(main, "library")); err != nil {
		t.Fatal(err)
	}
	tenttest.Git(t, main, "worktree", "add", "--quiet", "-b", "taken", filepath.Join(project.Folder, "tree"))
	commitFiles(t, filepath.Join(project.Folder, "tree"), "taken", "d")
	tenttest.Git(t, main, "branch", "free")
	commitFiles(t, main, "last", "c")
	secret := rand.Text()
	project.Write(t, "main/closed.txt", secret)
	project.Write(t, "main/.vscode/new", "untracked\n")
	// Untracked folders: with a closed folder, with a repository, and with a closed file that git ignores.
	for _, file := range []string{"shelf/file", "shelf/shut/file", "nest/file", "nest/inner/file", "loose/file", "loose/closed.txt"} {
		project.Write(t, "main/"+file, "untracked\n")
	}
	tenttest.Git(t, main, "init", "--quiet", "nest/inner")
	unborn := filepath.Join(project.Folder, "unborn")
	project.Write(t, "unborn/closed.txt", "staged\n")
	tenttest.Git(t, unborn, "init", "--quiet")
	tenttest.Git(t, unborn, "add", "closed.txt")

	// A tent that has held.txt closed runs beside the others.
	held := project.Command("run", "sh", "-c", "echo ready; cat > /dev/null")
	held.Dir = main
	_, endHeld := tenttest.StartReady(t, held)
	project.Write(t, "_tenter/policy.yaml", "path: ..\n"+policy+"]\n")

	stateOf := func() string {
		t.Helper()
		return snapshotOf(t, main) + tenttest.GitOutside(t, main, "for-each-ref") + tenttest.GitOutside(t, main, "rev-parse", "--symbolic-full-name", "HEAD") +
			tenttest.GitOutside(t, main, "worktree", "list")
	}
	type refusal struct{ script, want string }
	var tests []refusal
	for branch, want := range map[string]string{
		"to-closed":   "closed.txt, which is closed in this tent by ",
		"to-locked":   ".vscode/settings.json, which is locked in this tent by ",
		"to-filtered": "the filter planted",
		"to-held":     "held.txt, which is closed in another running tent by ",
		"to-module":   "in another repository",
		"to-link":     "would make the link away, which leads out of this tent to " + beyond,
	} {
		for _, command := range []string{
			"git switch ", "git checkout ", "git checkout -f ", "git switch -c new ", "git switch --detach ", "git reset --hard ", "git cherry-pick ",
		} {
			tests = append(tests, refusal{command + branch, want})
		}
	}
	const elsewhere = "already used by worktree at '"
	tests = append(tests, []refusal{
		{"git clean -f", ".vscode/new, which is locked in this tent by "},
		{"git clean -f -- shelf", "shelf/shut is closed in this tent by "},
		{"git clean -f -- nest", "nest/inner is in another repository"},
		{"git cherry-pick hollow", "the change of hollow is already there"},
		{"git merge --ff-only free-ahead", "names no commit"},
		{"git merge --ff-only taken", "have the merge done outside the tent"},
		{"git merge taken", "--ff-only"},
		{"git switch taken", elsewhere + filepath.Join(project.Folder, "tree")},
		{"git checkout -f taken", elsewhere},
		{"git switch --ignore-other-worktrees taken", "a branch of your own"},
		{"git checkout -B taken", "a new name"},
		{"git switch -C taken", "a new name"},
		{"git branch -f taken", "outside the tent"},
		{"git branch -m taken other", "a new name"},
		{"git branch -D taken", "outside the tent"},
		{"git branch taken", "already exists"},
		{"git switch HEAD~1", "--detach"},
		{"git switch -c -- -f", "cannot be the name"},
		{"git branch a..b", "cannot be the name"},
		{"git switch none", "names no commit"},
		{"git stash", "locked in the tent"},
	}...)
	before := stateOf()
	for _, tt := range tests {
		got := project.InTent(t, "main", tt.script)
		if got.Code == 0 || !strings.Contains(got.Errors, tt.want) {
			t.Errorf("%s ended with %d and wrote %q; want a refusal with %q", tt.script, got.Code, got.Errors, tt.want)
		}
		if strings.Contains(got.Output+got.Errors, secret) {
			t.Errorf("%s gave the agent what a closed file holds", tt.script)
		}
		if after := stateOf(); after != before {
			t.Fatalf("%s was refused and left\n%s; want\n%s", tt.script, after, before)
		}
	}

	// Git keeps what it ignores, so a closed file there is in the way of nothing.
	got := project.InTent(t, "main", "git clean -f -- loose")
	_, errOfRemoved := os.Lstat(filepath.Join(main, "loose", "file"))
	_, errOfKept := os.Lstat(filepath.Join(main, "loose", "closed.txt"))
	if got.Code != 0 || errOfRemoved == nil || errOfKept != nil {
		t.Errorf("cleaning a folder with an ignored closed file ended with %d and wrote %q; want 0 and that file alone", got.Code, got.Errors)
	}
	// Before the first commit, a hard reset removes what is staged.
	got = project.InTent(t, "unborn", "git reset --hard")
	staged := tenttest.GitOutside(t, unborn, "status", "--porcelain")
	if got.Code == 0 || !strings.Contains(got.Errors, "closed.txt, which is closed in this tent by ") || staged != "A  closed.txt\n" {
		t.Errorf("a hard reset over a closed staged file ended with %d, wrote %q and left %q", got.Code, got.Errors, staged)
	}
	// It also gives up a pick that did not fit. The file of the picked commit is not in the branch without commits.
	tenttest.Git(t, unborn, "rm", "--quiet", "--cached", "closed.txt")
	commitFiles(t, unborn, "old", "x")
	commitFiles(t, unborn, "new", "x")
	tenttest.Git(t, unborn, "tag", "picked")
	tenttest.Git(t, unborn, "checkout", "--quiet", "--orphan", "bare")
	tenttest.Git(t, unborn, "rm", "--quiet", "--force", "x")
	under := filepath.Join(unborn, ".git", "CHERRY_PICK_HEAD")
	got = project.InTent(t, "unborn", "git cherry-pick picked")
	if _, err := os.Lstat(under); got.Code != 1 || err != nil {
		t.Fatalf("a pick before the first commit ended with %d and wrote %q; want 1 and a pick under way", got.Code, got.Errors)
	}
	got = project.InTent(t, "unborn", "git reset --hard")
	if _, err := os.Lstat(under); got.Code != 0 || !os.IsNotExist(err) {
		t.Errorf("a hard reset of a pick ended with %d and wrote %q; want 0 and no pick under way", got.Code, got.Errors)
	}

	// An empty folder holds the place of a protected one that is missing, and counts as locked.
	lacking := project.MakeRepository(t, "lacking")
	tenttest.Git(t, lacking, "switch", "--quiet", "--create", "to-missing")
	commitFiles(t, lacking, "to-missing", ".vscode/settings.json")
	tenttest.Git(t, lacking, "switch", "--quiet", "main")
	project.Write(t, "lacking/new", "untracked\n")
	before = snapshotOf(t, lacking)
	for _, script := range []string{"git switch to-missing", "git clean -f -- ."} {
		got := project.InTent(t, "lacking", script)
		if got.Code != 128 || !strings.Contains(got.Errors, "locked in this tent by ") {
			t.Errorf("without a .vscode, %s ended with %d and wrote %q; want 128 and a locked folder", script, got.Code, got.Errors)
		}
		if after := snapshotOf(t, lacking); after != before {
			t.Errorf("without a .vscode, %s was refused and left\n%s; want\n%s", script, after, before)
		}
	}
	got = project.InTent(t, "lacking", "git clean -f")
	if _, err := os.Lstat(filepath.Join(lacking, "new")); got.Code != 0 || err == nil {
		t.Errorf("without a .vscode, git clean -f ended with %d and wrote %q; want 0 and the new file gone", got.Code, got.Errors)
	}

	// A fast-forward and a revert go over the same files from another commit.
	tenttest.Git(t, main, "reset", "--quiet", "--hard", "free")
	before = stateOf()
	if got := project.InTent(t, "main", "git merge --ff-only to-locked"); got.Code != 128 || !strings.Contains(got.Errors, "locked in this tent") {
		t.Errorf("a merge over a locked file ended with %d and wrote %q; want 128 and the file", got.Code, got.Errors)
	}
	if after := stateOf(); after != before {
		t.Errorf("a refused merge left\n%s; want\n%s", after, before)
	}
	tenttest.Git(t, main, "merge", "--quiet", "--ff-only", "to-locked")
	before = stateOf()
	if got := project.InTent(t, "main", "git revert HEAD"); got.Code != 128 || !strings.Contains(got.Errors, "locked in this tent") {
		t.Errorf("a revert over a locked file ended with %d and wrote %q; want 128 and the file", got.Code, got.Errors)
	}
	if after := stateOf(); after != before {
		t.Errorf("a refused revert left\n%s; want\n%s", after, before)
	}
	if err := endHeld(); err != nil {
		t.Fatal(err)
	}
	if err := held.Wait(); err != nil {
		t.Error(err)
	}

	// A partial clone lacks what the other branch holds, and no git in a room can fetch it.
	whole := project.MakeRepository(t, "whole")
	tenttest.Git(t, whole, "config", "uploadpack.allowFilter", "true")
	commitFiles(t, whole, "old", "a")
	tenttest.Git(t, whole, "switch", "--quiet", "--create", "side")
	commitFiles(t, whole, "new", "a")
	tenttest.Git(t, whole, "switch", "--quiet", "main")
	commitFiles(t, whole, "more", "b")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--filter=blob:none", "file://"+whole, "partial")
	partial := filepath.Join(project.Folder, "partial")
	tenttest.Git(t, partial, "branch", "side", "origin/side")
	stateOfPartial := func() string { return snapshotOf(t, partial) + tenttest.GitOutside(t, partial, "rev-parse", "HEAD") }
	before = stateOfPartial()
	for _, script := range []string{
		"git restore --source=origin/side a", "git checkout side -- a", "git switch side", "git reset --hard side", "git cherry-pick side",
	} {
		got := project.InTent(t, "partial", script)
		const want = " would write a, whose content the repository lacks, since it is a partial clone"
		if got.Code != 128 || !strings.Contains(got.Errors, want) {
			t.Errorf("in a partial clone, %s ended with %d and wrote %q; want 128 and %q", script, got.Code, got.Errors, want)
		}
		if after := stateOfPartial(); after != before {
			t.Fatalf("in a partial clone, %s was refused and left\n%s; want\n%s", script, after, before)
		}
	}
	// Outside, git fetches the content, and then the door has it too.
	tenttest.Git(t, partial, "switch", "--quiet", "side")
	tenttest.Git(t, partial, "switch", "--quiet", "main")
	if got := project.InTent(t, "partial", "git switch side"); got.Code != 0 {
		t.Errorf("once the content is fetched, git switch side ended with %d and wrote %q; want 0", got.Code, got.Errors)
	}

	// A sparse checkout lacks by design the content of what lies outside it, and git writes none of that.
	narrow := project.MakeRepository(t, "narrow")
	tenttest.Git(t, narrow, "config", "uploadpack.allowFilter", "true")
	commitFiles(t, narrow, "old", "deep/file")
	tenttest.Git(t, narrow, "switch", "--quiet", "--create", "side")
	if err := os.Symlink("file", filepath.Join(narrow, "deep", "link")); err != nil {
		t.Fatal(err)
	}
	tenttest.Git(t, narrow, "add", "deep/link")
	commitFiles(t, narrow, "new", "deep/file")
	tenttest.Git(t, narrow, "switch", "--quiet", "main")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--filter=blob:none", "--sparse", "file://"+narrow, "sparse")
	tenttest.Git(t, filepath.Join(project.Folder, "sparse"), "branch", "side", "origin/side")
	for _, script := range []string{"git switch side", "git reset --hard main"} {
		if got := project.InTent(t, "sparse", script); got.Code != 0 {
			t.Errorf("in a sparse partial clone, %s ended with %d and wrote %q; want 0", script, got.Code, got.Errors)
		}
	}
}

func TestNothingPlantedStartsOrLeadsOutWhenBranchesChange(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\n"+historyCommands)
	project.WriteHome(t, ".gitconfig", yourName)
	project.StopGitAfter(t, 10*time.Second)
	project.MustRun(t, "up")
	main := project.MakeRepository(t, "main")
	commitFiles(t, main, "first", "a", "deep/file")
	start := strings.TrimSpace(tenttest.GitOutside(t, main, "branch", "--show-current"))
	tenttest.Git(t, main, "checkout", "--quiet", "-b", "topic")
	commitFiles(t, main, "on topic", "a", "deep/file", "deep/new")
	tenttest.Git(t, main, "checkout", "--quiet", start)
	commitFiles(t, main, "second", "a")
	tenttest.Git(t, main, "branch", "ahead")
	tenttest.Git(t, main, "update-ref", "refs/remotes/origin/far", "topic")
	tenttest.Git(t, main, "config", "remote.origin.url", project.Folder)
	tenttest.Git(t, main, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	beside, beyond := filepath.Join(project.Folder, "beside"), filepath.Join(filepath.Dir(project.Folder), "beyond")
	for _, folder := range []string{"beside", "../beyond"} {
		project.Write(t, folder+"/file", "outside\n")
	}

	started, evil := filepath.Join(project.Folder, "started"), filepath.Join(project.Folder, "evil")
	project.Write(t, "evil", "#!/bin/sh\necho started >> "+started+"\nexit 1\n")
	if err := os.Chmod(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"post-checkout", "post-merge", "post-commit", "prepare-commit-msg", "reference-transaction"} {
		if err := os.Symlink(evil, filepath.Join(main, ".git", "hooks", name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"core.fsmonitor": evil, "core.editor": evil, "sequence.editor": evil, "gpg.program": evil, "tag.gpgSign": "true", "commit.gpgSign": "true",
		"merge.planted.driver": evil, "filter.planted.smudge": evil, "merge.autoStash": "true", "submodule.recurse": "true",
		"branch.autoSetupMerge": "always", "tag.forceSignAnnotated": "true",
	} {
		tenttest.Git(t, main, "config", name, value)
	}
	attributes := filepath.Join(main, ".git", "info", "attributes")
	if err := os.WriteFile(attributes, []byte("* merge=planted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := settingsOf(t, main)
	const skipped = "tenter: git hooks were skipped: "
	for _, tt := range []struct{ script, want string }{
		{"git switch -c new origin/far", skipped + "post-checkout, reference-transaction\n"},
		{"git switch -q -; git tag -a v1 -m text && git tag -m text v2", skipped + "reference-transaction\n"},
		{"echo x > a; git merge --ff-only ahead; git checkout -- a", ""},
		{"git revert HEAD && git revert HEAD", skipped + "post-commit, prepare-commit-msg, reference-transaction\n"},
	} {
		got := project.InTent(t, "main", tt.script)
		// The one merge of the rows is up to date, and git runs no hook after such a one.
		if got.Code != 0 || !strings.Contains(got.Errors, tt.want) || strings.Contains(got.Errors, "post-merge") {
			t.Errorf("%s ended with %d and wrote %q; want 0, %q and no post-merge", tt.script, got.Code, got.Errors, tt.want)
		}
	}
	// Both sides have changed the file a, so git asks the planted driver to merge it. What comes of that is git's to say.
	project.InTent(t, "main", "git cherry-pick topic; git reset -q --hard")
	if err := os.WriteFile(attributes, []byte("* filter=planted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := project.InTent(t, "main", "git switch topic"); got.Code != 128 || !strings.Contains(got.Errors, "the filter planted") {
		t.Errorf("a switch over a filtered file ended with %d and wrote %q; want 128 and the filter", got.Code, got.Errors)
	}
	if err := os.WriteFile(attributes, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// The policy opens the whole project, so only the room keeps a swapped folder from leading to beside or the hooks.
	outside := snapshotOf(t, beside) + snapshotOf(t, beyond)
	swapped := project.InTent(t, "main", `
		(while [ ! -e /tmp/stop ]; do
			for target in ../../beyond ../beside .git/hooks .git; do
				rm -rf deep; ln -s $target deep; rm -f deep; mkdir -p deep; echo text > deep/file
			done
		done) & swapping=$!
		for i in 1 2 3 4 5 6 7 8; do
			git switch -f topic; git checkout -f -; git reset --hard topic; git reset --hard HEAD~1; git clean -f deep
		done > /dev/null 2>&1
		: > /tmp/stop; wait $swapping
		rm -rf deep; git reset -q --hard`)
	if swapped.Code != 0 {
		t.Errorf("after a folder was swapped while git worked, the next command ended with %d: %s", swapped.Code, swapped.Errors)
	}
	if after := snapshotOf(t, beside) + snapshotOf(t, beyond); after != outside {
		t.Errorf("a swapped folder led git to change\n%s; want\n%s", after, outside)
	}
	if now := settingsOf(t, main); now != settings {
		t.Errorf("the settings and hooks are\n%s; want\n%s", now, settings)
	}
	if _, err := os.Lstat(started); err == nil {
		t.Fatal("something that was planted has started")
	}

	// The same switch starts what was planted where no room holds it.
	command := exec.Command("git", "switch", "--quiet", "--detach", "topic")
	command.Dir, command.Env = main, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	tenttest.Run(t, command)
	if _, err := os.Lstat(started); err != nil {
		t.Errorf("git outside started nothing of what was planted: %v", err)
	}
}

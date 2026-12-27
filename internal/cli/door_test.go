// door_test.go tests git add and git commit through the git door of a real camp, and what an agent can try there.

package cli_test

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/door"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// outsideGit returns what git writes outside the tents when it is started in folder, without the user's settings.
func outsideGit(t *testing.T, folder string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", arguments...)
	command.Dir = folder
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	got := run(t, command)
	if got.code != 0 {
		t.Fatalf("git %q in %s ended with %d: %s", arguments, folder, got.code, got.errors)
	}
	return got.output
}

// inTent runs a shell script in a tent that starts in folder, seen from the project.
func inTent(t *testing.T, project *tenttest.Project, folder, script string, options ...string) finished {
	t.Helper()
	command := project.Command(append(append([]string{"run"}, options...), "sh", "-c", script)...)
	command.Dir = filepath.Join(project.Folder, folder)
	return run(t, command)
}

// writeHome puts content in the file name in the home folder of the project's user.
func writeHome(t *testing.T, project *tenttest.Project, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Home, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// makeRepository makes a repository in the project with one commit of the file kept.
func makeRepository(t *testing.T, project *tenttest.Project, name string) string {
	t.Helper()
	project.Write(t, name+"/kept", "before\n")
	folder := filepath.Join(project.Folder, name)
	tenttest.Git(t, folder, "init", "--quiet", "--initial-branch", "main")
	tenttest.Git(t, folder, "add", "kept")
	tenttest.Git(t, folder, "commit", "--quiet", "--message", "before")
	return folder
}

func TestAddAndCommitWorkInEveryKindOfRepository(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]\npacks: [git]")
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = private@example.com\n[core]\n\texcludesFile = ~/ignored\n"+
		"[includeIf \"gitdir:"+project.Folder+"/main/\"]\n\tpath = work\n")
	writeHome(t, project, "work", "[user]\n\temail = work@example.com\n")
	writeHome(t, project, "ignored", "*.noise\n")
	main := makeRepository(t, project, "main")
	tenttest.Git(t, main, "worktree", "add", "--quiet", "../tree")
	bare := filepath.Join(filepath.Dir(project.Folder), "far.git")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--bare", "main", bare)
	tenttest.Git(t, bare, "worktree", "add", "--quiet", "-b", "near", filepath.Join(project.Folder, "near"))
	tenttest.Git(t, bare, "config", "user.name", "Theirs")
	around := makeRepository(t, project, "around")
	tenttest.Git(t, around, "submodule", "--quiet", "add", main, "library")

	const script = `cd "$1" && mkdir -p deep && echo text > deep/new && echo noise > a.noise && echo after > kept &&
		cd deep && git add .. && printf 'last' > /tmp/message &&
		git --no-pager -P -c commit.gpgsign=false -C .. commit --quiet -F /tmp/message &&
		cd .. && git status --short -- deep kept && git diff && git log -1 --name-only --format='%an %ae %cn %ce %s'`
	tests := []struct{ folder, who string }{
		{"main", "You work@example.com You work@example.com"},
		{"tree", "You work@example.com You work@example.com"},
		{"near", "Theirs private@example.com Theirs private@example.com"},
		{"around/library", "You private@example.com You private@example.com"},
	}
	for _, tt := range tests {
		got := inTent(t, project, ".", strings.Replace(script, `"$1"`, tt.folder, 1))
		want := tt.who + " last\n\ndeep/new\nkept\n"
		if got.output != want || got.code != 0 {
			t.Errorf("in %s the tent wrote %q and ended with %d; want %q\n%s", tt.folder, got.output, got.code, want, got.errors)
		}
		folder := filepath.Join(project.Folder, tt.folder)
		if seen := outsideGit(t, folder, "log", "-1", "--name-only", "--format=%an %ae %cn %ce %s"); seen != want {
			t.Errorf("in %s the last commit is %q outside; want %q", tt.folder, seen, want)
		}
	}

	// The list of this tent does not hold the repository, so the door would refuse it.
	made := inTent(t, project, ".", `git init --quiet made && cd made && touch file && git add file && git commit --quiet -m x &&
		git log --format='%an %ae'`)
	if made.output != "You private@example.com\n" || made.code != 0 {
		t.Errorf("in a repository made in the tent, git wrote %q and ended with %d\n%s", made.output, made.code, made.errors)
	}
}

func TestTheDoorRefusesWhatTheTentDoesNotOpen(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [./open, ./other]\npacks: [git]", "./shown")
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	open := makeRepository(t, project, "open")
	makeRepository(t, project, "other")
	makeRepository(t, project, "shown")
	project.Write(t, "open/file", "text\n")
	autostash := filepath.Join(open, ".git", "MERGE_AUTOSTASH")
	request := func(change func(*door.Request)) string {
		asked := door.Request{Version: 1, Folder: []byte(open), Command: "commit", Message: []byte("x"),
			Options: []string{"--allow-empty"}}
		change(&asked)
		content, err := json.Marshal(asked)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	send := func(content string, spaces int) string {
		words := tenttest.Attack(t, "door", content, strconv.Itoa(spaces))
		for i, word := range words {
			words[i] = "'" + word + "'"
		}
		return strings.Join(words, " ")
	}
	const commit = "git commit --allow-empty -m x"
	const largest = 4 << 20
	good := request(func(*door.Request) {})
	tests := []struct {
		name, folder, script string
		options              []string
		// before is done outside, and may be nil.
		before func() error
		want   string
	}{
		{name: "only for reading", folder: "shown", script: commit, want: "_tenter/policy.yaml:"},
		{name: "outside --write", folder: "open", script: commit, options: []string{"--write", "../other"}, want: "--write"},
		{name: "a .git file of the agent's", folder: "open",
			script: `mkdir fake && echo "gitdir: $PWD/.git" > fake/.git && cd fake && ` + commit, want: "open/fake/.git was not known"},
		{name: "a variable about paths", folder: "open", script: "GIT_GLOB_PATHSPECS=1 git add file", want: "env -u GIT_GLOB_PATHSPECS"},
		{name: "no message", folder: "open", script: "git commit --allow-empty", want: "give it with -m"},
		{name: "a setting", folder: "open", script: "git -c core.editor=x commit -m x", want: "core.editor=x"},
		{name: "another version", folder: "open", script: send(request(func(asked *door.Request) { asked.Version = 2 }), 0),
			want: "another version"},
		{name: "a folder outside", folder: "open",
			script: send(request(func(asked *door.Request) { asked.Folder = []byte(project.Home) }), 0), want: "in no repository"},
		{name: "a folder behind ..", folder: "open",
			script: send(request(func(asked *door.Request) { asked.Folder = []byte(open + "/../shown") }), 0), want: "in no repository"},
		{name: "an option that is not listed", folder: "open",
			script: send(request(func(asked *door.Request) { asked.Options = []string{"--amend"} }), 0), want: "--amend"},
		{name: "another command", folder: "open",
			script: send(request(func(asked *door.Request) { asked.Command = "push" }), 0), want: "no command push"},
		{name: "cut off", folder: "open", script: send(good[:len(good)-5], 0), want: "cut off"},
		{name: "too large", folder: "open", script: send(good, largest), want: "more than 4194304 bytes"},
		{name: "changes set aside", folder: "open", script: commit, want: "conclude it outside",
			before: func() error { return os.WriteFile(autostash, []byte("0000\n"), 0o644) }},
	}
	for _, tt := range tests {
		if tt.before != nil {
			if err := tt.before(); err != nil {
				t.Fatal(err)
			}
		}
		got := inTent(t, project, tt.folder, tt.script, tt.options...)
		// The attacking program writes to standard output what the door said, with the code first.
		if said := got.output + got.errors; !strings.Contains(said, tt.want) || !strings.Contains(said, "tenter: error: ") {
			t.Errorf("%s: the tent wrote %q; want a refusal that holds %q", tt.name, said, tt.want)
		}
		if got.code != 128 && !strings.HasPrefix(got.output, "128 ") {
			t.Errorf("%s: the exit code is %d; want 128", tt.name, got.code)
		}
	}
	if err := os.Remove(autostash); err != nil {
		t.Errorf("the door did not leave the changes that were set aside: %v", err)
	}
	for _, folder := range []string{"open", "other", "shown"} {
		if seen := outsideGit(t, filepath.Join(project.Folder, folder), "log", "--format=%s"); seen != "before\n" {
			t.Errorf("after the refusals, %s has the commits %q; want only the first", folder, seen)
		}
	}

	killProgram(t, project)
	mustRun(t, project, "up")
	if got := inTent(t, project, "open", "GIT_AUTHOR_NAME=x git add file && GIT_AUTHOR_NAME=x git commit --quiet -m good"); got.code != 0 ||
		strings.Count(got.errors, "does not use GIT_AUTHOR_NAME") != 1 {
		t.Errorf("the good commit ended with %d and wrote %q; want 0 and one line about the variable", got.code, got.errors)
	}
	if seen := outsideGit(t, open, "log", "--format=%an %s"); seen != "You good\nme before\n" {
		t.Errorf("the commits are %q; want the good one after the first", seen)
	}
}

func TestTheDoorLeavesOutWhatItCannotTakeAndTakesTheRest(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	secret := rand.Text()
	write := func(content string, names ...string) {
		t.Helper()
		for _, name := range names {
			project.Write(t, "main/"+name, content)
		}
	}
	main := makeRepository(t, project, "main")
	write("*.filtered filter=planted\n", ".gitattributes")
	write("before\n", "gone", "closed.txt", "put", "mix/file", "part/known", "part/open/known")
	tenttest.Git(t, main, "add", "--all")
	tenttest.Git(t, main, "submodule", "--quiet", "add", makeRepository(t, project, "origin"), "library")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "first")
	tenttest.Git(t, main, "tag", "first")

	write("after\n", "kept", "new", "mix/file", "mix/new", "part/open/known", "part/open/new", "b.filtered", "linked/file")
	write(secret, "closed.txt", "part/known", "shut/new")
	write("gitdir: /nowhere\n", "linked/.git")
	tenttest.Git(t, filepath.Join(main, "mix"), "init", "--quiet")
	tenttest.Git(t, filepath.Join(main, "library"), "commit", "--quiet", "--allow-empty", "--message", "later")
	makeRepository(t, project, "main/inner")
	if err := os.Remove(filepath.Join(main, "gone")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("main", filepath.Join(project.Folder, "alias")); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/files/ready", "ready\n")
	project.Write(t, "_tenter/policy.yaml", `path: ..
write: [., ./main/part/open]
exclude: ['./**/closed.txt', ./main/part, ./main/shut]
files: {./main/put: ready}
packs: [git]
`)
	mustRun(t, project, "up", "--yes")

	policy := "closed in this tent by " + filepath.Join(project.Folder, "_tenter", "policy.yaml")
	const filtered = "in need of the filter planted, a program that the git door does not start: b.filtered"
	const known = "D\tgone\nM\tkept\nM\tmix/file\nM\tpart/open/known\n"
	leftOfKnown := []string{policy + ":3: closed.txt, part/known", policy + ":4: put", "in another repository: library"}
	const all = "D\tgone\nM\tkept\nM\tmix/file\nA\tmix/new\nA\tnew\nM\tpart/open/known\n"
	leftOfAll := []string{policy + ":3: closed.txt, part/, part/known, shut/", policy + ":4: put", filtered,
		"in another repository: fresh, inner, library, linked"}
	tests := []struct {
		script string
		code   int
		// changed is what the index holds beyond the first commit, and commits is how many commits follow that one.
		changed string
		commits int
		// left holds the end of each line about what is left out.
		left []string
	}{
		{"git init --quiet fresh && touch fresh/file && git add fresh", 1, "", 0, []string{"in another repository: fresh"}},
		{"mkdir deep && cd deep && git add -A", 0, all, 0, leftOfAll},
		// The path leads through a link to the checkout.
		{`git add "${PWD%/main}/alias"`, 0, all, 0, leftOfAll},
		{"git add -u 2>/dev/null && git commit -qm x .", 0, known, 1, leftOfKnown},
		{"git add -u", 0, known, 0, leftOfKnown},
		{"git add kept shut/new '*.filtered' inner/kept put", 0, "M\tkept\n", 0,
			[]string{policy + ":3: part/, shut/, shut/new", policy + ":4: put", filtered, "in another repository: inner/kept"}},
		{"git add shut/new inner put", 1, "", 0, []string{policy + ":3: shut/new", policy + ":4: put", "in another repository: inner"}},
		{"git add", 0, "", 0, nil},
		{"git add part/open/new", 0, "A\tpart/open/new\n", 0, nil},
		{`printf 'new\0gone\0closed.txt\0' | git add --pathspec-from-file=- --pathspec-file-nul`, 0, "D\tgone\nA\tnew\n", 0,
			[]string{policy + ":3: closed.txt"}},
		{"git commit -qam x", 0, known, 1, leftOfKnown},
		{"git commit -qm x ':!kept'", 0, strings.Replace(known, "M\tkept\n", "", 1), 1, leftOfKnown},
		{"git commit -qm x kept closed.txt", 0, "M\tkept\n", 1, []string{policy + ":3: closed.txt"}},
		{"git add new && git commit -qim x closed.txt put", 0, "A\tnew\n", 1, []string{policy + ":3: closed.txt", policy + ":4: put"}},
		{"git commit -qm x -o closed.txt", 1, "", 0, []string{policy + ":3: closed.txt"}},
		{"git commit -qam x kept", 128, "", 0, nil},
	}
	for _, tt := range tests {
		got := inTent(t, project, "main", tt.script)
		if got.code != tt.code {
			t.Errorf("%s ended with %d; want %d\n%s", tt.script, got.code, tt.code, got.errors)
		}
		if count := strings.Count(got.errors, "tenter: left out, "); count != len(tt.left) {
			t.Errorf("%s wrote %q; want %d lines about what is left out", tt.script, got.errors, len(tt.left))
		}
		for _, line := range tt.left {
			if !strings.Contains(got.errors, "tenter: left out, "+line+"\n") {
				t.Errorf("%s wrote %q; want it to say %q", tt.script, got.errors, line)
			}
		}
		if changed := outsideGit(t, main, "diff", "--cached", "--name-status", "--no-renames", "first"); changed != tt.changed {
			t.Errorf("after %s the index has the changes %q; want %q", tt.script, changed, tt.changed)
		}
		if commits := outsideGit(t, main, "rev-list", "--count", "first..HEAD"); commits != strconv.Itoa(tt.commits)+"\n" {
			t.Errorf("%s made %q commits; want %d", tt.script, commits, tt.commits)
		}
		tenttest.Git(t, main, "reset", "--quiet", "first")
	}

	// A file is staged through its filter outside the tent, and is older than the index, so that git takes it as unchanged.
	write("before\n", "c.filtered")
	tenttest.Git(t, main, "add", "c.filtered")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "filtered")
	write("after\n", "c.filtered")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(main, "c.filtered"), past, past); err != nil {
		t.Fatal(err)
	}
	outsideGit(t, main, "-c", "filter.planted.clean=tr a-z A-Z", "add", "c.filtered")
	got := inTent(t, project, "main", "git commit -qm x .")
	if got.code != 0 || !strings.Contains(got.errors, "a program that the git door does not start: c.filtered\n") {
		t.Errorf("a commit beside a staged filtered file ended with %d and wrote %q; want 0 and c.filtered named", got.code, got.errors)
	}
	if committed := outsideGit(t, main, "show", "HEAD:c.filtered"); committed != "before\n" {
		t.Errorf("the commit holds %q of the staged filtered file; want it as before", committed)
	}
	if staged := outsideGit(t, main, "show", ":c.filtered"); staged != "AFTER\n" {
		t.Errorf("the index holds %q of the staged filtered file; want it still staged", staged)
	}
	if objects := outsideGit(t, main, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("an object holds what a closed file does")
	}
}

func TestNothingPlantedStartsOrLeaksThroughTheDoor(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]\nexclude: ['./**/closed.txt', ./tree/file]\npacks: [git]")
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	secret := rand.Text()
	main := makeRepository(t, project, "main")
	// The content is its own, so that git does not report the removal as a rename.
	project.Write(t, "main/gone.filtered", "gone\n")
	tenttest.Git(t, main, "add", "gone.filtered")
	// The project names a submodule that is not fetched, and an agent has put a repository of its own there.
	filled := makeRepository(t, project, "main/zsub")
	at := strings.TrimSpace(outsideGit(t, filled, "rev-parse", "HEAD"))
	tenttest.Git(t, main, "update-index", "--add", "--cacheinfo", "160000,"+at+",zsub")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "filtered")
	tenttest.Git(t, main, "worktree", "add", "--quiet", "../tree")
	tenttest.Git(t, main, "tag", "first")
	started := filepath.Join(project.Folder, "started")
	project.Write(t, "evil", "#!/bin/sh\necho started >> "+started+"\nexit 1\n")
	evil := filepath.Join(project.Folder, "evil")
	if err := os.Chmod(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pre-commit", "commit-msg", "post-commit"} {
		if err := os.Symlink(evil, filepath.Join(main, ".git", "hooks", name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"core.fsmonitor": evil, "hook.a=b.c.command": evil, "hook.a=b.c.event": "pre-commit", "commit.gpgSign": "true", "gpg.program": evil,
		"core.editor": evil, "filter.planted.clean": evil, "filter.planted.required": "true",
	} {
		tenttest.Git(t, main, "config", name, value)
	}
	project.Write(t, "main/zsub/kept", "after\n")
	tenttest.Git(t, filled, "config", "core.fsmonitor", evil)
	if err := os.RemoveAll(filepath.Join(main, ".git", "info")); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "main/closed.txt", secret)
	project.Write(t, "tree/file", secret)
	project.Write(t, "main/.gitattributes", "*.filtered filter=planted\n")
	project.Write(t, "main/a.filtered", "text\n")
	makeRepository(t, project, "main/inner")
	project.Write(t, "main/plain", "text\n")
	settings, err := os.ReadFile(filepath.Join(main, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		command string
		code    int
		want    []string
	}{
		{"git add .", 0, []string{"the filter planted", "a.filtered", "another repository: inner\n"}},
		{"git add -f closed.txt", 1, []string{"closed in this tent by ", "_tenter/policy.yaml:3: closed.txt\n"}},
		{"git add -N a.filtered", 1, []string{"a.filtered"}},
		{"mkdir -p deep && cd deep && git add ':!x'", 0, []string{"a.filtered", "another repository: inner\n"}},
		{"git add ../tree/file", 128, []string{"outside repository"}},
	}
	for _, tt := range tests {
		got := inTent(t, project, "main", tt.command)
		if got.code != tt.code {
			t.Errorf("%s ended with %d; want %d", tt.command, got.code, tt.code)
		}
		for _, want := range tt.want {
			if !strings.Contains(got.errors, want) {
				t.Errorf("%s wrote %q; want it to hold %q", tt.command, got.errors, want)
			}
		}
		if strings.Contains(got.output+got.errors, secret) {
			t.Errorf("%s gave the agent what a closed file holds", tt.command)
		}
	}
	if err := os.Remove(filepath.Join(main, "gone.filtered")); err != nil {
		t.Fatal(err)
	}
	done := inTent(t, project, "main", "git add gone.filtered plain .gitattributes && git commit --quiet -am good")
	if done.code != 0 {
		t.Errorf("the good commit ended with %d: %s", done.code, done.errors)
	}
	if _, err := os.Lstat(started); err == nil {
		t.Error("something that was planted has started")
	}
	if objects := outsideGit(t, main, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("an object holds what a closed file does")
	}
	if seen := outsideGit(t, main, "log", "--name-only", "--format=%s"); seen != "good\n\n.gitattributes\ngone.filtered\nplain\nfiltered\n\ngone.filtered\nzsub\nbefore\n\nkept\n" {
		t.Errorf("the commits are %q; want the good one after the first", seen)
	}
	refs := outsideGit(t, main, "for-each-ref", "--format=%(refname) %(subject)")
	if refs != "refs/heads/main good\nrefs/heads/tree filtered\nrefs/tags/first filtered\n" {
		t.Errorf("the branches and tags are %q", refs)
	}
	if now, err := os.ReadFile(filepath.Join(main, ".git", "config")); err != nil || string(now) != string(settings) {
		t.Errorf("the settings are %q, %v; want them as before", now, err)
	}

	for _, name := range []string{"index", "COMMIT_EDITMSG"} {
		linked := makeRepository(t, project, "linked-"+name)
		target, link := filepath.Join(project.Folder, "target-"+name), filepath.Join(linked, ".git", name)
		if err := os.Rename(link, target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		before := stateOf(t, target)
		inTent(t, project, "linked-"+name, "echo after > kept; git add kept; git commit --allow-empty -m planted")
		if after := stateOf(t, target); after != before {
			t.Errorf("through the link %s, the door changed %q to %q", name, before, after)
		}
	}
}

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
		cd deep && git add .. && printf 'last' > /tmp/message && git -C .. commit --quiet -F /tmp/message &&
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
		{name: "a setting", folder: "open", script: "git -c a.b=c commit -m x", want: "a.b=c"},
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

func TestNothingPlantedStartsOrLeaksThroughTheDoor(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]\nexclude: ['./**/closed.txt', ./tree/file]\npacks: [git]")
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	secret := rand.Text()
	main := makeRepository(t, project, "main")
	// The content is its own, so that git does not report the removal as a rename.
	project.Write(t, "main/gone.filtered", "gone\n")
	tenttest.Git(t, main, "add", "gone.filtered")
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
		want    []string
	}{
		{"git add .", []string{"closed in this tent: closed.txt", "filter", "a.filtered", "another repository: inner/"}},
		{"git add -f closed.txt", []string{"closed in this tent: closed.txt"}},
		{"git add -N a.filtered", []string{"a.filtered"}},
		{"mkdir -p deep && cd deep && git add ':!x'", []string{"a.filtered", "another repository: inner/"}},
		{"git add ../tree/file", []string{"outside repository"}},
	}
	for _, tt := range tests {
		got := inTent(t, project, "main", tt.command)
		if got.code != 128 {
			t.Errorf("%s ended with %d; want 128", tt.command, got.code)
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
	done := inTent(t, project, "main", "git add gone.filtered plain .gitattributes && git commit --quiet -m good")
	if done.code != 0 {
		t.Errorf("the good commit ended with %d: %s", done.code, done.errors)
	}
	if _, err := os.Lstat(started); err == nil {
		t.Error("something that was planted has started")
	}
	if objects := outsideGit(t, main, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("an object holds what a closed file does")
	}
	if seen := outsideGit(t, main, "log", "--name-only", "--format=%s"); seen != "good\n\n.gitattributes\ngone.filtered\nplain\nfiltered\n\ngone.filtered\nbefore\n\nkept\n" {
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

// door_test.go tests git add and git commit through the git door of a real camp, and what an agent can try there.

package doortest_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/door"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the built program.
func TestMain(m *testing.M) {
	tenttest.Main(m)
}

// outsideGit returns what git writes outside the tents when it is started in folder, without the user's settings.
func outsideGit(t *testing.T, folder string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", arguments...)
	command.Dir = folder
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	got := tenttest.Run(t, command)
	if got.Code != 0 {
		t.Fatalf("git %q in %s ended with %d: %s", arguments, folder, got.Code, got.Errors)
	}
	return got.Output
}

// inTent runs a shell script in a tent that starts in folder, seen from the project.
func inTent(t *testing.T, project *tenttest.Project, folder, script string, options ...string) tenttest.Finished {
	t.Helper()
	command := project.Command(append(append([]string{"run"}, options...), "sh", "-c", script)...)
	command.Dir = filepath.Join(project.Folder, folder)
	return tenttest.Run(t, command)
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
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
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
		if got.Output != want || strings.Contains(got.Errors, "hooks") || got.Code != 0 {
			t.Errorf("in %s the tent wrote %q and ended with %d; want %q, and nothing about hooks\n%s",
				tt.folder, got.Output, got.Code, want, got.Errors)
		}
		folder := filepath.Join(project.Folder, tt.folder)
		if seen := outsideGit(t, folder, "log", "-1", "--name-only", "--format=%an %ae %cn %ce %s"); seen != want {
			t.Errorf("in %s the last commit is %q outside; want %q", tt.folder, seen, want)
		}
	}

	const each = `for i in 1 2 3 4; do echo x > "$0-$i"; git add "$0-$i" && git commit -q --allow-empty -m "$0-$i" || exit 1; done`
	agents, wrote := make([]*exec.Cmd, 3), make([]bytes.Buffer, 3)
	var wanted []string
	for i, folder := range []string{"main", "main", "tree"} {
		name := "agent" + strconv.Itoa(i)
		agents[i] = project.Command("run", "sh", "-c", each, name)
		agents[i].Dir, agents[i].Stderr = filepath.Join(project.Folder, folder), &wrote[i]
		if err := agents[i].Start(); err != nil {
			t.Fatal(err)
		}
		for number := 1; number <= 4; number++ {
			wanted = append(wanted, name+"-"+strconv.Itoa(number))
		}
	}
	for i, agent := range agents {
		if err := agent.Wait(); err != nil {
			t.Errorf("agent %d, which committed beside others, ended with %v: %s", i, err, wrote[i].String())
		}
	}
	committed := slices.DeleteFunc(strings.Fields(outsideGit(t, main, "log", "--branches", "--format=%s")),
		func(subject string) bool { return !strings.HasPrefix(subject, "agent") })
	if slices.Sort(committed); !slices.Equal(committed, wanted) {
		t.Errorf("the agents that committed at once made %q; want %q", committed, wanted)
	}

	// Git makes the commit, and then cannot read the file that lacks its object to say what changed.
	for _, isFirst := range []bool{true, false} {
		name := "lacking-" + strconv.FormatBool(isFirst)
		lacking := filepath.Join(project.Folder, name)
		project.Write(t, name+"/lost", "lost\n")
		tenttest.Git(t, lacking, "init", "--quiet")
		tenttest.Git(t, lacking, "add", "lost")
		object := strings.TrimSpace(outsideGit(t, lacking, "rev-parse", ":lost"))
		want := "x\n"
		if isFirst {
			// Git looks for the object when it makes the folder of a commit, but not when that is made already.
			tenttest.Git(t, lacking, "write-tree")
		} else {
			tenttest.Git(t, lacking, "commit", "--quiet", "--message", "before")
			want = "x\nbefore\n"
		}
		// Git would otherwise read the file in place of its object.
		project.Write(t, name+"/lost", "found\n")
		if !isFirst {
			tenttest.Git(t, lacking, "add", "lost")
		}
		for setting, value := range map[string]string{"core.repositoryFormatVersion": "1", "extensions.partialClone": "far",
			"remote.far.promisor": "true", "remote.far.url": main} {
			tenttest.Git(t, lacking, "config", setting, value)
		}
		if err := os.Remove(filepath.Join(lacking, ".git", "objects", object[:2], object[2:])); err != nil {
			t.Fatal(err)
		}
		got := inTent(t, project, name, "git commit -s -m 'x  '")
		if got.Code != 0 || !strings.Contains(got.Errors, "tenter: the commit was made, though git ended with 128\n") {
			t.Errorf("in %s, the commit ended with %d and wrote %q; want 0, and that it was made", name, got.Code, got.Errors)
		}
		if seen := outsideGit(t, lacking, "log", "--format=%s"); seen != want {
			t.Errorf("%s has the commits %q; want %q", name, seen, want)
		}
	}

	// The list of this tent does not hold the repository, so the guard would refuse it.
	made := inTent(t, project, ".", `git init --quiet made && cd made && touch file && git add file && git commit --quiet -m x &&
		git log --format='%an %ae'`)
	if made.Output != "You private@example.com\n" || made.Code != 0 {
		t.Errorf("in a repository made in the tent, git wrote %q and ended with %d\n%s", made.Output, made.Code, made.Errors)
	}
}

func TestGitInARoomReadsWhatTheTentOpensAndNothingClosed(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	lender := makeRepository(t, project, "../lender")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--shared", lender, "borrower")
	const settings = "[user]\n\tname = Included\n"
	project.Write(t, "../settings", settings)
	project.Write(t, "closed.conf", settings)
	project.Write(t, "shut/settings", settings)
	tests := []struct {
		folder string
		// include is the settings file that the repository includes, seen from the project. It may be empty.
		include string
		// author is who makes the commit, and is empty when the guard must refuse it.
		author string
	}{
		{"borrower", "", "You"},
		{"../beside", "", "You"},
		{"with-open-settings", "../settings", "Included"},
		{"with-closed-file", "closed.conf", ""},
		{"with-closed-folder", "shut/settings", ""},
		{"with-records", ".tenter/settings", ""},
	}
	for _, tt := range tests {
		if tt.folder != "borrower" {
			makeRepository(t, project, tt.folder)
		}
		if tt.include != "" {
			tenttest.Git(t, filepath.Join(project.Folder, tt.folder), "config", "include.path", filepath.Join(project.Folder, tt.include))
		}
		project.Write(t, tt.folder+"/kept", "after\n")
	}
	project.Write(t, "_tenter/policy.yaml", fmt.Sprintf(`path: ..
write: [., %q]
read: [%q, %q, %q]
exclude: [./closed.conf, ./shut]
packs: [git]
`, filepath.Join(project.Folder, "../beside"), lender, filepath.Join(project.Folder, "../settings"), tenttest.Attacker(t)))
	project.MustRun(t, "up", "--yes")
	project.Write(t, ".tenter/settings", settings)

	for _, tt := range tests {
		folder := filepath.Join(project.Folder, tt.folder)
		content, err := json.Marshal(door.Request{Version: 1, Folder: []byte(folder), Command: "commit", Options: []string{"--all"},
			Message: []byte("x")})
		if err != nil {
			t.Fatal(err)
		}
		// The git in the tent would itself fail at a closed settings file, so the request is sent without it.
		words := tenttest.Attack(t, "guard", string(content), "0")
		got := tenttest.Run(t, project.Command(append([]string{"run"}, words...)...))
		code, want := "0", "me before\n\nkept\n"
		if tt.author == "" {
			code = "128"
			if !strings.Contains(got.Output, "Permission denied") {
				t.Errorf("%s: the guard said %q; want that git may not read %s", tt.folder, got.Output, tt.include)
			}
		} else {
			want = tt.author + " x\n\nkept\n" + want
		}
		if !strings.HasPrefix(got.Output, code+" ") {
			t.Errorf("%s: the guard said %q; want the code %s\n%s", tt.folder, got.Output, code, got.Errors)
		}
		if seen := outsideGit(t, folder, "log", "--name-only", "--format=%an %s"); seen != want {
			t.Errorf("%s has the commits %q; want %q", tt.folder, seen, want)
		}
	}
}

func TestTheDoorRefusesWhatTheTentDoesNotOpen(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [./open, ./other, ./piped]\npacks: [git]", "./shown")
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	open := makeRepository(t, project, "open")
	makeRepository(t, project, "other")
	makeRepository(t, project, "shown")
	piped := makeRepository(t, project, "piped")
	pipe := filepath.Join(piped, ".git", "config")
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
		words := tenttest.Attack(t, "guard", content, strconv.Itoa(spaces))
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
		// The git in the tent would wait for the pipe itself, so the request is sent without it.
		{name: "a pipe with the settings", folder: "piped",
			script: send(request(func(asked *door.Request) { asked.Folder = []byte(piped) }), 0), want: "must be an ordinary file",
			before: func() error { return errors.Join(os.Remove(pipe), syscall.Mkfifo(pipe, 0o644)) }},
	}
	for _, tt := range tests {
		if tt.before != nil {
			if err := tt.before(); err != nil {
				t.Fatal(err)
			}
		}
		got := inTent(t, project, tt.folder, tt.script, tt.options...)
		// The attacking program writes to standard output what the guard said, with the code first.
		if said := got.Output + got.Errors; !strings.Contains(said, tt.want) || !strings.Contains(said, "tenter: error: ") {
			t.Errorf("%s: the tent wrote %q; want a refusal that holds %q", tt.name, said, tt.want)
		}
		if got.Code != 128 && !strings.HasPrefix(got.Output, "128 ") {
			t.Errorf("%s: the exit code is %d; want 128", tt.name, got.Code)
		}
	}
	if err := os.Remove(autostash); err != nil {
		t.Errorf("the guard did not leave the changes that were set aside: %v", err)
	}
	for _, folder := range []string{"open", "other", "shown"} {
		if seen := outsideGit(t, filepath.Join(project.Folder, folder), "log", "--format=%s"); seen != "before\n" {
			t.Errorf("after the refusals, %s has the commits %q; want only the first", folder, seen)
		}
	}

	project.KillProgram(t)
	project.MustRun(t, "up")
	if got := inTent(t, project, "open", "GIT_AUTHOR_NAME=x git add file && GIT_AUTHOR_NAME=x git commit --quiet -m good"); got.Code != 0 ||
		strings.Count(got.Errors, "does not use GIT_AUTHOR_NAME") != 1 {
		t.Errorf("the good commit ended with %d and wrote %q; want 0 and one line about the variable", got.Code, got.Errors)
	}
	if seen := outsideGit(t, open, "log", "--format=%an %s"); seen != "You good\nme before\n" {
		t.Errorf("the commits are %q; want the good one after the first", seen)
	}
}

func TestTheGuardLeavesOutWhatItCannotTakeAndTakesTheRest(t *testing.T) {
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
	project.MustRun(t, "up", "--yes")

	policy := "closed in this tent by " + filepath.Join(project.Folder, "_tenter", "policy.yaml")
	const filtered = "in need of the filter planted, a program that the git guard does not start: b.filtered"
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
		// Git does not list the file as changed until its content is added too.
		{"git add -N new shut/new && git ls-files | grep -qx new", 0, "", 0, []string{policy + ":3: shut/new"}},
		{"git add --chmod=+x kept closed.txt && git ls-files --stage kept | grep -q ^100755", 0, "M\tkept\n", 0,
			[]string{policy + ":3: closed.txt"}},
	}
	for _, tt := range tests {
		got := inTent(t, project, "main", tt.script)
		if got.Code != tt.code {
			t.Errorf("%s ended with %d; want %d\n%s", tt.script, got.Code, tt.code, got.Errors)
		}
		if count := strings.Count(got.Errors, "tenter: left out, "); count != len(tt.left) {
			t.Errorf("%s wrote %q; want %d lines about what is left out", tt.script, got.Errors, len(tt.left))
		}
		for _, line := range tt.left {
			if !strings.Contains(got.Errors, "tenter: left out, "+line+"\n") {
				t.Errorf("%s wrote %q; want it to say %q", tt.script, got.Errors, line)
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

	tenttest.Git(t, main, "worktree", "add", "--quiet", "-b", "side", "../side", "first")
	project.Write(t, "side/sided", "text\n")
	tenttest.Git(t, filepath.Join(project.Folder, "side"), "add", "sided")
	tenttest.Git(t, filepath.Join(project.Folder, "side"), "commit", "--quiet", "--message", "sided")
	// Git stores what has changed in the checkout when it merges, so the closed files are unchanged meanwhile.
	write("before\n", "closed.txt", "part/known")
	tenttest.Git(t, main, "merge", "--quiet", "--no-commit", "--no-ff", "side")
	write(secret, "closed.txt", "part/known")
	merged := inTent(t, project, "main", "git commit -qam merged")
	if merged.Code != 0 || strings.Count(merged.Errors, "tenter: left out, ") != len(leftOfKnown) {
		t.Errorf("the commit that concludes a merge ended with %d and wrote %q; want 0 and the left out files", merged.Code, merged.Errors)
	}
	if parents := strings.Fields(outsideGit(t, main, "log", "-1", "--format=%P")); len(parents) != 2 {
		t.Errorf("the commit that concludes a merge has the parents %q; want two", parents)
	}
	if changed := outsideGit(t, main, "diff", "--name-status", "--no-renames", "first", "HEAD"); changed != known+"A\tsided\n" {
		t.Errorf("the commit that concludes a merge has the changes %q; want %q and the merged file", changed, known)
	}
	tenttest.Git(t, main, "reset", "--quiet", "first")

	conflicted := makeRepository(t, project, "conflicted")
	tenttest.Git(t, conflicted, "switch", "--quiet", "--create", "theirs")
	project.Write(t, "conflicted/kept", "theirs\n")
	tenttest.Git(t, conflicted, "commit", "--quiet", "--all", "--message", "theirs")
	tenttest.Git(t, conflicted, "switch", "--quiet", "main")
	project.Write(t, "conflicted/kept", "ours\n")
	tenttest.Git(t, conflicted, "commit", "--quiet", "--all", "--message", "ours")
	merge := exec.Command("git", "-c", "user.name=me", "-c", "user.email=me@example.com", "merge", "theirs")
	merge.Dir, merge.Env = conflicted, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	if stopped := tenttest.Run(t, merge); stopped.Code != 1 || !strings.Contains(stopped.Output, "CONFLICT") {
		t.Fatalf("the merge outside ended with %d and wrote %q; want 1 and a conflict\n%s", stopped.Code, stopped.Output, stopped.Errors)
	}
	tips := outsideGit(t, conflicted, "rev-parse", "main", "theirs")
	early := inTent(t, project, "conflicted", "git commit -m early")
	if early.Code != 128 || !strings.Contains(early.Errors, "you have unmerged files") {
		t.Errorf("a commit before the conflict is settled ended with %d and wrote %q; want 128 and git's own message", early.Code, early.Errors)
	}
	if now := outsideGit(t, conflicted, "rev-parse", "HEAD", "MERGE_HEAD"); now != tips {
		t.Errorf("after the refused commit, HEAD and the merged commit are %q; want %q, with the merge under way", now, tips)
	}
	settled := inTent(t, project, "conflicted", `echo both > kept && git add kept && git commit -m "settled"`)
	if settled.Code != 0 {
		t.Errorf("the commit that settles a conflict ended with %d: %s", settled.Code, settled.Errors)
	}
	if parents := outsideGit(t, conflicted, "rev-parse", "HEAD^@"); parents != tips {
		t.Errorf("the commit that settles a conflict has the parents %q; want %q", parents, tips)
	}
	if committed := outsideGit(t, conflicted, "show", "HEAD:kept"); committed != "both\n" {
		t.Errorf("the commit that settles a conflict holds %q; want the corrected file", committed)
	}
	if _, err := os.Lstat(filepath.Join(conflicted, ".git", "MERGE_HEAD")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after the commit that settles a conflict, MERGE_HEAD gives %v; want none", err)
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
	if got.Code != 0 || !strings.Contains(got.Errors, "a program that the git guard does not start: c.filtered\n") {
		t.Errorf("a commit beside a staged filtered file ended with %d and wrote %q; want 0 and c.filtered named", got.Code, got.Errors)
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
	project := tenttest.NewCamp(t, "write: [.]\nexclude: ['./**/closed.txt', ./tree/file]\npacks: [git]")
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
		"core.editor": evil, "filter.a=b.clean": evil, "filter.a=b.required": "true",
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
	project.Write(t, "main/.gitattributes", "*.filtered filter=a=b\n")
	// Git compares the content of a file whose time has changed, and sends it through its filter for that.
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(main, "gone.filtered"), past, past); err != nil {
		t.Fatal(err)
	}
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
		{"git add .", 0, []string{"the filter a=b, a program that the git guard does not start: a.filtered\n", "another repository: inner\n"}},
		{"git add -f closed.txt", 1, []string{"closed in this tent by ", "_tenter/policy.yaml:3: closed.txt\n"}},
		{"git add -N a.filtered", 1, []string{"a.filtered"}},
		{"mkdir -p deep && cd deep && git add ':!x'", 0, []string{"a.filtered", "another repository: inner\n"}},
		{"git add ../tree/file", 128, []string{"outside repository"}},
	}
	for _, tt := range tests {
		got := inTent(t, project, "main", tt.command)
		if got.Code != tt.code {
			t.Errorf("%s ended with %d; want %d", tt.command, got.Code, tt.code)
		}
		for _, want := range tt.want {
			if !strings.Contains(got.Errors, want) {
				t.Errorf("%s wrote %q; want it to hold %q", tt.command, got.Errors, want)
			}
		}
		if strings.Contains(got.Output+got.Errors, secret) {
			t.Errorf("%s gave the agent what a closed file holds", tt.command)
		}
	}
	if err := os.Remove(filepath.Join(main, "gone.filtered")); err != nil {
		t.Fatal(err)
	}
	done := inTent(t, project, "main", "git add gone.filtered plain .gitattributes && git commit --quiet -am good")
	if done.Code != 0 || !strings.Contains(done.Errors, "tenter: git hooks were skipped: commit-msg, post-commit, pre-commit\n") {
		t.Errorf("the good commit ended with %d and wrote %q; want 0, and the skipped hooks named", done.Code, done.Errors)
	}
	if _, err := os.Lstat(started); err == nil {
		t.Error("something that was planted has started")
	}
	if objects := outsideGit(t, main, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("an object holds what a closed file does")
	}
	// This git would itself start the planted monitor, which the last check of the test would take for the guard's work.
	if seen := outsideGit(t, main, "-c", "core.fsmonitor=false", "log", "--name-only", "--format=%s"); seen != "good\n\n.gitattributes\ngone.filtered\nplain\nfiltered\n\ngone.filtered\nzsub\nbefore\n\nkept\n" {
		t.Errorf("the commits are %q; want the good one after the first", seen)
	}
	refs := outsideGit(t, main, "for-each-ref", "--format=%(refname) %(subject)")
	if refs != "refs/heads/main good\nrefs/heads/tree filtered\nrefs/tags/first filtered\n" {
		t.Errorf("the branches and tags are %q", refs)
	}
	if now, err := os.ReadFile(filepath.Join(main, ".git", "config")); err != nil || string(now) != string(settings) {
		t.Errorf("the settings are %q, %v; want them as before", now, err)
	}
	if err := os.Mkdir(filepath.Join(main, "own-hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(evil, filepath.Join(main, "own-hooks", "post-commit")); err != nil {
		t.Fatal(err)
	}
	tenttest.Git(t, main, "config", "--unset", "hook.a=b.c.event")
	tenttest.Git(t, main, "config", "core.hooksPath", "own-hooks")
	got := inTent(t, project, "main", "git commit --quiet --allow-empty -m x")
	if !strings.Contains(got.Errors, "tenter: git hooks were skipped: post-commit\n") {
		t.Errorf("with a folder of its own for hooks, the commit wrote %q; want only the hook there named", got.Errors)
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
		before := tenttest.StateOf(t, target)
		inTent(t, project, "linked-"+name, "echo after > kept; git add kept; git commit --allow-empty -m planted")
		if after := tenttest.StateOf(t, target); after != before {
			t.Errorf("through the link %s, the guard changed %q to %q", name, before, after)
		}
	}

	attacked := makeRepository(t, project, "attacked")
	project.Write(t, "attacked/closed.txt", secret)
	project.StopGitAfter(t, 10*time.Second)
	project.MustRun(t, "up")
	swapped := inTent(t, project, "attacked", `
		git config core.fsmonitor ../evil; ln -s ../../../evil .git/hooks/post-index-change; echo evil > .git/config
		(while [ ! -e /tmp/stop ]; do
			rm -f swapped; ln -s closed.txt swapped; rm -f swapped; mkfifo swapped; rm -f swapped; echo text > swapped
		done) & swapping=$!
		for i in 1 2 3 4 5 6 7 8; do git add -A; git commit -q --allow-empty -am $i; done
		# A killed loop would leave its last command running, which could put the pipe back after the removal below.
		: > /tmp/stop; wait $swapping
		rm -f swapped; echo last > swapped; git add swapped && git commit -q -m last`)
	if swapped.Code != 0 {
		t.Errorf("after files were swapped while the guard worked, the next commit ended with %d: %s", swapped.Code, swapped.Errors)
	}
	if seen := outsideGit(t, attacked, "show", "--format=%s", "HEAD:swapped"); seen != "last\n" {
		t.Errorf("after files were swapped while the guard worked, the last commit holds %q; want the last text", seen)
	}
	if objects := outsideGit(t, attacked, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("a swapped file put what a closed file holds in an object")
	}
	outsideGit(t, attacked, "status")
	if _, err := os.Lstat(started); err == nil {
		t.Error("something that was planted has started, in a room or by git status outside")
	}
}

// commitUntilHeld starts a tent that commits in the repository main of project, and returns when git holds its lock.
// Git then waits for a reader of a pipe, for as long as it may.
// It returns the tent, what the tent writes as errors, and the number of the first process of git's room.
func commitUntilHeld(t *testing.T, project *tenttest.Project) (tent *exec.Cmd, errors *bytes.Buffer, firstProcess int) {
	t.Helper()
	gitFolder := filepath.Join(project.Folder, "main", ".git")
	pipe := filepath.Join(gitFolder, "COMMIT_EDITMSG")
	if err := os.Remove(pipe); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Fatal(err)
	}
	tent, errors = project.Command("run", "sh", "-c", "git commit --quiet -am held"), &bytes.Buffer{}
	tent.Dir, tent.Stderr = filepath.Join(project.Folder, "main"), errors
	if err := tent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if tent.ProcessState == nil {
			_ = tent.Process.Kill()
			_ = tent.Wait()
		}
	})
	for deadline := time.Now().Add(30 * time.Second); len(locksIn(t, gitFolder)) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			// The command writes to errors until it has ended.
			_ = tent.Process.Kill()
			_ = tent.Wait()
			t.Fatalf("waited in vain until git holds its lock: the commit ended with %v and wrote %q",
				tent.ProcessState, errors.String())
		}
	}
	written, err := filepath.Glob(filepath.Join(project.CampFolder(t), "commands", "*"))
	if err != nil || len(written) != 1 {
		t.Fatalf("the notes of commands are %q, %v; want one", written, err)
	}
	content, err := os.ReadFile(written[0])
	if err != nil {
		t.Fatal(err)
	}
	var noted struct {
		FirstProcess int `json:"first_process"`
	}
	if err := json.Unmarshal(content, &noted); err != nil || noted.FirstProcess == 0 {
		t.Fatalf("the note of the command is %s, %v; want a process in it", content, err)
	}
	return tent, errors, noted.FirstProcess
}

// waitUntil returns when isSo reports true, and fails the test when it does not come to that.
func waitUntil(t *testing.T, what string, isSo func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !isSo(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain until %s", what)
		}
	}
}

// locksIn returns the lock files below gitFolder.
func locksIn(t *testing.T, gitFolder string) []string {
	t.Helper()
	var locks []string
	err := filepath.WalkDir(gitFolder, func(path string, _ fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".lock") {
			locks = append(locks, path)
		}
		// Git removes files meanwhile.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return locks
}

func TestNothingIsLeftOfAStoppedCommand(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
	writeHome(t, project, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	main := makeRepository(t, project, "main")
	gitFolder, campFolder := filepath.Join(main, ".git"), project.CampFolder(t)
	const limit = 20 * time.Second
	project.StopGitAfter(t, limit)
	project.MustRun(t, "up")

	killBeside := func() {
		project.KillProgram(t)
		if locks := locksIn(t, gitFolder); len(locks) == 0 {
			t.Error("git left no lock when the camp daemon was killed, so the test shows nothing")
		}
	}
	// The git that waits is the only child of the first process of its room.
	var held int
	crashGit := func(*exec.Cmd) {
		content, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", held, held))
		if err != nil {
			t.Fatal(err)
		}
		git, err := strconv.Atoi(strings.TrimSpace(string(content)))
		if err != nil {
			t.Fatalf("the processes of the room are %q; want git alone", content)
		}
		// Git removes no lock at this signal.
		if err := syscall.Kill(git, syscall.SIGBUS); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		stop func(tent *exec.Cmd)
		// said is part of what the agent is told.
		said string
	}{
		{"the time limit", func(*exec.Cmd) {}, "git had not ended after 20s and was stopped"},
		{"a crash of git", crashGit, ""},
		// The new daemon has a limit that no command below reaches.
		{"tenter up", func(*exec.Cmd) {
			project.StopGitAfter(t, 10*time.Minute)
			project.MustRun(t, "up")
		}, "the git guard gave no answer"},
		{"the end of the tent", func(tent *exec.Cmd) { _ = tent.Process.Kill() }, ""},
		{"a killed daemon and tenter up", func(*exec.Cmd) {
			killBeside()
			project.MustRun(t, "up")
		}, "the git guard gave no answer"},
		{"a killed daemon and tenter down", func(*exec.Cmd) {
			killBeside()
			project.MustRun(t, "down", "--yes")
			if _, err := os.Lstat(campFolder); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("after tenter down, the folder of the camp gives %v; want none", err)
			}
		}, ""},
	}
	want := ""
	for _, tt := range tests {
		project.Write(t, "main/kept", tt.name)
		tent, written, firstProcess := commitUntilHeld(t, project)
		held = firstProcess
		// The room for questions is there too while git does the command.
		rooms := processesBelow(project.ProgramID(t))
		if !slices.Contains(rooms, firstProcess) {
			t.Errorf("%s: the camp daemon has the processes %v; want %d among them", tt.name, rooms, firstProcess)
		}
		tt.stop(tent)
		_ = tent.Wait()
		if !strings.Contains(written.String(), tt.said) || tent.ProcessState.ExitCode() == 0 {
			t.Errorf("%s: the commit ended with %v and wrote %q; want it to fail with %q", tt.name, tent.ProcessState, written.String(), tt.said)
		}
		isCleared := func() bool {
			notes, err := filepath.Glob(filepath.Join(campFolder, "commands", "*"))
			return err == nil && len(notes) == 0 && len(locksIn(t, gitFolder)) == 0
		}
		// Only the end of the tent is something that nobody waits for the guard to act on.
		if tent.ProcessState.ExitCode() != -1 && !isCleared() {
			t.Errorf("%s left the locks %q or a note", tt.name, locksIn(t, gitFolder))
		}
		// A process that has ended keeps its number for a moment.
		waitUntil(t, "nothing is left after "+tt.name,
			func() bool {
				lives := func(process int) bool { return !errors.Is(syscall.Kill(process, 0), syscall.ESRCH) }
				return isCleared() && !slices.ContainsFunc(rooms, lives)
			})
		if err := os.Remove(filepath.Join(gitFolder, "COMMIT_EDITMSG")); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(campFolder); errors.Is(err, fs.ErrNotExist) {
			project.MustRun(t, "up")
		}
		if got := inTent(t, project, "main", "git commit --quiet -am '"+tt.name+"'"); got.Code != 0 {
			t.Errorf("%s: the next commit ended with %d: %s", tt.name, got.Code, got.Errors)
		}
		want = tt.name + "\n" + want
	}
	if seen := outsideGit(t, main, "log", "--format=%s"); seen != want+"before\n" {
		t.Errorf("the commits are %q; want %q and the first", seen, want)
	}
}

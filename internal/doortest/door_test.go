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

	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the built program.
func TestMain(m *testing.M) {
	tenttest.Main(m)
}

func TestAddAndCommitWorkInEveryKindOfRepository(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]\ngit: [add, commit]")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = private@example.com\n[core]\n\texcludesFile = ~/ignored\n"+
		"[includeIf \"gitdir:"+project.Folder+"/main/\"]\n\tpath = work\n")
	project.WriteHome(t, "work", "[user]\n\temail = work@example.com\n")
	project.WriteHome(t, "ignored", "*.noise\n")
	main := project.MakeRepository(t, "main")
	tenttest.Git(t, main, "worktree", "add", "--quiet", "../tree")
	bare := filepath.Join(filepath.Dir(project.Folder), "far.git")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--bare", "main", bare)
	tenttest.Git(t, bare, "worktree", "add", "--quiet", "-b", "near", filepath.Join(project.Folder, "near"))
	tenttest.Git(t, bare, "config", "user.name", "Theirs")
	around := project.MakeRepository(t, "around")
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
		got := project.InTent(t, ".", strings.Replace(script, `"$1"`, tt.folder, 1))
		want := tt.who + " last\n\ndeep/new\nkept\n"
		if got.Output != want || strings.Contains(got.Errors, "hooks") || got.Code != 0 {
			t.Errorf("in %s the tent wrote %q and ended with %d; want %q, and nothing about hooks\n%s",
				tt.folder, got.Output, got.Code, want, got.Errors)
		}
		folder := filepath.Join(project.Folder, tt.folder)
		if seen := tenttest.GitOutside(t, folder, "log", "-1", "--name-only", "--format=%an %ae %cn %ce %s"); seen != want {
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
	committed := slices.DeleteFunc(strings.Fields(tenttest.GitOutside(t, main, "log", "--branches", "--format=%s")),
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
		object := strings.TrimSpace(tenttest.GitOutside(t, lacking, "rev-parse", ":lost"))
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
		got := project.InTent(t, name, "git commit -s -m 'x  '")
		if got.Code != 0 || !strings.Contains(got.Errors, "tenter: the commit was made, though git ended with 128\n") {
			t.Errorf("in %s, the commit ended with %d and wrote %q; want 0, and that it was made", name, got.Code, got.Errors)
		}
		if seen := tenttest.GitOutside(t, lacking, "log", "--format=%s"); seen != want {
			t.Errorf("%s has the commits %q; want %q", name, seen, want)
		}
	}

	// The list of this tent does not hold the repository, so the doorman would refuse it.
	made := project.InTent(t, ".", `cd tree && git init --quiet made && cd made && git config a.b c && touch file && git add file &&
		git commit --quiet -m x && git worktree add --quiet -b side ../side && git -C ../side commit --quiet --allow-empty -m y &&
		git merge --quiet side && git clone --quiet . ../copy && git rm --quiet file && git commit --quiet -m z &&
		git -C ../copy fetch --quiet && git -C ../copy log --format='%an %ae %s' origin/HEAD`)
	if made.Output != "You private@example.com z\nYou private@example.com y\nYou private@example.com x\n" || made.Code != 0 {
		t.Errorf("in a repository made in the tent, git wrote %q and ended with %d\n%s", made.Output, made.Code, made.Errors)
	}

	project.WriteHome(t, "other-settings", "[user]\n\tname = Other\n\temail = other@example.com\n")
	project.Variables = []string{"GIT_CONFIG_GLOBAL=" + filepath.Join(project.Home, "other-settings")}
	project.MustRun(t, "up")
	named := project.InTent(t, "main", "git commit --quiet --allow-empty -m named")
	if seen := tenttest.GitOutside(t, main, "log", "-1", "--format=%an %ae %s"); seen != "Other other@example.com named\n" {
		t.Errorf("with GIT_CONFIG_GLOBAL, the last commit is %q; want that of the file it leads to\n%s", seen, named.Errors)
	}
}

func TestGitInARoomReadsWhatTheTentOpensAndNothingClosed(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	lender := project.MakeRepository(t, "../lender")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--shared", lender, "borrower")
	tenttest.Git(t, project.Folder, "clone", "--quiet", "--shared", project.MakeRepository(t, "../closed-lender"), "closed-borrower")
	// A lender that is gone is named as one that is there, so that the answer does not tell them apart.
	const alternates = "closed-borrower/.git/objects/info/alternates"
	borrowed, err := os.ReadFile(filepath.Join(project.Folder, alternates))
	if err != nil {
		t.Fatal(err)
	}
	project.Write(t, alternates, string(borrowed)+filepath.Join(filepath.Dir(project.Folder), "gone-lender", "objects")+"\n")
	const settings = "[user]\n\tname = Included\n"
	project.Write(t, "../settings", settings)
	project.Write(t, "closed.conf", settings)
	project.Write(t, "shut/settings", settings)
	tests := []struct {
		folder string
		// include is the settings file that the repository includes, seen from the project. It may be empty.
		include string
		// author is who makes the commit, and is empty when the doorman must refuse it.
		author string
		// refusals are parts of what the doorman says when it refuses.
		refusals []string
	}{
		{"borrower", "", "You", nil},
		{"closed-borrower", "", "", []string{"closed-lender/.git/objects, which this tent does not open",
			"gone-lender/objects, which this tent does not open"}},
		{"../beside", "", "You", nil},
		{"with-open-settings", "../settings", "Included", nil},
		{"with-closed-file", "closed.conf", "", []string{"Permission denied"}},
		{"with-closed-folder", "shut/settings", "", []string{"Permission denied"}},
		{"with-records", ".tenter/settings", "", []string{"Permission denied"}},
	}
	for _, tt := range tests {
		if !strings.HasSuffix(tt.folder, "borrower") {
			project.MakeRepository(t, tt.folder)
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
git: [add, commit]
`, filepath.Join(project.Folder, "../beside"), lender, filepath.Join(project.Folder, "../settings"), tenttest.Attacker(t)))
	project.MustRun(t, "up", "--yes")
	project.Write(t, ".tenter/settings", settings)

	for _, tt := range tests {
		folder := filepath.Join(project.Folder, tt.folder)
		content, err := json.Marshal(tenttest.DoormanRequest{Version: 1, Folder: []byte(folder), Command: "commit", Options: []string{"--all"},
			Message: []byte("x")})
		if err != nil {
			t.Fatal(err)
		}
		// The git in the tent would itself fail at a closed settings file, so the request is sent without it.
		words := tenttest.Attack(t, "doorman", string(content), "0")
		got := tenttest.Run(t, project.Command(append([]string{"run"}, words...)...))
		code, want := "0", "me before\n\nkept\n"
		if tt.author == "" {
			code = "128"
			for _, refusal := range tt.refusals {
				if !strings.Contains(got.Output, refusal) {
					t.Errorf("%s: the doorman said %q; want %q", tt.folder, got.Output, refusal)
				}
			}
		} else {
			want = tt.author + " x\n\nkept\n" + want
		}
		if !strings.HasPrefix(got.Output, code+" ") {
			t.Errorf("%s: the doorman said %q; want the code %s\n%s", tt.folder, got.Output, code, got.Errors)
		}
		if seen := tenttest.GitOutside(t, folder, "log", "--name-only", "--format=%an %s"); seen != want {
			t.Errorf("%s has the commits %q; want %q", tt.folder, seen, want)
		}
	}

	named := project.MakeRepository(t, "with-attributes")
	project.Write(t, "attributes", "*.txt text\n")
	tenttest.Git(t, named, "config", "core.attributesFile", filepath.Join(project.Folder, "attributes"))
	project.Write(t, "with-attributes/a.txt", "a\r\n")
	got := project.InTent(t, "with-attributes", "git add a.txt")
	if staged := tenttest.GitOutside(t, named, "show", ":a.txt"); got.Code != 0 || staged != "a\n" {
		t.Errorf("git add ended with %d and staged %q; want 0 and the line ends of the repository's own attributes file\n%s",
			got.Code, staged, got.Errors)
	}
	const unused = "closed.conf that the repository's settings name is not used"
	if strings.Contains(got.Errors, "is not used") {
		t.Errorf("git add with an open attributes file wrote %q; want nothing about it", got.Errors)
	}
	tenttest.Git(t, named, "config", "core.attributesFile", filepath.Join(project.Folder, "closed.conf"))
	project.Write(t, "with-attributes/b.txt", "b\n")
	if got := project.InTent(t, "with-attributes", "git add b.txt"); got.Code != 0 || !strings.Contains(got.Errors, unused) {
		t.Errorf("git add with a closed attributes file ended with %d and wrote %q; want 0 and %q", got.Code, got.Errors, unused)
	}
}

func TestTheDoorRefusesWhatTheTentDoesNotOpen(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [./open, ./other, ./piped]\npacks: [git]\ngit: [add, commit]", "./shown")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	open := project.MakeRepository(t, "open")
	project.MakeRepository(t, "other")
	project.MakeRepository(t, "shown")
	piped := project.MakeRepository(t, "piped")
	pipe := filepath.Join(piped, ".git", "config")
	project.Write(t, "open/file", "text\n")
	autostash := filepath.Join(open, ".git", "MERGE_AUTOSTASH")
	request := func(change func(*tenttest.DoormanRequest)) string {
		asked := tenttest.DoormanRequest{Version: 1, Folder: []byte(open), Command: "commit", Message: []byte("x"),
			Options: []string{"--allow-empty"}}
		change(&asked)
		content, err := json.Marshal(asked)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	send := func(content string, spaces int) string {
		words := tenttest.Attack(t, "doorman", content, strconv.Itoa(spaces))
		for i, word := range words {
			words[i] = "'" + word + "'"
		}
		return strings.Join(words, " ")
	}
	const commit = "git commit --allow-empty -m x"
	const largest = 4 << 20
	good := request(func(*tenttest.DoormanRequest) {})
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
			script: `mkdir fake && echo "gitdir: $PWD/.git" > fake/.git && cd fake && ` + commit, want: "open/fake/.git leads to the git folder"},
		{name: "a variable about paths", folder: "open", script: "GIT_GLOB_PATHSPECS=1 git add file", want: "env -u GIT_GLOB_PATHSPECS"},
		{name: "no message", folder: "open", script: "git commit --allow-empty", want: "give it with -m"},
		{name: "a setting", folder: "open", script: "git -c core.editor=x commit -m x", want: "core.editor=x"},
		{name: "another version", folder: "open", script: send(request(func(asked *tenttest.DoormanRequest) { asked.Version = 2 }), 0),
			want: "another version"},
		{name: "a folder outside", folder: "open",
			script: send(request(func(asked *tenttest.DoormanRequest) { asked.Folder = []byte(project.Home) }), 0), want: "in no repository"},
		{name: "a folder behind ..", folder: "open",
			script: send(request(func(asked *tenttest.DoormanRequest) { asked.Folder = []byte(open + "/../shown") }), 0), want: "in no repository"},
		{name: "an option that is not listed", folder: "open",
			script: send(request(func(asked *tenttest.DoormanRequest) { asked.Options = []string{"--amend"} }), 0), want: "--amend"},
		{name: "another command", folder: "open",
			script: send(request(func(asked *tenttest.DoormanRequest) { asked.Command = "fetch" }), 0), want: "no command fetch"},
		{name: "a command that the policy does not list", folder: "open",
			script: send(request(func(asked *tenttest.DoormanRequest) {
				asked.Command, asked.Options, asked.Message, asked.Paths = "rm", nil, nil, [][]byte{[]byte("kept")}
			}), 0), want: "does not have git rm"},
		{name: "cut off", folder: "open", script: send(good[:len(good)-5], 0), want: "cut off"},
		{name: "too large", folder: "open", script: send(good, largest), want: "more than 4194304 bytes"},
		{name: "changes set aside", folder: "open", script: commit, want: "conclude it outside",
			before: func() error { return os.WriteFile(autostash, []byte("0000\n"), 0o644) }},
		// The git in the tent would wait for the pipe itself, so the request is sent without it.
		{name: "a pipe with the settings", folder: "piped",
			script: send(request(func(asked *tenttest.DoormanRequest) { asked.Folder = []byte(piped) }), 0), want: "must be an ordinary file",
			before: func() error { return errors.Join(os.Remove(pipe), syscall.Mkfifo(pipe, 0o644)) }},
	}
	for _, tt := range tests {
		if tt.before != nil {
			if err := tt.before(); err != nil {
				t.Fatal(err)
			}
		}
		got := project.InTent(t, tt.folder, tt.script, tt.options...)
		// The attacking program writes to standard output what the doorman said, with the code first.
		if said := got.Output + got.Errors; !strings.Contains(said, tt.want) || !strings.Contains(said, "tenter: error: ") {
			t.Errorf("%s: the tent wrote %q; want a refusal that holds %q", tt.name, said, tt.want)
		}
		if got.Code != 128 && !strings.HasPrefix(got.Output, "128 ") {
			t.Errorf("%s: the exit code is %d; want 128", tt.name, got.Code)
		}
	}
	if err := os.Remove(autostash); err != nil {
		t.Errorf("the doorman did not leave the changes that were set aside: %v", err)
	}
	for _, folder := range []string{"open", "other", "shown"} {
		if seen := tenttest.GitOutside(t, filepath.Join(project.Folder, folder), "log", "--format=%s"); seen != "before\n" {
			t.Errorf("after the refusals, %s has the commits %q; want only the first", folder, seen)
		}
	}

	project.KillProgram(t)
	project.MustRun(t, "up")
	if got := project.InTent(t, "open", "GIT_AUTHOR_NAME=x git add file && GIT_AUTHOR_NAME=x git commit --quiet -m good"); got.Code != 0 ||
		strings.Count(got.Errors, "does not use GIT_AUTHOR_NAME") != 1 {
		t.Errorf("the good commit ended with %d and wrote %q; want 0 and one line about the variable", got.Code, got.Errors)
	}
	if seen := tenttest.GitOutside(t, open, "log", "--format=%an %s"); seen != "You good\nme before\n" {
		t.Errorf("the commits are %q; want the good one after the first", seen)
	}
	if got := project.InTent(t, "open", "git commit --allow-empty -m unheard >/dev/full"); got.Code != 0 || got.Errors != "" {
		t.Errorf("a commit whose output cannot be written ended with %d and wrote %q; want 0 and nothing", got.Code, got.Errors)
	}

	tenttest.Git(t, open, "worktree", "add", "--quiet", "../side")
	project.Write(t, "side/deep/file", "")
	for _, tt := range []struct {
		files string
		code  int
		// last is the subject of the last commit in the other worktree.
		last string
	}{
		{"write: [\"${worktree}\"]\nread: [., %q]", 128, "unheard\n"},
		{"write: [.]\nread: [%q]", 0, "x\n"},
	} {
		project.Write(t, "_tenter/policy.yaml",
			fmt.Sprintf("path: ..\npacks: [git]\ngit: [add, commit]\n"+tt.files+"\n", tenttest.Attacker(t)))
		own := rand.Text()
		got := project.InTent(t, "side/deep", "git commit --quiet --allow-empty -m "+own+" && cd ../../open && "+commit)
		if seen := tenttest.GitOutside(t, filepath.Join(project.Folder, "side"), "log", "-1", "--format=%s"); seen != own+"\n" {
			t.Errorf("with %s, the last commit in the tent's own worktree is %q; want %q\n%s", tt.files, seen, own, got.Errors)
		}
		if seen := tenttest.GitOutside(t, open, "log", "-1", "--format=%s"); got.Code != tt.code || seen != tt.last {
			t.Errorf("with %s, a commit in another worktree ended with %d and the last one there is %q; want %d and %q\n%s",
				tt.files, got.Code, seen, tt.code, tt.last, got.Errors)
		}
	}
}

// notStarted is what the doorman says of a filter after its name, up to the files that need it.
const notStarted = "a program that the git doorman does not start, so that someone outside must run the command: "

func TestTheDoormanLeavesOutWhatItCannotTakeAndTakesTheRest(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n[filter \"planted\"]\n\tclean = cat\n")
	secret := rand.Text()
	write := func(content string, names ...string) {
		t.Helper()
		for _, name := range names {
			project.Write(t, "main/"+name, content)
		}
	}
	main := project.MakeRepository(t, "main")
	// No settings describe the filter of the files named new, so they are taken as they are.
	write("*.filtered filter=planted\nnew filter=undescribed\n", ".gitattributes")
	write("hidden.env\nhidden/\nvendored/\n", ".gitignore")
	write("before\n", "gone", "closed.txt", "put", "mix/file", "part/known", "part/open/known", "shut/known")
	tenttest.Git(t, main, "add", "--all")
	tenttest.Git(t, main, "submodule", "--quiet", "add", project.MakeRepository(t, "origin"), "library")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "first")
	tenttest.Git(t, main, "tag", "first")

	write("after\n", "kept", "new", "mix/file", "mix/new", "part/open/known", "part/open/new", "b.filtered", "linked/file")
	write(secret, "closed.txt", "part/known", "shut/new", "hidden.env", "hidden/new")
	write("gitdir: /nowhere\n", "linked/.git")
	project.MakeRepository(t, "main/vendored")
	tenttest.Git(t, filepath.Join(main, "mix"), "init", "--quiet")
	tenttest.Git(t, filepath.Join(main, "library"), "commit", "--quiet", "--allow-empty", "--message", "later")
	project.MakeRepository(t, "main/inner")
	if err := os.Remove(filepath.Join(main, "gone")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("main", filepath.Join(project.Folder, "alias")); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/files/ready", "ready\n")
	project.Write(t, "_tenter/policy.yaml", `path: ..
write: [., ./main/part/open]
exclude: ['./**/closed.txt', ./main/part, ./main/shut, ./main/hidden.env, ./main/hidden]
files: {./main/put: ready}
packs: [git]
git: [add, commit]
`)
	project.MustRun(t, "up", "--yes")

	policy := "closed in this tent by " + filepath.Join(project.Folder, "_tenter", "policy.yaml")
	beyond := filepath.Join(filepath.Dir(project.Folder), "beyond")
	const leadsOut = "a link that leads out of this tent to "
	const filtered = "in need of the filter planted, " + notStarted + "b.filtered"
	const known = "D\tgone\nM\tkept\nM\tmix/file\nM\tpart/open/known\n"
	leftOfKnown := []string{policy + ":3: closed.txt, part/known, shut/known", policy + ":4: put", "in another repository: library"}
	const all = "D\tgone\nM\tkept\nM\tmix/file\nA\tmix/new\nA\tnew\nM\tpart/open/known\n"
	leftOfAll := []string{policy + ":3: closed.txt, part/, part/known, shut/, shut/known", policy + ":4: put", filtered,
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
		{"git add -Af", 0, all, 0, []string{policy + ":3: closed.txt, hidden.env, hidden/, part/, part/known, shut/, shut/known",
			policy + ":4: put", filtered, "in another repository: fresh, inner, library, linked, vendored"}},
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
		{"ln -s ../../beyond out; ln -s shut hidden-by; ln -s kept in; git add out hidden-by in; code=$?; rm out hidden-by in; exit $code", 0, "A\tin\n", 0,
			[]string{leadsOut + beyond + ": out", leadsOut + filepath.Join(main, "shut") + ": hidden-by"}},
		{"ln -s /tmp/x out; git add out; code=$?; rm out; exit $code", 1, "", 0, []string{leadsOut + "/tmp/x: out"}},
		// Git does not list the file as changed until its content is added too.
		{"git add -N new shut/new && git ls-files | grep -qx new", 0, "", 0, []string{policy + ":3: shut/new"}},
		{"git add --chmod=+x kept closed.txt && git ls-files --stage kept | grep -q ^100755", 0, "M\tkept\n", 0,
			[]string{policy + ":3: closed.txt"}},
	}
	for _, tt := range tests {
		got := project.InTent(t, "main", tt.script)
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
		if changed := tenttest.GitOutside(t, main, "diff", "--cached", "--name-status", "--no-renames", "first"); changed != tt.changed {
			t.Errorf("after %s the index has the changes %q; want %q", tt.script, changed, tt.changed)
		}
		if commits := tenttest.GitOutside(t, main, "rev-list", "--count", "first..HEAD"); commits != strconv.Itoa(tt.commits)+"\n" {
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
	merged := project.InTent(t, "main", "git commit -qam merged")
	if merged.Code != 0 || strings.Count(merged.Errors, "tenter: left out, ") != len(leftOfKnown) {
		t.Errorf("the commit that concludes a merge ended with %d and wrote %q; want 0 and the left out files", merged.Code, merged.Errors)
	}
	if parents := strings.Fields(tenttest.GitOutside(t, main, "log", "-1", "--format=%P")); len(parents) != 2 {
		t.Errorf("the commit that concludes a merge has the parents %q; want two", parents)
	}
	if changed := tenttest.GitOutside(t, main, "diff", "--name-status", "--no-renames", "first", "HEAD"); changed != known+"A\tsided\n" {
		t.Errorf("the commit that concludes a merge has the changes %q; want %q and the merged file", changed, known)
	}
	tenttest.Git(t, main, "reset", "--quiet", "first")

	conflicted := project.MakeRepository(t, "conflicted")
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
	tips := tenttest.GitOutside(t, conflicted, "rev-parse", "main", "theirs")
	early := project.InTent(t, "conflicted", "git commit -m early")
	if early.Code != 128 || !strings.Contains(early.Errors, "you have unmerged files") {
		t.Errorf("a commit before the conflict is settled ended with %d and wrote %q; want 128 and git's own message", early.Code, early.Errors)
	}
	if now := tenttest.GitOutside(t, conflicted, "rev-parse", "HEAD", "MERGE_HEAD"); now != tips {
		t.Errorf("after the refused commit, HEAD and the merged commit are %q; want %q, with the merge under way", now, tips)
	}
	settled := project.InTent(t, "conflicted", `echo both > kept && git add kept && git commit -m "settled"`)
	if settled.Code != 0 {
		t.Errorf("the commit that settles a conflict ended with %d: %s", settled.Code, settled.Errors)
	}
	if parents := tenttest.GitOutside(t, conflicted, "rev-parse", "HEAD^@"); parents != tips {
		t.Errorf("the commit that settles a conflict has the parents %q; want %q", parents, tips)
	}
	if committed := tenttest.GitOutside(t, conflicted, "show", "HEAD:kept"); committed != "both\n" {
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
	tenttest.GitOutside(t, main, "-c", "filter.planted.clean=tr a-z A-Z", "add", "c.filtered")
	got := project.InTent(t, "main", "git commit -qm x .")
	if got.Code != 0 || !strings.Contains(got.Errors, notStarted+"c.filtered\n") {
		t.Errorf("a commit beside a staged filtered file ended with %d and wrote %q; want 0 and c.filtered named", got.Code, got.Errors)
	}
	if committed := tenttest.GitOutside(t, main, "show", "HEAD:c.filtered"); committed != "before\n" {
		t.Errorf("the commit holds %q of the staged filtered file; want it as before", committed)
	}
	if staged := tenttest.GitOutside(t, main, "show", ":c.filtered"); staged != "AFTER\n" {
		t.Errorf("the index holds %q of the staged filtered file; want it still staged", staged)
	}
	if objects := tenttest.GitOutside(t, main, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("an object holds what a closed file does")
	}
}

func TestNoLinkThatLeadsOutIsStored(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]\ngit: [add, commit, revert]")
	project.WriteHome(t, ".gitconfig", yourName)
	main := project.MakeRepository(t, "main")
	beyond := filepath.Join(filepath.Dir(project.Folder), "beyond")
	// What the links lead to is itself a link, and no answer may tell the agent where that leads.
	if err := os.Symlink("hidden", beyond); err != nil {
		t.Fatal(err)
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(main, name)); err != nil {
			t.Fatal(err)
		}
		tenttest.Git(t, main, "add", name)
	}
	// loseContent removes the object that says what the staged link holds.
	loseContent := func(name string) {
		t.Helper()
		id := strings.TrimSpace(tenttest.GitOutside(t, main, "rev-parse", ":"+name))
		if err := os.Remove(filepath.Join(main, ".git", "objects", id[:2], id[2:])); err != nil {
			t.Fatal(err)
		}
	}
	commitFiles(t, main, "first", "a/b/file", "turn/file")
	if err := os.RemoveAll(filepath.Join(main, "turn")); err != nil {
		t.Fatal(err)
	}
	tenttest.Git(t, main, "add", "--all")
	link("a/b", "turn")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "turned")
	// The link through stays in the project only as long as turn is a link to a deeper folder.
	link("turn/../../../beyond", "through")
	link("../../beyond", "old")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "linked")

	if got := project.InTent(t, "main", "echo more > kept && git add -A && git commit -qam beside"); got.Code != 0 || strings.Contains(got.Errors, "left out") {
		t.Errorf("a commit beside an old link that leads out ended with %d and wrote %q; want 0 and nothing left out", got.Code, got.Errors)
	}
	head := strings.TrimSpace(tenttest.GitOutside(t, main, "rev-parse", "HEAD"))
	// The old time has git take the link for a changed file, however soon it is made anew.
	const remade = "rm old && ln -s ../../beyond old && touch -h -t 200001010000 old && echo remade > kept && "
	shell := project.OpenShell(t)
	for _, tt := range []struct {
		script string
		code   int
		// left is whether the link is left out.
		left bool
	}{
		{remade + "git add old", 0, false},
		{remade + "git add -A", 0, false},
		{remade + "git commit -qam x", 0, false},
		{remade + "git commit -qm x old kept", 0, false},
		{"rm old && ln -s ../../beyond/other old && git add old", 1, true},
	} {
		got := shell.Run(t, "main", tt.script)
		if left := strings.Contains(got.Errors, "left out"); got.Code != tt.code || left != tt.left {
			t.Errorf("%s ended with %d and wrote %q; want %d, and that a link is left out: %t", tt.script, got.Code, got.Errors, tt.code, tt.left)
		}
		if stored := tenttest.GitOutside(t, main, "show", ":old"); stored != "../../beyond" {
			t.Errorf("after %s the index holds the link to %q; want ../../beyond", tt.script, stored)
		}
		tenttest.Git(t, main, "reset", "--quiet", "--hard", head)
	}

	const turned = "rm turn && mkdir turn && echo text > turn/file && "
	tests := []struct {
		// staged is a link that leads out and that is staged outside before the script runs, when it is not empty.
		staged, script, want string
	}{
		{"", turned + "git add -A", "git add would store the link through"},
		{"", turned + "git commit -qam x", "git commit would store the link through"},
		{"", "git revert HEAD~2", "git revert would store the link through"},
		{"new", "git commit -qm x", "git commit would store the link new"},
		{"new", "git commit -qsam x", "git commit would store the link new"},
		{"new", "echo text > kept; git commit -qim x kept", "git commit would store the link new"},
	}
	for _, tt := range tests {
		if tt.staged != "" {
			link("../../beyond", tt.staged)
		}
		before := tenttest.GitOutside(t, main, "ls-files", "--stage") + tenttest.GitOutside(t, main, "rev-parse", "HEAD")
		got := shell.Run(t, "main", tt.script)
		if want := tt.want + ", which leads out of this tent to " + beyond + ": nothing was changed"; got.Code != 128 || !strings.Contains(got.Errors, want) {
			t.Errorf("%s ended with %d and wrote %q; want 128 and %q", tt.script, got.Code, got.Errors, want)
		}
		if after := tenttest.GitOutside(t, main, "ls-files", "--stage") + tenttest.GitOutside(t, main, "rev-parse", "HEAD"); after != before {
			t.Errorf("%s was refused and left the index and the commit\n%s; want\n%s", tt.script, after, before)
		}
		if locks, err := filepath.Glob(filepath.Join(main, ".git", "*.lock")); err != nil || len(locks) > 0 {
			t.Errorf("%s left the locks %v, %v", tt.script, locks, err)
		}
		tenttest.Git(t, main, "reset", "--quiet", "--hard")
	}
	shell.End(t)

	// An index that another git has left behind does not stand in for the one that git commits.
	index, err := os.ReadFile(filepath.Join(main, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	leftOver := filepath.Join(main, ".git", "next-index-1.lock")
	if err := os.WriteFile(leftOver, index, 0o644); err != nil {
		t.Fatal(err)
	}
	link("../../beyond", "new")
	if got := project.InTent(t, "main", "git commit -qm x"); got.Code != 128 || !strings.Contains(got.Errors, "git commit would store the link new") {
		t.Errorf("a commit beside an index left behind ended with %d and wrote %q; want 128 and the link named", got.Code, got.Errors)
	}
	if err := os.Remove(leftOver); err != nil {
		t.Fatal(err)
	}

	// A commit of another path leaves the link staged.
	if got := project.InTent(t, "main", "echo text > kept; git commit -qm other kept"); got.Code != 0 {
		t.Errorf("a commit of another path than the staged link ended with %d: %s", got.Code, got.Errors)
	}
	if status := tenttest.GitOutside(t, main, "status", "--porcelain"); status != "A  new\n" {
		t.Errorf("after the commit of another path the status is %q; want the link still staged", status)
	}
	// Git outside stores the same link.
	tenttest.Git(t, main, "commit", "--quiet", "--message", "outside")
	if stored := tenttest.GitOutside(t, main, "show", "HEAD:new"); stored != "../../beyond" {
		t.Errorf("the commit outside holds the link to %q; want ../../beyond", stored)
	}

	swapped := project.InTent(t, "main", tenttest.WhileSwapping(t, `
		for i in 1 2 3 4 5 6 7 8; do git add -A; git commit -q --allow-empty -am $i; done 2> /dev/null`,
		"swapped", "link:../../beyond", "file", "link:kept")+
		"rm -f swapped; echo last > swapped; git add swapped && git commit -q -m last")
	if swapped.Code != 0 {
		t.Errorf("after a link was swapped while the doorman worked, the next commit ended with %d: %s", swapped.Code, swapped.Errors)
	}
	for commit := range strings.FieldsSeq(tenttest.GitOutside(t, main, "rev-list", "HEAD")) {
		tree := tenttest.GitOutside(t, main, "ls-tree", commit, "swapped")
		if strings.HasPrefix(tree, "120000 ") && tenttest.GitOutside(t, main, "show", commit+":swapped") == "../../beyond" {
			t.Errorf("the commit %s holds the swapped link that leads out", commit)
		}
	}

	// Nobody can tell where a new link leads when the repository lacks what it holds.
	link("../../unseen", "unseen")
	loseContent("unseen")
	const unseen = "git cannot read what the link unseen holds: nothing was changed"
	if got := project.InTent(t, "main", "git commit -qm x"); got.Code != 128 || !strings.Contains(got.Errors, unseen) {
		t.Errorf("a commit of a new link that cannot be read ended with %d and wrote %q; want 128 and %q", got.Code, got.Errors, unseen)
	}
	tenttest.Git(t, main, "rm", "--quiet", "--force", "unseen")

	// The repository lacks what an old link holds, as a partial clone can.
	link("../../elsewhere", "unread")
	tenttest.Git(t, main, "commit", "--quiet", "--message", "unread")
	loseContent("unread")
	if got := project.InTent(t, "main", "echo again > kept && git add kept"); got.Code != 0 {
		t.Errorf("git add beside an old link that cannot be read ended with %d and wrote %q; want 0", got.Code, got.Errors)
	}
	// A new link in its place counts as new.
	if err := os.Remove(filepath.Join(main, "unread")); err != nil {
		t.Fatal(err)
	}
	link("/proc", "unread")
	got := project.InTent(t, "main", "git commit -qm x")
	if got.Code != 128 || !strings.Contains(got.Errors, "git commit would store the link unread") {
		t.Errorf("a commit of a link in the place of one that cannot be read ended with %d and wrote %q; want 128 and the link named", got.Code, got.Errors)
	}
}

func TestNothingPlantedStartsOrLeaksThroughTheDoor(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\nexclude: ['./**/closed.txt', ./tree/file]\npacks: [git]\ngit: [add, commit]")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	secret := rand.Text()
	main := project.MakeRepository(t, "main")
	// The content is its own, so that git does not report the removal as a rename.
	project.Write(t, "main/gone.filtered", "gone\n")
	tenttest.Git(t, main, "add", "gone.filtered")
	// The project names a submodule that is not fetched, and an agent has put a repository of its own there.
	filled := project.MakeRepository(t, "main/zsub")
	at := strings.TrimSpace(tenttest.GitOutside(t, filled, "rev-parse", "HEAD"))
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
	// The doorman leaves out a file with only a new time that needs a filter.
	// Git still compares its content when it commits, and the planted filter must not start then.
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(main, "gone.filtered"), past, past); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "main/a.filtered", "text\n")
	project.MakeRepository(t, "main/inner")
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
		{"git add .", 0, []string{"the filter a=b, " + notStarted + "a.filtered, gone.filtered\n",
			"another repository: inner\n"}},
		{"git add -f closed.txt", 1, []string{"closed in this tent by ", "_tenter/policy.yaml:3: closed.txt\n"}},
		{"git add -N a.filtered", 1, []string{"a.filtered"}},
		{"mkdir -p deep && cd deep && git add ':!x'", 0, []string{"a.filtered", "another repository: inner\n"}},
		{"git add ../tree/file", 128, []string{"outside repository"}},
		{"git commit -qm compared", 0, nil},
	}
	for _, tt := range tests {
		got := project.InTent(t, "main", tt.command)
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
	done := project.InTent(t, "main", "git add gone.filtered plain .gitattributes && git commit --quiet -am good")
	if done.Code != 0 || !strings.Contains(done.Errors, "tenter: git hooks were skipped: commit-msg, post-commit, pre-commit\n") {
		t.Errorf("the good commit ended with %d and wrote %q; want 0, and the skipped hooks named", done.Code, done.Errors)
	}
	if _, err := os.Lstat(started); err == nil {
		t.Error("something that was planted has started")
	}
	if objects := tenttest.GitOutside(t, main, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("an object holds what a closed file does")
	}
	// This git would itself start the planted monitor, which the last check of the test would take for the doorman's work.
	if seen := tenttest.GitOutside(t, main, "-c", "core.fsmonitor=false", "log", "--name-only", "--format=%s"); seen != "good\n\ngone.filtered\ncompared\n\n.gitattributes\nplain\nfiltered\n\ngone.filtered\nzsub\nbefore\n\nkept\n" {
		t.Errorf("the commits are %q; want the good one after the first", seen)
	}
	refs := tenttest.GitOutside(t, main, "for-each-ref", "--format=%(refname) %(subject)")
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
	got := project.InTent(t, "main", "git commit --quiet --allow-empty -m x")
	if !strings.Contains(got.Errors, "tenter: git hooks were skipped: post-commit\n") {
		t.Errorf("with a folder of its own for hooks, the commit wrote %q; want only the hook there named", got.Errors)
	}

	for _, name := range []string{"index", "COMMIT_EDITMSG"} {
		linked := project.MakeRepository(t, "linked-"+name)
		target, link := filepath.Join(project.Folder, "target-"+name), filepath.Join(linked, ".git", name)
		if err := os.Rename(link, target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		before := tenttest.StateOf(t, target)
		project.InTent(t, "linked-"+name, "echo after > kept; git add kept; git commit --allow-empty -m planted")
		if after := tenttest.StateOf(t, target); after != before {
			t.Errorf("through the link %s, the doorman changed %q to %q", name, before, after)
		}
	}

	attacked := project.MakeRepository(t, "attacked")
	project.Write(t, "attacked/closed.txt", secret)
	// A git that opens one of the pipes below waits for a writer until this limit.
	project.StopGitAfter(t, time.Minute)
	project.MustRun(t, "up")
	swapped := project.InTent(t, "attacked", `
		git config core.fsmonitor ../evil; ln -s ../../../evil .git/hooks/post-index-change; echo evil > .git/config
		`+tenttest.WhileSwapping(t, "for i in 1 2 3 4 5 6 7 8; do git add -A; git commit -q --allow-empty -am $i; done",
		"swapped", "link:closed.txt", "pipe", "file")+
		"rm -f swapped; echo last > swapped; git add swapped && git commit -q -m last")
	if swapped.Code != 0 {
		t.Errorf("after files were swapped while the doorman worked, the next commit ended with %d: %s", swapped.Code, swapped.Errors)
	}
	if seen := tenttest.GitOutside(t, attacked, "show", "--format=%s", "HEAD:swapped"); seen != "last\n" {
		t.Errorf("after files were swapped while the doorman worked, the last commit holds %q; want the last text", seen)
	}
	if objects := tenttest.GitOutside(t, attacked, "cat-file", "--batch-all-objects", "--batch"); strings.Contains(objects, secret) {
		t.Error("a swapped file put what a closed file holds in an object")
	}
	tenttest.GitOutside(t, attacked, "status")
	if _, err := os.Lstat(started); err == nil {
		t.Error("something that was planted has started, in a room or by git status outside")
	}
}

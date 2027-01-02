// git_test.go tests what an agent gets when it starts git in a real tent, and the name that its own commits have.

package cli_test

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestGitInATentSaysWhatTheLockStops(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]\ngit: [add, commit]")
	project.Write(t, "file", "before")
	tenttest.Git(t, project.Folder, "init", "--quiet")
	tenttest.Git(t, project.Folder, "add", "file")
	tenttest.Git(t, project.Folder, "commit", "--quiet", "--message", "first")
	project.Write(t, "file", "after")
	const instead, alias = "git show HEAD:<file>", "write add or commit out"
	tests := []struct {
		command string
		// said is a part of the line that tenter adds, and is empty when it adds none.
		said string
	}{
		{"git status", ""},
		{"git -C . -c a.b=c log", ""},
		{"git commit -h", ""},
		{"git branch new", instead},
		{"git switch -c new", instead},
		{"git rm -qf file", instead},
		{"git config a.b c", instead},
		{"git config --get a.b", ""},
		{"git -c alias.ci=commit ci -qam x", alias},
		{"git --git-dir .git branch new", ""},
		{"GIT_DIR=.git git branch new", ""},
		{"git -C /tmp branch new", ""},
		{"git -C /tmp commit -m x", ""},
	}
	var commands strings.Builder
	for _, tt := range tests {
		commands.WriteString(tt.command + "\n")
	}
	// The script writes the exit code of each command, and the line that tenter added.
	const script = `while read -r line; do
	sh -c "$line" > /dev/null 2> /tmp/said < /dev/null
	echo "$? $(grep '^tenter: ' /tmp/said)"
done`
	each := func(before string) []string {
		t.Helper()
		command := project.Command("run", "sh", "-c", before+script)
		command.Stdin = strings.NewReader(commands.String())
		got := tenttest.Run(t, command)
		lines := strings.Split(strings.TrimSuffix(got.Output, "\n"), "\n")
		if len(lines) != len(tests) {
			t.Fatalf("the tent wrote %q; want a line for each command\n%s", lines, got.Errors)
		}
		return lines
	}
	withShim := each("")
	withRealGit := each("mkdir /tmp/real && ln -s /run/tenter/git /tmp/real/git && export PATH=/tmp/real:$PATH\n")
	for i, tt := range tests {
		code, said, _ := strings.Cut(withShim[i], " ")
		if want := strings.TrimSpace(withRealGit[i]); code != want {
			t.Errorf("%s ended with %s; want %s as the real git", tt.command, code, want)
		}
		if (said != "") != (tt.said != "") || !strings.Contains(said, tt.said) {
			t.Errorf("%s got the line %q; want it to hold %q", tt.command, said, tt.said)
		}
	}

	if got := project.InTent(t, ".", "git status --short"); got.Output != " M file\n?? _tenter/\n" || got.Errors != "" || got.Code != 0 {
		t.Errorf("with no ignore file of your own, git status ended with %d and wrote %q and %q; want the changes alone", got.Code, got.Output, got.Errors)
	}

	// Git is quiet about tenter's own closed folder alone. Your ignore file counts too, also when its last line has no end.
	project.WriteHome(t, ".gitconfig", "[core]\n\texcludesFile = ~/ignored\n")
	project.WriteHome(t, "ignored", "*.noise")
	project.Write(t, "a.noise", "")
	project.Write(t, "shut/file", "")
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]\nexclude: [./shut]\n")
	const closed = "warning: could not open directory 'shut/': Permission denied\n"
	// This is the first tent since the policy changed, so tenter tells of the changed lines here and not beside git's.
	if got := project.InTent(t, ".", "test -d .tenter && ! ls .tenter"); got.Code != 0 {
		t.Errorf("listing .tenter wrote %q and %q; want the folder there and closed", got.Output, got.Errors)
	}
	if got := project.InTent(t, ".", "git status --short"); got.Output != " M file\n?? _tenter/\n" || got.Errors != closed || got.Code != 0 {
		t.Errorf("git status ended with %d and wrote %q and %q; want the changes, and %q alone", got.Code, got.Output, got.Errors, closed)
	}

	// The text and the line name what the tent has, and no way round it.
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]\ngit: [mv, rm, restore]\n")
	told := project.InTent(t, ".", "cat /etc/tenter; git branch new")
	for _, want := range []string{
		"but git rm, git mv and git restore work there", "of what changes it only git rm, mv and restore work there",
		"add, commit, reset, checkout, switch, branch, tag, revert, cherry-pick, clean, merge, push and push-main.\n",
	} {
		if !strings.Contains(told.Output+told.Errors, want) {
			t.Errorf("with rm, mv and restore, the tent was told\n%s\n%s; want %q", told.Output, told.Errors, want)
		}
	}
	for _, way := range []string{instead, "in place of", "git commit"} {
		if strings.Contains(told.Output+told.Errors, way) {
			t.Errorf("with rm, mv and restore, the tent was told\n%s\n%s; want nothing of %q", told.Output, told.Errors, way)
		}
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]\ngit: [switch, reset, merge, checkout]\n")
	told = project.InTent(t, ".", "cat /etc/tenter; git stash")
	for _, want := range []string{
		"but git reset, git checkout, git switch and git merge work there", "With git reset --hard, work that is in no commit",
		"takes only --ff-only", "such as git stash and rebase", "of what changes it only git reset, checkout, switch and merge work there",
		"git checkout -- <file>",
	} {
		if !strings.Contains(told.Output+told.Errors, want) {
			t.Errorf("with commands on branches, the tent was told\n%s\n%s; want %q", told.Output, told.Errors, want)
		}
	}

	// A tent has the commands that its policy lists, and no others.
	const none = "none: git only reads"
	for _, tt := range []struct{ lines, commands string }{
		{"packs: [git]", none},
		{"packs: [git]\ngit: []", none},
		{"packs: [claude]", none},
		{"packs: [claude, git]", none},
		{"packs: [claude, git]\ngit: [commit]", "commit\ncommands that run outside"},
	} {
		project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\n"+tt.lines+"\n")
		if shown, code := project.Tenter(t, "show"); code != 0 || !strings.Contains(shown, "commands of the git door:\n  "+tt.commands) {
			t.Errorf("with %q, tenter show ended with %d and printed\n%s; want the commands %q", tt.lines, code, shown, tt.commands)
		}
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]\n")
	const line = "with the pack git and the line git: [add, commit] in the policy.\n"
	for _, command := range []string{"git add file", "git commit -qam x"} {
		if got := project.InTent(t, ".", command); got.Code != 128 || !strings.HasSuffix(got.Errors, line) {
			t.Errorf("without a line git, %s ended with %d and wrote %q; want 128 and %q at the end", command, got.Code, got.Errors, line)
		}
	}
	const inNew = "git status --short && git init -q /tmp/new && cd /tmp/new && touch a && git add a && " +
		"git -c user.name=a -c user.email=a@example.com commit -qm made && git log --format=%s"
	if got := project.InTent(t, ".", inNew); got.Code != 0 || !strings.HasSuffix(got.Output, "made\n") {
		t.Errorf("without a line git, what asks and a new repository ended with %d and wrote %q; want 0 and the commit\n%s",
			got.Code, got.Output, got.Errors)
	}
}

func TestDoormanOfTheUserTakesThePlaceOfTheGitDoorman(t *testing.T) {
	t.Parallel()
	const replaces = "it takes the place of tenter's own doorman for git"
	project := withOutside(t)
	writeProgram(t, filepath.Join(toolsOf(project), "my-git"), `case " $* " in
*" --amend "*) echo "no amending" >&2; exit 3 ;;
esac
exec git -c user.name=Doorman -c user.email=doorman@example.com "$@"`)
	main := project.MakeRepository(t, "main")
	policy := "path: ..\nwrite: [.]\npacks: [git]\ngit: [add, commit]\nread: [" + strconv.Quote(tenttest.Attacker(t)) + "]\n"
	const newForm = "outside:\n  greet: echo hello\n  git: {doorman: my-git}\n"
	project.Write(t, "_tenter/policy.yaml", policy+newForm)
	if said, code := project.Tenter(t, "up"); code != 3 || !strings.Contains(said, replaces) {
		t.Errorf("tenter up ended with %d and said %q; want 3, and that %s", code, said, replaces)
	}
	project.MustRun(t, "up", "--yes")

	// The user said yes to v1.6.0, where the entry was reached only by tenter outside git.
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	encoded := func(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }
	mustWrite(t, filepath.Join(project.CampFolder(t), "logins"), fmt.Appendf(nil,
		`{"version":2,"logins":[],"outside":[`+
			`{"file":%[1]q,"name":%[2]q,"words":[%[3]q,%[4]q],"takes_arguments":false,"program":%[5]q},`+
			`{"file":%[1]q,"name":%[6]q,"words":[%[7]q],"takes_arguments":true,"program":%[8]q}]}`,
		encoded(policyFile), encoded("greet"), encoded("echo"), encoded("hello"), encoded("/usr/bin/echo"),
		encoded("git"), encoded("my-git"), encoded(filepath.Join(toolsOf(project), "my-git"))))
	project.Write(t, "_tenter/policy.yaml", policy+strings.Replace(newForm, "doorman: my-git", "run: my-git, arguments: any", 1))
	mustRefuse(t, project, policyFile+":", "up")
	project.Write(t, "_tenter/policy.yaml", policy+newForm)
	said, code := project.Tenter(t, "up")
	if code != 3 || !strings.Contains(said, replaces) || strings.Contains(said, "the command greet") {
		t.Errorf("with a yes to v1.6.0, tenter up ended with %d and said %q; want 3, and a question about git alone", code, said)
	}
	mustRefuse(t, project, policyFile+": the command git under outside is not as it was settled",
		"run", "git", "-C", "main", "commit", "--allow-empty", "-m", "without a yes")
	project.MustRun(t, "up", "--yes")
	if said := project.MustRun(t, "up"); strings.Contains(said, "the command ") {
		t.Errorf("after the new yes, tenter up said %q; want nothing about a command", said)
	}

	tests := []struct {
		script, errors string
		code           int
	}{
		{`echo after > kept && git add kept && git commit --quiet -m "two  words"`, "", 0},
		{"cd .. && echo 'from input' | git -C main commit --quiet --allow-empty -F -", "", 0},
		{"git commit --amend -m x", "no amending\n", 3},
		{"git status --short", "", 0},
		{"git commit --allow-empty -m unheard >/dev/full", "", 0},
	}
	for _, tt := range tests {
		if got := project.InTent(t, "main", tt.script); got.Errors != tt.errors || got.Code != tt.code {
			t.Errorf("%s ended with %d and wrote %q; want %d and %q", tt.script, got.Code, got.Errors, tt.code, tt.errors)
		}
	}
	if seen := tenttest.GitOutside(t, main, "log", "--format=%an %s"); seen != "Doorman unheard\nDoorman from input\nDoorman two  words\nme before\n" {
		t.Errorf("the commits are %q; want three that the doorman made after the first", seen)
	}

	// Nothing leads round the doorman: the git folder is locked, and the git doorman has no socket in the tent.
	if got := project.InTent(t, "main", "touch .git/planted"); got.Code == 0 {
		t.Error("beside a doorman of the user's, the tent could write in .git; want it locked")
	}
	asked := project.Command(append([]string{"run"}, tenttest.Attack(t, "doorman", "{}", "0")...)...)
	if got := tenttest.Run(t, asked); got.Code == 0 || !strings.Contains(got.Errors, "sockets/door: connect: no such file") {
		t.Errorf("beside a doorman of the user's, a call to the git doorman gave %d, %q and %q; want no socket", got.Code, got.Output, got.Errors)
	}
	if told := project.InTent(t, ".", "cat /etc/tenter").Output; !strings.Contains(told, "outside the tent gets git add and git commit,") {
		t.Errorf("the agent can read\n%s; want that a program of the user's gets the commands", told)
	}
}

func TestCommitsInATentHaveYourName(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
	settings := "[user]\n\tname = \"a \\\"b\\\" \\\\ c\"\n\temail = me@example.com\n[core]\n\teditor = hidden\n\texcludesFile = ~/ignored\n"
	project.WriteHome(t, ".gitconfig", settings)
	project.WriteHome(t, "ignored", "*.noise\n")
	commit := project.Command("run", "sh", "-c", `git init -q /tmp/new && cd /tmp/new && git commit -q --allow-empty -m x &&
		git log -1 --format='%an, %ae, %cn' && ! grep hidden /etc/gitconfig && touch a.noise file && git status --short`)
	if got := tenttest.Run(t, commit); got.Output != "a \"b\" \\ c, me@example.com, a \"b\" \\ c\n?? file\n" || got.Code != 0 {
		t.Errorf("the commit in a new repository gave %q and %d; want your name and address, and the file that you do not ignore\n%s",
			got.Output, got.Code, got.Errors)
	}

	project.Write(t, "made/.git/HEAD", "ref: refs/heads/main\n")
	pipe := filepath.Join(project.Folder, "made/.git/config")
	prepared := exec.Command("sh", "-ec", "mkdir made/.git/objects made/.git/refs && mkfifo made/.git/config")
	prepared.Dir = project.Folder
	if got := tenttest.Run(t, prepared); got.Code != 0 {
		t.Fatal(got.Errors)
	}
	held := project.Command("run", "sh", "-c", "test -e /etc/gitconfig || echo none")
	held.Dir = filepath.Join(project.Folder, "made")
	if got := tenttest.Run(t, held); got.Output != "none\n" || !strings.Contains(got.Errors, pipe+" must be an ordinary file") {
		t.Errorf("with a pipe as config, the tent wrote %q and tenter said %q; want no /etc/gitconfig, and the pipe named",
			got.Output, got.Errors)
	}

	programs := filepath.Join(project.Machine, "bin")
	if err := os.Mkdir(programs, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bwrap", "sh"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(programs, name)); err != nil {
			t.Fatal(err)
		}
	}
	project.Variables = []string{"PATH=" + programs}
	without := tenttest.Run(t, project.Command("run", "sh", "-c", "test -e /run/tenter/git || test -e /etc/gitconfig || echo none"))
	if without.Output != "none\n" {
		t.Errorf("on a machine without git, the tent wrote %q; want nothing of git\n%s", without.Output, without.Errors)
	}
}

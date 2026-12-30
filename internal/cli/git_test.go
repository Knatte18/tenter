// git_test.go tests what an agent gets when it starts git in a real tent, and the name that its own commits have.

package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestGitInATentSaysWhatTheLockStops(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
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

	// The text and the line name what the tent has, and no way round it.
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: [git]\ngit: [mv, rm, restore]\n")
	told := project.InTent(t, ".", "cat /etc/tenter; git branch new")
	for _, want := range []string{
		"but git rm, git mv and git restore work there", "of what changes it only git rm, mv and restore work there",
		"add, commit, reset, checkout, switch, branch, tag, revert, cherry-pick, clean and merge.\n",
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
}

func TestCommitsInATentHaveYourName(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\npacks: [git]")
	settings := "[user]\n\tname = \"a \\\"b\\\" \\\\ c\"\n\temail = me@example.com\n[core]\n\teditor = hidden\n"
	if err := os.WriteFile(filepath.Join(project.Home, ".gitconfig"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	commit := project.Command("run", "sh", "-c", `git init -q /tmp/new && cd /tmp/new && git commit -q --allow-empty -m x &&
		git log -1 --format='%an, %ae, %cn' && ! grep hidden /etc/gitconfig`)
	if got := tenttest.Run(t, commit); got.Output != "a \"b\" \\ c, me@example.com, a \"b\" \\ c\n" || got.Code != 0 {
		t.Errorf("the commit in a new repository gave %q and %d; want your name and address\n%s", got.Output, got.Code, got.Errors)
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

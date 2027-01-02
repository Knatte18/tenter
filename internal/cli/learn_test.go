// learn_test.go tests what tenter learn proposes, and that its looser tent loosens nothing else.

package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// learnedPack returns the pack that tenter learn has kept for sh, without its first line, and nothing when there is none.
func learnedPack(t *testing.T, project *tenttest.Project) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(project.Folder, ".tenter", "learned", "sh.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	} else if err != nil {
		t.Fatal(err)
	}
	comment, pack, _ := strings.Cut(string(content), "\n")
	if !strings.HasPrefix(comment, "# ") {
		t.Errorf("the pack begins with %q; want a comment", comment)
	}
	return pack
}

func TestProposedPackLetsTheSameProgramRun(t *testing.T) {
	t.Parallel()
	const forged = "x\nwrite:\n  - ~"
	tests := []struct {
		name string
		// script gets the command line that fetches an address as its arguments.
		script string
		home   map[string]string
		// pack is what is proposed, and empty for nothing.
		pack string
		// says holds what the user is told.
		says []string
		// learned is the exit code in the looser tent.
		learned int
		// output is what the script writes in an ordinary tent that has the pack.
		output string
	}{
		{
			"FolderInTheHomeFolder", "cat ~/notes/one ~/notes/two ~/notes/deep/three || exit 1",
			map[string]string{"notes/one": "1\n", "notes/two": "2\n", "notes/deep/three": "3\n"},
			"read:\n  - ~/notes\n", []string{"may have stopped early"}, 1, "1\n2\n3\n",
		},
		{
			"ProgramOfTheSystem", "bwrap --version > /dev/null && echo started", nil,
			"commands:\n  - bwrap\n", []string{"packs/sh.yaml", "policy.yaml"}, 0, "started\n",
		},
		{
			"Address", `"$@"`, nil,
			"network:\n  - 'open.test:80'\n", nil, 0, "200 \"served\"\n",
		},
		{
			"MissingPathAndLogins", "test -e ~/.nothing; cat ~/.ssh/key; test -e ~/data && echo found",
			map[string]string{".ssh/key": "SECRET", "data": ""},
			"read:\n  - ~/data\n", []string{"logins often lie there: ~/.ssh\n", "may have stopped early"}, 1, "found\n",
		},
		{
			"WrittenFolders", "mkdir -p ~/.cache/tool ~/made && echo > ~/.cache/tool/a && echo > ~/made/b && echo wrote", nil,
			"write:\n  - ~/made\ncache:\n  - ~/.cache/tool\n", nil, 0, "wrote\n",
		},
		{
			"ProgramInAnotherFolderOfPATH", "learnedtool",
			map[string]string{"tools/learnedtool": "#!/bin/sh\necho ran\n"},
			"commands:\n  - learnedtool\n", []string{"may have stopped early"}, 127, "ran\n",
		},
		{
			"ScriptWithAnInterpreter", "~/start", map[string]string{"start": "#!/usr/bin/bwrap --version\n"},
			"commands:\n  - bwrap\nread:\n  - ~/start\n", []string{"may have stopped early"}, 127, "",
		},
		{
			"NameThatLooksLikeALine", `cat "$(printf "$HOME/x\nwrite:\n  - ~")"`, map[string]string{forged: ""},
			"", []string{`~/x\x0awrite:\x0a  - ~ has a name`}, 1, "",
		},
		{
			"NothingNew", "cat own && /usr/bin/env true", nil,
			"", []string{"nothing more is needed"}, 0, "own\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The small programs of some systems read their messages there.
			project := tenttest.NewCamp(t, "write: [.]", "/usr/share/coreutils")
			routeToServer(t, project, "open.test", "23.1.2.3")
			// A folder of PATH that no ordinary tent has until a pack opens a program in it.
			project.Variables = append(project.Variables,
				"PATH="+filepath.Join(project.Home, "tools")+string(os.PathListSeparator)+tenttest.SearchPath())
			project.Write(t, "own", "own\n")
			for name, content := range tt.home {
				file := filepath.Join(project.Home, name)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				project.WriteHome(t, name, content)
				if err := os.Chmod(file, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
			policy := readFile(t, policyFile)
			program := append([]string{"sh", "-c", tt.script, "sh"}, tenttest.Attack(t, "fetch", "http://open.test/")...)
			do := func(command string) tenttest.Finished {
				t.Helper()
				return tenttest.Run(t, project.Command(append([]string{command}, program...)...))
			}

			before := do("run")
			got := do("learn")
			if got.Code != tt.learned {
				t.Errorf("tenter learn ended with %d; want %d\n%s", got.Code, tt.learned, got.Errors)
			}
			for _, part := range append(tt.says, "every address on the internet", "all of /usr") {
				if !strings.Contains(got.Errors, part) {
					t.Errorf("tenter learn said\n%s; want it to hold %q", got.Errors, part)
				}
			}
			pack := learnedPack(t, project)
			if pack != tt.pack || !strings.Contains(got.Errors, pack) {
				t.Errorf("tenter learn kept the pack\n%s; want\n%s\nand it printed\n%s", pack, tt.pack, got.Errors)
			}
			if after := readFile(t, policyFile); after != policy {
				t.Errorf("tenter learn changed the policy to\n%s", after)
			}
			if again := do("run"); again.Output != before.Output || again.Code != before.Code {
				t.Errorf("after tenter learn, the tent gave %d and %q; want %d and %q as before",
					again.Code, again.Output, before.Code, before.Output)
			}
			if tt.pack == "" || tt.output == "" {
				return
			}
			if before.Output == tt.output && !strings.Contains(tt.pack, "write:") {
				t.Error("the program works without the pack, so this does not show that the pack is enough")
			}
			project.Write(t, "_tenter/packs/learned.yaml", pack)
			project.Write(t, "_tenter/policy.yaml", policy+"packs: [learned]\n")
			if got := do("run"); got.Output != tt.output || got.Code != 0 {
				t.Errorf("with the pack, the program gave %d and %q; want 0 and %q\n%s", got.Code, got.Output, tt.output, got.Errors)
			}
			if strings.Contains(pack, "write:") {
				// Without the pack, the file lies only in the tent.
				readFile(t, filepath.Join(project.Home, "made", "b"))
			}
			if got := do("learn"); got.Output != tt.output || strings.Contains(got.Errors, "this pack is kept") {
				t.Errorf("with the pack, tenter learn gave %q and said\n%s; want %q and no pack", got.Output, got.Errors, tt.output)
			}
		})
	}
}

func TestLearnLoosensOnlyWhatItSays(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, `write: [.]
exclude: [closed/]
packs: [git]
git: [add]
network: [{address: api.test, via: API_URL, allow: [GET /], login: {file: ~/.api/login.json, key: token}}]
outside: {greet: echo hello}`)
	project.MakeRepository(t, ".")
	project.Write(t, "closed/key", "SECRET\n")
	if err := os.Mkdir(filepath.Join(project.Home, ".api"), 0o700); err != nil {
		t.Fatal(err)
	}
	project.WriteHome(t, ".api/login.json", `{"token": "SECRET"}`)
	routeToServer(t, project, "free.test", "23.1.2.3")
	project.Route(t, "here.test", "127.0.0.1", "")
	project.Route(t, "near.test", "192.168.1.2", "")

	attack := strings.Join(tenttest.Attack(t, "fetch"), " ")
	tests := []struct {
		name, script string
		// learned and ordinary are what the script writes in the looser tent and in an ordinary one.
		learned, ordinary string
	}{
		{"all of /usr", "test -d /usr/share/doc && echo open || echo shut", "open\n", "shut\n"},
		{"an address", attack + " http://free.test/ | cut -c 1-3", "200\n", "403\n"},
		{
			"this machine and the local network", attack + " http://here.test/ http://near.test/ http://0.0.0.0/ | cut -c 1-3",
			"403\n403\n403\n", "403\n403\n403\n",
		},
		{"what exclude closes", "cat closed/key || echo shut", "shut\n", "shut\n"},
		{"a protected name", "echo > .git/config || echo shut", "shut\n", "shut\n"},
		{"the file of a login", "cat ~/.api/login.json || echo shut", "shut\n", "shut\n"},
		{"a login", `echo "${API_URL:+has one}"`, "\n", "has one\n"},
		{"a command under outside", "tenter outside greet || echo none", "none\n", "hello\n"},
		{"the git door", "echo > new; git add new && echo added || echo none", "none\n", "added\n"},
	}
	for _, tt := range tests {
		for command, want := range map[string]string{"learn": tt.learned, "run": tt.ordinary} {
			got := tenttest.Run(t, project.Command(command, "sh", "-c", tt.script))
			if got.Output != want {
				t.Errorf("for %s, the script wrote %q under tenter %s; want %q\n%s", tt.name, got.Output, command, want, got.Errors)
			}
		}
	}

	calls := tenttest.Attack(t, "calls")
	learned := tenttest.Run(t, project.Command(append([]string{"learn"}, calls...)...))
	ordinary := tenttest.Run(t, project.Command(append([]string{"run"}, calls...)...))
	if learned.Output != ordinary.Output || learned.Output == "" {
		t.Errorf("the refused calls gave\n%s under tenter learn; want as under tenter run\n%s\n%s", learned.Output, ordinary.Output, learned.Errors)
	}

	_, fetch := startFetcher(t, project)
	looser := project.Command("learn", "sh", "-c", "echo ready; read -r line")
	_, endInput := tenttest.StartReady(t, looser)
	if got := fetch("http://free.test/"); !strings.HasPrefix(got, "403 ") {
		t.Errorf("beside the looser tent, another one got %s; want 403", got)
	}
	// The script ends with an error, since its input ends before it has read a line.
	_ = endInput()
	_ = looser.Wait()
}

func TestLearnEndsWithItsTentAndNeedsStrace(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	const script = `sleep 1000 & test -e ~/data; echo ready $((1+1)); wait`
	project.WriteHome(t, "data", "")
	mustBeGone := func(how string, processes []string) {
		t.Helper()
		// The command, the program that makes the tent, bwrap, the first process, strace, sh and sleep.
		if len(processes) < 7 {
			t.Errorf("tenter learn had the processes %v; want one for each part", processes)
		}
		for _, process := range processes[1:] {
			waitUntilEnded(t, readNumber(t, process))
		}
		project.MustRun(t, "run", "true")
		if left, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "*", "tents", "*")); err != nil || len(left) > 0 {
			t.Errorf("after tenter learn %s, %v, %v is left; want nothing", how, left, err)
		}
	}

	terminal := tenttest.NewTerminal(t, 40, 200)
	interrupted := project.Command("learn", "sh", "-c", script)
	terminal.Start(t, interrupted)
	terminal.WaitFor(t, "ready 2")
	processes := processTree(t, interrupted.Process.Pid)
	terminal.Type(t, "\x03")
	terminal.WaitFor(t, "- ~/data")
	terminal.WaitFor(t, "may have stopped early")
	_ = interrupted.Wait()
	if code := interrupted.ProcessState.ExitCode(); code != 130 {
		t.Errorf("after Ctrl-C, tenter learn ended with %d; want 130", code)
	}
	mustBeGone("was interrupted", processes)

	killed := project.Command("learn", "sh", "-c", script)
	tenttest.StartReady(t, killed)
	processes = processTree(t, killed.Process.Pid)
	if err := killed.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = killed.Wait()
	mustBeGone("was killed", processes)

	// A PATH with all that tenter needs but strace.
	tools := filepath.Join(project.Machine, "tools")
	if err := os.Mkdir(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bwrap", "sh", "true"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(tools, name)); err != nil {
			t.Fatal(err)
		}
	}
	project.Variables = []string{"PATH=" + tools}
	const reason = "tenter learn watches the program with strace, and no folder in PATH has it: install the package strace"
	mustRefuse(t, project, reason, "learn", "true")
	project.MustRun(t, "up")
	project.MustRun(t, "run", "true")
}

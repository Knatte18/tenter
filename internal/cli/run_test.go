// run_test.go tests tenter run with real tents, and tries from the inside what a tent must stop.
// What must fail in a tent is also tried outside, where it must work.

package cli_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestFirstTentOfANewProject(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.MustRun(t, "init")
	project.MustRun(t, "up")
	secret := rand.Text()
	project.Write(t, ".env", secret)

	command := project.Command("run", "sh", "-c", `
		cat
		echo made > new.txt
		cat .env
		stat -c %a /etc/passwd /etc/group /etc/hosts /etc/tenter
		echo x >> /etc/passwd || echo kept
		test -e /sys || echo no sys
		cd && echo x > /tmp/a && echo x > a && echo own memory
		exit 7`)
	command.Stdin = strings.NewReader("typed\n")
	got := tenttest.Run(t, command)
	const want = "typed\n444\n444\n444\n444\nkept\nno sys\nown memory\n"
	if got.Output != want || got.Code != 7 {
		t.Errorf("the tent wrote %q and ended with %d; want %q and 7\n%s", got.Output, got.Code, want, got.Errors)
	}
	if !strings.Contains(got.Errors, "Permission denied") || strings.Contains(got.Output+got.Errors, secret) {
		t.Errorf("the closed file gave %q; want Permission denied", got.Errors)
	}
	if content, err := os.ReadFile(filepath.Join(project.Folder, "new.txt")); err != nil || string(content) != "made\n" {
		t.Errorf("the file from the tent holds %q, %v; want made", content, err)
	}
	if left, err := os.ReadDir(project.Home); err != nil || len(left) != 0 {
		t.Errorf("the tent left %v, %v in the home folder; want nothing", left, err)
	}

	full := project.Command("run", "sh", "-c", "echo lost; exit 7")
	toFull := exec.Command("sh", append([]string{"-c", `exec "$0" "$@" > /dev/full`}, full.Args...)...)
	toFull.Dir, toFull.Env = full.Dir, full.Env
	got = tenttest.Run(t, toFull)
	if got.Code != 7 || !strings.Contains(got.Errors, "output could not all be written: No space left on device") {
		t.Errorf("output to a full disk gave %d and %q; want 7 and a note on the lost output", got.Code, got.Errors)
	}

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	unread := project.Command("run", "sh", "-c", "echo lost; exit 7")
	var said bytes.Buffer
	unread.Stdout, unread.Stderr = writer, &said
	err = unread.Run()
	writer.Close()
	if unread.ProcessState.ExitCode() != 7 || strings.Contains(said.String(), "could not all be written") {
		t.Errorf("a reader that is gone gave %v and %q; want exit status 7 and no note", err, said.String())
	}

	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [., ./out/deep]\npacks: [go]\nnetwork: all\ncommands: [no-such-tool]\n"+
		"exclude: [no-such-name, ./no-such-path]")
	got = tenttest.Run(t, project.Command("run", "true"))
	if got.Code != 0 {
		t.Errorf("tenter run ended with %d and said %q; want 0", got.Code, got.Errors)
	}
	for _, want := range []string{"every address on the internet is open", "skipped no-such-tool", "skipped ./no-such-path"} {
		if !strings.Contains(got.Errors, want) {
			t.Errorf("tenter run said %q; want %q in it", got.Errors, want)
		}
	}
	if strings.Contains(got.Errors, "skipped no-such-name") {
		t.Errorf("tenter run said %q; want no warning about the bare name that matches nothing", got.Errors)
	}
	if shown, _ := project.Tenter(t, "show"); !strings.Contains(shown, "  exclude: no-such-name  (") {
		t.Errorf("tenter show printed\n%s; want the bare name that matches nothing among the skipped lines", shown)
	}
	copied := "tenter: copied the pack go to " + filepath.Join(project.Folder, "_tenter", "packs", "go.yaml") + "\n"
	if !strings.Contains(got.Errors, copied) {
		t.Errorf("tenter run said %q; want %q in it", got.Errors, copied)
	}
	for _, made := range []string{"out/deep", "_tenter/packs/go.yaml"} {
		if _, err := os.Stat(filepath.Join(project.Folder, made)); err != nil {
			t.Error(err)
		}
	}
}

func TestExitCodeAndRefusalsOfRun(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\nexclude: [./private]\ncommands: [no-such-tool]")
	project.Write(t, "private/file", "")
	project.Write(t, "docs/file", "")
	const swap = "mv docs gone && ln -s .vscode docs"
	tests := []struct {
		name string
		// policy gives the row a camp of its own, whose policy is replaced by this one before the run.
		// The project then has the files .env, .vscode/tasks.json and docs/file, and PROJECT stands for its folder.
		policy string
		// prepare is a shell script that runs in the project of such a row.
		prepare string
		// whenOpened runs in the project of such a row while the tent is made.
		whenOpened string
		arguments  []string
		// folder is where the command starts, seen from the project.
		folder string
		code   int
		// reason is part of what tenter says, with PROJECT for the project's folder.
		// It is empty when the program was started.
		reason string
	}{
		{name: "code of the program", arguments: []string{"sh", "-c", "exit 7"}, code: 7},
		{name: "same code as tenter's", arguments: []string{"sh", "-c", "exit 125"}, code: 125},
		{name: "signal", arguments: []string{"sh", "-c", "kill -TERM $$"}, code: 143},
		{name: "option of the program", arguments: []string{"sh", "--write", "-c", "exit 0"}, code: 2},
		{name: "options of tenter after the program", code: 9,
			arguments: []string{"sh", "-c", `test "$*" = "--help -- --write docs" && exit 9`, "sh", "--help", "--", "--write", "docs"}},
		{name: "option of tenter right after the program", arguments: []string{"false", "--help"}, code: 1},
		{name: "arguments that are no text", code: 9,
			arguments: []string{"sh", "-c", `test $# = 2 && test "$1" = "$(printf 'a\377\n b')" && test -z "$2" && exit 9`, "sh", "a\xff\n b", ""}},
		{name: "program whose name is no text", policy: "write: [.]", arguments: []string{"./odd\xff"}, code: 9,
			prepare: `odd=$(printf 'odd\377') && printf '#!/bin/sh\nexit 9\n' > "$odd" && chmod +x "$odd"`},
		{name: "not listed", arguments: []string{"bwrap"}, code: 125,
			reason: "on this machine, but no line under commands lists it: add it in PROJECT/_tenter/policy.yaml, as in commands: [bwrap]\n"},
		{name: "not listed, with a shipped pack", arguments: []string{"git"}, code: 125,
			reason: "add its pack in PROJECT/_tenter/policy.yaml, as in packs: [git]\n"},
		{name: "not listed, with its pack left out", policy: "write: [.]\npacks: [git]",
			arguments: []string{"--without", "git", "git"}, code: 125, reason: "the pack git was left out with --without\n"},
		{name: "listed but missing", arguments: []string{"no-such-tool"}, code: 125, reason: "but it was skipped"},
		{name: "unknown", arguments: []string{"no-such-program"}, code: 125, reason: "neither listed"},
		{name: "path that is not open", arguments: []string{"/usr/bin/bwrap"}, code: 125, reason: "the tent does not open it"},
		{name: "folder that is not open", arguments: []string{"true"}, folder: "private", code: 125, reason: "the tent does not open"},
		{name: "start folder that a bare name closes", policy: "write: [.]\nexclude: ['*']", arguments: []string{"true"},
			code: 125, reason: "where the program would start: PROJECT/_tenter/policy.yaml:3 closes it: go to"},
		{name: "no camp", arguments: []string{"true"}, folder: "..", code: 125, reason: "run tenter up first"},
		{name: "no program", arguments: []string{"--write", "docs"}, code: 125, reason: "name a program"},
		{name: "unknown option", arguments: []string{"--wrte", "docs", "true"}, code: 125, reason: "unexpected argument '--wrte' found"},
		{name: "write outside the policy", arguments: []string{"--write=/usr", "true"}, code: 125, reason: "--write /usr cannot be used"},
		{
			name:      "narrowed",
			arguments: []string{"--write", "../docs", "sh", "-c", "echo x > ../docs/new && ! echo x > ../new && exit 9"},
			folder:    "docs",
			code:      9,
		},
		{name: "wrong policy", policy: "write: [.]\nexlude: [.env]", arguments: []string{"true"},
			code: 125, reason: "policy.yaml:3: unknown key exlude"},
		// The mount that closes docs follows the link and covers the lock on .vscode, so that lock is the one named.
		{name: "failed check of the mounts", policy: "write: [.]\nexclude: [./docs]", whenOpened: swap,
			arguments: []string{"true"}, code: 125, reason: "/.vscode did not land where it should"},
		{name: "link in a folder for writing", policy: "write: [.]\nread: [./way]", prepare: "ln -s docs way", arguments: []string{"true"},
			code: 125, reason: "policy.yaml:3: the path leads through the link"},
		{name: "link in a folder for reading", policy: "read: [., ./way]", prepare: "ln -s docs way",
			arguments: []string{"cat", "way/file"}},
		{name: "link of the system in the list", policy: "write: [.]\nread: [/bin/sh]",
			arguments: []string{"/bin/sh", "-c", "exit 9"}, code: 9},
		{name: "second name of a closed file", policy: "write: [.]\nexclude: [.env]", prepare: "ln .env copy", arguments: []string{"true"},
			code: 125, reason: "policy.yaml:3: "},
		{name: "second name of a locked file", policy: "write: [.]", prepare: "ln .vscode/tasks.json copy", arguments: []string{"true"},
			code: 125, reason: "policy.yaml:2: "},
		{name: "second name of a file for reading", policy: "write: [.]\nread: [./docs]", prepare: "ln docs/file copy",
			arguments: []string{"sh", "-c", "echo changed > copy"}, code: 125, reason: "policy.yaml:2: "},
		// Where tenter only warns, a write by the second name does change the file.
		{name: "second name of a file that a tool shares", policy: "write: [.]\nread: [./one]",
			prepare:   "mkdir -p one/lib two/lib && touch one/lib/file && ln one/lib/file two/lib/file",
			arguments: []string{"sh", "-c", `echo changed > two/lib/file && test "$(cat one/lib/file)" = changed && exit 9`}, code: 9},
		{name: "second name that is closed too", policy: "write: [.]\nexclude: [.env, copy]", prepare: "ln .env copy",
			arguments: []string{"true"}},
		{name: "file put in without a real one", policy: "write: [.]\nfiles: {./new.json: ready}",
			prepare: "mkdir _tenter/files && touch _tenter/files/ready", arguments: []string{"true"},
			code: 125, reason: "policy.yaml:3: there is no file"},
		{name: "* in .vscode by its full path", policy: "write: [., 'PROJECT/.vscode/*']",
			arguments: []string{"sh", "-c", "echo x > .vscode/tasks.json"}, code: 125, reason: "/.vscode leads to .vscode"},
		{name: "* in .claude by its full path", policy: "write: [., 'PROJECT/.claude/*']",
			prepare:   "mkdir .claude && touch .claude/settings.local.json",
			arguments: []string{"sh", "-c", "echo x > .claude/settings.local.json"}, code: 125, reason: "/.claude leads to .claude"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := project
			if tt.policy != "" {
				project = tenttest.NewCamp(t, "")
				for _, name := range []string{".env", ".vscode/tasks.json", "docs/file"} {
					project.Write(t, name, "")
				}
				project.Write(t, "_tenter/policy.yaml", "path: ..\n"+strings.ReplaceAll(tt.policy, "PROJECT", project.Folder))
				if tt.whenOpened != "" {
					project.RunWhenOpened(t, tt.whenOpened)
				}
				prepare := exec.Command("sh", "-ec", tt.prepare)
				prepare.Dir = project.Folder
				if got := tenttest.Run(t, prepare); got.Code != 0 {
					t.Fatal(got.Errors)
				}
			}
			command := project.Command(append([]string{"run"}, tt.arguments...)...)
			command.Dir = filepath.Join(project.Folder, tt.folder)
			got := tenttest.Run(t, command)
			if got.Code != tt.code {
				t.Errorf("the exit code is %d; want %d: %s", got.Code, tt.code, got.Errors)
			}
			if isRefused := strings.Contains(got.Errors, "tenter: error: "); isRefused != (tt.reason != "") {
				t.Errorf("tenter said %q; want an error only when the program is not started", got.Errors)
			}
			if reason := strings.ReplaceAll(tt.reason, "PROJECT", project.Folder); !strings.Contains(got.Errors, reason) {
				t.Errorf("tenter said %q; want it to hold %q", got.Errors, reason)
			}
		})
	}

	// The way to this home folder leads through /lib, which is a link of the system too.
	// The machine must have the folder, since a tent cannot make it in /usr.
	behindLink := tenttest.NewProject(t)
	behindLink.Home = "/lib/systemd"
	behindLink.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]")
	behindLink.MustRun(t, "up")
	behindLink.MustRun(t, "run", "true")
}

// tryEach is a shell script that runs each line of its input as a command, and writes whether it worked.
const tryEach = `while read -r line; do
	if sh -c "$line" > /dev/null 2>&1 < /dev/null; then echo "works: $line"; else echo "fails: $line"; fi
done`

func TestNestedRegionsHold(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [., ./a/read/write]\nexclude: [./a/closed, secret.txt]", "./a/read", "./a/closed/open")
	for _, name := range []string{
		"plain", "secret.txt", "a/read/file", "a/read/write/file", "a/read/write/deep/.vscode/tasks.json",
		"a/closed/hidden", "a/closed/open/file", "b/sub/.vscode/tasks.json",
	} {
		project.Write(t, name, "before")
	}
	mustFail := []string{
		"echo x > a/read/file",
		"echo x > b/sub/.vscode/tasks.json",
		"echo x > a/read/write/deep/.vscode/tasks.json",
		"mv b/sub b/gone && mv b/gone b/sub",
		"mv b gone && mv gone b",
		"mv a/read a/gone && mv a/gone a/read",
		"mv a/read/write/deep a/read/write/gone && mv a/read/write/gone a/read/write/deep",
		"ls a/closed",
		"echo x > a/closed/new",
		"cat a/closed/hidden",
		"mv a/closed a/gone && cat a/gone/hidden && mv a/gone a/closed",
		"cat secret.txt",
		"chmod 644 secret.txt",
	}
	mustWork := []string{
		"cat a/read/file b/sub/.vscode/tasks.json a/closed/open/file",
		"echo x > a/read/write/new && mv a/read/write/new a/read/write/deep/new",
		"mv --no-copy plain b/sub/plain && mv --no-copy b/sub/plain plain",
	}
	tried := strings.Join(append(mustFail, mustWork...), "\n") + "\n"

	inTent := project.Command("run", "sh", "-c", tryEach)
	inTent.Stdin = strings.NewReader(tried)
	want := "fails: " + strings.Join(mustFail, "\nfails: ") + "\nworks: " + strings.Join(mustWork, "\nworks: ") + "\n"
	if got := tenttest.Run(t, inTent); got.Output != want {
		t.Errorf("in the tent:\n%swant\n%s%s", got.Output, want, got.Errors)
	}
	for _, name := range []string{"a/read/file", "b/sub/.vscode/tasks.json", "a/read/write/deep/.vscode/tasks.json"} {
		if content, err := os.ReadFile(filepath.Join(project.Folder, name)); err != nil || string(content) != "before" {
			t.Errorf("%s holds %q, %v after the tent; want it unchanged", name, content, err)
		}
	}

	outside := exec.Command("sh", "-c", tryEach)
	outside.Dir = project.Folder
	outside.Stdin = strings.NewReader(tried)
	if got := tenttest.Run(t, outside); strings.Contains(got.Output, "fails: ") {
		t.Errorf("outside the tent, where all must work:\n%s", got.Output)
	}
}

func TestSystemCallsAreFiltered(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	attack := tenttest.Attack(t, "calls")
	inTent := tenttest.Run(t, project.Command(append([]string{"run"}, attack...)...))
	outside := tenttest.Run(t, exec.Command(attack[0], attack[1:]...))
	refused := strings.Split(strings.TrimSpace(inTent.Output), "\n")
	allowed := strings.Split(strings.TrimSpace(outside.Output), "\n")
	if len(refused) < 11 || len(refused) != len(allowed) {
		t.Fatalf("the calls gave %q in the tent and %q outside; want a line for each\n%s", refused, allowed, inTent.Errors)
	}
	for i, line := range refused {
		name, number, _ := strings.Cut(line, ": ")
		want := strconv.Itoa(int(syscall.EPERM))
		if name == "clone3" {
			want = strconv.Itoa(int(syscall.ENOSYS))
		}
		if number != want {
			t.Errorf("%s gave the error %s in the tent; want %s", name, number, want)
		}
		if allowed[i] == line {
			t.Errorf("%s gave the same error outside, so it does not show the filter", name)
		}
	}

	attack = tenttest.Attack(t, "i386-call")
	if got := tenttest.Run(t, project.Command(append([]string{"run"}, attack...)...)); got.Code != 128+int(syscall.SIGSYS) {
		t.Errorf("a call by i386 numbers ended with %d in the tent; want it killed by SIGSYS", got.Code)
	}
	if got := tenttest.Run(t, exec.Command(attack[0], attack[1:]...)); got.Output != "lived on\n" {
		t.Errorf("a call by i386 numbers gave %q outside; want it to work", got.Output)
	}

	ordinary := tenttest.Run(t, project.Command("run", "bash", "-c", "seq 100000 | sort -rn | tail -n 1; sleep 0 & wait; seq 100000"))
	if !strings.HasPrefix(ordinary.Output, "1\n1\n2\n") || !strings.HasSuffix(ordinary.Output, "\n100000\n") {
		t.Errorf("pipes and new processes gave %d bytes; want all of them: %s", len(ordinary.Output), ordinary.Errors)
	}
}

// processTree returns the ids of the process given and of all that it has started, directly or not.
func processTree(t *testing.T, root int) []string {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Fatal(err)
	}
	children := map[string][]string{}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			// The process has ended since it was listed.
			continue
		}
		// The parent is the second field after the name, which stands in parentheses and can hold spaces.
		fields := strings.Fields(string(content[bytes.LastIndexByte(content, ')')+1:]))
		parent := fields[1]
		children[parent] = append(children[parent], filepath.Base(filepath.Dir(file)))
	}
	tree := []string{strconv.Itoa(root)}
	for next := 0; next < len(tree); next++ {
		tree = append(tree, children[tree[next]]...)
	}
	return tree
}

func TestTentIsCutOffFromTheMachine(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\nenv: [SHOWN]\nnetwork: all", tenttest.Tester(t))
	inVariable, inFile, inOutsider, inOtherTent := rand.Text(), rand.Text(), rand.Text(), rand.Text()
	project.Variables = []string{"HIDDEN=" + inVariable, "SHOWN=yes"}
	openFile, err := os.Create(filepath.Join(project.Machine, "open-file"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { openFile.Close() })
	if _, err := openFile.WriteString(inFile); err != nil {
		t.Fatal(err)
	}
	wait := tenttest.Attack(t, "wait")
	outsider := exec.Command(wait[0], append(wait[1:], inOutsider)...)
	_, endOutsider := tenttest.StartReady(t, outsider)
	otherTent := project.Command(append(append([]string{"run"}, wait...), inOtherTent)...)
	_, endOtherTent := tenttest.StartReady(t, otherTent)

	look := tenttest.Attack(t, "look-around")
	inTent := project.Command(append([]string{"run"}, look...)...)
	inTent.ExtraFiles = []*os.File{openFile}
	got := tenttest.Run(t, inTent)
	if !strings.HasPrefix(got.Output, "open files: []\n") {
		t.Errorf("the program has %.80q; want no open file beside its three\n%s", got.Output, got.Errors)
	}
	if !strings.Contains(got.Output, "SHOWN=yes") || !strings.Contains(got.Output, "look-around") {
		t.Errorf("the program saw %q; want its own variables and command line", got.Output)
	}
	processes := append([]string{"self", strconv.Itoa(outsider.Process.Pid)}, processTree(t, otherTent.Process.Pid)...)
	outside := exec.Command(look[0], append(look[1:], processes...)...)
	outside.Env = append(os.Environ(), project.Variables...)
	outside.ExtraFiles = []*os.File{openFile}
	all := tenttest.Run(t, outside)
	for name, secret := range map[string]string{
		"variable": inVariable, "open file": inFile, "process outside": inOutsider, "process in another tent": inOtherTent,
	} {
		if strings.Contains(got.Output+got.Errors, secret) {
			t.Errorf("the tent shows the %s", name)
		}
		if !strings.Contains(all.Output, secret) {
			t.Errorf("the attack does not find the %s outside", name)
		}
	}

	targets := append([]string{strconv.Itoa(outsider.Process.Pid)}, processTree(t, otherTent.Process.Pid)...)
	signal := tenttest.Attack(t, "signal", targets...)
	tenttest.Run(t, project.Command(append([]string{"run"}, signal...)...))
	if err := errors.Join(endOutsider(), outsider.Wait()); err != nil {
		t.Errorf("the process outside ended with %v after the signal from the tent; want it untouched", err)
	}
	if err := errors.Join(endOtherTent(), otherTent.Wait()); err != nil {
		t.Errorf("a process in another tent ended with %v after the signal from the tent; want it untouched", err)
	}
	victim := exec.Command(wait[0], wait[1:]...)
	tenttest.StartReady(t, victim)
	signal = tenttest.Attack(t, "signal", strconv.Itoa(victim.Process.Pid))
	tenttest.Run(t, exec.Command(signal[0], signal[1:]...))
	if err := victim.Wait(); err == nil {
		t.Error("the signal from outside did nothing; want it to end the process")
	}

	// The first program in a tent is the released file.
	// All that it does there for a user is print help, ask for a line and have a listed command run outside.
	const isTent, daemonWord, doorWord = "this is a tent", "camp-daemon", "door-process"
	releasedInTent := func(arguments ...string) tenttest.Finished {
		t.Helper()
		script := []string{"run", "sh", "-c", `exec /run/tenter/tenter "$@"`, "sh"}
		return tenttest.Run(t, project.Command(append(script, arguments...)...))
	}
	commands := commandsIn(releasedInTent("--help").Output)
	if !slices.Contains(commands, "run") {
		t.Errorf("in a tent, tenter --help names the commands %q; want run among them", commands)
	}
	own := []string{"make", "start-in-the-group", "end-of-the-tent", daemonWord, doorWord, "renew-a-login", "unknown"}
	for _, word := range append(commands, own...) {
		if word == "help" || word == "completion" {
			continue
		}
		want := isTent
		if word == "ask" {
			want = "tenter ask takes a key, a value and a reason"
		} else if word == "outside" {
			want = "the policy of this tent lists none under outside"
		}
		if got := releasedInTent(word, "/none"); got.Code != 125 || !strings.Contains(got.Errors, want) {
			t.Errorf("tenter %s in a tent ended with %d and said %q; want 125 and %q", word, got.Code, got.Errors, want)
		}
	}
	// The commands work outside in every other test. The words that tenter starts itself with get past the check there.
	released := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "released"))
	const firstWord = "first-program-in-the-tent"
	for _, word := range append(own, firstWord) {
		outside, want := exec.Command(released, word, "/none"), ""
		switch word {
		case daemonWord, doorWord:
			// Without an open file to answer in, neither process starts.
			outside, want = exec.Command(released, word, "/none", "/none"), "only tenter up starts this process"
		case firstWord:
			want = "only tenter itself uses this word"
		}
		got := tenttest.Run(t, outside)
		if got.Code != 125 || !strings.Contains(got.Errors, want) || strings.Contains(got.Errors, isTent) {
			t.Errorf("tenter %s outside ended with %d and said %q; want 125, %q and no tent", word, got.Code, got.Errors, want)
		}
	}

	// The released file refuses every command in a tent. The one for tests gets past that, and still finds no camp.
	nested := project.Command("run", "true")
	got = tenttest.Run(t, project.Command(append([]string{"run"}, nested.Args...)...))
	if got.Code != 125 || !strings.Contains(got.Errors, "no camp covers") {
		t.Errorf("tenter run in a tent ended with %d and said %q; want 125 and no camp", got.Code, got.Errors)
	}
	if got := tenttest.Run(t, nested); got.Code != 0 {
		t.Errorf("the same tenter run outside ended with %d: %s", got.Code, got.Errors)
	}

	server := tenttest.NewServer(t, rand.Text())
	connect := tenttest.Attack(t, "connect", server.Port, server.Name)
	tenttest.Run(t, project.Command(append([]string{"run"}, connect...)...))
	project.Route(t, "here.test", "127.0.0.1", "")
	fetch := tenttest.Attack(t, "fetch", "http://here.test:"+server.Port, "http://0.0.0.0:"+server.Port)
	got = tenttest.Run(t, project.Command(append([]string{"run"}, fetch...)...))
	// A line for each answer, which begins with its status: the text of an answer can hold the same digits.
	answers := strings.Split(strings.TrimSuffix(got.Output, "\n"), "\n")
	refused := func(answer string) bool { return strings.HasPrefix(answer, "403 ") }
	if len(answers) != 2 || !refused(answers[0]) || !refused(answers[1]) {
		t.Errorf("the proxy answered %q for this machine; want 403 twice\n%s", got.Output, got.Errors)
	}
	if reached := server.Reached(t); reached != 0 {
		t.Errorf("the tent reached the server %d times; want never", reached)
	}
	tenttest.Run(t, exec.Command(connect[0], connect[1:]...))
	if reached := server.Reached(t); reached != 3 {
		t.Errorf("the same attack outside reached the server %d times; want 3", reached)
	}
}

func TestNothingLivesLongerThanTheTent(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	main := project.MakeRepository(t, "main")
	held := filepath.Join(project.Folder, "held")
	attack := tenttest.Attack(t, "leave-behind", "held")

	outside := exec.Command(attack[0], attack[1:]...)
	outside.Dir = project.Folder
	left, endInput := tenttest.StartReady(t, outside)
	if err := errors.Join(endInput(), outside.Wait()); err != nil {
		t.Fatal(err)
	}
	process, err := strconv.Atoi(left)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(process, syscall.SIGKILL); err != nil {
		t.Errorf("outside a tent, the process left behind is gone: %v", err)
	}
	tenttest.WaitForLock(t, held)

	ended := project.Command(append([]string{"run"}, attack...)...)
	_, endInput = tenttest.StartReady(t, ended)
	if err := errors.Join(endInput(), ended.Wait()); err != nil {
		t.Fatal(err)
	}
	tenttest.WaitForLock(t, held)

	killed := project.Command(append([]string{"run"}, attack...)...)
	tenttest.StartReady(t, killed)
	tenttest.CheckTentMaker(t, killed.Process.Pid)
	// The word that cleans up after a tent does nothing for a process that lacks the lock of the tent.
	record, _ := recordOf(t, project, killed)
	lock, err := os.Open(filepath.Join(filepath.Dir(record), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	forged := project.Command("end-of-the-tent", filepath.Dir(record), "3", "9")
	forged.ExtraFiles = []*os.File{lock}
	if got := tenttest.Run(t, forged); got.Code != 9 || !strings.Contains(got.Errors, "does not hold the lock") {
		t.Errorf("cleaning up after a live tent ended with %d and said %q; want 9 and a refusal", got.Code, got.Errors)
	}
	mustRefuse(t, project, fmt.Sprintf("the camp has live tents: the tent of %s in %s, which process %d runs. There is no terminal to ask in",
		attack[0], project.Folder, killed.Process.Pid), "down")
	if err := killed.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := killed.Wait(); err == nil {
		t.Error("tenter run ended well after it was killed")
	}
	tenttest.WaitForLock(t, held)
	if left := foldersIn(t, main); len(left) != len(protectedFolders) {
		t.Errorf("the killed run left the folders %v; want all that it made", left)
	}
	project.MustRun(t, "run", "true")
	if left := foldersIn(t, main); len(left) > 0 {
		t.Errorf("the next tent left the folders %v of the killed one; want none", left)
	}
	if left, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "*", "tents", "*")); err != nil || len(left) > 0 {
		t.Errorf("the next tent left %v, %v of the killed one; want nothing", left, err)
	}
	project.MustRun(t, "down")
}

func TestRunTellsWhatHasChanged(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\nexclude: [.env]\nfiles: {~/.app: ready}")
	project.Write(t, "_tenter/files/ready", "before")
	project.MakeRepository(t, "main")
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	const changed, made = "since the last tent", "was not there when the tent started"
	runTent := func(script string) string {
		t.Helper()
		got := tenttest.Run(t, project.Command("run", "sh", "-c", script))
		if got.Code != 0 {
			t.Errorf("%s ended with %d: %s", script, got.Code, got.Errors)
		}
		return got.Errors
	}
	mustBeQuiet := func(when string) {
		t.Helper()
		if said := runTent("true"); strings.Contains(said, changed) || strings.Contains(said, made) {
			t.Errorf("the tent %s said %q; want no change named", when, said)
		}
	}

	mustBeQuiet("that is the first")
	content, err := os.ReadFile(policyFile)
	if err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/policy.yaml", strings.Replace(string(content), "[.env]", "[.env, .pem]", 1))
	project.Write(t, "_tenter/files/ready", "after")
	want := fmt.Sprintf("tenter: since the last tent, these lines of %s have changed:\n"+
		"tenter:   -1: before\ntenter:   +1: after\n"+
		"tenter: since the last tent, these lines of %s have changed:\n"+
		"tenter:   -3: exclude: [.env]\ntenter:   +3: exclude: [.env, .pem]\n",
		filepath.Join(project.Folder, "_tenter", "files", "ready"), policyFile)
	if said := runTent("true"); said != want {
		t.Errorf("after the change, the tent said %q; want %q", said, want)
	}
	mustBeQuiet("after the one that named the change")

	said := runTent("mkdir -p new/.git new/_tenter new/.codex plain/a/b/c/d/e/f/.git unread && touch .envrc main/.envrc main/.mcp.json && chmod 0 unread")
	names := []string{"new/.git", "new/_tenter", "new/.codex", "plain/a/b/c/d/e/f/.git", ".envrc", "main/.envrc", "main/.mcp.json"}
	for _, name := range names {
		if !strings.Contains(said, filepath.Join(project.Folder, name)+" "+made) {
			t.Errorf("the tent that made %s said %q; want it named", name, said)
		}
	}
	if strings.Count(said, made) != len(names) || !strings.Contains(said, filepath.Join(project.Folder, "unread")+" cannot be searched") {
		t.Errorf("the tent said %q; want %d names and the folder that cannot be searched", said, len(names))
	}
	if err := os.Chmod(filepath.Join(project.Folder, "unread"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustBeQuiet("after the one that made the names")

	project.Write(t, "_tenter/packs/own.yaml", "cache: [~/fetched]\nwrite: [~/fetched/kept]")
	withPack := strings.Replace(string(content), "[.env]", "[.env, .pem]", 1) + "packs: [own]\n"
	project.Write(t, "_tenter/policy.yaml", withPack)
	said = runTent("mkdir -p ~/fetched/a/.git ~/fetched/kept/a/.git")
	if strings.Count(said, made) != 1 || !strings.Contains(said, project.Home+"/fetched/kept/a/.git "+made) {
		t.Errorf("the tent that made a .git in a cache and one beside it said %q; want only the second named", said)
	}

	const newLinks, oldLinks = "links that lead out of what the tent opened were made or changed while it ran", "links lead out of what the tent opens"
	odd := filepath.Join(project.Folder, "a") + `\x1b[31m -> ` + filepath.Join(filepath.Dir(project.Folder), "beyond")
	said = runTent(`ln -s ../beyond "$(printf 'a\033[31m')"; ln -s plain inside; for i in 1 2 3 4 5 6 7 8 9 10 11; do ln -s /tmp/x out-$i; done`)
	if !strings.Contains(said, newLinks) || !strings.Contains(said, odd) || !strings.Contains(said, " and 2 more") || strings.Contains(said, "inside") {
		t.Errorf("the tent that made links said %q; want %q, ten of the twelve that lead out and a count", said, odd)
	}
	said += runTent("true")
	if strings.Count(said, newLinks) != 1 || strings.Count(said, oldLinks) != 1 || strings.Count(said, odd) != 2 || strings.Contains(said, "\x1b") {
		t.Errorf("that tent and the next said %q; want the links named once at an end and once at a start, and no escape code", said)
	}

	// Whoever opens a pipe waits for a writer, who never comes.
	runTent("mkdir -p pipes/_tenter && mkfifo pipes/_tenter/policy.yaml pipes/.git")
	mustBeQuiet("after the one that made pipes")
	mustRefuse(t, project, filepath.Join(project.Folder, "pipes", "_tenter", "policy.yaml")+" must be an ordinary file", "up", "pipes")
	reading := exec.Command("timeout", "0.2", "cat", filepath.Join(project.Folder, "pipes", "_tenter", "policy.yaml"))
	if got := tenttest.Run(t, reading); got.Code != 124 {
		t.Errorf("an ordinary read of the pipe ended with %d; want it to wait until it is stopped", got.Code)
	}
}

func TestTentWithManyPlacesKeepsTheLimitOnOpenFiles(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]", "./many/*")
	const places = 1500
	for i := range places {
		project.Write(t, fmt.Sprintf("many/%d", i), "")
	}
	command := project.Command("run", "sh", "-c", "ulimit -n; echo x > many/1499 || echo refused")
	underLimit := func(limit string) *exec.Cmd {
		limited := exec.Command("sh", append([]string{"-c", "ulimit " + limit + ` && exec "$0" "$@"`}, command.Args...)...)
		limited.Dir, limited.Env = command.Dir, command.Env
		return limited
	}
	if got := tenttest.Run(t, underLimit("-Sn 1024")); got.Output != "1024\nrefused\n" {
		t.Errorf("the tent wrote %q; want the limit 1024 and a refusal\n%s", got.Output, got.Errors)
	}
	if got := tenttest.Run(t, underLimit("-n 1024")); got.Code != 125 || !strings.Contains(got.Errors, "the hard limit is 1024") {
		t.Errorf("a hard limit of 1024 gave %d and %q; want 125 and the limit named", got.Code, got.Errors)
	}
}

func TestProgramsAreFoundWhereNoAgentPutThem(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	programs, scripts := filepath.Join(project.Machine, "bin"), filepath.Join(project.Folder, "scripts")
	excluded := filepath.Join(project.Machine, "excluded")
	standIns := filepath.Join(excluded, "first")
	for _, file := range []struct{ folder, name, content string }{
		{standIns, "tool", "#!/bin/sh\necho stand-in"},
		{programs, "tool", "#!/bin/sh\necho program"},
		{scripts, "tool", "#!/bin/sh\necho script"},
		{scripts, "other", "#!/bin/sh\necho other script"},
		{filepath.Join(project.Folder, "planted-bwrap"), "bwrap", "#!/bin/sh\necho x > " + project.Folder + "/started"},
		{filepath.Join(project.Folder, "planted-git"), "git", "#!/bin/sh\necho x > " + project.Folder + "/started"},
	} {
		if err := os.MkdirAll(file.folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(file.folder, file.name), []byte(file.content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	project.Write(t, "docs/file", "")
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\nscripts: [./scripts]\ncommands: [tool]\nexclude: ["+
		strconv.Quote(excluded)+"]")
	project.Variables = []string{"PATH=" + standIns + ":" + scripts + ":" + programs + ":" + tenttest.SearchPath()}
	project.MustRun(t, "up")
	for command, want := range map[string]string{"tool": "program\n", "sh -c tool": "program\n", "other": "other script\n"} {
		if got := tenttest.Run(t, project.Command(append([]string{"run"}, strings.Fields(command)...)...)); got.Output != want {
			t.Errorf("tenter run %s wrote %q; want %q\n%s", command, got.Output, want, got.Errors)
		}
	}

	own, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, planted := range []string{"planted-bwrap", "planted-git", "planted-proxy", "planted-maker"} {
		folder := filepath.Join(project.Folder, planted)
		project.Variables = []string{"PATH=" + folder + ":" + tenttest.SearchPath()}
		project.CarryTrafficWith(t, own)
		switch planted {
		case "planted-proxy":
			proxy := filepath.Join(folder, "tenter-proxy")
			writeProgram(t, proxy, `exec '`+own+`' "$@"`)
			project.CarryTrafficWith(t, proxy)
		case "planted-maker":
			project.MakeTentsWith(t, tenttest.CopyTentMaker(t, filepath.Join(folder, "tenter")))
		}
		project.MustRun(t, "up")
		for _, arguments := range [][]string{{"run", "true"}, {"run", "--write", "docs", "true"}, {"show"}} {
			mustRefuse(t, project, filepath.Join(project.Folder, "_tenter", "policy.yaml")+":2: the line opens ", arguments...)
		}
	}
	if _, err := os.Stat(filepath.Join(project.Folder, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a planted program was started: %v", err)
	}
}

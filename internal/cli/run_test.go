// run_test.go tests tenter run with real tents, and tries from the inside what a tent must stop.
// What must fail in a tent is also tried outside, where it must work.

package cli_test

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// finished is what a command wrote, and how it ended.
type finished struct {
	output, errors string
	code           int
}

// run runs command to its end.
func run(t *testing.T, command *exec.Cmd) finished {
	t.Helper()
	var output, written bytes.Buffer
	command.Stdout, command.Stderr = &output, &written
	var ended *exec.ExitError
	if err := command.Run(); err != nil && !errors.As(err, &ended) {
		t.Fatal(err)
	}
	return finished{output: output.String(), errors: written.String(), code: command.ProcessState.ExitCode()}
}

// startReady starts command, and returns the first line it writes and a function that ends its input.
// The process is stopped when the test ends.
func startReady(t *testing.T, command *exec.Cmd) (line string, endInput func() error) {
	t.Helper()
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var written bytes.Buffer
	command.Stderr = &written
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	line, err = bufio.NewReader(output).ReadString('\n')
	if err != nil {
		_ = command.Wait()
		t.Fatalf("%v wrote no line: %v: %s", command.Args, err, written.String())
	}
	return strings.TrimSpace(line), input.Close
}

// newCamp returns a project whose camp is started with the policy given, the lines under read and the attacking program.
// The logins in it are settled. The policy must not have a read list of its own.
func newCamp(t *testing.T, policy string, read ...string) *tenttest.Project {
	t.Helper()
	project := tenttest.NewProject(t)
	quoted := []string{strconv.Quote(tenttest.Attacker(t))}
	for _, line := range read {
		quoted = append(quoted, strconv.Quote(line))
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\n"+policy+"\nread: ["+strings.Join(quoted, ", ")+"]\n")
	mustRun(t, project, "up", "--yes")
	return project
}

func TestFirstTentOfANewProject(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	mustRun(t, project, "init")
	mustRun(t, project, "up")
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
	got := run(t, command)
	const want = "typed\n444\n444\n444\n444\nkept\nno sys\nown memory\n"
	if got.output != want || got.code != 7 {
		t.Errorf("the tent wrote %q and ended with %d; want %q and 7\n%s", got.output, got.code, want, got.errors)
	}
	if !strings.Contains(got.errors, "Permission denied") || strings.Contains(got.output+got.errors, secret) {
		t.Errorf("the closed file gave %q; want Permission denied", got.errors)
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
	got = run(t, toFull)
	if got.code != 7 || !strings.Contains(got.errors, "output could not all be written") {
		t.Errorf("output to a full disk gave %d and %q; want 7 and a note on the lost output", got.code, got.errors)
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

	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [., ./out/deep]\npacks: [go]\nnetwork: all\ncommands: [no-such-tool]")
	got = run(t, project.Command("run", "true"))
	if got.code != 0 || !strings.Contains(got.errors, "every address on the internet is open") || !strings.Contains(got.errors, "skipped no-such-tool") {
		t.Errorf("tenter run ended with %d and said %q; want 0, and a note on the open addresses and the skipped program", got.code, got.errors)
	}
	for _, made := range []string{"out/deep", "_tenter/packs/go.yaml"} {
		if _, err := os.Stat(filepath.Join(project.Folder, made)); err != nil {
			t.Error(err)
		}
	}
}

func TestExitCodeAndRefusalsOfRun(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]\nexclude: [./private]\ncommands: [no-such-tool]")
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
		// reason is part of what tenter says, and is empty when the program was started.
		reason string
	}{
		{name: "code of the program", arguments: []string{"sh", "-c", "exit 7"}, code: 7},
		{name: "same code as tenter's", arguments: []string{"sh", "-c", "exit 125"}, code: 125},
		{name: "signal", arguments: []string{"sh", "-c", "kill -TERM $$"}, code: 143},
		{name: "option of the program", arguments: []string{"sh", "--write", "-c", "exit 0"}, code: 2},
		{name: "options of tenter after the program", code: 9,
			arguments: []string{"sh", "-c", `test "$*" = "--help -- --write docs" && exit 9`, "sh", "--help", "--", "--write", "docs"}},
		{name: "not listed", arguments: []string{"bwrap"}, code: 125, reason: "on this machine, but no line under commands lists it"},
		{name: "listed but missing", arguments: []string{"no-such-tool"}, code: 125, reason: "but it was skipped"},
		{name: "unknown", arguments: []string{"no-such-program"}, code: 125, reason: "neither listed"},
		{name: "path that is not open", arguments: []string{"/usr/bin/bwrap"}, code: 125, reason: "the tent does not open it"},
		{name: "folder that is not open", arguments: []string{"true"}, folder: "private", code: 125, reason: "the tent does not open"},
		{name: "no camp", arguments: []string{"true"}, folder: "..", code: 125, reason: "run tenter up first"},
		{name: "no program", arguments: []string{"--write", "docs"}, code: 125, reason: "name a program"},
		{name: "unknown option", arguments: []string{"--wrte", "docs", "true"}, code: 125, reason: "no option --wrte"},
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
		{name: "second name of a closed file", policy: "write: [.]\nexclude: [.env]", prepare: "ln .env copy", arguments: []string{"true"},
			code: 125, reason: "policy.yaml:3: "},
		{name: "second name of a locked file", policy: "write: [.]", prepare: "ln .vscode/tasks.json copy", arguments: []string{"true"},
			code: 125, reason: "policy.yaml:2: "},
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
				project = newCamp(t, "")
				for _, name := range []string{".env", ".vscode/tasks.json", "docs/file"} {
					project.Write(t, name, "")
				}
				project.Write(t, "_tenter/policy.yaml", "path: ..\n"+strings.ReplaceAll(tt.policy, "PROJECT", project.Folder))
				project.WhenOpened = tt.whenOpened
				prepare := exec.Command("sh", "-ec", tt.prepare)
				prepare.Dir = project.Folder
				if got := run(t, prepare); got.code != 0 {
					t.Fatal(got.errors)
				}
			}
			command := project.Command(append([]string{"run"}, tt.arguments...)...)
			command.Dir = filepath.Join(project.Folder, tt.folder)
			got := run(t, command)
			if got.code != tt.code {
				t.Errorf("the exit code is %d; want %d: %s", got.code, tt.code, got.errors)
			}
			if isRefused := strings.Contains(got.errors, "tenter: error: "); isRefused != (tt.reason != "") {
				t.Errorf("tenter said %q; want an error only when the program is not started", got.errors)
			}
			if !strings.Contains(got.errors, tt.reason) {
				t.Errorf("tenter said %q; want it to hold %q", got.errors, tt.reason)
			}
		})
	}
}

// tryEach is a shell script that runs each line of its input as a command, and writes whether it worked.
const tryEach = `while read -r line; do
	if sh -c "$line" > /dev/null 2>&1 < /dev/null; then echo "works: $line"; else echo "fails: $line"; fi
done`

func TestNestedRegionsHold(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [., ./a/read/write]\nexclude: [./a/closed, secret.txt]", "./a/read", "./a/closed/open")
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
	if got := run(t, inTent); got.output != want {
		t.Errorf("in the tent:\n%swant\n%s%s", got.output, want, got.errors)
	}
	for _, name := range []string{"a/read/file", "b/sub/.vscode/tasks.json", "a/read/write/deep/.vscode/tasks.json"} {
		if content, err := os.ReadFile(filepath.Join(project.Folder, name)); err != nil || string(content) != "before" {
			t.Errorf("%s holds %q, %v after the tent; want it unchanged", name, content, err)
		}
	}

	outside := exec.Command("sh", "-c", tryEach)
	outside.Dir = project.Folder
	outside.Stdin = strings.NewReader(tried)
	if got := run(t, outside); strings.Contains(got.output, "fails: ") {
		t.Errorf("outside the tent, where all must work:\n%s", got.output)
	}
}

func TestSystemCallsAreFiltered(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]")
	attack := tenttest.Attack(t, "calls")
	inTent := run(t, project.Command(append([]string{"run"}, attack...)...))
	outside := run(t, exec.Command(attack[0], attack[1:]...))
	refused := strings.Split(strings.TrimSpace(inTent.output), "\n")
	allowed := strings.Split(strings.TrimSpace(outside.output), "\n")
	if len(refused) < 11 || len(refused) != len(allowed) {
		t.Fatalf("the calls gave %q in the tent and %q outside; want a line for each\n%s", refused, allowed, inTent.errors)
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
	if got := run(t, project.Command(append([]string{"run"}, attack...)...)); got.code != 128+int(syscall.SIGSYS) {
		t.Errorf("a call by i386 numbers ended with %d in the tent; want it killed by SIGSYS", got.code)
	}
	if got := run(t, exec.Command(attack[0], attack[1:]...)); got.output != "lived on\n" {
		t.Errorf("a call by i386 numbers gave %q outside; want it to work", got.output)
	}

	ordinary := run(t, project.Command("run", "bash", "-c", "seq 100000 | sort -rn | tail -n 1; sleep 0 & wait; seq 100000"))
	if !strings.HasPrefix(ordinary.output, "1\n1\n2\n") || !strings.HasSuffix(ordinary.output, "\n100000\n") {
		t.Errorf("pipes and new processes gave %d bytes; want all of them: %s", len(ordinary.output), ordinary.errors)
	}
}

func TestTentIsCutOffFromTheMachine(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]\nenv: [SHOWN]\nnetwork: all")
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
	_, endOutsider := startReady(t, outsider)
	otherTent := project.Command(append(append([]string{"run"}, wait...), inOtherTent)...)
	startReady(t, otherTent)

	look := tenttest.Attack(t, "look-around")
	inTent := project.Command(append([]string{"run"}, look...)...)
	inTent.ExtraFiles = []*os.File{openFile}
	got := run(t, inTent)
	if !strings.HasPrefix(got.output, "open files: []\n") {
		t.Errorf("the program has %.80q; want no open file beside its three\n%s", got.output, got.errors)
	}
	if !strings.Contains(got.output, "SHOWN=yes") || !strings.Contains(got.output, "look-around") {
		t.Errorf("the program saw %q; want its own variables and command line", got.output)
	}
	outside := exec.Command(look[0], append(look[1:], "self", strconv.Itoa(outsider.Process.Pid), strconv.Itoa(otherTent.Process.Pid))...)
	outside.Env = append(os.Environ(), project.Variables...)
	outside.ExtraFiles = []*os.File{openFile}
	all := run(t, outside)
	for name, secret := range map[string]string{
		"variable": inVariable, "open file": inFile, "process outside": inOutsider, "process in another tent": inOtherTent,
	} {
		if strings.Contains(got.output+got.errors, secret) {
			t.Errorf("the tent shows the %s", name)
		}
		if !strings.Contains(all.output, secret) {
			t.Errorf("the attack does not find the %s outside", name)
		}
	}

	signal := tenttest.Attack(t, "signal", strconv.Itoa(outsider.Process.Pid))
	run(t, project.Command(append([]string{"run"}, signal...)...))
	if err := errors.Join(endOutsider(), outsider.Wait()); err != nil {
		t.Errorf("the process outside ended with %v after the signal from the tent; want it untouched", err)
	}
	victim := exec.Command(wait[0], wait[1:]...)
	startReady(t, victim)
	signal = tenttest.Attack(t, "signal", strconv.Itoa(victim.Process.Pid))
	run(t, exec.Command(signal[0], signal[1:]...))
	if err := victim.Wait(); err == nil {
		t.Error("the signal from outside did nothing; want it to end the process")
	}

	// The built program refuses every command in a tent. Here it gets past that, and still finds no camp.
	nested := project.Command("run", "true")
	got = run(t, project.Command(append([]string{"run"}, nested.Args...)...))
	if got.code != 125 || !strings.Contains(got.errors, "no camp covers") {
		t.Errorf("tenter run in a tent ended with %d and said %q; want 125 and no camp", got.code, got.errors)
	}
	if got := run(t, nested); got.code != 0 {
		t.Errorf("the same tenter run outside ended with %d: %s", got.code, got.errors)
	}

	server := tenttest.NewServer(t, rand.Text())
	connect := tenttest.Attack(t, "connect", server.Port, server.Name)
	run(t, project.Command(append([]string{"run"}, connect...)...))
	project.Route(t, "here.test", "127.0.0.1", "")
	fetch := tenttest.Attack(t, "fetch", "http://here.test:"+server.Port, "http://0.0.0.0:"+server.Port)
	got = run(t, project.Command(append([]string{"run"}, fetch...)...))
	// A line for each answer, which begins with its status: the text of an answer can hold the same digits.
	answers := strings.Split(strings.TrimSuffix(got.output, "\n"), "\n")
	refused := func(answer string) bool { return strings.HasPrefix(answer, "403 ") }
	if len(answers) != 2 || !refused(answers[0]) || !refused(answers[1]) {
		t.Errorf("the proxy answered %q for this machine; want 403 twice\n%s", got.output, got.errors)
	}
	if reached := server.Reached(t); reached != 0 {
		t.Errorf("the tent reached the server %d times; want never", reached)
	}
	run(t, exec.Command(connect[0], connect[1:]...))
	if reached := server.Reached(t); reached != 3 {
		t.Errorf("the same attack outside reached the server %d times; want 3", reached)
	}
}

// waitForLock waits until no process holds the lock on file.
func waitForLock(t *testing.T, file string) {
	t.Helper()
	opened, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if err := syscall.Flock(int(opened.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	// A process that another test is starting can hold a copy of the open file for a moment.
	// Closing the file alone would then leave it locked.
	if err := syscall.Flock(int(opened.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
}

func TestNothingLivesLongerThanTheTent(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]")
	held := filepath.Join(project.Folder, "held")
	attack := tenttest.Attack(t, "leave-behind", "held")

	outside := exec.Command(attack[0], attack[1:]...)
	outside.Dir = project.Folder
	left, endInput := startReady(t, outside)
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
	waitForLock(t, held)

	ended := project.Command(append([]string{"run"}, attack...)...)
	_, endInput = startReady(t, ended)
	if err := errors.Join(endInput(), ended.Wait()); err != nil {
		t.Fatal(err)
	}
	waitForLock(t, held)

	killed := project.Command(append([]string{"run"}, attack...)...)
	startReady(t, killed)
	mustRefuse(t, project, fmt.Sprintf("the camp has live tents: the tent of %s in %s, which process %d runs. There is no terminal to ask in",
		attack[0], project.Folder, killed.Process.Pid), "down")
	if err := killed.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := killed.Wait(); err == nil {
		t.Error("tenter run ended well after it was killed")
	}
	waitForLock(t, held)
	mustRun(t, project, "run", "true")
	if left, err := filepath.Glob(filepath.Join(project.Machine, "run", "tenter", "*", "tents", "*")); err != nil || len(left) > 0 {
		t.Errorf("the next tent left %v, %v of the killed one; want nothing", left, err)
	}
	mustRun(t, project, "down")
}

func TestRunTellsWhatHasChanged(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]\nexclude: [.env]\nfiles: {~/.app: ready}")
	project.Write(t, "_tenter/files/ready", "before")
	// A line under exclude that names no file gets a note of its own.
	project.Write(t, ".env", "")
	project.Write(t, ".pem", "")
	policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	const changed, made = "since the last tent", "was not there when the tent started"
	runTent := func(script string) string {
		t.Helper()
		got := run(t, project.Command("run", "sh", "-c", script))
		if got.code != 0 {
			t.Errorf("%s ended with %d: %s", script, got.code, got.errors)
		}
		return got.errors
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

	said := runTent("mkdir -p new/.git new/_tenter plain unread && touch .envrc && chmod 0 unread")
	for _, name := range []string{"new/.git", "new/_tenter", ".envrc"} {
		if !strings.Contains(said, filepath.Join(project.Folder, name)+" "+made) {
			t.Errorf("the tent that made %s said %q; want it named", name, said)
		}
	}
	if strings.Count(said, made) != 3 || !strings.Contains(said, filepath.Join(project.Folder, "unread")+" cannot be searched") {
		t.Errorf("the tent said %q; want three names and the folder that cannot be searched", said)
	}
	if err := os.Chmod(filepath.Join(project.Folder, "unread"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustBeQuiet("after the one that made the names")

	// Whoever opens a pipe waits for a writer, who never comes.
	runTent("mkdir -p pipes/_tenter && mkfifo pipes/_tenter/policy.yaml pipes/.git")
	mustBeQuiet("after the one that made pipes")
	mustRefuse(t, project, filepath.Join(project.Folder, "pipes", "_tenter", "policy.yaml")+" must be an ordinary file", "up", "pipes")
	reading := exec.Command("timeout", "0.2", "cat", filepath.Join(project.Folder, "pipes", "_tenter", "policy.yaml"))
	if got := run(t, reading); got.code != 124 {
		t.Errorf("an ordinary read of the pipe ended with %d; want it to wait until it is stopped", got.code)
	}
}

func TestTentWithManyPlacesKeepsTheLimitOnOpenFiles(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]", "./many/*")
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
	if got := run(t, underLimit("-Sn 1024")); got.output != "1024\nrefused\n" {
		t.Errorf("the tent wrote %q; want the limit 1024 and a refusal\n%s", got.output, got.errors)
	}
	if got := run(t, underLimit("-n 1024")); got.code != 125 || !strings.Contains(got.errors, "the hard limit is 1024") {
		t.Errorf("a hard limit of 1024 gave %d and %q; want 125 and the limit named", got.code, got.errors)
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
	mustRun(t, project, "up")
	for command, want := range map[string]string{"tool": "program\n", "sh -c tool": "program\n", "other": "other script\n"} {
		if got := run(t, project.Command(append([]string{"run"}, strings.Fields(command)...)...)); got.output != want {
			t.Errorf("tenter run %s wrote %q; want %q\n%s", command, got.output, want, got.errors)
		}
	}

	for _, planted := range []string{"planted-bwrap", "planted-git"} {
		project.Variables = []string{"PATH=" + filepath.Join(project.Folder, planted) + ":" + tenttest.SearchPath()}
		mustRun(t, project, "up")
		for _, arguments := range [][]string{{"run", "true"}, {"run", "--write", "docs", "true"}, {"show"}} {
			mustRefuse(t, project, filepath.Join(project.Folder, "_tenter", "policy.yaml")+":2: the line opens ", arguments...)
		}
	}
	if _, err := os.Stat(filepath.Join(project.Folder, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a planted program was started: %v", err)
	}
}

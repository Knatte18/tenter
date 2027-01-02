// outside_test.go tests the commands that run outside a tent for its agent.
// It tests what they get, who may call which, what ends them, and that the user settles each.

package cli_test

import (
	"encoding/base64"
	"encoding/json"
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

// notRun begins what tenter says when it refuses a call.
const notRun = "tenter: error: the command was not run outside: "

// working is a program that says "ready" and then runs until it is stopped.
// It writes its process id in the file that its first argument names, with .pid after it.
// Before that, it starts a process in a session of its own, whose id is in the file with .left after it.
// With a second argument, it takes no notice of the signal that asks it to end.
const working = `setsid sh -c 'echo $$ > "$1.new"; mv "$1.new" "$1.left"; exec sleep 600' sh "$1" > /dev/null 2>&1 &
until [ -s "$1.left" ]; do sleep 0.02; done
[ -z "$2" ] || trap '' TERM
echo $$ > "$1.new" && mv "$1.new" "$1.pid"
echo ready
while :; do sleep 0.1; done`

// parent is a program that starts a child in its own group, which takes no notice of the signal that asks it to end.
// The process id of the child is in the file that the first argument names with .child after it.
// Its own is in the one with .pid after it. It says "ready", and ends once there is a file with .go after it.
const parent = `sh -c 'trap "" TERM; echo $$ > "$1.new"; mv "$1.new" "$1.child"; while :; do sleep 0.1; done' sh "$1" > /dev/null 2>&1 &
until [ -s "$1.child" ]; do sleep 0.02; done
echo $$ > "$1.new" && mv "$1.new" "$1.pid"
echo ready
until [ -e "$1.go" ]; do sleep 0.02; done`

// withOutside returns a project with the commands given under outside, which are its lines without what they begin with.
// The programs of the tests lie in the folder tools beside the project, which is first in PATH.
func withOutside(t *testing.T, commands ...string) *tenttest.Project {
	t.Helper()
	project := tenttest.NewProject(t)
	project.Variables = []string{"PATH=" + toolsOf(project) + ":/usr/bin:/bin", "MODE=of tenter up"}
	listOutside(t, project, commands...)
	return project
}

// toolsOf returns the folder with the programs of a test, where no tent can write.
func toolsOf(project *tenttest.Project) string {
	return filepath.Join(filepath.Dir(project.Folder), "tools")
}

// listOutside writes a policy with the commands given under outside.
func listOutside(t *testing.T, project *tenttest.Project, commands ...string) {
	t.Helper()
	policy := "path: ..\nwrite: [.]\nenv: [MODE=of the tent]\nread: [" + strconv.Quote(tenttest.Attacker(t)) + "]\noutside:\n"
	for _, command := range commands {
		policy += "  " + command + "\n"
	}
	project.Write(t, "_tenter/policy.yaml", policy)
}

// call returns the command of a new tent, with the options given, that has the words run outside it.
func call(project *tenttest.Project, options []string, words ...string) *exec.Cmd {
	run := append(append([]string{"run"}, options...), "sh", "-c", `exec tenter outside "$@"`, "sh")
	return project.Command(append(run, words...)...)
}

// readID returns the process id in the file name of the project, once it is there.
func readID(t *testing.T, project *tenttest.Project, name string) int {
	t.Helper()
	file := filepath.Join(project.Folder, name)
	waitForFile(t, file)
	return readNumber(t, readFile(t, file))
}

// doorState returns the state of the door process that tenter camps --json tells for the project's one camp.
func doorState(t *testing.T, project *tenttest.Project) string {
	t.Helper()
	got := tenttest.Run(t, project.Command("camps", "--json"))
	var camps []struct{ Door string }
	if err := json.Unmarshal([]byte(got.Output), &camps); err != nil || len(camps) != 1 {
		t.Fatalf("tenter camps --json printed %q, %v; want one camp", got.Output, err)
	}
	return camps[0].Door
}

func TestListedCommandsRunOutside(t *testing.T) {
	t.Parallel()
	project := withOutside(t, "greet: echo hello there", "mixed: cat - /no-such-file", "any: {doorman: env}")
	project.WriteHome(t, "notes", "of the user\n")
	if err := os.Symlink(project.Home, filepath.Join(project.Folder, "link")); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "inner/file", "")
	project.MustRun(t, "up", "--yes")

	nested := project.Command("run", "echo", "a tent of its own").Args
	tests := []struct {
		name   string
		words  []string
		input  string
		output string
		errors string
		code   int
	}{
		{"AsListed", []string{"greet"}, "", "hello there\n", "", 0},
		{"FixedWithInputAndCode", []string{"mixed"}, "given", "given", "no-such-file", 1},
		{"ArgumentsAreWords", []string{"any", "printf", "%s|", "a b", "$HOME;x", "--help", ""}, "", "a b|$HOME;x|--help||", "", 0},
		{"StreamsApart", []string{"any", "sh", "-c", "cat; echo wrong >&2; exit 7"}, "given", "given", "wrong\n", 7},
		{"EndedBySignal", []string{"any", "sh", "-c", "kill -KILL $$"}, "", "", "", 137},
		{"ProgramIsMissing", []string{"any", "no-such-program"}, "", "", "no-such-program", 127},
		{"OfTheUser", []string{"any", "sh", "-c", `cat "$HOME/notes"; echo "$MODE"`}, "", "of the user\nof tenter up\n", "", 0},
		{"InTheFolder", []string{"any", "sh", "-c", `pwd -P; echo "$PWD"`}, "", project.Folder + "\n" + project.Folder + "\n", "", 0},
		{"NoTerminal", []string{"any", "sh", "-c", "tty; exec < /dev/tty"}, "", "not a tty\n", "/dev/tty", 2},
		{"StartsATent", append([]string{"any"}, nested...), "", "a tent of its own\n", "", 0},
		{"NotListed", []string{"echo"}, "", "", notRun + "the policy of this tent lists no echo", 125},
		{"ArgumentTooMany", []string{"greet", "you"}, "", "", notRun + "greet takes no arguments", 125},
	}
	for _, tt := range tests {
		calls := map[string]*exec.Cmd{"tenter outside": call(project, nil, tt.words...)}
		// A name that is not listed stays that of a program in the tent.
		if tt.name != "NotListed" {
			calls["the name alone"] = project.Command(append([]string{"run", "env"}, tt.words...)...)
		}
		for how, called := range calls {
			called.Stdin = strings.NewReader(tt.input)
			got := tenttest.Run(t, called)
			if got.Output != tt.output || !strings.Contains(got.Errors, tt.errors) || got.Code != tt.code {
				t.Errorf("%s: with %s, %q gave %d, %q and %q; want %d, %q and %q",
					tt.name, how, tt.words, got.Code, got.Output, got.Errors, tt.code, tt.output, tt.errors)
			}
		}
	}

	inFolder := func(folder, words string) tenttest.Finished {
		t.Helper()
		return project.InTent(t, ".", "cd "+folder+" && exec tenter outside "+words)
	}
	if got := inFolder("inner", "any pwd"); got.Output != project.Folder+"/inner\n" {
		t.Errorf("in inner, the command started in %q; want that folder\n%s", got.Output, got.Errors)
	}
	if got := inFolder("/tmp", "greet"); got.Code != 125 || !strings.Contains(got.Errors, notRun+"the policy does not open /tmp") {
		t.Errorf("in the /tmp of the tent, a call gave %d and %q; want a refusal", got.Code, got.Errors)
	}
	// An agent can say that it stands in any folder, as in one that it has put a link in the place of.
	encoded := func(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }
	claim := fmt.Sprintf(`{"version":1,"words":[%q],"folder":%q}`, encoded("greet"), encoded(project.Folder+"/link"))
	said := tenttest.Attack(t, "say", "/run/tenter/sockets/outside", claim)
	got := tenttest.Run(t, project.Command(append([]string{"run"}, said...)...))
	if !strings.Contains(got.Output, "/link cannot be used outside") {
		t.Errorf("from a link that leads out, a call gave %q and %q; want a refusal", got.Output, got.Errors)
	}

	_, ask := startAsker(t, project, "exec tenter outside any cat", "wait")
	for _, line := range []string{"one\n", "two\n"} {
		if got := ask(strings.TrimSpace(line)); got != line {
			t.Errorf("while the command runs, it answered %q; want %q", got, line)
		}
	}
	told := project.InTent(t, ".", "cat /etc/tenter").Output
	if !strings.Contains(told, "\n  greet\n  mixed\n  any [argument]...\n  tenter outside greet does the same as greet") {
		t.Errorf("the agent can read\n%s; want the names of its commands", told)
	}
}

func TestListedNameWinsOverAProgramAndCannotBeTaken(t *testing.T) {
	t.Parallel()
	project := withOutside(t, "tool: echo from outside")
	hidden := filepath.Join(toolsOf(project), "tool")
	writeProgram(t, hidden, "echo from the tent")
	policy := readFile(t, filepath.Join(project.Folder, "_tenter", "policy.yaml"))
	project.Write(t, "_tenter/policy.yaml", policy+"commands: [tool]\n")
	project.Write(t, "free/file", "")
	writeProgram(t, filepath.Join(project.Folder, "script"), "tool")
	maker := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "own", "tenter"))
	project.MakeTentsWith(t, maker)
	project.MustRun(t, "up", "--yes")

	if shown, code := project.Tenter(t, "show"); code != 0 || !strings.Contains(shown, "in the place of the tent's own "+hidden+"\n") {
		t.Errorf("tenter show ended with %d and printed\n%s; want that the name hides %s", code, shown, hidden)
	}
	told := project.InTent(t, ".", "cat /etc/tenter").Output
	if !strings.Contains(told, "\n  tool  (hides "+hidden+", which its full path still starts)\n") {
		t.Errorf("the agent can read\n%s; want that the name hides %s", told, hidden)
	}
	if got := tenttest.Run(t, project.Command("run", "tool")); got.Output != "from outside\n" {
		t.Errorf("as the program of the tent, the name gave %q; want the command outside\n%s", got.Output, got.Errors)
	}
	got := project.InTent(t, ".", "tool; ./script; "+hidden)
	if got.Output != "from outside\nfrom outside\nfrom the tent\n" {
		t.Errorf("in a shell, in a script and by the path of the program, the tent wrote %q; want the last alone from the tent\n%s",
			got.Output, got.Errors)
	}

	base := filepath.Dir(project.Folder)
	folder, err := filepath.Rel(base, "/run/tenter/outside")
	if err != nil {
		t.Fatal(err)
	}
	folder = "/" + folder
	attack := slices.Concat(tryWays(base, writeTries, folder+"/tool"), tryWays(base, makeTries, folder+"/planted"),
		tryWays(base, []string{"move+"}, folder), tryWays(base, []string{"cover+"}, folder+"/tool"))
	want := fmt.Sprintf("tries: %d\nfrom outside\n", len(writeTries)+len(makeTries)+2)
	attacked := append([]string{"run", "sh", "-c", `"$@"; tool`, "sh"}, tenttest.Attack(t, "files", attack...)...)
	got = tenttest.Run(t, project.Command(attacked...))
	if !strings.HasSuffix(got.Output, want) || strings.Contains(got.Output, ": <nil>\n") {
		t.Errorf("the attack on the name wrote\n%s\nwant every try refused, and then %q\n%s", got.Output, want, got.Errors)
	}
	unlocked := t.TempDir()
	writeProgram(t, filepath.Join(unlocked, "names", "tool"), "echo from outside")
	if err := os.MkdirAll(filepath.Join(unlocked, "project", "free"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, try := range writeTries {
		copied, before, output := attackCopy(t, unlocked, try, []string{"/names/tool"})
		if state := tenttest.StateOf(t, copied+"/names/tool"); state == before["/names/tool"] {
			t.Errorf("%s does not change the file where nothing locks it:\n%s", try, output)
		}
	}
	for _, try := range makeTries {
		copied, _, output := attackCopy(t, unlocked, try, []string{"/names/planted"})
		if state := tenttest.StateOf(t, copied+"/names/planted"); state == "gone" {
			t.Errorf("%s makes no file where nothing locks the folder:\n%s", try, output)
		}
	}
	moving := tenttest.Attack(t, "files", tryWays(unlocked, []string{"move+"}, "/names")...)
	output := tenttest.Run(t, exec.Command(moving[0], moving[1:]...)).Output
	if state := tenttest.StateOf(t, filepath.Join(unlocked, "names", "tool")); state != "gone" {
		t.Errorf("the folder is not moved where nothing locks it:\n%s", output)
	}

	// An update of tenter takes away the file that a live tent has under the name.
	_, ask := startAsker(t, project, "while read -r _; do tool < /dev/null 2>&1; done", "wait")
	if got := ask("before"); got != "from outside\n" {
		t.Errorf("before the update, the name gave %q; want the command outside", got)
	}
	if err := os.Remove(maker); err != nil {
		t.Fatal(err)
	}
	if got := ask("after"); got != "from outside\n" {
		t.Errorf("after the update, the name gave %q; want the command outside", got)
	}
}

func TestDoormanOfTheGuideTakesTwoWordsAndNoMore(t *testing.T) {
	t.Parallel()
	guide := readFile(t, "../../docs/design/doors.md")
	_, after, _ := strings.Cut(guide, "```sh\n#!/bin/sh\n")
	doorman, _, isWhole := strings.Cut(after, "```")
	if !isWhole {
		t.Fatal("the guide has no doorman")
	}
	project := withOutside(t, "testdb: {doorman: testdb}")
	writeProgram(t, filepath.Join(toolsOf(project), "testdb"), doorman)
	writeProgram(t, filepath.Join(toolsOf(project), "docker"), `echo "docker $*"`)
	project.MustRun(t, "up", "--yes")
	for _, tt := range []struct {
		words  []string
		output string
		code   int
	}{
		{[]string{"start"}, "docker start testdb\n", 0},
		{[]string{"stop"}, "docker stop testdb\n", 0},
		{[]string{"rm"}, "", 2},
		{[]string{"start", "otherdb"}, "", 2},
		{nil, "", 2},
	} {
		byHand := exec.Command(filepath.Join(toolsOf(project), "testdb"), tt.words...)
		byHand.Env = project.Command().Env
		calls := map[string]*exec.Cmd{"by hand": byHand, "from a tent": call(project, nil, append([]string{"testdb"}, tt.words...)...)}
		for how, command := range calls {
			if got := tenttest.Run(t, command); got.Output != tt.output || got.Code != tt.code {
				t.Errorf("%s, the doorman gave %q for %q and ended with %d; want %q and %d\n%s",
					how, got.Output, tt.words, got.Code, tt.output, tt.code, got.Errors)
			}
		}
	}
}

func TestCommandEndsWithItsCaller(t *testing.T) {
	t.Parallel()
	project := withOutside(t, "work: {doorman: work}", "any: {doorman: env}")
	writeProgram(t, filepath.Join(toolsOf(project), "work"), working)
	project.MustRun(t, "up", "--yes")
	// mustEnd checks that the command with the name is stopped, and that the process in a session of its own is not.
	mustEnd := func(name string) {
		t.Helper()
		waitUntilEnded(t, readID(t, project, name+".pid"))
		left := readID(t, project, name+".left")
		if err := syscall.Kill(left, syscall.SIGKILL); err != nil {
			t.Errorf("%s: the process in a session of its own gave %v; want it to live on", name, err)
		}
	}

	const killCaller = `tenter outside work caller > /dev/null &
until [ -s caller.pid ]; do sleep 0.02; done
kill -KILL $!
echo killed
exec sleep 600`
	tenttest.StartReady(t, project.Command("run", "sh", "-c", killCaller))
	mustEnd("caller")

	for _, options := range [][]string{{"tent"}, {"stubborn", "yes"}} {
		tent := call(project, nil, append([]string{"work"}, options...)...)
		if line, _ := tenttest.StartReady(t, tent); line != "ready" {
			t.Fatalf("the command said %q; want ready", line)
		}
		if err := tent.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		mustEnd(options[0])
	}

	const leaveBehind = `setsid sh -c 'echo $$ > "left.new"; mv left.new left; exec sleep 600' &
until [ -s left ]; do sleep 0.02; done
echo done`
	if got := tenttest.Run(t, call(project, nil, "any", "sh", "-c", leaveBehind)); got.Output != "done\n" || got.Code != 0 {
		t.Errorf("a command that leaves a process behind gave %d, %q and %q; want done", got.Code, got.Output, got.Errors)
	}
	// It holds the output of the command, and the call has ended all the same.
	if err := syscall.Kill(readID(t, project, "left"), syscall.SIGKILL); err != nil {
		t.Errorf("the process that was left behind gave %v; want it to live on", err)
	}
}

func TestLiveTentsReachADoorThatIsStartedAgain(t *testing.T) {
	t.Parallel()
	project := withOutside(t, "greet: echo hello", "work: {doorman: work}", "parent: {doorman: parent}")
	writeProgram(t, filepath.Join(toolsOf(project), "work"), working)
	writeProgram(t, filepath.Join(toolsOf(project), "parent"), parent)
	maker := tenttest.CopyTentMaker(t, filepath.Join(project.Machine, "own", "tenter"))
	project.MakeTentsWith(t, maker)
	project.MustRun(t, "up", "--yes")
	// Each answer is one line, written once the call has ended, with all that the call said.
	// A call can print what the command writes and then lose the door process, which the next answer must not get.
	const asker = `while read -r name; do echo $(tenter outside "$name" 2>&1); done`
	_, ask := startAsker(t, project, asker, "wait")
	mustGreet := func(when string) {
		t.Helper()
		if got := ask("greet"); got != "hello\n" {
			t.Errorf("%s, a call from the live tent gave %q; want hello", when, got)
		}
		if state := doorState(t, project); state != "running" {
			t.Errorf("%s, the door process is %q; want it running", when, state)
		}
	}
	// startWork starts a tent whose call runs until it is cut off, and then writes what the agent is told.
	startWork := func(command, name string) {
		t.Helper()
		script := `tenter outside "$1" "$0" 2> "$0.said"; echo "ended with $?" >> "$0.said"; exec sleep 600`
		tenttest.StartReady(t, project.Command("run", "sh", "-c", script, name, command))
	}
	// mustBeCutOff checks what the agent is told about the command with the name.
	mustBeCutOff := func(name string) {
		t.Helper()
		said := waitForText(t, filepath.Join(project.Folder, name+".said"), "ended with")
		if !strings.Contains(said, "tenter: error: the command outside was cut off: ") || !strings.HasSuffix(said, "ended with 125\n") {
			t.Errorf("the agent was told %q; want that the command was cut off, and 125", said)
		}
	}
	// endLeft waits until the command is gone, and ends the process that it left in a session of its own.
	endLeft := func(name string) {
		t.Helper()
		waitUntilEnded(t, readID(t, project, name+".pid"))
		if err := syscall.Kill(readID(t, project, name+".left"), syscall.SIGKILL); err != nil {
			t.Error(err)
		}
	}
	mustGreet("at first")

	stopped := []struct {
		name   string
		number int
	}{{"the camp daemon", project.ProgramID(t)}, {"the door process", project.DoorID(t)}}
	for _, process := range stopped {
		if err := syscall.Kill(process.number, syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
	}
	late := project.Command("run", "true")
	lateSaid := filepath.Join(project.Machine, "late-said")
	lateErrors, err := os.Create(lateSaid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lateErrors.Close() })
	late.Stderr = lateErrors
	if err := late.Start(); err != nil {
		t.Fatal(err)
	}
	for _, process := range stopped {
		said := waitForText(t, lateSaid, process.name+" has not answered for 5 seconds")
		if !strings.Contains(said, "run tenter up") {
			t.Errorf("while %s is stopped, tenter run said %q; want it to name tenter up", process.name, said)
		}
		if err := syscall.Kill(process.number, syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
	}
	if err := late.Wait(); err != nil {
		t.Errorf("tenter run ended with %v once both processes went on; want it to have waited", err)
	}

	startWork("work", "interrupted")
	interrupted := project.DoorID(t)
	if err := syscall.Kill(interrupted, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	mustBeCutOff("interrupted")
	endLeft("interrupted")
	waitUntilEnded(t, interrupted)
	project.MustRun(t, "up")
	mustGreet("after an interrupted door process")

	startWork("work", "asked")
	first := project.DoorID(t)
	project.MustRun(t, "up")
	mustBeCutOff("asked")
	endLeft("asked")
	waitUntilEnded(t, first)
	mustGreet("after tenter up")

	startWork("work", "killed")
	// The leader of the one obeys the signal that asks, and that of the other has ended before the next tenter up.
	var children []int
	for _, name := range []string{"obeys", "gone"} {
		startWork("parent", name)
		child := readID(t, project, name+".child")
		t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
		children = append(children, child)
	}
	if err := syscall.Kill(project.DoorID(t), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	mustBeCutOff("killed")
	mustBeCutOff("obeys")
	mustBeCutOff("gone")
	project.Write(t, "gone.go", "")
	waitUntilEnded(t, readID(t, project, "gone.pid"))
	const advice = "try again in a few seconds, and when that does not help, someone outside the tent must run tenter up"
	if got := ask("greet"); !strings.HasPrefix(got, notRun) || !strings.Contains(got, advice) {
		t.Errorf("without a door process, a call gave %q; want a refusal that says what to do", got)
	}
	if state := doorState(t, project); state != "crashed" {
		t.Errorf("the door process that was killed is %q; want crashed", state)
	}
	if got := tenttest.Run(t, project.Command("run", "true")); got.Code != 0 || !strings.Contains(got.Errors, "run no command outside") {
		t.Errorf("without a door process, a new tent ended with %d and said %q; want it to run, and a warning", got.Code, got.Errors)
	}
	_, askLate := startAsker(t, project, asker, "wait")
	if got := askLate("greet"); !strings.HasPrefix(got, notRun) || !strings.Contains(got, advice) {
		t.Errorf("in a tent started without a door process, a call gave %q; want a refusal that says what to do", got)
	}
	daemon := project.ProgramID(t)
	if said := project.MustRun(t, "up"); !strings.Contains(said, "had lost its door process") {
		t.Errorf("after the kill, tenter up said %q; want that only the door process is new", said)
	}
	if now := project.ProgramID(t); now != daemon {
		t.Errorf("after the kill of the door process, tenter up replaced the camp daemon %d by %d; want it to live on", daemon, now)
	}
	endLeft("killed")
	for _, child := range children {
		waitUntilEnded(t, child)
	}
	mustGreet("after the kill")
	if got := askLate("greet"); got != "hello\n" {
		t.Errorf("after tenter up, a call from the tent started without a door process gave %q; want hello", got)
	}

	policy := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	for _, tt := range []struct {
		name   string
		change func() error
	}{
		{"a change of the policy", func() error {
			return os.WriteFile(policy, []byte(readFile(t, policy)+"exclude: [.env]\n"), 0o644)
		}},
		// An update of tenter puts other files in the place of its programs.
		{"an update", func() error { return os.Chmod(maker, 0o700) }},
		{"the kill of the daemon", func() error { return syscall.Kill(project.ProgramID(t), syscall.SIGKILL) }},
	} {
		daemon, door := project.ProgramID(t), project.DoorID(t)
		if err := syscall.Kill(door, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		waitUntilEnded(t, door)
		if err := tt.change(); err != nil {
			t.Fatal(err)
		}
		project.MustRun(t, "up")
		if project.ProgramID(t) == daemon {
			t.Errorf("after %s and the kill of the door process, tenter up left the old camp daemon; want a new one", tt.name)
		}
		mustGreet("after " + tt.name)
	}

	startWork("work", "down")
	last := project.DoorID(t)
	project.MustRun(t, "down", "--yes")
	waitUntilEnded(t, last)
	endLeft("down")
}

func TestCommandKnowsWhichTentAsks(t *testing.T) {
	t.Parallel()
	project := withOutside(t, "who: who-asks")
	writeProgram(t, filepath.Join(toolsOf(project), "who-asks"), `printf '%s\n' "$TENTER_FOLDER" "$TENTER_WRITE" "$TENTER_LABEL"`)
	project.Write(t, "one/file", "")
	project.Write(t, "two/file", "")
	project.MustRun(t, "up", "--yes")
	long := strings.Repeat("round:", 34)
	one, two := filepath.Join(project.Folder, "one"), filepath.Join(project.Folder, "two")
	for _, tt := range []struct {
		folder  string
		options []string
		want    string
	}{
		{one, []string{"--label", long, "--write", ".", "--write", "../two"}, one + "\n" + one + "\n" + two + "\n" + long + "\n"},
		{two, []string{"--label", "shop:review"}, two + "\n\nshop:review\n"},
		{two, nil, two + "\n\n\n"},
	} {
		// What the agent sets itself is not what the command hears.
		script := `cd .. && TENTER_LABEL=forged TENTER_FOLDER=/forged TENTER_WRITE=/forged exec tenter outside who`
		if got := project.InTent(t, strings.TrimPrefix(tt.folder, project.Folder+"/"), script, tt.options...); got.Output != tt.want {
			t.Errorf("for a tent with %q, the command heard %q; want %q\n%s", tt.options, got.Output, tt.want, got.Errors)
		}
	}
	mustRefuse(t, project, "--label takes a text", "run", "--label", "two\nlines", "true")
}

func TestFullTentLeavesTheOthersTheirCommands(t *testing.T) {
	t.Parallel()
	project := withOutside(t, "greet: echo hello", "hold: hold")
	writeProgram(t, filepath.Join(toolsOf(project), "hold"), "echo held >> held\nexec sleep 600")
	project.Write(t, "held", "")
	project.MustRun(t, "up", "--yes")
	const fill = `for number in $(seq 32); do tenter outside hold & done
until [ "$(wc -l < held)" = 32 ]; do sleep 0.02; done
tenter outside greet 2>&1
exec sleep 600`
	tent := project.Command("run", "sh", "-c", fill)
	if line, _ := tenttest.StartReady(t, tent); !strings.HasPrefix(line, notRun+"32 commands of this tent run outside already") {
		t.Errorf("beside 32 commands, one more gave %q; want a refusal", line)
	}
	if got := tenttest.Run(t, call(project, nil, "greet")); got.Output != "hello\n" || got.Code != 0 {
		t.Errorf("beside a full tent, a call from another gave %d, %q and %q; want hello", got.Code, got.Output, got.Errors)
	}
}

func TestUserSettlesWhatRunsOutside(t *testing.T) {
	t.Parallel()
	const unsettled = "the commands above are not settled, and there is no terminal to ask in"
	project := withOutside(t, "job: job one")
	tools := toolsOf(project)
	writeProgram(t, filepath.Join(tools, "job"), `echo "first $*"`)
	mustGive := func(want string, words ...string) {
		t.Helper()
		if got := tenttest.Run(t, call(project, nil, words...)); got.Output != want {
			t.Errorf("%q gave %q; want %q\n%s", words, got.Output, want, got.Errors)
		}
	}
	mustAsk := func(shown ...string) {
		t.Helper()
		mustEndWith(t, project, 3, unsettled, "up")
		said, _ := project.Tenter(t, "up")
		for _, line := range shown {
			if !strings.Contains(said, line) {
				t.Errorf("tenter up said %q; want %q in it", said, line)
			}
		}
	}
	mustNotAsk := func() {
		t.Helper()
		if said := project.MustRun(t, "up"); strings.Contains(said, "the command job") {
			t.Errorf("tenter up said %q; want nothing about a command that is settled", said)
		}
	}

	mustAsk("command: job one", "program: "+tools+"/job")
	project.MustRun(t, "up", "--yes")
	mustGive("first one\n", "job")
	writeProgram(t, filepath.Join(tools, "job"), `echo "second $*"`)
	mustNotAsk()
	mustGive("second one\n", "job")
	if err := os.RemoveAll(filepath.Join(project.Machine, "run", "tenter")); err != nil {
		t.Fatal(err)
	}
	mustNotAsk()

	listOutside(t, project, "job: {doorman: job one}")
	mustRefuse(t, project, filepath.Join(project.Folder, "_tenter", "policy.yaml")+": the command job under outside is not as it was settled", "run", "true")
	mustAsk("doorman: job one", "no longer command: job one")
	project.MustRun(t, "up", "--yes")
	mustGive("second one two\n", "job", "two")

	other := filepath.Join(filepath.Dir(tools), "other")
	writeProgram(t, filepath.Join(other, "job"), `echo "other $*"`)
	before := project.Variables
	project.Variables = []string{"PATH=" + other + ":" + tools + ":/usr/bin:/bin"}
	mustAsk("program: " + other + "/job")
	project.Variables = before
	mustNotAsk()
	if shown, code := project.Tenter(t, "show"); code != 0 || !strings.Contains(shown, tools+"/job") {
		t.Errorf("tenter show ended with %d and printed\n%s; want the path of the program", code, shown)
	}

	// An agent could change this one.
	writeProgram(t, filepath.Join(project.Folder, "job"), "echo planted")
	listOutside(t, project, "job: "+filepath.Join(project.Folder, "job"))
	if said, code := project.Tenter(t, "up", "--yes"); code != 125 || !strings.Contains(said, filepath.Join(project.Folder, "job")) {
		t.Errorf("with a program that a tent can write, tenter up ended with %d and said %q; want a refusal", code, said)
	}

	listOutside(t, project, "job: job one")
	project.Write(t, "_tenter/packs/own.yaml", "outside: {packed: job two}\n")
	policy := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	project.Write(t, "_tenter/policy.yaml", readFile(t, policy)+"packs: [own]\n")
	project.MustRun(t, "up", "--yes")
	mustGive("second two\n", "packed")
	got := tenttest.Run(t, call(project, []string{"--without", "own"}, "packed"))
	if got.Code != 125 || !strings.Contains(got.Errors, notRun+"the policy of this tent lists no packed") {
		t.Errorf("without the pack, its command gave %d and %q; want a refusal", got.Code, got.Errors)
	}
}

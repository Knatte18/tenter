// askrust_test.go tests what tenter asks the program in Rust, and what it does with the answer.
// It also tests that the two stop and end together. A stand-in takes the place of the program in Rust.

package cli_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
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

// inBase64 returns text as the program in Rust and tenter write it to each other.
func inBase64(text string) string {
	return base64.StdEncoding.EncodeToString([]byte(text))
}

// readFile returns the content of a file that must be there.
func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// askedExample is a question to the program in Rust and its answers, as both sides know them.
type askedExample struct {
	// Policy is the content of the policy that the answers are about, where the file holds it.
	Policy   string                     `json:"policy"`
	Question json.RawMessage            `json:"question"`
	Answers  map[string]json.RawMessage `json:"answers"`
}

// readAskedExample returns the question and the answers in a file among the examples.
func readAskedExample(t *testing.T, name string) askedExample {
	t.Helper()
	var example askedExample
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join("..", "..", "examples", name))), &example); err != nil {
		t.Fatal(err)
	}
	return example
}

// The arguments that ask the program in Rust, each for its own thing.
const (
	packsWord = "copy-missing-packs"
	listWord  = "finished-list"
)

// inExample is the folder of the project in the examples.
const inExample = "/home/me/Code/webshop"

// standInCase is an answer that a stand-in for the program in Rust gives, with which tenter run starts no program.
type standInCase struct {
	name, word string
	example    askedExample
	// answer is a failure of the stand-in when it starts as an error of tenter does.
	answer string
	// said is part of what tenter says.
	said string
}

// check runs tenter run with the stand-in, and compares what is asked with the example.
func (tt standInCase) check(t *testing.T) {
	t.Helper()
	policy := "path: ..\nwrite: [.]"
	project := tenttest.NewCamp(t, "write: [.]")
	project.Write(t, "_tenter/policy.yaml", policy)
	if tt.word == packsWord {
		project.Write(t, "_tenter/policy.yaml", policy+"\npacks: [go, claude, own]")
		project.Write(t, "_tenter/packs/own.yaml", "read: [/usr/share/dict]")
		removeDefaultPack(t, project)
	}
	at := func(name string) string { return filepath.Join(project.Machine, name) }
	maker, standIn := tenttest.CopyTentMaker(t, at("maker")), at("stand-in")
	writeProgram(t, standIn, `test "$1" = `+tt.word+` || exec `+maker+` "$@"
		cd `+project.Machine+`
		echo "$*" > arguments; readlink "/proc/$$/fd/$2" > lock; cat > question
		if grep -q "^tenter: error: " answer; then cat answer >&2; exit 125; fi
		cat answer`)
	answer := strings.ReplaceAll(tt.answer, `"`+inBase64(inExample)+`"`, `"`+inBase64(project.Folder)+`"`)
	// An answer about a list holds the policy as it is, and one with no list has a line added to it.
	for _, added := range []string{"", "exclude: [/proc]\n"} {
		answer = strings.ReplaceAll(answer, `"`+inBase64(tt.example.Policy+added)+`"`, `"`+inBase64(policy)+`"`)
	}
	if err := os.WriteFile(at("answer"), []byte(answer), 0o600); err != nil {
		t.Fatal(err)
	}
	project.MakeTentsWith(t, standIn)

	if said, code := project.Tenter(t, "run", "true"); code != 125 || !strings.Contains(said, tt.said) {
		t.Errorf("%s: tenter run ended with %d and said %q; want 125 and %q", tt.name, code, said, tt.said)
	}
	question := readFile(t, at("question"))
	if got, want := readFile(t, at("lock")), filepath.Join(project.Folder, ".tenter")+"\n"; got != want {
		t.Errorf("%s: the open file that was handed over is %q; want %q", tt.name, got, want)
	}
	if got, want := readFile(t, at("arguments")), tt.word+" 3\n"; got != want {
		t.Errorf("%s: the arguments are %q; want %q", tt.name, got, want)
	}
	if tt.word == listWord {
		tt.checkListQuestion(t, project, question)
		return
	}
	var want bytes.Buffer
	if err := json.Compact(&want, tt.example.Question); err != nil {
		t.Fatal(err)
	}
	asked := strings.ReplaceAll(want.String(), inBase64(inExample+"/_tenter"), inBase64(project.Folder+"/_tenter"))
	if question != asked {
		t.Errorf("%s: the question is %s; want %s", tt.name, question, asked)
	}
}

// removeDefaultPack removes the project's copy of the default pack, so that the next tent needs a new one.
func removeDefaultPack(t *testing.T, project *tenttest.Project) {
	t.Helper()
	if err := os.Remove(filepath.Join(project.Folder, "_tenter", "packs", "default.yaml")); err != nil {
		t.Fatal(err)
	}
}

// checkListQuestion compares a question for the finished list with the example and with what tenter run gives.
// The user, the runtime folder and the false key differ from run to run, and are not compared.
func (tt standInCase) checkListQuestion(t *testing.T, project *tenttest.Project, question string) {
	t.Helper()
	var asked, example map[string]json.RawMessage
	if err := errors.Join(json.Unmarshal([]byte(question), &asked), json.Unmarshal(tt.example.Question, &example)); err != nil {
		t.Fatal(err)
	}
	if got, want := slices.Sorted(maps.Keys(asked)), slices.Sorted(maps.Keys(example)); !slices.Equal(got, want) {
		t.Errorf("%s: the question has the fields %q; want %q", tt.name, got, want)
	}
	for field, want := range map[string]string{
		"tenter_folder":  `"` + inBase64(project.Folder+"/_tenter") + `"`,
		"project_folder": `"` + inBase64(project.Folder) + `"`,
		"start_folder":   `"` + inBase64(project.Folder) + `"`,
		"only_write":     "null",
		"with_uncopied":  "false",
	} {
		if got := string(asked[field]); got != want {
			t.Errorf("%s: the question has %s as %s; want %s", tt.name, field, got, want)
		}
	}
	var programs [][]byte
	if err := json.Unmarshal(asked["own_programs"], &programs); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, program := range programs {
		names = append(names, filepath.Base(string(program)))
	}
	// The test binary is both tenter and the proxy.
	own := filepath.Base(os.Args[0])
	if want := []string{own, "bwrap", "git", "stand-in", own}; !slices.Equal(names, want) {
		t.Errorf("%s: the question names the programs %q; want %q", tt.name, names, want)
	}
	if string(asked["false_key"]) == "null" {
		t.Errorf("%s: the question has no false key", tt.name)
	}
}

func TestTenterDoesWhatTheProgramInRustAnswers(t *testing.T) {
	t.Parallel()
	packs, list := readAskedExample(t, "packs-of-the-camp.json"), readAskedExample(t, "list-of-the-camp.json")
	const unknownKey = "tenter: error: " + inExample + "/_tenter/policy.yaml:23: unknown key colour\n"
	const noList = inExample + "/_tenter/policy.yaml:23: /proc is a place that tenter makes for every tent"
	const packsChanged = "tenter: error: the packs were changed while tenter copied them, so run the command again\n"
	const unreadable = "gave an answer that cannot be read"
	var unknownWord struct {
		Error string `json:"error"`
	}
	content := readFile(t, filepath.Join("..", "..", "examples", "unknown-word.json"))
	if err := json.Unmarshal([]byte(content), &unknownWord); err != nil {
		t.Fatal(err)
	}
	usageOfOlder := unknownWord.Error + "\n"
	const installAll = "/stand-in, which must be from the same version as tenter, does not know what tenter asks it for: " +
		"install all of tenter's files from the same version\n"
	for _, tt := range []standInCase{
		{"refused line", listWord, list, string(list.Answers["refused at a line"]), unknownKey},
		{"no list", listWord, list, string(list.Answers["no list"]), "tenter: error: " + noList},
		{"cut off", listWord, list, string(list.Answers["cut off"]), packsChanged},
		{"not copied", listWord, list, string(list.Answers["not copied"]), packsChanged},
		{"older program", listWord, list, usageOfOlder, installAll},
		{"unknown field", listWord, list, `{"read": null, "refusal": null, "unready": null, "new": 1}`, unreadable},
		{"nothing", listWord, list, `{"read": null, "refusal": null, "unready": null}`, unreadable},
		// The stand-in copies nothing, so the pack is still missing when the list is asked for again.
		{"packs", packsWord, packs, string(packs.Answers["done"]),
			"tenter: copied the pack default to " + inExample + "/_tenter/packs/default.yaml\n" + packsChanged},
		{"packs that fail", packsWord, packs, string(packs.Answers["failed"]),
			"tenter: error: " + inExample + "/_tenter/packs/default is there without its default.yaml"},
	} {
		tt.check(t)
	}
}

// waitForState waits until the process with the number given is in one of the states, which are letters as in /proc.
// A process that is gone counts as a zombie, Z.
func waitForState(t *testing.T, number int, states string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		state := "Z"
		content, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(number), "stat"))
		if err == nil {
			// The name of the program stands in brackets before the state, and can hold any sign.
			state = string(content[bytes.LastIndexByte(content, ')')+2])
		} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ESRCH) {
			t.Fatal(err)
		}
		if strings.Contains(states, state) {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("the process %d is in the state %s; want one of %s", number, state, states)
		}
	}
}

// neverAnswer has a stand-in take the place of the program in Rust, which hangs when it is asked with word.
// It returns a function that waits until the stand-in is asked, and returns the number of its process.
func neverAnswer(t *testing.T, project *tenttest.Project, word string) (waitForChild func() int) {
	t.Helper()
	at := func(name string) string { return filepath.Join(project.Machine, name) }
	maker, started := tenttest.CopyTentMaker(t, at("maker")), at("started")
	writeProgram(t, at("stand-in"), `test "$1" = `+word+` || exec `+maker+` "$@"
		echo $$ > `+started+`.new; mv `+started+`.new `+started+`; exec sleep 1000`)
	project.MakeTentsWith(t, at("stand-in"))
	return func() int {
		t.Helper()
		waitForFile(t, started)
		number, err := strconv.Atoi(strings.TrimSpace(readFile(t, started)))
		if err := errors.Join(err, os.Remove(started)); err != nil {
			t.Fatal(err)
		}
		return number
	}
}

func TestTenterAndTheProgramInRustStopAndEndTogether(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "")
	removeDefaultPack(t, project)
	waitForChild := neverAnswer(t, project, packsWord)

	const refused, cameFirst = "exit status 125", "tenter: error: the program was not started, since a signal came first: "
	for _, tt := range []struct {
		name    string
		signal  syscall.Signal
		toChild bool
		// end is how tenter run ends, and said is part of what it says.
		end, said string
	}{
		{"TERM", syscall.SIGTERM, false, refused, cameFirst + "terminated\n"},
		{"KILL", syscall.SIGKILL, false, "signal: killed", ""},
		// Ctrl-C comes to both, and can end the program first.
		{"INT that has come only to the program", syscall.SIGINT, true, refused, cameFirst + "interrupt\n"},
	} {
		run := project.Command("run", "true")
		var said bytes.Buffer
		run.Stdout, run.Stderr = &said, &said
		if err := run.Start(); err != nil {
			t.Fatal(err)
		}
		child := waitForChild()
		// Nobody else may copy packs, or ask for a list, while the question is open.
		other := project.Command("run", "true")
		if err := other.Start(); err != nil {
			t.Fatal(err)
		}
		waitForBlockedProcess(t, other.Process.Pid)
		target := run.Process.Pid
		if tt.toChild {
			target = child
		}
		if err := syscall.Kill(target, tt.signal); err != nil {
			t.Error(err)
		}
		_ = run.Wait()
		if got := run.ProcessState.String(); got != tt.end || !strings.Contains(said.String(), tt.said) {
			t.Errorf("%s: tenter run ended with %q and said %q; want %q and %q", tt.name, got, said.String(), tt.end, tt.said)
		}
		waitForState(t, child, "Z")

		child = waitForChild()
		if err := other.Process.Kill(); err != nil {
			t.Error(err)
		}
		_ = other.Wait()
		waitForState(t, child, "Z")
	}

	terminal := tenttest.NewTerminal(t, 40, 100)
	command := project.Command("run", "true")
	shell := exec.Command("sh", "-c", "exec "+plainBash)
	shell.Dir, shell.Env = command.Dir, append(command.Env, "TENTER="+strings.Join(command.Args, " "))
	terminal.Start(t, shell)
	terminal.Type(t, "$TENTER\r")
	child := waitForChild()
	terminal.Type(t, "\x1a")
	terminal.WaitFor(t, "Stopped")
	waitForState(t, child, "T")
	terminal.WaitFor(t, "$ ")
	terminal.Type(t, "fg\r")
	waitForState(t, child, "S")
	terminal.Type(t, "\x03")
	waitForState(t, child, "Z")
	terminal.WaitFor(t, "$ ")
	terminal.Type(t, "echo code $?\r")
	terminal.WaitFor(t, "code 125")
}

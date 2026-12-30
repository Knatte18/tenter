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
	pathWord  = "path-of-the-camp"
	packsWord = "bring-packs-up-to-date"
	listWord  = "finished-list"
)

// inExample is the folder of the project in the examples.
const inExample = "/home/me/Code/webshop"

// policyInExample is the content of the policy that the path is settled from in the examples.
const policyInExample = "read: [.]\npath: ..\npacks: [git, default, git]"

// standInCase is an answer that a stand-in for the program in Rust gives, and what tenter makes of it.
type standInCase struct {
	name, word string
	// command is the command of tenter that asks.
	command string
	example askedExample
	// answer is a failure of the stand-in when it starts as an error of tenter does.
	answer string
	// said is part of what tenter says, where PROJECT stands for the folder of the project.
	said string
	code int
}

// check runs the command with the stand-in, and compares what is asked with the example.
func (tt standInCase) check(t *testing.T) {
	t.Helper()
	project := tenttest.NewProject(t)
	policy := "path: ..\nwrite: [.]"
	if tt.word == packsWord {
		policy += "\npacks: [go, claude, own]"
		project.Write(t, "_tenter/packs/own.yaml", "read: [/usr/share/dict]")
	}
	project.Write(t, "_tenter/policy.yaml", policy)
	at := func(name string) string { return filepath.Join(project.Machine, name) }
	maker, standIn := tenttest.CopyTentMaker(t, at("maker")), at("stand-in")
	writeProgram(t, standIn, `test "$1" = `+tt.word+` || exec `+maker+` "$@"
		cd `+project.Machine+`
		echo "$*" > arguments; readlink "/proc/$$/fd/$2" > lock; cat > question
		if grep -q "^tenter: error: " answer; then cat answer >&2; exit 125; fi
		cat answer`)
	answer := strings.ReplaceAll(tt.answer, `"`+inBase64(inExample)+`"`, `"`+inBase64(project.Folder)+`"`)
	answer = strings.ReplaceAll(answer, `"`+inBase64(policyInExample)+`"`, `"`+inBase64(policy)+`"`)
	// An answer about a list holds the policy as it is, and one with no list has a line added to it.
	for _, added := range []string{"", "exclude: [/proc]\n"} {
		answer = strings.ReplaceAll(answer, `"`+inBase64(tt.example.Policy+added)+`"`, `"`+inBase64(policy)+`"`)
	}
	if err := os.WriteFile(at("answer"), []byte(answer), 0o600); err != nil {
		t.Fatal(err)
	}
	// Only tenter up needs no camp that is already started.
	if tt.word == listWord && !strings.HasPrefix(tt.command, "up") {
		project.MustRun(t, "up")
	}
	project.MakeTentsWith(t, standIn)

	said, code := project.Tenter(t, strings.Fields(tt.command)...)
	if want := strings.ReplaceAll(tt.said, "PROJECT", project.Folder); code != tt.code || !strings.Contains(said, want) {
		t.Errorf("%s: tenter %s ended with %d and said %q; want %d and %q", tt.name, tt.command, code, said, tt.code, want)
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

// checkListQuestion compares a question for the finished list with the example and with what the command gives.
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
	isRun := strings.HasPrefix(tt.command, "run")
	for field, want := range map[string]string{
		"tenter_folder":  `"` + inBase64(project.Folder+"/_tenter") + `"`,
		"project_folder": `"` + inBase64(project.Folder) + `"`,
		"start_folder":   `"` + inBase64(project.Folder) + `"`,
		"only_write":     "null",
		"with_uncopied":  strconv.FormatBool(!isRun),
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
	if hasKey := string(asked["false_key"]) != "null"; hasKey != isRun {
		t.Errorf("%s: the question has a false key: %t; want %t", tt.name, hasKey, isRun)
	}
}

func TestTenterDoesWhatTheProgramInRustAnswers(t *testing.T) {
	t.Parallel()
	path, packs := readAskedExample(t, "path-of-the-camp.json"), readAskedExample(t, "packs-of-the-camp.json")
	list := readAskedExample(t, "list-of-the-camp.json")
	const up, run = "up --yes", "run true"
	const unknownKey = "tenter: error: " + inExample + "/_tenter/policy.yaml:23: unknown key colour\n"
	const noList = inExample + "/_tenter/policy.yaml:23: /proc is a place that tenter makes for every tent"
	const packsChanged = "tenter: error: the packs were changed while tenter copied them, so run the command again\n"
	refusedLine, refusedList := string(list.Answers["refused at a line"]), string(list.Answers["no list"])
	cutOff := string(list.Answers["cut off"])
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
		{"refused line in run", listWord, run, list, refusedLine, unknownKey, 125},
		{"refused line in up", listWord, up, list, refusedLine, unknownKey, 125},
		{"no list for run", listWord, run, list, refusedList, "tenter: error: " + noList, 125},
		{"no list for up", listWord, up, list, refusedList, "tenter: warning: tenter has not tried whether " +
			"this machine can make tents, since this policy gives none here: " + noList, 0},
		{"cut off in run", listWord, run, list, cutOff, packsChanged, 125},
		{"not copied", listWord, run, list, string(list.Answers["not copied"]), packsChanged, 125},
		{"older program in up", pathWord, up, path, usageOfOlder, installAll, 125},
		{"path", pathWord, up, path, string(path.Answers["settled"]), "is started, and covers PROJECT\n", 0},
		{"another policy", pathWord, up, path,
			strings.ReplaceAll(string(path.Answers["settled"]), `"`+inBase64(policyInExample)+`"`, `"`+inBase64("path: /usr")+`"`),
			"tenter: error: " + inExample + "/_tenter/policy.yaml:2: the policy was changed while tenter up read it", 125},
		{"refused line", pathWord, up, path, string(path.Answers["refused at a line"]),
			"tenter: error: " + inExample + `/_tenter/policy.yaml:2: the variable SHOP must hold a full path, and holds web\xffshop` + "\n", 125},
		{"refused file", pathWord, up, path, string(path.Answers["refused as a whole"]),
			"tenter: error: " + inExample + "/_tenter/policy.yaml must be an ordinary file\n", 125},
		{"unknown field", pathWord, up, path, `{"settled": null, "refusal": null, "new": 1}`,
			"gave an answer that cannot be read", 125},
		{"nothing", pathWord, up, path, `{"settled": null, "refusal": null}`, "settled no path", 125},
		{"packs", packsWord, up, packs, string(packs.Answers["done"]),
			"tenter: copied the pack default to " + inExample + "/_tenter/packs/default.yaml\n" +
				"tenter: replaced the pack claude in PROJECT/_tenter/packs, which nobody had changed, with the one of this tenter\n" +
				"tenter: warning: kept the pack go, which differs from the one of this tenter: " +
				"compare " + inExample + "/_tenter/packs/go.yaml with " + inExample + "/.tenter/packs/go.yaml\n", 0},
		{"packs that fail", packsWord, up, packs, string(packs.Answers["failed"]),
			"tenter: error: " + inExample + "/_tenter/packs/default is there without its default.yaml", 125},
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
	checkEndingDuringUp(t, packsWord)
	checkEndingDuringUp(t, listWord)
}

// checkEndingDuringUp ends tenter up or the program in Rust while the program does not answer the question with word.
func checkEndingDuringUp(t *testing.T, word string) {
	t.Helper()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	waitForChild := neverAnswer(t, project, word)

	for _, tt := range []struct {
		name    string
		signal  syscall.Signal
		toChild bool
	}{
		{"TERM", syscall.SIGTERM, false},
		{"KILL", syscall.SIGKILL, false},
		// Ctrl-C comes to both, and can end the program first.
		{"INT that has come only to the program", syscall.SIGINT, true},
	} {
		up := project.Command("up")
		var said bytes.Buffer
		up.Stdout, up.Stderr = &said, &said
		if err := up.Start(); err != nil {
			t.Fatal(err)
		}
		child := waitForChild()
		// Nobody else may bring the packs up to date, or ask for a list, while the question is open.
		other := project.Command("up")
		if err := other.Start(); err != nil {
			t.Fatal(err)
		}
		waitForBlockedProcess(t, other.Process.Pid)
		target := up.Process.Pid
		if tt.toChild {
			target = child
		}
		if err := syscall.Kill(target, tt.signal); err != nil {
			t.Error(err)
		}
		_ = up.Wait()
		if status := up.ProcessState.Sys().(syscall.WaitStatus); status.Signal() != tt.signal || strings.Contains(said.String(), "error") {
			t.Errorf("%s: tenter up ended with %v and said %q; want it ended by the signal, without an error", tt.name, up.ProcessState, said.String())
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
	command := project.Command("up")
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
	terminal.WaitFor(t, "code 130")
}

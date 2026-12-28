// askrust_test.go tests what tenter up asks the program in Rust, and what it does with the answer.
// It also tests that the two stop and end together. A stand-in takes the place of the program in Rust.

package cli_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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

func TestUpChecksThePathOfTheCampWithTheProgramInRust(t *testing.T) {
	t.Parallel()
	const inExample = "/home/me/Code/webshop"
	var example struct {
		Question json.RawMessage            `json:"question"`
		Answers  map[string]json.RawMessage `json:"answers"`
	}
	content := readFile(t, filepath.Join("..", "..", "examples", "path-of-the-camp.json"))
	if err := json.Unmarshal([]byte(content), &example); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, answer string
		// said is part of what tenter says, where PROJECT stands for the folder of the project.
		said string
		code int
	}{
		{"path", string(example.Answers["settled"]), "is started, and covers PROJECT\n", 0},
		{"another path", strings.ReplaceAll(string(example.Answers["settled"]), `"`+inBase64(inExample)+`"`, `"`+inBase64("/usr")+`"`),
			"tenter: error: " + inExample + "/_tenter/policy.yaml:2: ", 125},
		{"refused line", string(example.Answers["refused at a line"]),
			"tenter: error: " + inExample + `/_tenter/policy.yaml:2: the variable SHOP must hold a full path, and holds web\xffshop` + "\n", 125},
		{"refused file", string(example.Answers["refused as a whole"]),
			"tenter: error: " + inExample + "/_tenter/policy.yaml must be an ordinary file\n", 125},
		{"unknown field", `{"settled": null, "refusal": null, "new": 1}`, "gave an answer that cannot be read", 125},
		{"nothing", `{"settled": null, "refusal": null}`, "settled no path", 125},
	} {
		project := tenttest.NewProject(t)
		project.Write(t, "_tenter/policy.yaml", "path: ..")
		at := func(name string) string { return filepath.Join(project.Machine, name) }
		maker, standIn := tenttest.CopyTentMaker(t, at("maker")), at("stand-in")
		writeProgram(t, standIn, `test "$1" != make || exec `+maker+` "$@"
			cd `+project.Machine+`
			echo "$*" > arguments; readlink "/proc/$$/fd/$2" > lock; cat > question; cat answer`)
		answer := strings.ReplaceAll(tt.answer, `"`+inBase64(inExample)+`"`, `"`+inBase64(project.Folder)+`"`)
		if err := os.WriteFile(at("answer"), []byte(answer), 0o600); err != nil {
			t.Fatal(err)
		}
		project.MakeTentsWith(t, standIn)

		said, code := project.Tenter(t, "up")
		if want := strings.ReplaceAll(tt.said, "PROJECT", project.Folder); code != tt.code || !strings.Contains(said, want) {
			t.Errorf("%s: tenter up ended with %d and said %q; want %d and %q", tt.name, code, said, tt.code, want)
		}
		if got := readFile(t, at("arguments")); got != "path-of-the-camp 3\n" {
			t.Errorf("%s: the arguments are %q; want the word and the number of the lock", tt.name, got)
		}
		if got, want := readFile(t, at("lock")), filepath.Join(project.Folder, ".tenter")+"\n"; got != want {
			t.Errorf("%s: the open file that was handed over is %q; want %q", tt.name, got, want)
		}
		var want bytes.Buffer
		if err := json.Compact(&want, example.Question); err != nil {
			t.Fatal(err)
		}
		asked := strings.ReplaceAll(want.String(), inBase64(inExample+"/_tenter"), inBase64(project.Folder+"/_tenter"))
		if got := readFile(t, at("question")); got != asked {
			t.Errorf("%s: the question is %s; want %s", tt.name, got, asked)
		}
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

func TestUpAndTheProgramInRustStopAndEndTogether(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/policy.yaml", "path: ..")
	standIn, started := filepath.Join(project.Machine, "stand-in"), filepath.Join(project.Machine, "started")
	writeProgram(t, standIn, "echo $$ > "+started+".new; mv "+started+".new "+started+"; exec sleep 1000")
	project.MakeTentsWith(t, standIn)
	// waitForChild returns the number of the program that a tenter up has just started.
	waitForChild := func() int {
		waitForFile(t, started)
		number, err := strconv.Atoi(strings.TrimSpace(readFile(t, started)))
		if err := errors.Join(err, os.Remove(started)); err != nil {
			t.Fatal(err)
		}
		return number
	}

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
		// Nobody else may bring the packs up to date while the question is open.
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

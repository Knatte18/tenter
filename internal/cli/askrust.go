// askrust.go asks the program in Rust questions, one at a time.

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/place"
)

// usageStart begins what the program in Rust says when it does not know the word it is asked with.
const usageStart = "usage: "

// endingSignals holds the signals that a terminal or a user ends a command with.
var endingSignals = []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// writtenRefusal says why a question has no other answer. Position is nil when no line is to blame.
type writtenRefusal struct {
	Position *writtenPosition `json:"position"`
	Text     form.Bytes       `json:"text"`
}

// writtenPosition is a place in a policy or a pack.
type writtenPosition struct {
	File form.Bytes `json:"file"`
	Line int        `json:"line"`
}

// read returns the position itself.
func (position writtenPosition) read() place.Position {
	return place.Position{File: string(position.File), Line: position.Line}
}

// asError returns the refusal as an error, which names the line when one is to blame.
func (refusal writtenRefusal) asError() error {
	if refusal.Position == nil {
		return errors.New(string(refusal.Text))
	}
	return refuseAt(refusal.Position.read(), string(refusal.Text))
}

// askRust starts the program in Rust with word, gives it question, and reads its answer into answer.
// The program holds lock too until it has ended.
// A signal that ends the program alone ends this process as well, as it does when it comes to both.
func (p program) askRust(word string, lock *camp.Lock, question, answer any) error {
	path, err := p.findMaker()
	if err != nil {
		return err
	}
	content, err := json.Marshal(question)
	if err != nil {
		return err
	}
	// The first of the files that are handed over gets the number after those of input, output and errors.
	command := exec.Command(path, word, "3")
	command.ExtraFiles = []*os.File{lock.File()}
	var written, said bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = bytes.NewReader(content), &written, &said
	if err := runBound(command); err != nil {
		if signal, isCutOff := endingSignalOf(err); isCutOff {
			endWith(signal)
			return fmt.Errorf("a signal came first: %v", signal)
		}
		reason := whyItFailed(said.String(), err)
		if strings.HasPrefix(reason.Error(), usageStart) {
			return doesNotFit(path, errors.New("does not know what tenter asks it for"))
		}
		// Installing again mends nothing when the machine kept the program from starting or ended it.
		var ended *exec.ExitError
		if errors.As(err, &ended) && ended.Exited() {
			return doesNotFit(path, fmt.Errorf("failed: %w", reason))
		}
		return fmt.Errorf("%s, which must be from the same version as tenter, failed: %w", path, reason)
	}
	err = json.Unmarshal(written.Bytes(), answer)
	if err == nil {
		err = form.Check(written.Bytes(), answer)
	}
	if err != nil {
		return doesNotFit(path, fmt.Errorf("gave an answer that cannot be read: %w", err))
	}
	return nil
}

// whyItFailed returns what a program wrote about its failure as an error, or how it ended when it wrote nothing.
func whyItFailed(said string, ended error) error {
	if reason := strings.TrimPrefix(strings.TrimSpace(said), "tenter: error: "); reason != "" {
		return errors.New(reason)
	}
	return ended
}

// doesNotFit returns an error that says what the program at path did wrong, and what the user can do.
// The text of did follows the name of the program in a sentence.
func doesNotFit(path string, did error) error {
	return fmt.Errorf("%s, which must be from the same version as tenter, %w: install all of tenter's files from the same version",
		path, did)
}

// runBound runs command to its end. The kernel kills it when this process ends.
func runBound(command *exec.Cmd) error {
	// The kernel kills it with the thread that started it, not with the process.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return command.Run()
}

// endingSignalOf returns the signal that ended a program, and true when err says that a user ended it with one.
func endingSignalOf(err error) (os.Signal, bool) {
	var ended *exec.ExitError
	if !errors.As(err, &ended) {
		return nil, false
	}
	status, isKnown := ended.Sys().(syscall.WaitStatus)
	if !isKnown || !status.Signaled() {
		return nil, false
	}
	return status.Signal(), slices.Contains(endingSignals, status.Signal())
}

// endWith ends this process with the signal that ended a program.
// Such a signal often comes to both, and the program can have ended before this process gets its own.
func endWith(signal os.Signal) {
	number, isKnown := signal.(syscall.Signal)
	if !isKnown {
		return
	}
	// A signal to one's own thread works before the call returns.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_ = syscall.Tgkill(syscall.Getpid(), syscall.Gettid(), number)
	// Where this process catches the signal, another goroutine tells about it and ends the process.
	const patience = 5 * time.Second
	time.Sleep(patience)
}

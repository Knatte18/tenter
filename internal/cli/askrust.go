// askrust.go asks the program in Rust questions, one at a time.

package cli

import (
	"bytes"
	"context"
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

// campPathWord is the argument that asks for the folder that a policy settles for its camp.
const campPathWord = "path-of-the-camp"

// usageStart begins what the program in Rust says when it does not know the word it is asked with.
const usageStart = "usage: "

// endingSignals holds the signals that a terminal or a user ends a command with.
var endingSignals = []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// campPathQuestion asks for the folder that a policy settles for its camp.
type campPathQuestion struct {
	TenterFolder form.Bytes `json:"tenter_folder"`
}

// campPathAnswer says what the policy settles, or why it settles nothing. Exactly one of the two is there.
type campPathAnswer struct {
	Settled *settledPath    `json:"settled"`
	Refusal *writtenRefusal `json:"refusal"`
}

// settledPath is what a policy settles for its camp.
type settledPath struct {
	// Path is the looked-up path of the folder that the camp covers, and Position the line that names it.
	Path     form.Bytes      `json:"path"`
	Position writtenPosition `json:"position"`
	// Packs holds the names of the packs in use, the default pack first and each once.
	Packs []form.Bytes `json:"packs"`
	// Policy is the content of the policy that the rest was read from.
	Policy form.Bytes `json:"policy"`
}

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

// cutOffError means that a question got no answer, since a signal that ends a command came first.
type cutOffError struct {
	signal os.Signal
}

// Error implements error.
func (e *cutOffError) Error() string {
	return "a signal came first: " + e.signal.String()
}

// askRust starts the program in Rust with word, gives it question, and reads its answer into answer.
// The program holds lock too until it has ended.
// A signal that ends the program alone ends this process as well, as it does when it comes to both.
func (p program) askRust(word string, lock *camp.Lock, question, answer any) error {
	err := p.askRustUntil(context.Background(), word, lock, question, answer)
	var cut *cutOffError
	if errors.As(err, &cut) {
		endWith(cut.signal)
	}
	return err
}

// askRustUntil starts the program in Rust with word, gives it question, and reads its answer into answer.
// It kills the program when ctx is done. The program holds lock too until it has ended.
// The program has ended when askRustUntil returns. There is no lock to hold when lock is nil.
// When a user ended the program with a signal, the error is a cutOffError.
func (p program) askRustUntil(ctx context.Context, word string, lock *camp.Lock, question, answer any) error {
	path, err := p.findMaker()
	if err != nil {
		return err
	}
	content, err := json.Marshal(question)
	if err != nil {
		return err
	}
	command := exec.CommandContext(ctx, path, word)
	if lock != nil {
		// The first of the files that are handed over gets the number after those of input, output and errors.
		command.Args = append(command.Args, "3")
		command.ExtraFiles = []*os.File{lock.File()}
	}
	var written, said bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = bytes.NewReader(content), &written, &said
	if err := runBound(command); err != nil {
		if signal, isCutOff := endingSignalOf(err); isCutOff {
			return &cutOffError{signal}
		}
		reason := whyNothingTold(said.String(), err)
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

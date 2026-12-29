// askrust.go asks the program in Rust questions, one at a time, and checks the camp's path against its answer.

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
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/policy"
)

// campPathWord is the argument that asks for the folder that a policy settles for its camp.
const campPathWord = "path-of-the-camp"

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

// settledPath is the looked-up path of the folder that a camp covers, and the line that names it.
type settledPath struct {
	Path     form.Bytes      `json:"path"`
	Position writtenPosition `json:"position"`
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
func (position writtenPosition) read() policy.Position {
	return policy.Position{File: string(position.File), Line: position.Line}
}

// asError returns the refusal as an error, which is a policy.LineError when a line is to blame.
func (refusal writtenRefusal) asError() error {
	if refusal.Position == nil {
		return errors.New(string(refusal.Text))
	}
	return refusal.Position.read().Refuse(string(refusal.Text))
}

// checkPath refuses the camp unless the program in Rust settles its path from the policy too.
// lock must be the one on .tenter, for one writer.
func (p program) checkPath(found camp.Camp, lock *camp.Lock) error {
	question := campPathQuestion{TenterFolder: form.Bytes(found.TenterFolder)}
	var answer campPathAnswer
	if err := p.askRust(campPathWord, lock, question, &answer); err != nil {
		return err
	}
	switch {
	case answer.Refusal != nil:
		return answer.Refusal.asError()
	case answer.Settled == nil:
		return errors.New("the program that reads the policy settled no path, and did not say why")
	case string(answer.Settled.Path) != found.Path:
		return answer.Settled.Position.read().Refuse(fmt.Sprintf("%s settles the path %s, and tenter %s: "+
			"the policy was changed while tenter up read it, so run tenter up again, "+
			"or the two are not from the same version, so install both from one",
			p.settings.TentMaker.Path, answer.Settled.Path, found.Path))
	}
	return nil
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
		return fmt.Errorf("%s, which must be from the same version as tenter, failed: %w", path, whyNothingTold(said.String(), err))
	}
	err = json.Unmarshal(written.Bytes(), answer)
	if err == nil {
		err = form.Check(written.Bytes(), answer)
	}
	if err != nil {
		return fmt.Errorf("%s, which must be from the same version as tenter, gave an answer that cannot be read: %w", path, err)
	}
	return nil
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

// lasting.go makes a tent that stays until it is ended, and runs one program after the other in it.

package tent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"

	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/terminal"
)

// Lasting is a tent in which several programs run, one at a time.
// Each can start no other program, and is gone before the next one starts.
type Lasting struct {
	made *tent
	// stopKilling ends the watch on Input.Ended.
	stopKilling func()
	// waitForTent waits until every process in the tent is gone.
	waitForTent func()
}

// Step is one program to run in a Lasting.
type Step struct {
	Name string
	// Path is the full path of the program in the tent.
	Path string
	// Arguments do not hold the name.
	Arguments   []string
	Environment []place.Variable
	// Folder is where the program starts.
	Folder string

	Input  io.Reader
	Output io.Writer
	Errors io.Writer
}

// MakeLasting makes a tent from input, whose Program, streams, Made, Asked and Signals do not count.
// The calling goroutine is locked to its thread until it has called End, which it must do itself.
func MakeLasting(input Input) (*Lasting, error) {
	// The kernel ends bwrap with the thread that started it.
	runtime.LockOSThread()
	for {
		made, err := makeLasting(input)
		if err == nil {
			return made, nil
		}
		if !errors.Is(err, errSocketGone) {
			runtime.UnlockOSThread()
			return nil, err
		}
	}
}

// makeLasting makes one try at the tent. The calling goroutine must be locked to its thread.
func makeLasting(input Input) (*Lasting, error) {
	made, err := begin(input)
	if err != nil {
		return nil, err
	}
	lasting := &Lasting{made: made, stopKilling: made.killWhen(input.Ended), waitForTent: func() {}}
	if err := lasting.prepare(input); err != nil {
		lasting.stop()
		return nil, err
	}
	return lasting, nil
}

// prepare waits until the tent is made, and has its first program wait for programs to run.
func (lasting *Lasting) prepare(input Input) error {
	firstProcess, err := lasting.made.waitUntilReady()
	if err != nil {
		return err
	}
	// The first process cannot have ended while the program in it waits for the start message,
	// so its number is still its own.
	if lasting.waitForTent, err = watchProcess(firstProcess); err != nil {
		lasting.waitForTent = func() {}
		return err
	}
	return lasting.made.start(inside.Start{OpenFiles: lasting.made.openFiles, SocketFolders: input.openSocketFolders(), Serves: true},
		"the first program")
}

// Run runs a program in the tent, and returns its exit code when all it wrote is passed on.
// For a program that a signal ended, the code is 128 and the number of the signal.
// After an error nothing is known of how the program went, and the tent must be ended.
func (lasting *Lasting) Run(step Step) (code int, err error) {
	streams, err := terminal.Open(terminal.Outer{})
	if err != nil {
		return 0, err
	}
	defer streams.Close()
	order := inside.Order{Path: step.Path, Arguments: append([]string{step.Name}, step.Arguments...), Folder: step.Folder}
	for _, variable := range step.Environment {
		order.Environment = append(order.Environment, variable.Name+"="+variable.Value)
	}
	err = order.Send(lasting.made.socket, [...]*os.File{streams.TheirInput, streams.TheirOutput, streams.TheirErrors})
	streams.CloseTheirs()
	if err != nil {
		return 0, fmt.Errorf("the tent ended before %s was started: %w", step.Name, err)
	}
	waitForOutput := streams.Carry(step.Input, step.Output, step.Errors)
	answer, err := inside.ReadMessage(lasting.made.socket)
	if err != nil {
		return 0, fmt.Errorf("the tent ended while %s ran in it: %w", step.Name, err)
	}
	switch answer.Kind {
	case inside.Ended:
		waitForOutput()
		return int(answer.Number), nil
	case inside.NotStarted:
		return 0, &NotStartedError{Name: step.Name, Err: syscall.Errno(answer.Number)}
	}
	return 0, fmt.Errorf("the first program in the tent said %d, and not how %s ended", answer.Kind, step.Name)
}

// End ends the tent, and returns when every process in it is gone.
func (lasting *Lasting) End() {
	lasting.stop()
	runtime.UnlockOSThread()
}

// stop does the work of End, but keeps the goroutine locked to its thread.
func (lasting *Lasting) stop() {
	lasting.stopKilling()
	lasting.made.end()
	lasting.waitForTent()
}

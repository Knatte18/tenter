// pipes.go carries what a git in the room for questions reads and writes, so that it holds no file from outside.

package door

import (
	"errors"
	"io"
	"os"
	"sync"

	"github.com/Knatte18/tenter/internal/handover"
)

// pipes holds both ends of the pipes for the input, the output and the errors of one git.
type pipes struct {
	// theirs are the ends for git.
	theirs handover.OrderFiles
	// input, output and errors are the ends of the guard.
	input, output, errors *os.File
}

// openPipes opens the pipes for one git.
func openPipes() (*pipes, error) {
	opened := &pipes{}
	var inputErr, outputErr, errorsErr error
	opened.theirs[0], opened.input, inputErr = os.Pipe()
	opened.output, opened.theirs[1], outputErr = os.Pipe()
	opened.errors, opened.theirs[2], errorsErr = os.Pipe()
	if err := errors.Join(inputErr, outputErr, errorsErr); err != nil {
		opened.close()
		opened.closeTheirs()
		return nil, err
	}
	return opened, nil
}

// carry begins to copy what is read from input to git, and what git writes to output and errorsOutput.
// The function it returns waits until all output is written, and must be called when git has ended.
// Input may still be waited for then.
func (opened *pipes) carry(input io.Reader, output, errorsOutput io.Writer) (waitForOutput func()) {
	go func() {
		// Git may end or close its input before it has read all, and that is no fault.
		_, _ = io.Copy(opened.input, input)
		opened.input.Close()
	}()
	var outputs sync.WaitGroup
	outputs.Go(func() { _, _ = io.Copy(output, opened.output) })
	outputs.Go(func() { _, _ = io.Copy(errorsOutput, opened.errors) })
	return outputs.Wait
}

// close closes the ends of the guard.
func (opened *pipes) close() {
	opened.input.Close()
	opened.output.Close()
	opened.errors.Close()
}

// closeTheirs closes the ends for git in this process.
func (opened *pipes) closeTheirs() {
	for _, file := range opened.theirs {
		file.Close()
	}
}

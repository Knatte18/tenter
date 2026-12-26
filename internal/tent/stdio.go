// stdio.go carries input, output and errors through three pipes, so that the program never holds a file from outside.

package tent

import (
	"errors"
	"io"
	"os"
	"sync"
)

// streams holds both ends of the three pipes.
type streams struct {
	input, output, errors                *os.File
	theirInput, theirOutput, theirErrors *os.File
}

// openStreams opens the three pipes.
func openStreams() (*streams, error) {
	opened := &streams{}
	var inputErr, outputErr, errorsErr error
	opened.theirInput, opened.input, inputErr = os.Pipe()
	opened.output, opened.theirOutput, outputErr = os.Pipe()
	opened.errors, opened.theirErrors, errorsErr = os.Pipe()
	if err := errors.Join(inputErr, outputErr, errorsErr); err != nil {
		opened.closeOurs()
		opened.closeTheirs()
		return nil, err
	}
	return opened, nil
}

// copy carries what is read from input to the program, and what the program writes to output and errors.
// The function it returns waits until all output is written, and must be called when the tent has ended.
// Input may still be waited for then.
func (opened *streams) copy(input io.Reader, output, errors io.Writer) (waitForOutput func()) {
	go func() {
		// The program may end or close its input before it has read all, and that is no fault.
		_, _ = io.Copy(opened.input, input)
		opened.input.Close()
	}()
	var outputs sync.WaitGroup
	carry := func(to io.Writer, from *os.File) {
		// When the reader outside is gone, closing the pipe tells the program so at its next write.
		defer from.Close()
		_, _ = io.Copy(to, from)
	}
	outputs.Go(func() { carry(output, opened.output) })
	outputs.Go(func() { carry(errors, opened.errors) })
	return outputs.Wait
}

// closeOurs closes the ends that tenter uses.
func (opened *streams) closeOurs() {
	opened.input.Close()
	opened.output.Close()
	opened.errors.Close()
}

// closeTheirs closes the ends that the program uses.
func (opened *streams) closeTheirs() {
	opened.theirInput.Close()
	opened.theirOutput.Close()
	opened.theirErrors.Close()
}

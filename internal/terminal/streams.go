// streams.go holds the ends of a program's terminal or pipes, and copies between them and the outside.

package terminal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/term"
)

const (
	// chunk is how many bytes are read at once.
	chunk = 32 << 10
	// mostWaiting is more reads than it takes to empty a terminal that nobody writes to any more.
	mostWaiting = 64
)

// Streams holds both ends of what a program reads and writes through.
// The outer terminal is taken and given back by one goroutine at a time.
type Streams struct {
	// TheirInput, TheirOutput and TheirErrors are the ends for the program, and can be one and the same file.
	TheirInput, TheirOutput, TheirErrors *os.File

	outer Outer
	// input and output are the same file when the program has a terminal.
	input, output *os.File
	// errors is nil when errors come with output.
	errors *os.File

	// before holds the settings the outer terminal had, and is nil while this process has not changed them.
	before *term.State
	// stopTyping ends the reading of the outer terminal, and is nil while nothing reads it.
	stopTyping func()
	// typing is held by the one goroutine that may read the outer terminal.
	typing sync.Mutex
	// hasInputEnded is guarded by typing.
	hasInputEnded bool

	// carrying guards the copying of one chunk from the program's terminal.
	carrying sync.Mutex
	buffer   []byte
	screen   io.Writer
}

// Open opens a terminal for a program when outer has both input and output, and three pipes otherwise.
// Errors go through a pipe of their own unless they are a terminal too.
func Open(outer Outer) (*Streams, error) {
	opened := &Streams{outer: outer}
	var inputErr, outputErr, errorsErr error
	if outer.output != nil {
		opened.buffer = make([]byte, chunk)
		opened.output, opened.TheirOutput, outputErr = outer.openInner()
		opened.input, opened.TheirInput = opened.output, opened.TheirOutput
	} else {
		opened.TheirInput, opened.input, inputErr = os.Pipe()
		opened.output, opened.TheirOutput, outputErr = os.Pipe()
	}
	if outer.takesErrors {
		opened.TheirErrors = opened.TheirOutput
	} else {
		opened.errors, opened.TheirErrors, errorsErr = os.Pipe()
	}
	if err := errors.Join(inputErr, outputErr, errorsErr); err != nil {
		opened.Close()
		opened.CloseTheirs()
		return nil, err
	}
	return opened, nil
}

// openInner opens both sides of a new terminal that looks like the outer one.
func (outer Outer) openInner() (ours, theirs *os.File, err error) {
	ours, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			ours.Close()
		}
	}()
	var locked, number int32
	if err := control(ours, syscall.TIOCSPTLCK, unsafe.Pointer(&locked)); err != nil {
		return nil, nil, err
	}
	if err := control(ours, syscall.TIOCGPTN, unsafe.Pointer(&number)); err != nil {
		return nil, nil, err
	}
	theirs, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	// In the background, the outer settings are those of another program. The size is the window's.
	var settingsErr error
	if outer.isInForeground() {
		settingsErr = outer.copySettings(theirs)
	}
	if err := errors.Join(settingsErr, outer.copySize(theirs)); err != nil {
		theirs.Close()
		return nil, nil, err
	}
	return ours, theirs, nil
}

// Carry begins to copy what the program writes to output and errors, and what is read from input to the program.
// Input that is a terminal is read only while that terminal is taken.
// The function it returns waits until all output is written, and must be called when the program has ended.
// Input may still be waited for then.
func (s *Streams) Carry(input io.Reader, output, errors io.Writer) (waitForOutput func()) {
	if s.outer.input == nil {
		go func() {
			// The program may end or close its input before it has read all, and that is no fault.
			_, _ = io.Copy(s.input, input)
			s.input.Close()
		}()
	}
	var outputs sync.WaitGroup
	carry := func(to io.Writer, from *os.File) {
		// When the reader outside is gone, closing the pipe tells the program so at its next write.
		defer from.Close()
		_, _ = io.Copy(to, from)
	}
	if s.outer.output != nil {
		s.screen = output
		outputs.Go(s.carryScreen)
	} else {
		outputs.Go(func() { carry(output, s.output) })
	}
	if s.errors != nil {
		outputs.Go(func() { carry(errors, s.errors) })
	}
	return outputs.Wait
}

// carryScreen copies what the program writes to its terminal, until nobody holds the program's side.
func (s *Streams) carryScreen() {
	defer s.output.Close()
	connection, err := s.output.SyscallConn()
	if err != nil {
		return
	}
	_ = connection.Read(func(number uintptr) (isDone bool) {
		for {
			if isEmpty, err := s.carryChunk(number); err != nil {
				return !isEmpty
			}
		}
	})
}

// carryChunk copies what the program's terminal, open as number, has ready.
// It reports whether that terminal had nothing ready, which comes with an error.
// An error from the writing outside never counts as that.
func (s *Streams) carryChunk(number uintptr) (isEmpty bool, err error) {
	s.carrying.Lock()
	defer s.carrying.Unlock()
	count, err := syscall.Read(int(number), s.buffer)
	if errors.Is(err, syscall.EINTR) {
		return false, nil
	} else if err != nil {
		return errors.Is(err, syscall.EAGAIN), err
	}
	if count == 0 {
		return false, io.EOF
	}
	_, err = s.screen.Write(s.buffer[:count])
	return false, err
}

// TakeTerminal lets the program have the outer terminal, if there is one and this process is in the foreground there.
// It must be called again when this process has been continued, since either can have changed.
// Output must be carried already.
func (s *Streams) TakeTerminal() {
	if s.outer.input == nil {
		return
	}
	s.stopReading()
	if !s.outer.isInForeground() {
		// Whoever has the terminal now has given it settings of its own.
		s.before = nil
		return
	}
	if s.outer.output != nil {
		// This fails only when the terminal is gone, and then there is nothing to take.
		if before, err := term.MakeRaw(int(s.outer.input.Fd())); err == nil && s.before == nil {
			s.before = before
		}
		s.FollowSize()
	}
	s.startReading()
}

// GiveTerminalBack ends the reading of the outer terminal, and gives it the settings that it had when it was taken.
// What the program has written to its terminal is copied first.
// It reports whether the settings had been changed, so that no key made a signal outside.
func (s *Streams) GiveTerminalBack() (wasChanged bool) {
	s.stopReading()
	if s.before == nil {
		return false
	}
	if connection, err := s.output.SyscallConn(); err == nil {
		// It fails when the output has ended, and then all is copied.
		_ = connection.Control(func(number uintptr) {
			for range mostWaiting {
				if _, err := s.carryChunk(number); err != nil {
					return
				}
			}
		})
	}
	if s.outer.isInForeground() {
		// This fails only when the terminal is gone.
		_ = term.Restore(int(s.outer.input.Fd()), s.before)
	}
	s.before = nil
	return true
}

// FollowSize gives the program's terminal the size of the outer window, if the program has the outer terminal.
func (s *Streams) FollowSize() {
	if s.before != nil {
		// This fails only when one of the terminals is gone.
		_ = s.outer.copySize(s.output)
	}
}

// startReading begins to copy what is typed in the outer terminal to the program.
func (s *Streams) startReading() {
	// Unlike the input this process was given, an open file of its own can be closed to end a read.
	keys, err := os.OpenFile("/dev/tty", os.O_RDONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		// The terminal is gone, so nothing can be typed.
		return
	}
	s.stopTyping = func() { keys.Close() }
	go func() {
		// An earlier reader can still wait for the program to take what it read.
		s.typing.Lock()
		defer s.typing.Unlock()
		if !s.hasInputEnded {
			s.hasInputEnded = s.carryKeys(keys)
		}
	}()
}

// stopReading leaves what is typed from now on to other programs.
func (s *Streams) stopReading() {
	if s.stopTyping != nil {
		s.stopTyping()
		s.stopTyping = nil
	}
}

// carryKeys copies from keys to the program until keys is closed here or one of the two takes no more.
// It reports whether the input has ended for good.
func (s *Streams) carryKeys(keys *os.File) (hasEnded bool) {
	buffer := make([]byte, chunk)
	for {
		count, err := keys.Read(buffer)
		if count > 0 {
			if _, err := s.input.Write(buffer[:count]); err != nil {
				return true
			}
		}
		if errors.Is(err, os.ErrClosed) {
			return false
		} else if err != nil {
			// For a program with a terminal this is a hangup, as the outer terminal has had one.
			s.input.Close()
			return true
		}
	}
}

// ReadErrors returns what the program's side has written to errors.
// It waits until nobody holds that side, and must not be called once output is carried.
func (s *Streams) ReadErrors() (string, error) {
	from := s.errors
	if from == nil {
		from = s.output
	}
	written, err := io.ReadAll(from)
	// A terminal answers with EIO when nobody holds its other side.
	if err != nil && !errors.Is(err, syscall.EIO) {
		return "", err
	}
	return strings.ReplaceAll(string(written), "\r\n", "\n"), nil
}

// Close closes the ends that are not the program's.
func (s *Streams) Close() {
	s.input.Close()
	s.output.Close()
	s.errors.Close()
}

// CloseTheirs closes the ends for the program in this process.
func (s *Streams) CloseTheirs() {
	s.TheirInput.Close()
	s.TheirOutput.Close()
	s.TheirErrors.Close()
}

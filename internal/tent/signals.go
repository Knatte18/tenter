// signals.go passes signals on to the program, and lets this process stop and go on with it.

package tent

import (
	"os"
	"sync"
	"syscall"

	"github.com/Knatte18/tenter/internal/inside"
)

// SignalError means that a signal ended the run before the program was started.
type SignalError struct {
	Signal os.Signal
}

// Error implements error.
func (e *SignalError) Error() string {
	return "the program was not started, since a signal came first: " + e.Signal.String()
}

// endOnSignal stops the tent when a signal comes that would end a program.
// The function it returns ends that, and gives a SignalError when such a signal has come.
// It may be called several times, and gives the same each time.
func (made *tent) endOnSignal(input Input) (stop func() error) {
	stopped, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case got := <-input.Signals:
				switch got {
				case syscall.SIGTSTP:
					input.Stop(false)
				case syscall.SIGCONT, syscall.SIGWINCH:
				default:
					_ = made.bwrap.Process.Kill()
					ended <- &SignalError{Signal: got}
					return
				}
			case <-stopped:
				ended <- nil
				return
			}
		}
	}()
	return sync.OnceValue(func() error {
		close(stopped)
		return <-ended
	})
}

// waitUntilEnded returns the exit code that the first program says the program ended with.
// Until then it passes signals on, and stops this process when the program has stopped.
// The code is not known when the first program ends without saying it.
func (made *tent) waitUntilEnded(input Input) (code int, isKnown bool) {
	messages := make(chan inside.Message)
	go func() {
		defer close(messages)
		for {
			message, err := inside.ReadMessage(made.socket)
			if err != nil {
				return
			}
			messages <- message
			if message.Kind == inside.Ended {
				return
			}
		}
	}()
	for {
		select {
		case got := <-input.Signals:
			switch got {
			case syscall.SIGWINCH:
				made.streams.FollowSize()
				continue
			case syscall.SIGCONT:
				made.streams.TakeTerminal()
			}
			made.signalProgram(got)
			if got == syscall.SIGHUP {
				// A process that is stopped acts on no hangup, and once the shell outside is gone, nothing continues it.
				made.signalProgram(syscall.SIGCONT)
			}
		case message, isOpen := <-messages:
			if !isOpen {
				return 0, false
			}
			// Every other message is ignored, since an agent can have sent it.
			switch message.Kind {
			case inside.Ended:
				return int(message.Number & 0xff), true
			case inside.Stopped:
				made.stopHere(input)
				made.signalProgram(syscall.SIGCONT)
			}
		}
	}
}

// waitForOutput calls wait, which waits until all output is written, and lets this process be stopped meanwhile.
// Any other signal is dropped, since the program it was for has ended.
func (made *tent) waitForOutput(input Input, wait func()) {
	written := make(chan struct{})
	go func() {
		defer close(written)
		wait()
	}()
	for {
		select {
		case got := <-input.Signals:
			if got == syscall.SIGTSTP {
				made.stopHere(input)
			}
		case <-written:
			return
		}
	}
}

// stopHere stops this process, without the outer terminal, and returns when it has been continued.
func (made *tent) stopHere(input Input) {
	input.Stop(made.streams.GiveTerminalBack())
	made.streams.TakeTerminal()
}

// signalProgram has the first program signal the program's process group.
func (made *tent) signalProgram(signal os.Signal) {
	// When this fails, the first program has ended, and the program with it.
	_ = inside.SendSignal(made.socket, signal.(syscall.Signal))
}

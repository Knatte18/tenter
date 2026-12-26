// signals.go catches the signals that tenter run gets for its program, and stops tenter run itself.

package cli

import (
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/Knatte18/tenter/internal/tent"
)

// passedOn holds the signals that are for the program, and those that say that the outer terminal may have changed.
var passedOn = []os.Signal{
	syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGTSTP,
	syscall.SIGCONT, syscall.SIGWINCH,
}

// catchSignals catches the signals for the program from now on.
// Until the function it returns is called, a signal that would end a program ends this process as a refusal.
// That function gives the signals to its caller, and may be called once.
func (p program) catchSignals() (handOver func() <-chan os.Signal) {
	const mostWaiting = 32
	signals := make(chan os.Signal, mostWaiting)
	for _, one := range passedOn {
		// What nohup or a shell has made this process ignore is not for the program either.
		// Of the signals that would end a program, only HUP and INT can show that.
		// The Go runtime replaces an ignore of the others as it starts.
		if !isIgnored(one) {
			signal.Notify(signals, one)
		}
	}
	asked, isHandedOver := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(isHandedOver)
		for {
			select {
			case got := <-signals:
				switch got {
				case syscall.SIGTSTP:
					stopSelf(false)
				case syscall.SIGCONT, syscall.SIGWINCH:
				default:
					// What runs now, such as waiting for a lock, cannot be told to end.
					p.say("error: ", (&tent.SignalError{Signal: got}).Error())
					os.Exit(exitRefused)
				}
			case <-asked:
				return
			}
		}
	}()
	return func() <-chan os.Signal {
		close(asked)
		<-isHandedOver
		return signals
	}
}

// signalAction is struct sigaction as the kernel has it.
type signalAction struct {
	handler  uintptr
	flags    uint64
	restorer uintptr
	mask     uint64
}

// ignoring is the action SIG_IGN. The zero value of signalAction is the default one.
var ignoring = signalAction{handler: 1}

// isIgnored reports whether this process ignores a signal.
func isIgnored(one os.Signal) bool {
	// Package signal never reports an inherited ignore of SIGTSTP, so the kernel is asked.
	if one != syscall.SIGTSTP {
		return signal.Ignored(one)
	}
	var action signalAction
	_, _, errno := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(syscall.SIGTSTP),
		0, uintptr(unsafe.Pointer(&action)), unsafe.Sizeof(action.mask), 0, 0)
	if errno != 0 {
		panic(errno)
	}
	return action.handler == ignoring.handler
}

// setAction sets what a signal does to this process, and returns what it did.
func setAction(signal syscall.Signal, action signalAction) (before signalAction) {
	// Package signal cannot do this: once it has caught SIGTSTP, it never gives back the default action.
	_, _, errno := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(signal),
		uintptr(unsafe.Pointer(&action)), uintptr(unsafe.Pointer(&before)), unsafe.Sizeof(action.mask), 0, 0)
	if errno != 0 {
		panic(errno)
	}
	return before
}

// stopSelf stops this process as SIGTSTP does, and returns when it has been continued.
// With wholeGroup it first stops the rest of the process group, as the key Ctrl-Z does.
// It returns at once when nobody could continue the process, since the kernel does not stop it then.
func stopSelf(wholeGroup bool) {
	// A signal to one's own thread works before the call returns.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	stopAction := setAction(syscall.SIGTSTP, ignoring)
	if wholeGroup {
		// This process is always in its own group, so there is someone to signal.
		_ = syscall.Kill(0, syscall.SIGTSTP)
	}
	setAction(syscall.SIGTSTP, signalAction{})
	// The signal that continues this process must not be passed on later, when the program may have stopped again.
	continueAction := setAction(syscall.SIGCONT, signalAction{})
	_ = syscall.Tgkill(syscall.Getpid(), syscall.Gettid(), syscall.SIGTSTP)
	setAction(syscall.SIGCONT, continueAction)
	setAction(syscall.SIGTSTP, stopAction)
}

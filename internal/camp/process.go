// process.go holds on to a process, asks it to end and waits for that.
// A process that is held is never taken for another one that gets the same number.

package camp

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// process is a hold on a process, which never leads to another one that gets the same number.
// A nil process is one that has ended.
type process struct {
	file int
}

// holdProcess holds the process with the number given, and returns nil when there is none.
func holdProcess(number int) (*process, error) {
	file, err := unix.PidfdOpen(number, 0)
	// The kernel refuses the number of a thread that does not lead its process, with ENOENT or, on some kernels, EINVAL.
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EINVAL) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("hold process %d: %w", number, err)
	}
	return &process{file: file}, nil
}

// holdStarted holds the process with the number given that started at the time given, in the kernel's clock ticks.
// It returns nil when there is none, also for the number 0.
func holdStarted(number int, start uint64) (*process, error) {
	if number == 0 {
		return nil, nil
	}
	held, err := holdProcess(number)
	if err != nil || held == nil {
		return nil, err
	}
	// Another process can have got the number, and it then has another start time.
	started, err := StartTime(number)
	if err == nil && started == start {
		return held, nil
	}
	held.release()
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return nil, nil
	}
	return nil, err
}

// askToEnd asks the process to end, also when it is stopped.
func (held *process) askToEnd() error {
	// The signal to go on comes last, since a process that is stopped acts on no other.
	return errors.Join(held.signal(syscall.SIGTERM), held.signal(syscall.SIGCONT))
}

// signal sends a signal to the process, unless it has ended.
func (held *process) signal(signal syscall.Signal) error {
	if held == nil {
		return nil
	}
	if err := unix.PidfdSendSignal(held.file, signal, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("signal a process of the camp: %w", err)
	}
	return nil
}

// waitForEnd waits until the process has ended, for as long as wait, and reports whether it has.
func (held *process) waitForEnd(wait time.Duration) (bool, error) {
	if held == nil {
		return true, nil
	}
	deadline := time.Now().Add(wait)
	for {
		milliseconds := int(max(0, time.Until(deadline)).Milliseconds())
		// The open process can be read when it has ended.
		count, err := unix.Poll([]unix.PollFd{{Fd: int32(held.file), Events: unix.POLLIN}}, milliseconds)
		if errors.Is(err, unix.EINTR) {
			continue
		} else if err != nil {
			return false, fmt.Errorf("wait for a process of the camp: %w", err)
		}
		return count > 0, nil
	}
}

// release lets go of the process.
func (held *process) release() {
	if held != nil {
		unix.Close(held.file)
	}
}

// stop.go stops the live tents of a camp that is stopping, first by asking and then by force.
// It holds on to each process before it signals it, so that a number that was given to another process is never hit.

package camp

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// forEver is a wait without an end.
const forEver time.Duration = -1

// StopTents ends every tent of the camp of tenterFolder, and returns when their processes are gone.
// It does nothing for a camp that is not stopping.
// Each program is asked to end, and has the time askedWait for it.
// What is left is killed, and the process that made the tent then has the time killedWait to end by itself.
func (camps Camps) StopTents(tenterFolder string, askedWait, killedWait time.Duration) error {
	ending, err := camps.holdTents(tenterFolder)
	defer func() {
		for _, tent := range ending {
			tent.maker.release()
			tent.first.release()
		}
	}()
	if err != nil {
		return err
	}
	for _, tent := range ending {
		if err := tent.maker.askToEnd(); err != nil {
			return err
		}
	}
	left, err := waitForMakers(ending, askedWait)
	if err != nil {
		return err
	}
	for _, tent := range left {
		if err := tent.holdFirst(); err != nil {
			return err
		}
		if err := tent.first.signal(syscall.SIGKILL); err != nil {
			return err
		}
	}
	if left, err = waitForMakers(left, killedWait); err != nil {
		return err
	}
	for _, tent := range left {
		if err := tent.maker.signal(syscall.SIGKILL); err != nil {
			return err
		}
	}
	for _, tent := range ending {
		if err := tent.waitUntilGone(); err != nil {
			return err
		}
	}
	return nil
}

// endingTent is a tent that is being stopped.
type endingTent struct {
	recordedTent
	// maker is the process that made the tent, and nil when it has ended.
	maker *process
	// first is the tent's first process, and nil until it is held and when it has ended.
	first *process
}

// holdTents returns the tents of the camp of tenterFolder, with the process that made each held.
// It returns none when the camp is gone or is not stopping.
func (camps Camps) holdTents(tenterFolder string) ([]*endingTent, error) {
	lock, err := camps.lock()
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	folder := camps.folderOf(tenterFolder)
	camp, err := readRecord(folder)
	if errors.Is(err, fs.ErrNotExist) || err == nil && camp.State != Stopping {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	recorded, err := readableTents(folder)
	if err != nil {
		return nil, err
	}
	var held []*endingTent
	for _, one := range recorded {
		tent := &endingTent{recordedTent: one}
		held = append(held, tent)
		if !one.isLive {
			continue
		}
		if tent.maker, err = holdProcess(one.tent.ProcessID); err != nil {
			return held, err
		}
		// Another process can have got the number before it was held, but then the lock is free.
		isLive, err := isLocked(filepath.Join(one.folder, lockFile))
		if err != nil {
			return held, err
		}
		if !isLive {
			tent.maker.release()
			tent.maker = nil
		}
	}
	return held, nil
}

// waitForMakers waits until the maker of every tent has ended, for as long as wait, and returns the tents that are left.
func waitForMakers(tents []*endingTent, wait time.Duration) ([]*endingTent, error) {
	deadline := time.Now().Add(wait)
	var left []*endingTent
	for _, tent := range tents {
		hasEnded, err := tent.maker.waitForEnd(max(0, time.Until(deadline)))
		if err != nil {
			return nil, err
		}
		if !hasEnded {
			left = append(left, tent)
		}
	}
	return left, nil
}

// holdFirst holds the tent's first process, when it is known and has not ended.
func (tent *endingTent) holdFirst() error {
	if tent.first != nil {
		return nil
	}
	// The maker writes the number when the tent is made, which can be after the tent was asked to end.
	// The file is gone when the maker has ended in an ordinary way, and the first process ended before it.
	if read, err := readTent(tent.folder); err == nil {
		tent.tent = read
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	held, err := holdStarted(tent.tent.FirstProcess, tent.tent.FirstProcessStart)
	tent.first = held
	return err
}

// waitUntilGone waits until the maker and the first process of the tent have ended.
func (tent *endingTent) waitUntilGone() error {
	if _, err := tent.maker.waitForEnd(forEver); err != nil {
		return err
	}
	if err := tent.holdFirst(); err != nil {
		return err
	}
	_, err := tent.first.waitForEnd(forEver)
	return err
}

// KillStarted kills the process with the number given that started at the time given, and returns when it is gone.
// wait is the longest that it waits for that.
// It does nothing when that process has ended, also when another one has got its number, and nothing for the number 0.
func KillStarted(number int, start uint64, wait time.Duration) error {
	held, err := holdStarted(number, start)
	if err != nil {
		return err
	}
	defer held.release()
	if err := held.signal(syscall.SIGKILL); err != nil {
		return err
	}
	hasEnded, err := held.waitForEnd(wait)
	if err == nil && !hasEnded {
		err = fmt.Errorf("process %d was killed, and has not ended after %s", number, wait)
	}
	return err
}

// KillFirstProcess kills the first process that another program wrote in the folder of its tent.
// It returns when that is gone, and waits for it no longer than wait.
// It does nothing when that program wrote none, and it must have ended.
func KillFirstProcess(folder string, wait time.Duration) error {
	var first firstProcessRecord
	if err := readFirstProcess(folder, &first); err != nil {
		return err
	}
	return KillStarted(first.FirstProcess, first.FirstProcessStart, wait)
}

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
		milliseconds := -1
		if wait != forEver {
			milliseconds = int(max(0, time.Until(deadline)).Milliseconds())
		}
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

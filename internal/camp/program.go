// program.go keeps track of the camp daemon, which a camp has in the background, and stops it.
// The daemon holds a lock in the camp's folder for as long as it lives, and its process id lies beside the lock.
// A program that the daemon starts with the lock holds it too, until it ends.

package camp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	programLockFile = "program.lock"
	programFile     = "program.json"
	// programVersion is the form of the record of a camp daemon.
	programVersion = 1
)

// CrashedError means that the camp is started and has no daemon.
type CrashedError struct {
	Camp Camp
}

// Error implements error.
func (e *CrashedError) Error() string {
	return fmt.Sprintf("the camp of %s has crashed", e.Camp.TenterFolder)
}

// programRecord is the form of a camp daemon in its file.
type programRecord struct {
	Version   int `json:"version"`
	ProcessID int `json:"process_id"`
	// ProcessStart is when the process started, in the kernel's clock ticks since the machine did.
	ProcessStart uint64 `json:"process_start"`
}

// LockProgram makes this process the daemon of the camp whose folder is given.
// It is that until the lock is released or the process ends. A camp has only one daemon.
// A program that is started with the lock holds it too, until it ends.
func LockProgram(folder string) (*Lock, error) {
	lock, err := takeLock(filepath.Join(folder, programLockFile))
	if err != nil {
		return nil, err
	}
	if lock == nil {
		return nil, errors.New("the camp has another daemon already")
	}
	if err := writeProgram(folder); err != nil {
		lock.Release()
		return nil, err
	}
	return lock, nil
}

// writeProgram writes in folder that this process is the camp daemon.
func writeProgram(folder string) error {
	started, err := StartTime(os.Getpid())
	if err != nil {
		return err
	}
	content, err := json.Marshal(programRecord{Version: programVersion, ProcessID: os.Getpid(), ProcessStart: started})
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(folder, programFile), content)
}

// StopProgram ends the daemon of the camp of tenterFolder, and returns when its process and its lock are gone.
// It does nothing for a camp that is not stopping.
// The daemon is asked to end and has the time askedWait for it.
// It is then killed, and an error is returned when it is not gone after killedWait more.
func (camps Camps) StopProgram(tenterFolder string, askedWait, killedWait time.Duration) error {
	look := func() (*process, bool, error) { return camps.holdStoppingProgram(tenterFolder) }
	return stopProgram(tenterFolder, look, askedWait, killedWait)
}

// holdStoppingProgram holds the daemon of the camp of tenterFolder, and reports whether its lock is held.
// It returns nil and false when the camp is not stopping.
func (camps Camps) holdStoppingProgram(tenterFolder string) (held *process, isHeld bool, err error) {
	// A camp that is started anew meanwhile would have a daemon that must live on.
	lock, err := camps.lock()
	if err != nil {
		return nil, false, err
	}
	defer lock.Release()
	folder := camps.folderOf(tenterFolder)
	camp, err := readRecord(folder)
	if errors.Is(err, fs.ErrNotExist) || err == nil && camp.State != Stopping {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	return holdProgram(folder)
}

// holdProgram holds the process that is written in folder as the camp daemon, and reports whether its lock is held.
// The process is nil when none is written or the written one is gone.
func holdProgram(folder string) (held *process, isHeld bool, err error) {
	written, err := readProgram(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	held, err = holdStarted(written.ProcessID, written.ProcessStart)
	if err != nil {
		return nil, false, err
	}
	isHeld, err = isLocked(filepath.Join(folder, programLockFile))
	if err != nil {
		held.release()
		return nil, false, err
	}
	return held, isHeld, nil
}

// stopProgram ends the camp daemon that look finds, and returns when neither its process nor its lock is left.
// Each call of look returns the process of the daemon, or nil, and whether the lock is held.
// The daemon is asked to end and has askedWait. It is then killed and has killedWait.
// An error names tenterFolder when something is left after that.
func stopProgram(tenterFolder string, look func() (*process, bool, error), askedWait, killedWait time.Duration) error {
	const pause = 10 * time.Millisecond
	end, isKilling := (*process).askToEnd, false
	for deadline := time.Now().Add(askedWait); ; {
		held, isHeld, err := look()
		if err != nil {
			return err
		}
		hasEnded, err := held.waitForEnd(0)
		if err == nil && !hasEnded {
			if err = end(held); err == nil {
				_, err = held.waitForEnd(max(0, time.Until(deadline)))
			}
		}
		held.release()
		if err != nil || hasEnded && !isHeld {
			return err
		}
		// The daemon has ended and its lock is still held, so there is no process left to wait on.
		if hasEnded {
			time.Sleep(pause)
		}
		if time.Now().Before(deadline) {
			continue
		}
		if isKilling {
			return fmt.Errorf("the camp daemon of %s was killed, and its lock %s is still not free after %s",
				tenterFolder, programLockFile, killedWait)
		}
		end, isKilling = func(held *process) error { return held.signal(syscall.SIGKILL) }, true
		deadline = time.Now().Add(killedWait)
	}
}

// readProgram returns what is written in folder about the camp daemon, which may have ended.
func readProgram(folder string) (programRecord, error) {
	file := filepath.Join(folder, programFile)
	content, err := os.ReadFile(file)
	if err != nil {
		return programRecord{}, err
	}
	var read programRecord
	if err := json.Unmarshal(content, &read); err != nil {
		return programRecord{}, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	if read.Version != programVersion {
		return programRecord{}, fmt.Errorf("%s was written by another version of tenter: stop that camp with that version", file)
	}
	return read, nil
}

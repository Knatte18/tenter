// program.go keeps track of the program that a camp has in the background, and stops it.
// The program holds a lock in the camp's folder for as long as it lives, and its process id lies beside the lock.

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
	// programVersion is the form of the record of a camp's program.
	programVersion = 1
)

// CrashedError means that the camp is started and has no program.
type CrashedError struct {
	Camp Camp
}

// Error implements error.
func (e *CrashedError) Error() string {
	return fmt.Sprintf("the camp of %s has crashed", e.Camp.TenterFolder)
}

// programRecord is the form of a camp's program in its file.
type programRecord struct {
	Version   int `json:"version"`
	ProcessID int `json:"process_id"`
	// ProcessStart is when the process started, in the kernel's clock ticks since the machine did.
	ProcessStart uint64 `json:"process_start"`
}

// LockProgram makes this process the program of the camp whose folder is given.
// It is that until the lock is released or the process ends. A camp has only one program.
func LockProgram(folder string) (*Lock, error) {
	lock, err := takeLock(filepath.Join(folder, programLockFile))
	if err != nil {
		return nil, err
	}
	if lock == nil {
		return nil, errors.New("the camp has another program already")
	}
	if err := writeProgram(folder); err != nil {
		lock.Release()
		return nil, err
	}
	return lock, nil
}

// writeProgram writes in folder that this process is the camp's program.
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

// StopProgram ends the program of the camp of tenterFolder, and returns when it is gone.
// It does nothing for a camp that is not stopping.
// The program is asked to end, has the time askedWait for it, and is then killed.
func (camps Camps) StopProgram(tenterFolder string, askedWait time.Duration) error {
	held, err := camps.holdStoppingProgram(tenterFolder, askedWait)
	if err != nil {
		return err
	}
	return held.end(askedWait)
}

// holdStoppingProgram holds the program of the camp of tenterFolder, and returns nil when there is none to stop.
func (camps Camps) holdStoppingProgram(tenterFolder string, wait time.Duration) (*process, error) {
	// A camp that is started anew meanwhile would have a program that must live on.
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
	return holdProgram(folder, wait)
}

// holdProgram holds the program of the camp in folder, and returns nil when the camp has none.
// It waits at most wait for a program that has the lock and has not written its process id yet.
func holdProgram(folder string, wait time.Duration) (*process, error) {
	const pause = 10 * time.Millisecond
	for deadline := time.Now().Add(wait); ; time.Sleep(pause) {
		written, err := readProgram(folder)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		held, err := holdStarted(written.ProcessID, written.ProcessStart)
		if err != nil {
			return nil, err
		}
		isLive, err := isLocked(filepath.Join(folder, programLockFile))
		if err == nil && isLive && held != nil {
			return held, nil
		}
		held.release()
		if err != nil || !isLive {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the camp has a program, and %s does not say which process it is",
				filepath.Join(folder, programFile))
		}
	}
}

// readProgram returns what is written in folder about the camp's program, which may have ended.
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

// end asks the process to end, waits for askedWait, kills it when it is left, and returns when it is gone.
// It lets go of the process.
func (held *process) end(askedWait time.Duration) error {
	defer held.release()
	if err := held.askToEnd(); err != nil {
		return err
	}
	if hasEnded, err := held.waitForEnd(askedWait); err != nil || hasEnded {
		return err
	}
	if err := held.signal(syscall.SIGKILL); err != nil {
		return err
	}
	_, err := held.waitForEnd(forEver)
	return err
}

// replace.go starts camps, and marks a camp while it gets a new program.
// The mark is a lock, so it is gone however the process that set it ends.

package camp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// replacingFile is locked while the camp is being replaced.
const replacingFile = "replacing"

// errReplacing means that another process has marked the camp as being replaced.
var errReplacing = errors.New("the camp is being replaced")

// Replacement is a started camp that this process gives a new program.
// Until it is released, the camp takes no tent and cannot be stopped.
type Replacement struct {
	// Folder is the path of the camp's folder.
	Folder string
	// Before is Started or Crashed, and empty for a new camp.
	Before State
	// Served holds the live tents that a program can serve.
	Served []ServedTent
	// Unserved holds the live tents whose records have another form, so that no program can serve them.
	Unserved []Tent
	mark     *Lock
}

// ServedTent is a live tent, with its finished list in the form it has in a file.
type ServedTent struct {
	Tent
	List []byte
}

// Replace marks a camp as started and as being replaced, and leaves its old program as it is.
// Both paths must be looked up. It waits while another process replaces the camp.
// What tents that have ended left behind is removed.
func (camps Camps) Replace(tenterFolder, path string) (*Replacement, error) {
	if err := os.Mkdir(camps.Folder, 0o700); errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoSession
	} else if err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	var begun *Replacement
	err := camps.whenNotReplaced(tenterFolder, func() (err error) {
		begun, err = camps.tryToReplace(tenterFolder, path)
		return err
	})
	return begun, err
}

// StopProgram ends the camp's old program when it has one, and returns when it is gone.
// The program is asked to end, has the time askedWait for it, and is then killed.
func (replacement *Replacement) StopProgram(askedWait time.Duration) error {
	held, err := holdProgram(replacement.Folder, askedWait)
	if err != nil {
		return err
	}
	return held.end(askedWait)
}

// Release takes the mark away. The camp has crashed when it has no program then.
func (replacement *Replacement) Release() {
	replacement.mark.Release()
}

// WaitWhileReplaced waits for as long as the camp of tenterFolder is marked as being replaced.
func (camps Camps) WaitWhileReplaced(tenterFolder string) error {
	file, err := os.Open(filepath.Join(camps.folderOf(tenterFolder), replacingFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	lock, err := lockFileAs(file, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	lock.Release()
	return nil
}

// whenNotReplaced calls try, and again after each wait while try gives errReplacing for the camp of tenterFolder.
func (camps Camps) whenNotReplaced(tenterFolder string, try func() error) error {
	for {
		if err := try(); !errors.Is(err, errReplacing) {
			return err
		}
		if err := camps.WaitWhileReplaced(tenterFolder); err != nil {
			return err
		}
	}
}

// tryToReplace is Replace, but gives errReplacing when another process replaces the camp.
func (camps Camps) tryToReplace(tenterFolder, path string) (*Replacement, error) {
	lock, err := camps.lock()
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	all, err := camps.all()
	if err != nil {
		return nil, err
	}
	isNew := true
	for _, other := range all {
		switch {
		case other.TenterFolder != tenterFolder:
			if covers(other.Path, path) || covers(path, other.Path) {
				return nil, &OverlapError{Path: path, Other: other}
			}
		case other.State == Stopping:
			return nil, &StoppingError{Camp: other}
		case other.Path != path:
			return nil, &MovedError{Camp: other, Path: path}
		default:
			isNew = false
		}
	}

	folder := camps.folderOf(tenterFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	mark, err := takeLock(filepath.Join(folder, replacingFile))
	if err != nil {
		return nil, err
	}
	if mark == nil {
		return nil, errReplacing
	}
	begun := &Replacement{Folder: folder, mark: mark}
	started := Camp{TenterFolder: tenterFolder, Path: path, State: Started}
	if isNew {
		err = camps.write(started)
	} else if err = begun.addTents(); err == nil {
		begun.Before, err = programState(folder)
	}
	if err != nil {
		mark.Release()
		return nil, err
	}
	return begun, nil
}

// addTents fills in the live tents of the camp, and removes what those that have ended left behind.
// The caller must hold the lock on all camps.
func (replacement *Replacement) addTents() error {
	recorded, err := recordedTents(replacement.Folder)
	if err != nil {
		return err
	}
	for _, one := range recorded {
		switch {
		case !one.isLive:
			err = os.RemoveAll(one.folder)
		case one.tent.HasOtherForm:
			replacement.Unserved = append(replacement.Unserved, one.tent)
		default:
			served := ServedTent{Tent: one.tent}
			served.List, err = os.ReadFile(filepath.Join(one.folder, listFile))
			replacement.Served = append(replacement.Served, served)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// judge returns the camp in folder with the state it has now, given the camp as its record says it is.
// The caller must hold the lock on all camps.
func judge(folder string, recorded Camp) (Camp, error) {
	if recorded.State != Started {
		return recorded, nil
	}
	isReplaced, err := isLocked(filepath.Join(folder, replacingFile))
	if err != nil {
		return Camp{}, err
	}
	if isReplaced {
		recorded.State = Replacing
		return recorded, nil
	}
	recorded.State, err = programState(folder)
	return recorded, err
}

// programState returns Started when the started camp in folder has a program, and Crashed when it has none.
func programState(folder string) (State, error) {
	hasProgram, err := isLocked(filepath.Join(folder, programLockFile))
	if err != nil {
		return "", err
	}
	if !hasProgram {
		return Crashed, nil
	}
	return Started, nil
}

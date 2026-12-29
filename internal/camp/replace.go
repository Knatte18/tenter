// replace.go starts camps, and marks a camp while it gets a new camp daemon.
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

// Replacement is a started camp that this process gives a new daemon.
// Until it is released, the camp takes no tent and cannot be stopped.
type Replacement struct {
	// Folder is the path of the camp's folder.
	Folder string
	// Before is Started or Crashed, and empty for a new camp.
	Before State
	// Unserved holds the live tents whose records have another form, so that no daemon can serve them.
	Unserved []Tent
	mark     *Lock
	// tenterFolder is the path of the camp's _tenter folder.
	tenterFolder string
}

// Replace marks a camp as started and as being replaced, and leaves its old daemon as it is.
// Both paths must be looked up. It waits while another process replaces the camp.
// What tents that have ended left behind is removed.
func (camps Camps) Replace(tenterFolder, path string) (*Replacement, error) {
	if err := camps.makeFolder(); err != nil {
		return nil, err
	}
	var begun *Replacement
	err := camps.whenNotReplaced(tenterFolder, func() (err error) {
		begun, err = camps.tryToReplace(tenterFolder, path)
		return err
	})
	return begun, err
}

// StopProgram ends the camp's old daemon when it has one, and returns when its process and its lock are gone.
// The daemon is asked to end and has the time askedWait for it.
// It is then killed, and an error is returned when it is not gone after killedWait more.
func (replacement *Replacement) StopProgram(askedWait, killedWait time.Duration) error {
	look := func() (*process, bool, error) { return holdProgram(replacement.Folder) }
	return stopProgram(replacement.tenterFolder, look, askedWait, killedWait)
}

// Release takes the mark away. The camp has crashed when it has no daemon then.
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
	begun := &Replacement{Folder: folder, mark: mark, tenterFolder: tenterFolder}
	started := Camp{TenterFolder: tenterFolder, Path: path, State: Started, Started: time.Now().Unix()}
	if isNew {
		err = camps.write(started)
	} else if err = begun.addUnserved(); err == nil {
		begun.Before, err = programState(folder)
	}
	if err != nil {
		mark.Release()
		return nil, err
	}
	return begun, nil
}

// addUnserved fills in the live tents that no daemon can serve, and removes what tents that have ended left behind.
// The caller must hold the lock on all camps.
func (replacement *Replacement) addUnserved() error {
	recorded, err := readableTents(replacement.Folder)
	if err != nil {
		return err
	}
	for _, one := range recorded {
		if !one.isLive {
			if err := os.RemoveAll(one.folder); err != nil {
				return err
			}
		} else if one.tent.HasOtherForm {
			replacement.Unserved = append(replacement.Unserved, one.tent)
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

// programState returns Started when the started camp in folder has a daemon, and Crashed when it has none.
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

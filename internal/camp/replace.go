// replace.go tells whether a camp has a daemon, and waits while a camp gets a new one.
// A camp that gets one is marked by a lock, so the mark is gone however the process that set it ends.

package camp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// replacingFile is locked while the camp is being replaced.
const replacingFile = "replacing"

// errReplacing means that another process has marked the camp as being replaced.
var errReplacing = errors.New("the camp is being replaced")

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
	hasProgram, err := isLocked(filepath.Join(folder, programLockFile))
	if err != nil {
		return Camp{}, err
	}
	if !hasProgram {
		recorded.State = Crashed
	}
	return recorded, nil
}

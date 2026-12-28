// handover.go lets another program make a tent and hold its record, and lets a later process take the record back.
// It also makes the folder for a tent that is only tried, and belongs to no camp.

package camp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The files that pass between tenter and the program that makes a tent in its place, in the folder of the tent.
const (
	handedListFile = "handed-list"
	outcomeFile    = "outcome"
	// firstProcessFile goes before the first process in the tent's record.
	firstProcessFile = "first-process"
)

// tryPrefix begins the name of each folder for a tent that is only tried.
const tryPrefix = "try-"

// HandedFiles holds the paths of the files that pass between tenter and the program that makes a tent in its place.
type HandedFiles struct {
	// List is what the program makes the tent from.
	List string
	// Outcome is where the program tells how the tent went.
	Outcome string
	// FirstProcess is where the program tells which process is the tent's first.
	FirstProcess string
}

// handedFilesIn returns the paths for the tent that has the folder given.
func handedFilesIn(folder string) HandedFiles {
	return HandedFiles{
		List:         filepath.Join(folder, handedListFile),
		Outcome:      filepath.Join(folder, outcomeFile),
		FirstProcess: filepath.Join(folder, firstProcessFile),
	}
}

// WriteList puts content in the file for the list.
func (files HandedFiles) WriteList(content []byte) error {
	return replaceFile(files.List, content)
}

// HandedFiles returns the paths of the files for the program that makes the tent in the place of this one.
func (own *OwnTent) HandedFiles() HandedFiles {
	return handedFilesIn(own.folder)
}

// Folder returns the path of the tent's own folder.
func (own *OwnTent) Folder() string {
	return own.folder
}

// LockNumber returns the number of the open file that holds the lock on the record.
func (own *OwnTent) LockNumber() int {
	return int(own.lock.file.Fd())
}

// KeepWhenReplaced makes the record last when this process becomes another program, which then holds its lock.
// Until then no program may be started, since it would hold the lock too.
func (own *OwnTent) KeepWhenReplaced() error {
	return setCloseWhenStarting(own.LockNumber(), 0)
}

// setCloseWhenStarting sets whether a program that this process becomes or starts gets the open file with the number.
// flag is FD_CLOEXEC when it does not, and 0 when it does.
func setCloseWhenStarting(number int, flag uintptr) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(number), syscall.F_SETFD, flag); errno != 0 {
		return fmt.Errorf("hand over the lock of the tent: %w", errno)
	}
	return nil
}

// TakeOver returns the record of the tent that has the folder given, for a process that became this one.
// number is that of an open file, which must be the tent's own lock file and hold its lock.
// It changes nothing when that is not so. The caller must be the only one who uses that open file.
func (camps Camps) TakeOver(folder string, number int) (*OwnTent, error) {
	tents := filepath.Dir(folder)
	if filepath.Base(tents) != tentsFolder || filepath.Dir(filepath.Dir(tents)) != filepath.Clean(camps.Folder) {
		return nil, fmt.Errorf("%s is no folder of a tent", folder)
	}
	path := filepath.Join(folder, lockFile)
	named, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if number <= syscall.Stderr {
		return nil, fmt.Errorf("the open file %d is not the lock of the tent in %s", number, folder)
	}
	file := os.NewFile(uintptr(number), path)
	opened, err := file.Stat()
	if err != nil || !os.SameFile(opened, named) {
		return nil, fmt.Errorf("the open file %d is not the lock of the tent in %s", number, folder)
	}
	// Taking a lock again that this open file has changes nothing, and nobody else can have it then.
	isHeld, err := isLocked(path)
	if err == nil && isHeld {
		isHeld, err = tryLock(file, syscall.LOCK_EX)
	}
	if err != nil {
		return nil, err
	}
	if !isHeld {
		return nil, fmt.Errorf("the open file %d does not hold the lock of the tent in %s", number, folder)
	}
	if err := setCloseWhenStarting(number, syscall.FD_CLOEXEC); err != nil {
		return nil, err
	}
	return &OwnTent{camps: camps, folder: folder, lock: &Lock{file: file}}, nil
}

// List returns the tent's finished list, in the form it has in a file.
func (own *OwnTent) List() ([]byte, error) {
	return os.ReadFile(filepath.Join(own.folder, listFile))
}

// TriedTent is the folder of a tent that is only tried. It lasts until it is removed or this process ends.
type TriedTent struct {
	camps  Camps
	folder string
	lock   *Lock
}

// AddTriedTent makes a folder for a tent that is only tried, and removes those that ended processes left behind.
func (camps Camps) AddTriedTent() (*TriedTent, error) {
	if err := camps.makeFolder(); err != nil {
		return nil, err
	}
	all, err := camps.lock()
	if err != nil {
		return nil, err
	}
	// Nobody may take the new folder for one that was left behind before it is locked.
	defer all.Release()
	if err := camps.removeLeftTries(); err != nil {
		return nil, err
	}
	folder, err := os.MkdirTemp(camps.Folder, tryPrefix)
	if err != nil {
		return nil, err
	}
	lock, err := takeLock(filepath.Join(folder, lockFile))
	if err == nil && lock == nil {
		err = fmt.Errorf("another process has locked %s", folder)
	}
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(folder))
	}
	return &TriedTent{camps: camps, folder: folder, lock: lock}, nil
}

// HandedFiles returns the paths of the files for the program that makes the tent.
func (tried *TriedTent) HandedFiles() HandedFiles {
	return handedFilesIn(tried.folder)
}

// Remove removes the folder, when the tent is gone.
func (tried *TriedTent) Remove() error {
	defer tried.lock.Release()
	all, err := tried.camps.lock()
	if err != nil {
		return err
	}
	defer all.Release()
	return os.RemoveAll(tried.folder)
}

// makeFolder makes the runtime folder when it is missing. The folder around it must exist, or the error is ErrNoSession.
func (camps Camps) makeFolder() error {
	err := os.Mkdir(camps.Folder, 0o700)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoSession
	} else if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// removeLeftTries removes the folders for tried tents whose process has ended.
// The caller must hold the lock on all camps.
func (camps Camps) removeLeftTries() error {
	entries, err := os.ReadDir(camps.Folder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), tryPrefix) {
			continue
		}
		folder := filepath.Join(camps.Folder, entry.Name())
		isLive, err := isLocked(filepath.Join(folder, lockFile))
		if err != nil {
			return err
		}
		if isLive {
			continue
		}
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
	}
	return nil
}

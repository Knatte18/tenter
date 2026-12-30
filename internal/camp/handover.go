// handover.go lets the program that makes a tent hold its record.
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

// The files that pass between tenter and the program that makes a tent, in the folder of the tent.
const (
	handedListFile = "handed-list"
	outcomeFile    = "outcome"
	// firstProcessFile goes before the first process in the tent's record.
	firstProcessFile = "first-process"
)

// tryPrefix begins the name of each folder for a tent that is only tried.
const tryPrefix = "try-"

// HandedFiles holds the paths of the files that pass between tenter and the program that makes a tent.
type HandedFiles struct {
	// List is what the program makes the tent from.
	List string
	// Outcome is where the program tells how the tent went.
	Outcome string
	// FirstProcess is where the program tells which process is the tent's first.
	FirstProcess string
}

// HandedFilesIn returns the paths for the tent that has the folder given.
func HandedFilesIn(folder string) HandedFiles {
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

// HandedFiles returns the paths of the files for the program that makes the tent.
func (own *OwnTent) HandedFiles() HandedFiles {
	return HandedFilesIn(own.folder)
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
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(own.LockNumber()), syscall.F_SETFD, 0); errno != 0 {
		return fmt.Errorf("hand over the lock of the tent: %w", errno)
	}
	return nil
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
	lock, err := LockFolder(folder)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(folder))
	}
	return &TriedTent{camps: camps, folder: folder, lock: lock}, nil
}

// HandedFiles returns the paths of the files for the program that makes the tent.
func (tried *TriedTent) HandedFiles() HandedFiles {
	return HandedFilesIn(tried.folder)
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

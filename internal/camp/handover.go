// handover.go lets the program that makes a tent hold its record.

package camp

import (
	"fmt"
	"path/filepath"
	"syscall"
)

// The files that pass between tenter and the program that makes a tent, in the folder of the tent.
const (
	handedListFile = "handed-list"
	outcomeFile    = "outcome"
	// firstProcessFile goes before the first process in the tent's record.
	firstProcessFile = "first-process"
)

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

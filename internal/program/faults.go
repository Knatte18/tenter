// faults.go writes the file in .tenter that says what went wrong in the program of a camp.

package program

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// faultsName is the name of the file of faults in .tenter.
const faultsName = "faults"

// faultFile is the file of faults of one camp.
type faultFile struct {
	// folder is the path of .tenter, which need not exist.
	folder string
}

// write adds text to the file, with the time.
// text must hold no key, no header and no output of a program.
// When something else than an ordinary file has the name, nothing is written.
func (faults faultFile) write(text string) {
	file, err := faults.open()
	if err != nil {
		// There is no other place to say it, and the program goes on without the file.
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339), text)
}

// open opens the file for adding to it, and makes it and .tenter when they are missing.
// A folder that it makes is ignored by git. It follows no link, and never waits.
func (faults faultFile) open() (*os.File, error) {
	// The folder can have been replaced since the last time, so it is opened anew.
	made := os.Mkdir(faults.folder, 0o700)
	if made != nil && !errors.Is(made, fs.ErrExist) {
		return nil, made
	}
	folder, err := os.OpenFile(faults.folder, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	if made == nil {
		// The fault matters more than this file, which tenter up makes when it is missing.
		_ = ignoreAllInGit(folder)
	}
	const adding = syscall.O_WRONLY | syscall.O_APPEND | syscall.O_CREAT |
		syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	number, err := syscall.Openat(int(folder.Fd()), faultsName, adding, 0o600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(number), faultsName)
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s must be an ordinary file", faultsName)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// ignoreAllInGit makes a .gitignore in the open folder that keeps all of it out of git.
// The folder must be one that this process has just made.
func ignoreAllInGit(folder *os.File) error {
	const ignore, unfinished = ".gitignore", ".gitignore.program"
	const making = syscall.O_WRONLY | syscall.O_CREAT | syscall.O_EXCL | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	directory := int(folder.Fd())
	number, err := syscall.Openat(directory, unfinished, making, 0o600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(number), unfinished)
	_, err = file.WriteString("*\n")
	// The file gets its name only when it is whole, since a .gitignore that is there is never written again.
	err = errors.Join(err, file.Close())
	if err == nil {
		err = syscall.Renameat(directory, unfinished, directory, ignore)
	}
	if err != nil {
		return errors.Join(err, syscall.Unlinkat(directory, unfinished))
	}
	return nil
}

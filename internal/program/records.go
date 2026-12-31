// records.go opens and removes files in .tenter for the proxy, which takes no lock on that folder.
// The camp daemon opens its file there by the same rules.

package program

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// RecordsFolder is the .tenter folder of a camp's project, as the proxy writes in it.
// An agent may have replaced it or what lies in it, so nothing in it is reached through a link.
type RecordsFolder struct {
	// Path need not exist.
	Path string
}

// OpenToAdd opens the file called name for reading it and adding to it.
// It makes the file and the folder when they are missing.
// A folder that it makes is ignored by git. It follows no link and never waits.
// The error names what to remove when something else than an ordinary file has the name.
func (records RecordsFolder) OpenToAdd(name string) (*os.File, error) {
	// The folder can have been replaced since the last time, so it is opened anew.
	made := os.Mkdir(records.Path, 0o700)
	if made != nil && !errors.Is(made, fs.ErrExist) {
		return nil, made
	}
	folder, err := records.open()
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	if made == nil {
		// What is to be written matters more than this file, which tenter up makes when it is missing.
		_ = ignoreAllInGit(folder)
	}
	const adding = syscall.O_RDWR | syscall.O_APPEND | syscall.O_CREAT |
		syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	path := filepath.Join(records.Path, name)
	errNotOrdinary := fmt.Errorf("%s must be an ordinary file: remove it", path)
	number, err := syscall.Openat(int(folder.Fd()), name, adding, 0o600)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.EISDIR) {
		return nil, errNotOrdinary
	} else if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(number), path)
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errNotOrdinary
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// RemoveWhere removes each file in the folder whose name isUnwanted holds for. It removes a link and not its target.
// A missing folder has no files.
func (records RecordsFolder) RemoveWhere(isUnwanted func(name string) bool) error {
	folder, err := records.open()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer folder.Close()
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		if !isUnwanted(name) {
			continue
		}
		if err := syscall.Unlinkat(int(folder.Fd()), name); err != nil && !errors.Is(err, syscall.ENOENT) {
			errs = append(errs, &fs.PathError{Op: "remove", Path: filepath.Join(records.Path, name), Err: err})
		}
	}
	return errors.Join(errs...)
}

// open opens the folder itself.
func (records RecordsFolder) open() (*os.File, error) {
	folder, err := os.OpenFile(records.Path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%s must be a folder, and not a link or a file: remove it", records.Path)
	}
	return folder, err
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

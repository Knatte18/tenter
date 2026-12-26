// lock.go holds the locks of the package, which the kernel frees when their process ends.

package camp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Lock is a lock that is held until it is released.
type Lock struct {
	file *os.File
}

// Release frees the lock.
func (lock *Lock) Release() {
	lock.file.Close()
}

// Records is the .tenter folder beside a _tenter folder, locked for one writer.
type Records struct {
	*Lock
	// Folder is the path of .tenter.
	Folder string
}

// LockRecords waits until no one else holds the .tenter folder beside tenterFolder, and locks it.
// It makes the folder when it is missing, with a .gitignore that keeps all of it out of git.
func LockRecords(tenterFolder string) (Records, error) {
	folder := filepath.Join(filepath.Dir(tenterFolder), ".tenter")
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return Records{}, err
	}
	// An agent can have made a link of this name, which would lead tenter's writing to another place.
	file, err := os.OpenFile(folder, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
		return Records{}, fmt.Errorf("%s must be a folder, and not a link or a file: remove it", folder)
	} else if err != nil {
		return Records{}, err
	}
	lock, err := lockAlone(file)
	if err != nil {
		return Records{}, err
	}
	if err := ignoreInGit(folder); err != nil {
		lock.Release()
		return Records{}, err
	}
	return Records{Lock: lock, Folder: folder}, nil
}

// ignoreInGit makes a .gitignore for everything in folder, when folder has none.
// The caller must hold the lock on folder.
func ignoreInGit(folder string) error {
	ignore := filepath.Join(folder, ".gitignore")
	if _, err := os.Lstat(ignore); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// The file gets its name only when it is whole, since a file that is there is never written again.
	unfinished := ignore + ".new"
	if err := os.Remove(unfinished); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := os.OpenFile(unfinished, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString("*\n")
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(unfinished, ignore)
}

// lockAlone waits until no one else has a lock on file, and locks it.
// It closes file when that fails.
func lockAlone(file *os.File) (*Lock, error) {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if err == nil {
			return &Lock{file: file}, nil
		}
		if !errors.Is(err, syscall.EINTR) {
			file.Close()
			return nil, fmt.Errorf("lock %s: %w", file.Name(), err)
		}
	}
}

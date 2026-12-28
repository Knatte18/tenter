// lock.go holds the locks of the package, which the kernel frees when their process ends.

package camp

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// ErrNoRecords means that there is no .tenter folder.
var ErrNoRecords = errors.New("there is no .tenter folder")

// Lock is a lock that is held until it is released.
type Lock struct {
	file *os.File
}

// Release frees the lock, unless a program that this process started holds it too.
func (lock *Lock) Release() {
	lock.file.Close()
}

// File returns the open file of the lock. A program that is started with it holds the lock too, until it ends.
func (lock *Lock) File() *os.File {
	return lock.file
}

// LockFolder takes the lock of a folder that holds one tent, and which nobody else has locked.
func LockFolder(folder string) (*Lock, error) {
	lock, err := takeLock(filepath.Join(folder, lockFile))
	if err == nil && lock == nil {
		err = fmt.Errorf("another process has locked %s", folder)
	}
	return lock, err
}

// WaitForFolder waits until nobody holds the lock of a folder that holds one tent, for as long as wait.
// It reports whether that is so. A folder that is gone, or that was never locked, is free.
func WaitForFolder(folder string, wait time.Duration) (isFree bool, err error) {
	const pause = 5 * time.Millisecond
	for deadline := time.Now().Add(wait); ; time.Sleep(pause) {
		isHeld, err := isLocked(filepath.Join(folder, lockFile))
		if err != nil || !isHeld {
			return err == nil, err
		}
		if time.Now().After(deadline) {
			return false, nil
		}
	}
}

// LockLogin waits until no one else holds the lock for the login file at the path given, and takes it.
// All camps of the user share it. A program that this process starts does not get it.
func (camps Camps) LockLogin(path string) (*Lock, error) {
	name := fmt.Sprintf("login-%x", sha256.Sum256([]byte(path)))
	file, err := os.OpenFile(filepath.Join(camps.Folder, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return lockAlone(file)
}

// Records is the .tenter folder beside a _tenter folder, locked for one writer or for readers.
// The lock also guards the policy and the packs in _tenter.
type Records struct {
	*Lock
	// Folder is the path of .tenter.
	Folder string
}

// LockRecords waits until no one else holds the .tenter folder beside tenterFolder, and locks it for one writer.
// It makes the folder when it is missing, with a .gitignore that keeps all of it out of git.
func LockRecords(tenterFolder string) (Records, error) {
	folder := RecordsFolder(tenterFolder)
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return Records{}, err
	}
	records, err := openRecords(folder, syscall.LOCK_EX)
	if err != nil {
		return Records{}, err
	}
	if err := ignoreInGit(folder); err != nil {
		records.Release()
		return Records{}, err
	}
	return records, nil
}

// ShareRecords waits until no writer holds the .tenter folder beside tenterFolder, and locks it for reading.
// Several can do so at once.
// It changes nothing on the disk, and a missing folder is ErrNoRecords.
func ShareRecords(tenterFolder string) (Records, error) {
	records, err := openRecords(RecordsFolder(tenterFolder), syscall.LOCK_SH)
	if errors.Is(err, fs.ErrNotExist) {
		return Records{}, ErrNoRecords
	}
	return records, err
}

// RecordsFolder returns the path of the .tenter folder beside tenterFolder, which need not exist.
func RecordsFolder(tenterFolder string) string {
	return filepath.Join(filepath.Dir(tenterFolder), ".tenter")
}

// openRecords locks the .tenter folder at folder in the way given.
func openRecords(folder string, way int) (Records, error) {
	// An agent can have made a link of this name, which would lead tenter's writing to another place.
	file, err := os.OpenFile(folder, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
		return Records{}, fmt.Errorf("%s must be a folder, and not a link or a file: remove it", folder)
	} else if err != nil {
		return Records{}, err
	}
	lock, err := lockFileAs(file, way)
	return Records{Lock: lock, Folder: folder}, err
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

// takeLock locks the file at path, which it makes when it is missing, and returns nil when someone else has a lock on it.
func takeLock(path string) (*Lock, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	isTaken, err := tryLock(file, syscall.LOCK_EX)
	if err != nil || !isTaken {
		file.Close()
		return nil, err
	}
	return &Lock{file: file}, nil
}

// isLocked reports whether someone holds the file at path locked for one. A missing file is not locked.
func isLocked(path string) (bool, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer file.Close()
	// Two that ask at once must not take each other for the holder, so neither asks for a lock of its own.
	isTaken, err := tryLock(file, syscall.LOCK_SH)
	return !isTaken && err == nil, err
}

// tryLock locks file in the way given, LOCK_EX or LOCK_SH, and reports whether it could without waiting.
func tryLock(file *os.File, way int) (bool, error) {
	for {
		err := syscall.Flock(int(file.Fd()), way|syscall.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, syscall.EWOULDBLOCK):
			return false, nil
		case !errors.Is(err, syscall.EINTR):
			return false, fmt.Errorf("try the lock on %s: %w", file.Name(), err)
		}
	}
}

// lockAlone waits until no one else has a lock on file, and locks it.
// It closes file when that fails.
func lockAlone(file *os.File) (*Lock, error) {
	return lockFileAs(file, syscall.LOCK_EX)
}

// lockFileAs waits until file can be locked in the way given, LOCK_EX or LOCK_SH, and locks it.
// It closes file when that fails.
func lockFileAs(file *os.File, way int) (*Lock, error) {
	for {
		err := syscall.Flock(int(file.Fd()), way)
		if err == nil {
			return &Lock{file: file}, nil
		}
		if !errors.Is(err, syscall.EINTR) {
			file.Close()
			return nil, fmt.Errorf("lock %s: %w", file.Name(), err)
		}
	}
}

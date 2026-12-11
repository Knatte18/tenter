//go:build linux

// registration_linux.go writes a git_check start's registration file and holds its lock until the start's check has run.

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// registrationLockName is the name of the lock file in the registration directory.
// A start registers under its exclusive lock.
const registrationLockName = "lock"

// registeredStart is a git_check start's registration file, held open under an exclusive lock.
type registeredStart struct {
	// path is the registration file.
	path string
	// file is the registration file, open, whose lock marks the start as running.
	file *os.File
}

// registerStart writes entry as the registration file `<cgroup base name>.json` in dir and locks it.
// It holds the exclusive lock of dir's lock file, made with mode 0600 where missing, while it writes.
// The file is written with mode 0600 under a temporary name, locked, and renamed into place.
// The file's lock stays held, and the file open, until release; the directory's lock is dropped before it answers.
// A failure leaves no file behind and names the file.
func registerStart(dir string, entry registration) (*registeredStart, error) {
	path := filepath.Join(dir, filepath.Base(entry.Cgroup)+".json")
	refuse := func(step string, err error) (*registeredStart, error) {
		return nil, fmt.Errorf("tenter: %s the registration file %s: %w; %s", step, path, err, registrationWayForward)
	}
	directoryLock, err := os.OpenFile(filepath.Join(dir, registrationLockName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return refuse("open the lock for", err)
	}
	defer directoryLock.Close()
	if err := unix.Flock(int(directoryLock.Fd()), unix.LOCK_EX); err != nil {
		return refuse("lock the directory for", err)
	}
	body, err := json.Marshal(entry)
	if err != nil {
		return refuse("encode", err)
	}
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return refuse("create", err)
	}
	abandon := func(step string, err error) (*registeredStart, error) {
		file.Close()
		_ = os.Remove(temporary)
		return refuse(step, err)
	}
	// The lock belongs to the file, so it holds through the rename.
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != nil {
		return abandon("lock", err)
	}
	if _, err := file.Write(body); err != nil {
		return abandon("write", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return abandon("rename into place", err)
	}
	return &registeredStart{path: path, file: file}, nil
}

// release closes the registration file, which drops its lock.
// With settled it first removes the file, without taking the directory's lock.
// Without it the file stays, beside the cgroup directory an unsettled start leaves.
func (registered *registeredStart) release(settled bool) error {
	var removeErr error
	if settled {
		removeErr = os.Remove(registered.path)
	}
	closeErr := registered.file.Close()
	if removeErr != nil {
		return fmt.Errorf("tenter: remove the registration file %s: %w", registered.path, removeErr)
	}
	return closeErr
}

// exchange_linux.go holds the store's system calls: the writers' lock and the atomic exchange of two entries.

package approval

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// A program that can read the store can hold its lock, so the wait for it is bounded.
const (
	lockWait  = 10 * time.Second
	lockRetry = 50 * time.Millisecond
)

// exchange swaps the entries at newPath and oldPath in one step.
func exchange(newPath, oldPath string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, newPath, unix.AT_FDCWD, oldPath, unix.RENAME_EXCHANGE); err != nil {
		return &os.LinkError{Op: "exchange", Old: newPath, New: oldPath, Err: err}
	}
	return nil
}

// lockStore takes the exclusive lock of the store's writers, which closing the answered file releases.
func lockStore(store string) (*os.File, error) {
	lockPath := filepath.Join(store, lockName)
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			lock.Close()
			return nil, fmt.Errorf("lock %s: %w", lockPath, err)
		}
		if time.Now().After(deadline) {
			lock.Close()
			return nil, fmt.Errorf("the approval store's lock %s is still held; "+
				"end the process that holds it, a running tenter approve or a program that can read the store, "+
				"and approve again", lockPath)
		}
		time.Sleep(lockRetry)
	}
}

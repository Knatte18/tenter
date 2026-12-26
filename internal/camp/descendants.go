// descendants.go signals the processes that this one has started, and those that they have.

package camp

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// SignalDescendants sends signals, in their order, to every process that descends from this one.
func SignalDescendants(signals ...syscall.Signal) error {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return err
	}
	children, started := map[int][]int{}, map[int]uint64{}
	for _, entry := range entries {
		number, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		parent, start, err := readStat(number)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue
		} else if err != nil {
			return err
		}
		children[parent] = append(children[parent], number)
		started[number] = start
	}
	var errs []error
	for left := children[os.Getpid()]; len(left) > 0; left = left[1:] {
		left = append(left, children[left[0]]...)
		held, err := holdStarted(left[0], started[left[0]])
		errs = append(errs, err)
		for _, signal := range signals {
			errs = append(errs, held.signal(signal))
		}
		held.release()
	}
	return errors.Join(errs...)
}

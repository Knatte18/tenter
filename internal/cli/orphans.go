// orphans.go finds out whether anyone is left who could continue this process when it is stopped.

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// continueWhenParentEnds has the kernel send SIGCONT to this process when its parent ends.
// The function it returns ends that. The calling goroutine must be locked to its thread until then.
// The signal also comes when only the thread of the parent that started this process ends.
// Nothing changes when whoever started this process has already chosen a signal for that.
func continueWhenParentEnds() (undo func()) {
	var chosen int32
	err := unix.Prctl(unix.PR_GET_PDEATHSIG, uintptr(unsafe.Pointer(&chosen)), 0, 0, 0)
	if err == nil && chosen == 0 {
		err = unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGCONT), 0, 0, 0)
	}
	if err != nil {
		panic(err)
	}
	runtime.KeepAlive(&chosen)
	return func() {
		if err := unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(chosen), 0, 0, 0); err != nil {
			panic(err)
		}
	}
}

// member is what the kernel tells about a process and those it belongs with.
type member struct {
	hasEnded               bool
	parent, group, session int
}

// isGroupOrphaned reports whether the process group of this process is orphaned, as POSIX calls it:
// no process in it has a parent in another group of the same session, which could continue it.
func isGroupOrphaned() bool {
	members := map[int]member{}
	// Without the list, nobody is found who could continue the group.
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		number, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// A process can end before it is read.
		if read, err := readMember(number); err == nil {
			members[number] = read
		}
	}
	own := members[os.Getpid()]
	for _, one := range members {
		parent, isKnown := members[one.parent]
		if one.group == own.group && !one.hasEnded && isKnown && parent.session == own.session && parent.group != own.group {
			return false
		}
	}
	return true
}

// readMember reads what the kernel tells about the process with the number given.
func readMember(number int) (member, error) {
	content, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(number), "stat"))
	if err != nil {
		return member{}, err
	}
	// The name before these fields stands in parentheses, and can itself hold spaces and parentheses.
	fields := bytes.Fields(content[bytes.LastIndexByte(content, ')')+1:])
	var numbers [3]int
	for i := range numbers {
		if numbers[i], err = strconv.Atoi(string(fields[i+1])); err != nil {
			return member{}, err
		}
	}
	hasEnded := string(fields[0]) == "Z" || string(fields[0]) == "X"
	return member{hasEnded: hasEnded, parent: numbers[0], group: numbers[1], session: numbers[2]}, nil
}

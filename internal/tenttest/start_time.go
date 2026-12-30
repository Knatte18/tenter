// start_time.go tells when a process started, which tests write in the records they make.

package tenttest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// startTimeField is where the start time of a process stands in /proc/<pid>/stat, counted from 1.
const startTimeField = 22

// StartTime returns when the process with the number given started, in the kernel's clock ticks since the machine did.
// The number and the time together stand for one process, also when another gets the number later.
func StartTime(process int) (uint64, error) {
	file := filepath.Join("/proc", strconv.Itoa(process), "stat")
	content, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	// The second field is the program's name in parentheses, and can itself hold spaces and parentheses.
	fields := bytes.Fields(content[bytes.LastIndexByte(content, ')')+1:])
	const fieldsBefore = 2
	if len(fields) < startTimeField-fieldsBefore {
		return 0, fmt.Errorf("%s has only %d fields", file, len(fields)+fieldsBefore)
	}
	return strconv.ParseUint(string(fields[startTimeField-fieldsBefore-1]), 10, 64)
}

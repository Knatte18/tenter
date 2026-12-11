// Package cgroup finds the calling process's cgroup v2 directory and the cgroup v2 mounts.
// It makes, kills and removes a cgroup below that directory.
// OwnDirectory reads /proc/self/cgroup and /proc/self/mountinfo, and Mounts reads the latter.
// Create makes a cgroup directory and opens it, for a child that clone3's CLONE_INTO_CGROUP starts inside it.
// Kill kills every process of a cgroup tree through cgroup.kill and waits for cgroup.events to show it empty.
// Freeze freezes a cgroup tree through cgroup.freeze and waits for cgroup.events to show it frozen, up to a deadline.
// Thaw thaws a cgroup tree through cgroup.freeze.
// ProcessDirectory answers the cgroup v2 directory of another process, as OwnDirectory does for the calling one.
// Remove removes a cgroup directory with every cgroup below it.
package cgroup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// selfCgroupPath lists the calling process's cgroup in each hierarchy.
	selfCgroupPath = "/proc/self/cgroup"
	// selfMountinfoPath lists the mounts of the calling process's mount namespace.
	selfMountinfoPath = "/proc/self/mountinfo"
	// cgroup2Type is the filesystem type of a cgroup v2 mount.
	cgroup2Type = "cgroup2"
)

// KillWait is the most Kill waits for a killed cgroup to hold no process.
const KillWait = 2 * time.Second

// killPoll is the interval at which Kill reads cgroup.events while it waits.
const killPoll = 10 * time.Millisecond

// ErrPopulated is the failure of Kill for a cgroup that still holds a process once KillWait has passed.
// A task in uninterruptible sleep, such as one on a hung mount, outlives the kill so.
var ErrPopulated = errors.New("the cgroup still holds a process")

// ErrNotFrozen is the failure of Freeze for a cgroup that did not show itself frozen by the deadline.
var ErrNotFrozen = errors.New("the cgroup did not show itself frozen")

// OwnDirectory answers the directory of the calling process's cgroup v2, in the cgroup v2 mount that shows it.
// It fails for a process in no cgroup v2 hierarchy, and where no cgroup v2 mount shows its cgroup.
func OwnDirectory() (string, error) {
	membership, err := os.ReadFile(selfCgroupPath)
	if err != nil {
		return "", err
	}
	mountinfo, err := os.ReadFile(selfMountinfoPath)
	if err != nil {
		return "", err
	}
	return ownDirectory(string(membership), string(mountinfo))
}

// ProcessDirectory answers the directory of the cgroup v2 of the process pid.
// The directory lies in a cgroup v2 mount of the calling process.
// It fails for a pid that has exited, and as OwnDirectory fails.
func ProcessDirectory(pid int) (string, error) {
	membership, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return "", err
	}
	mountinfo, err := os.ReadFile(selfMountinfoPath)
	if err != nil {
		return "", err
	}
	return ownDirectory(string(membership), string(mountinfo))
}

// ownDirectory answers the directory of the cgroup v2 that membership, a /proc/<pid>/cgroup, names.
// The directory lies in the first cgroup v2 mount of mountinfo, a /proc/<pid>/mountinfo, whose root holds the cgroup.
func ownDirectory(membership, mountinfo string) (string, error) {
	var cgroupPath string
	found := false
	for _, line := range strings.Split(membership, "\n") {
		if path, unified := strings.CutPrefix(line, "0::"); unified {
			cgroupPath, found = path, true
			break
		}
	}
	if !found {
		return "", fmt.Errorf("%s names no cgroup v2", selfCgroupPath)
	}
	for _, mount := range cgroup2Mounts(mountinfo) {
		if cgroupPath == mount.root {
			return mount.point, nil
		}
		if rest, beneath := strings.CutPrefix(cgroupPath, strings.TrimSuffix(mount.root, "/")+"/"); beneath {
			return filepath.Join(mount.point, rest), nil
		}
	}
	return "", fmt.Errorf("no cgroup v2 mount in %s shows the cgroup %s", selfMountinfoPath, cgroupPath)
}

// Mounts answers the mount point of each cgroup v2 mount of the calling process's mount namespace.
func Mounts() ([]string, error) {
	mountinfo, err := os.ReadFile(selfMountinfoPath)
	if err != nil {
		return nil, err
	}
	var points []string
	for _, mount := range cgroup2Mounts(string(mountinfo)) {
		points = append(points, mount.point)
	}
	return points, nil
}

// mount is one cgroup v2 mount: the directory of the hierarchy it shows and where it shows it.
type mount struct {
	root  string
	point string
}

// cgroup2Mounts answers the cgroup v2 mounts of mountinfo, a /proc/<pid>/mountinfo, in its order.
// A line's fourth field is the mount's root and its fifth the mount point;
// the filesystem type follows the field that is a lone `-`.
func cgroup2Mounts(mountinfo string) []mount {
	var mounts []mount
	for _, line := range strings.Split(mountinfo, "\n") {
		fields := strings.Fields(line)
		separator := -1
		for i, field := range fields {
			if field == "-" {
				separator = i
				break
			}
		}
		if separator < 5 || separator+1 >= len(fields) || fields[separator+1] != cgroup2Type {
			continue
		}
		mounts = append(mounts, mount{root: unescapeMountField(fields[3]), point: unescapeMountField(fields[4])})
	}
	return mounts
}

// unescapeMountField answers field, a path of a mountinfo line, with each `\` and three octal digits decoded.
// The kernel writes a space, tab, newline and backslash in a path so.
func unescapeMountField(field string) string {
	if !strings.Contains(field, `\`) {
		return field
	}
	var decoded strings.Builder
	for i := 0; i < len(field); i++ {
		if field[i] == '\\' && i+3 < len(field) {
			if value, err := strconv.ParseUint(field[i+1:i+4], 8, 8); err == nil {
				decoded.WriteByte(byte(value))
				i += 3
				continue
			}
		}
		decoded.WriteByte(field[i])
	}
	return decoded.String()
}

// Create makes the cgroup directory dir and answers it opened, for clone3's CLONE_INTO_CGROUP to start a child in.
// The receiver closes the file.
func Create(dir string) (*os.File, error) {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, err
	}
	file, err := os.Open(dir)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return file, nil
}

// Freeze freezes the cgroup tree at dir through its cgroup.freeze and waits for its cgroup.events to show it frozen.
// Past deadline it fails with an error matching ErrNotFrozen and leaves the tree frozen, for the caller to thaw.
// A failed write, such as on a directory that is gone, answers the write's error.
func Freeze(dir string, deadline time.Time) error {
	if err := writeControl(filepath.Join(dir, "cgroup.freeze"), "1"); err != nil {
		return err
	}
	for {
		frozen, err := isFrozen(dir)
		if err != nil || frozen {
			return err
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("%w by %s", ErrNotFrozen, deadline.Format(time.RFC3339Nano))
		}
		time.Sleep(killPoll)
	}
}

// Thaw thaws the cgroup tree at dir through its cgroup.freeze, and does not wait for its tasks to run.
func Thaw(dir string) error {
	return writeControl(filepath.Join(dir, "cgroup.freeze"), "0")
}

// writeControl writes value to the cgroup control file at path.
func writeControl(path, value string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = file.Write([]byte(value))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// isFrozen reports whether the cgroup at dir shows itself frozen, as its cgroup.events says.
func isFrozen(dir string) (bool, error) {
	events, err := os.ReadFile(filepath.Join(dir, "cgroup.events"))
	if err != nil {
		return false, err
	}
	for _, line := range bytes.Split(events, []byte("\n")) {
		if value, found := bytes.CutPrefix(line, []byte("frozen ")); found {
			return string(value) == "1", nil
		}
	}
	return false, fmt.Errorf("%s holds no frozen line", filepath.Join(dir, "cgroup.events"))
}

// Kill kills every process of the cgroup tree at dir with SIGKILL, through its cgroup.kill, frozen ones included.
// It then waits up to KillWait for cgroup.events to show the tree unpopulated.
// A tree still populated then fails with an error matching ErrPopulated.
func Kill(dir string) error {
	kill, err := os.OpenFile(filepath.Join(dir, "cgroup.kill"), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = kill.Write([]byte("1"))
	if closeErr := kill.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	deadline := time.Now().Add(KillWait)
	for {
		populated, err := isPopulated(dir)
		if err != nil || !populated {
			return err
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("%w %s after its kill", ErrPopulated, KillWait)
		}
		time.Sleep(killPoll)
	}
}

// isPopulated reports whether the cgroup tree at dir holds a live process, as its cgroup.events says.
func isPopulated(dir string) (bool, error) {
	events, err := os.ReadFile(filepath.Join(dir, "cgroup.events"))
	if err != nil {
		return false, err
	}
	for _, line := range bytes.Split(events, []byte("\n")) {
		if value, found := bytes.CutPrefix(line, []byte("populated ")); found {
			return string(value) != "0", nil
		}
	}
	return false, fmt.Errorf("%s holds no populated line", filepath.Join(dir, "cgroup.events"))
}

// Remove removes the cgroup directory dir, which holds no process, with every cgroup directory below it.
func Remove(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := Remove(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}

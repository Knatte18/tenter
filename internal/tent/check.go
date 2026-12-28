// check.go checks from outside, before the program is started, that each mount landed where it should.

package tent

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	// onlyPath is O_PATH: the opened file stands for its path, and nothing can be read through it.
	onlyPath = 0x200000
	// statxCall is the number of the call statx, which package syscall lacks.
	statxCall = 332
	// thisFile is AT_EMPTY_PATH, which asks about the open file itself.
	thisFile = 0x1000
	// basicFacts and mountNumber are STATX_BASIC_STATS and STATX_MNT_ID.
	basicFacts  = 0x7ff
	mountNumber = 0x1000
	// isRootOfMount is STATX_ATTR_MOUNT_ROOT.
	isRootOfMount = 0x2000
	// readOnlyMount is ST_RDONLY.
	readOnlyMount = 1
	// memoryFiles is TMPFS_MAGIC.
	memoryFiles = 0x01021994
)

// MisplacedError means that a mount of the tent is not what it should be, or that this cannot be told.
type MisplacedError struct {
	// Path is the place in the tent that the mount is for, and empty when no mount can be checked.
	// Err is then set.
	Path string
	// Err is why the mount cannot be checked, and nil when it is wrong.
	Err error
}

// Error implements error.
func (e *MisplacedError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("the mounts of the tent cannot be checked: %v", e.Err)
	}
	if e.Err != nil {
		return fmt.Sprintf("the mount of %s cannot be checked: %v", e.Path, e.Err)
	}
	return "the mount of " + e.Path + " did not land where it should"
}

// Unwrap returns the reason why the mount cannot be checked.
func (e *MisplacedError) Unwrap() error {
	return e.Err
}

// statx is struct statx from linux/stat.h.
type statx struct {
	mask, blockSize          uint32
	attributes               uint64
	names, owner, group      uint32
	mode                     uint16
	_                        uint16
	number, size, blocks     uint64
	knownAttributes          uint64
	_                        [8]uint64
	_                        [2]uint32
	deviceMajor, deviceMinor uint32
	mount                    uint64
	_                        [13]uint64
}

// facts is what is known about an open file or folder, and about the mount it was reached through.
type facts struct {
	deviceMajor, deviceMinor uint32
	number                   uint64
	// mode holds the kind and the rights, as the kernel writes them.
	mode uint16
	size uint64
	// mount is the number of the mount in mountinfo.
	mount uint64
	// isMount is true when the file or folder is the top of the mount.
	isMount    bool
	isReadOnly bool
	// isInMemory is true for a file or folder that lies on no disk.
	isInMemory bool
}

// isSameFile reports whether both are the same file or folder on the machine.
func (known facts) isSameFile(other facts) bool {
	return known.deviceMajor == other.deviceMajor && known.deviceMinor == other.deviceMinor && known.number == other.number
}

// readFacts returns the facts about an open file, which can be opened for its path alone.
func readFacts(file *os.File) (facts, error) {
	var got statx
	empty := []byte{0}
	_, _, errno := syscall.Syscall6(statxCall, file.Fd(), uintptr(unsafe.Pointer(&empty[0])), thisFile,
		basicFacts|mountNumber, uintptr(unsafe.Pointer(&got)), 0)
	if errno != 0 {
		return facts{}, &os.PathError{Op: "statx", Path: file.Name(), Err: errno}
	}
	var around syscall.Statfs_t
	if err := syscall.Fstatfs(int(file.Fd()), &around); err != nil {
		return facts{}, &os.PathError{Op: "fstatfs", Path: file.Name(), Err: err}
	}
	return facts{
		deviceMajor: got.deviceMajor,
		deviceMinor: got.deviceMinor,
		number:      got.number,
		mode:        got.mode,
		size:        got.size,
		mount:       got.mount,
		isMount:     got.attributes&isRootOfMount != 0,
		isReadOnly:  around.Flags&readOnlyMount != 0,
		isInMemory:  around.Type == memoryFiles,
	}, nil
}

// checks holds what must be true of the mounts of a tent.
type checks struct {
	visible []visibleCheck
	hidden  []hiddenCheck
	covers  []cover
}

// visibleCheck is about what a program in the tent finds at path.
type visibleCheck struct {
	path  string
	holds func(seen facts) bool
}

// hiddenCheck is about a mount at the source's own path that another mount can cover.
type hiddenCheck struct {
	from           *source
	mustBeReadOnly bool
}

// addMount adds the check of a source that is mounted at path.
func (all *checks) addMount(from *source, path string, isReadOnly bool) {
	all.visible = append(all.visible, visibleCheck{path, func(seen facts) bool {
		return seen.isMount && seen.isSameFile(from.known) && seen.isReadOnly == (isReadOnly || from.known.isReadOnly)
	}})
}

// addClosed adds the check of an empty file or folder in memory that closes or covers path.
// mode holds its kind and rights.
func (all *checks) addClosed(path string, mode uint16) {
	all.visible = append(all.visible, visibleCheck{path, func(seen facts) bool {
		isEmpty := mode&syscall.S_IFMT != syscall.S_IFREG || seen.size == 0
		return seen.isMount && seen.isInMemory && seen.isReadOnly && seen.mode == mode && isEmpty
	}})
}

// addCopy adds the check of a file in memory that covers the real file at path.
func (all *checks) addCopy(path string, real facts) {
	all.visible = append(all.visible, visibleCheck{path, func(seen facts) bool {
		return seen.isMount && seen.isInMemory && !seen.isSameFile(real)
	}})
}

// addSealedCopy adds the check of a read-only file in memory at path.
func (all *checks) addSealedCopy(path string) {
	all.visible = append(all.visible, visibleCheck{path, func(seen facts) bool {
		return seen.isMount && seen.isInMemory && seen.isReadOnly
	}})
}

// addReadOnly adds the check of a folder of the tent's own that nothing can be written in.
func (all *checks) addReadOnly(path string) {
	all.visible = append(all.visible, visibleCheck{path, func(seen facts) bool { return seen.isMount && seen.isReadOnly }})
}

// addHidden adds the check of a source that is mounted at its own path and may be covered there.
func (all *checks) addHidden(from *source, mustBeReadOnly bool) {
	all.hidden = append(all.hidden, hiddenCheck{from, mustBeReadOnly})
}

// run checks the mounts that the process sees, and returns a MisplacedError for the first that is wrong.
func (all *checks) run(process int) error {
	folder := filepath.Join("/proc", strconv.Itoa(process))
	// The mounts that hold folders in place come first, since a link there makes those further in wrong too.
	if err := all.runHidden(filepath.Join(folder, "mountinfo")); err != nil {
		return err
	}
	root, err := os.OpenFile(filepath.Join(folder, "root"), onlyPath|syscall.O_DIRECTORY, 0)
	if err != nil {
		return &MisplacedError{Err: err}
	}
	defer root.Close()
	for _, one := range all.visible {
		seen, err := factsIn(root, one.path)
		if err != nil || !one.holds(seen) {
			return &MisplacedError{Path: one.path, Err: err}
		}
	}
	return all.runCovers(root)
}

// factsIn returns the facts about what lies at path when root is the top folder.
func factsIn(root *os.File, path string) (facts, error) {
	file, err := safepath.OpenIn(root, path)
	if err != nil {
		return facts{}, err
	}
	defer file.Close()
	return readFacts(file)
}

// runHidden makes the hidden checks on the mounts that the file mountsInTent lists.
func (all *checks) runHidden(mountsInTent string) error {
	if len(all.hidden) == 0 {
		return nil
	}
	inTent, err := readMounts(mountsInTent)
	if err != nil {
		return &MisplacedError{Err: err}
	}
	outside, err := readMounts("/proc/self/mountinfo")
	if err != nil {
		return &MisplacedError{Err: err}
	}
	atPath := map[string][]mounted{}
	for _, one := range inTent {
		atPath[one.path] = append(atPath[one.path], one)
	}
	byNumber := map[uint64]mounted{}
	for _, one := range outside {
		byNumber[one.number] = one
	}
	for _, one := range all.hidden {
		path := one.from.path
		around, isKnown := byNumber[one.from.known.mount]
		if !isKnown || !place.Covers(around.path, path) {
			return &MisplacedError{Path: path, Err: fmt.Errorf("the mount it lies in outside, number %d, is not listed at a folder around it",
				one.from.known.mount)}
		}
		top := filepath.Join(around.top, strings.TrimPrefix(path, around.path))
		isRight := func(at mounted) bool {
			return at.device == around.device && at.top == top && (at.isReadOnly || !one.mustBeReadOnly)
		}
		if !slices.ContainsFunc(atPath[path], isRight) {
			return &MisplacedError{Path: path}
		}
	}
	return nil
}

// mounted is a line of mountinfo.
type mounted struct {
	number uint64
	device string
	// top is the path on the device of what is mounted.
	top string
	// path is where it is mounted.
	path       string
	isReadOnly bool
}

// readMounts returns the mounts that a mountinfo file lists.
func readMounts(file string) ([]mounted, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("the list of mounts cannot be read: %w", err)
	}
	var all []mounted
	for line := range strings.Lines(string(content)) {
		// The fields are the number, the one around it, the device, the top, the path and the options, and others follow.
		fields := strings.Split(line, " ")
		if len(fields) < 6 {
			return nil, fmt.Errorf("%s holds the line %q, which is no mount", file, line)
		}
		number, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s holds a mount without a number: %w", file, err)
		}
		all = append(all, mounted{
			number:     number,
			device:     fields[2],
			top:        unescapeMount(fields[3]),
			path:       unescapeMount(fields[4]),
			isReadOnly: slices.Contains(strings.Split(fields[5], ","), "ro"),
		})
	}
	return all, nil
}

// escapedByte matches a byte that the kernel writes as a backslash and three octal digits.
var escapedByte = regexp.MustCompile(`\\[0-3][0-7]{2}`)

// unescapeMount returns a path from mountinfo as it is on the disk.
func unescapeMount(text string) string {
	return escapedByte.ReplaceAllStringFunc(text, func(escaped string) string {
		digits := escaped[1:]
		return string([]byte{(digits[0]-'0')<<6 | (digits[1]-'0')<<3 | (digits[2] - '0')})
	})
}

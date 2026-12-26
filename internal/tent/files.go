// files.go gathers the open files that bwrap is given, and gives it a limit that is high enough for them.

package tent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall"
	"unsafe"

	"github.com/Knatte18/tenter/internal/terminal"
)

const (
	// firstNumber is the number of the first open file that a program gets beside its input, output and errors.
	firstNumber = 3
	// filesOfBwrap is more open files than bwrap and tenter need for themselves while the tent is made.
	filesOfBwrap = 64
	// leftFree is how many numbers, right after the socket, bwrap is given no file at,
	// so that it can open files before its limit on open files is raised.
	leftFree = 64
	// memoryFileCall is the number of the call memfd_create, which package syscall lacks.
	memoryFileCall = 319
	// closeWhenStarting is MFD_CLOEXEC.
	closeWhenStarting = 1
)

// argument is one argument of bwrap: a text, or the number of an open file when open is set.
type argument struct {
	text string
	// open may be called several times, and gives the same file each time.
	open func() (*os.File, error)
}

// files holds the open files that bwrap is given, in the order of their numbers there.
type files struct {
	list []*os.File
}

// add gives bwrap a file, and returns the number the file has there.
func (given *files) add(file *os.File) string {
	given.list = append(given.list, file)
	return strconv.Itoa(firstNumber + len(given.list) - 1)
}

// open returns the arguments as text, with the files among them opened and given to bwrap.
func (given *files) open(arguments []argument) ([]string, error) {
	text := make([]string, 0, len(arguments))
	for _, one := range arguments {
		if one.open == nil {
			text = append(text, one.text)
			continue
		}
		file, err := one.open()
		if err != nil {
			return nil, err
		}
		text = append(text, given.add(file))
	}
	return text, nil
}

// close closes tenter's own hold on the files.
func (given *files) close() {
	for _, file := range given.list {
		file.Close()
	}
}

// ends holds both ends of what tenter and the tent talk through.
type ends struct {
	streams                   *terminal.Streams
	socket, theirSocket       *os.File
	info, theirInfo           *os.File
	arguments, theirArguments *os.File
}

// openEnds opens the program's terminal or pipes, and the socket pair and pipes that tenter itself uses.
func openEnds(outer terminal.Outer) (*ends, error) {
	opened := &ends{}
	var err error
	if opened.streams, err = terminal.Open(outer); err != nil {
		return nil, err
	}
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err == nil {
		opened.socket = os.NewFile(uintptr(pair[0]), "socket")
		opened.theirSocket = os.NewFile(uintptr(pair[1]), "socket in the tent")
		opened.info, opened.theirInfo, err = os.Pipe()
	}
	if err == nil {
		opened.theirArguments, opened.arguments, err = os.Pipe()
	}
	if err != nil {
		opened.closeOurs()
		opened.closeTheirs()
		return nil, err
	}
	return opened, nil
}

// closeTheirs closes the ends that only the tent uses.
func (opened *ends) closeTheirs() {
	opened.streams.CloseTheirs()
	opened.theirSocket.Close()
	opened.theirInfo.Close()
	opened.theirArguments.Close()
}

// closeOurs closes the ends that tenter uses.
func (opened *ends) closeOurs() {
	opened.streams.Close()
	opened.socket.Close()
	opened.info.Close()
	opened.arguments.Close()
}

// withContent returns an option with an open file that holds content.
func withContent(option string, content []byte) []argument {
	return []argument{{text: option}, {open: func() (*os.File, error) {
		name := []byte("content\x00")
		// A pipe would hold only a part of a large file.
		number, _, errno := syscall.Syscall(memoryFileCall, uintptr(unsafe.Pointer(&name[0])), closeWhenStarting, 0)
		if errno != 0 {
			return nil, os.NewSyscallError("memfd_create", errno)
		}
		file := os.NewFile(number, "content")
		_, writeErr := file.Write(content)
		_, seekErr := file.Seek(0, io.SeekStart)
		if err := errors.Join(writeErr, seekErr); err != nil {
			file.Close()
			return nil, err
		}
		return file, nil
	}}}
}

// withFile returns an option with a file that is open already.
func withFile(option string, file *os.File) []argument {
	return []argument{{text: option}, {open: func() (*os.File, error) { return file, nil }}}
}

// checkOpenFiles refuses arguments with more open files than bwrap can be started with under the hard limit.
func checkOpenFiles(arguments []argument) error {
	needed := uint64(firstNumber + leftFree + filesOfBwrap)
	for _, one := range arguments {
		if one.open != nil {
			needed++
		}
	}
	// The numbers left free move files to higher numbers when bwrap is started,
	// and each of those is first copied to a number above all of them.
	needed *= 2
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return err
	}
	if needed > limit.Max {
		return fmt.Errorf("the tent needs %d open files, and the hard limit is %d: "+
			"raise the limit, which ulimit -Hn shows, or open fewer places with --write", needed, limit.Max)
	}
	return nil
}

// raiseOpenFiles lets a process have given open files beside its own, and returns the soft limit it had.
// The limit of this process is another one, since Go raises it before any code of tenter's runs.
func raiseOpenFiles(process, given int) (uint64, error) {
	var had syscall.Rlimit
	if err := limitProcess(process, nil, &had); err != nil {
		return 0, err
	}
	raised := had
	raised.Cur = min(max(had.Cur, uint64(firstNumber+given+filesOfBwrap)), had.Max)
	return had.Cur, limitProcess(process, &raised, nil)
}

// limitProcess sets the limit on open files of a process, reads it, or both. Either limit may be nil.
func limitProcess(process int, set, had *syscall.Rlimit) error {
	_, _, errno := syscall.RawSyscall6(syscall.SYS_PRLIMIT64, uintptr(process), syscall.RLIMIT_NOFILE,
		uintptr(unsafe.Pointer(set)), uintptr(unsafe.Pointer(had)), 0, 0)
	if errno != 0 {
		return fmt.Errorf("the limit on open files of bwrap: %w", errno)
	}
	return nil
}

// null returns an option with an open file that is empty.
func null(option string) []argument {
	return []argument{{text: option}, {open: func() (*os.File, error) { return os.Open(os.DevNull) }}}
}

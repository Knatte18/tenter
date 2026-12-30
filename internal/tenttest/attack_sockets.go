// attack_sockets.go talks to programs through socket files, both those outside the tent and those in it.
// It also uses what a limit on sockets could get in the way of: a debugger's calls, and Landlock itself.

package tenttest

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// SocketFile is a program outside the tents that listens at a socket file.
type SocketFile struct {
	path   string
	socket int
}

// ListenAt returns a program that listens at path until the test ends. It makes the folder that the file lies in.
func ListenAt(t *testing.T, path string) *SocketFile {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	listening := &SocketFile{path: path}
	t.Cleanup(func() { syscall.Close(listening.socket) })
	listening.listen(t)
	return listening
}

// listen makes the socket file and listens at it.
func (listening *SocketFile) listen(t *testing.T) {
	t.Helper()
	socket, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	listening.socket = socket
	if err := errors.Join(syscall.Bind(socket, &syscall.SockaddrUnix{Name: listening.path}), syscall.Listen(socket, 8)); err != nil {
		t.Fatal(err)
	}
}

// StartAgain ends the program and starts it again, with a new file at the same path.
func (listening *SocketFile) StartAgain(t *testing.T) {
	t.Helper()
	if err := errors.Join(syscall.Close(listening.socket), os.Remove(listening.path)); err != nil {
		t.Fatal(err)
	}
	listening.listen(t)
}

// Reached returns how many connections the program got since it was last asked.
func (listening *SocketFile) Reached(t *testing.T) int {
	t.Helper()
	return acceptAll(t, listening.socket)
}

// acceptAll takes every connection that waits at socket, which must not block, and returns how many there were.
func acceptAll(t *testing.T, socket int) int {
	t.Helper()
	for reached := 0; ; reached++ {
		connection, _, err := syscall.Accept4(socket, syscall.SOCK_CLOEXEC)
		if errors.Is(err, syscall.EAGAIN) {
			return reached
		} else if err != nil {
			t.Fatal(err)
		}
		syscall.Close(connection)
	}
}

// HasLandlock reports whether the kernel has Landlock, in any version.
func HasLandlock() bool {
	_, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	return errno == 0
}

// LimitsSockets reports whether the kernel's Landlock can keep a process from sockets by their paths.
func LimitsSockets() bool {
	const firstWithSockets = 9
	version, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	return errno == 0 && version >= firstWithSockets
}

// reachSockets connects to each of paths, and writes one line for each, with the path and the error.
func reachSockets(paths []string) error {
	for _, path := range paths {
		connection, err := net.Dial("unix", path)
		if err == nil {
			connection.Close()
		}
		number := syscall.Errno(0)
		if err != nil && !errors.As(err, &number) {
			return err
		}
		fmt.Printf("%q %d\n", path, int(number))
	}
	return nil
}

// sayToSocket sends the last of arguments to the socket in the first, after as many spaces as the second says.
// It writes all that it is answered, also when the other side stopped reading before the end.
func sayToSocket(arguments []string) error {
	spaces, err := strconv.Atoi(arguments[1])
	if err != nil {
		return err
	}
	connection, err := net.Dial("unix", arguments[0])
	if err != nil {
		return err
	}
	defer connection.Close()
	_, err = io.WriteString(connection, strings.Repeat(" ", spaces)+arguments[2])
	if err != nil && !errors.Is(err, syscall.EPIPE) {
		return err
	}
	_, err = io.Copy(os.Stdout, connection)
	if errors.Is(err, syscall.ECONNRESET) {
		return nil
	}
	return err
}

// holdSocket opens as many connections to the socket in the first of arguments as the second says, and sends nothing.
// It writes "held" when it has them, and keeps them until its input ends.
func holdSocket(arguments []string) error {
	wanted, err := strconv.Atoi(arguments[1])
	if err != nil {
		return err
	}
	for range wanted {
		connection, err := net.Dial("unix", arguments[0])
		if err != nil {
			return err
		}
		defer connection.Close()
	}
	fmt.Println("held")
	_, err = io.Copy(io.Discard, os.Stdin)
	return err
}

// answerAtSocket listens at the path given, writes that it is ready, and answers one connection.
func answerAtSocket(arguments []string) error {
	listener, err := net.Listen("unix", arguments[0])
	if err != nil {
		return err
	}
	defer listener.Close()
	fmt.Println("ready")
	connection, err := listener.Accept()
	if err != nil {
		return err
	}
	_, err = io.WriteString(connection, "answered")
	return errors.Join(err, connection.Close())
}

// talkThroughSockets has another process listen at each of paths, and writes what that one answers.
func talkThroughSockets(paths []string) error {
	for _, path := range paths {
		other := exec.Command(os.Args[0], attackWord, "answer", path)
		said, err := other.StdoutPipe()
		if err != nil {
			return err
		}
		if err := other.Start(); err != nil {
			return err
		}
		if _, err := bufio.NewReader(said).ReadString('\n'); err != nil {
			return errors.Join(err, other.Wait())
		}
		connection, err := net.Dial("unix", path)
		if err != nil {
			return errors.Join(err, other.Process.Kill(), other.Wait())
		}
		answer, err := io.ReadAll(connection)
		if err := errors.Join(err, connection.Close(), other.Wait()); err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", path, answer)
	}
	return nil
}

// useTools debugs a process of its own, and then limits itself with Landlock so that it can read no file.
// It writes what came of each.
func useTools([]string) error {
	// Only the thread that debugs a process can let it go, and Landlock limits one thread.
	runtime.LockOSThread()
	debugged := exec.Command(os.Args[0], attackWord, "wait")
	input, err := debugged.StdinPipe()
	if err != nil {
		return err
	}
	if err := debugged.Start(); err != nil {
		return err
	}
	err = syscall.PtraceAttach(debugged.Process.Pid)
	if err == nil {
		_, err = syscall.Wait4(debugged.Process.Pid, nil, 0, nil)
	}
	if err == nil {
		err = syscall.PtraceDetach(debugged.Process.Pid)
	}
	fmt.Println("debugger:", err)
	// The debugger can have seen another signal than the stop that it asked for, which then still holds the process.
	if err := errors.Join(debugged.Process.Signal(syscall.SIGCONT), input.Close(), debugged.Wait()); err != nil {
		return err
	}

	limits := unix.LandlockRulesetAttr{Access_fs: unix.LANDLOCK_ACCESS_FS_READ_FILE}
	rules, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits.Access_fs), 0)
	if errno != 0 {
		return errno
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rules, 0, 0); errno != 0 {
		return errno
	}
	_, err = syscall.Open("/etc/passwd", syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	fmt.Println("limits of its own:", err)
	return nil
}

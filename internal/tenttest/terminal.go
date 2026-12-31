// terminal.go holds a terminal that a test has the outer side of.

package tenttest

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Terminal is a terminal whose keys and window the test controls.
type Terminal struct {
	outer *os.File
	// inner stays open, so that the terminal can be asked about its settings when no program has it.
	inner *os.File

	mutex sync.Mutex
	// written is what programs have written and the test has not waited for yet.
	written string
	// changed holds a value when written may have grown.
	changed chan struct{}
}

// NewTerminal returns a terminal with a window of the given size, which is gone when the test ends.
func NewTerminal(t *testing.T, rows, columns int) *Terminal {
	t.Helper()
	outer, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { outer.Close() })
	var locked, number int32
	control(t, outer, syscall.TIOCSPTLCK, unsafe.Pointer(&locked))
	control(t, outer, syscall.TIOCGPTN, unsafe.Pointer(&number))
	inner, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { inner.Close() })
	terminal := &Terminal{outer: outer, inner: inner, changed: make(chan struct{}, 1)}
	terminal.SetSize(t, rows, columns)
	go terminal.read()
	return terminal
}

// read gathers what programs write, until the terminal is closed.
func (terminal *Terminal) read() {
	buffer := make([]byte, 4096)
	for {
		count, err := terminal.outer.Read(buffer)
		if err != nil {
			return
		}
		terminal.mutex.Lock()
		terminal.written += string(buffer[:count])
		terminal.mutex.Unlock()
		select {
		case terminal.changed <- struct{}{}:
		default:
		}
	}
}

// Start starts command from the terminal, in a session of its own. It is killed when the test ends.
func (terminal *Terminal) Start(t *testing.T, command *exec.Cmd) {
	t.Helper()
	command.Stdin, command.Stdout, command.Stderr = terminal.inner, terminal.inner, terminal.inner
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
}

// HangUp closes the outer side of the terminal, as closing its window does.
func (terminal *Terminal) HangUp(t *testing.T) {
	t.Helper()
	if err := terminal.outer.Close(); err != nil {
		t.Fatal(err)
	}
}

// Type presses the keys of text, where "\r" is Enter and "\x1a" is Ctrl-Z.
func (terminal *Terminal) Type(t *testing.T, text string) {
	t.Helper()
	if _, err := terminal.outer.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// WaitFor waits until programs have written text, after what was waited for last.
// It returns what stands between the two.
// The terminal itself writes what is typed too.
func (terminal *Terminal) WaitFor(t *testing.T, text string) string {
	t.Helper()
	const longest = 30 * time.Second
	tooLate := time.After(longest)
	for {
		terminal.mutex.Lock()
		written := terminal.written
		before, after, isFound := strings.Cut(written, text)
		if isFound {
			terminal.written = after
		}
		terminal.mutex.Unlock()
		if isFound {
			return before
		}
		select {
		case <-terminal.changed:
		case <-tooLate:
			t.Fatalf("the terminal shows %q; want %q", written, text)
		}
	}
}

// SetSize gives the window another size.
func (terminal *Terminal) SetSize(t *testing.T, rows, columns int) {
	t.Helper()
	size := [4]uint16{uint16(rows), uint16(columns)}
	control(t, terminal.inner, syscall.TIOCSWINSZ, unsafe.Pointer(&size))
}

// Settings returns the settings of the terminal, such as whether it shows what is typed.
func (terminal *Terminal) Settings(t *testing.T) syscall.Termios {
	t.Helper()
	var settings syscall.Termios
	control(t, terminal.inner, syscall.TCGETS, unsafe.Pointer(&settings))
	return settings
}

// control makes the system call ioctl on a terminal, with an argument that the request reads or fills in.
func control(t *testing.T, file *os.File, request uintptr, argument unsafe.Pointer) {
	t.Helper()
	connection, err := file.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var errno syscall.Errno
	err = connection.Control(func(number uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, number, request, uintptr(argument))
	})
	if err != nil {
		t.Fatal(err)
	}
	if errno != 0 {
		t.Fatalf("ioctl %#x: %v", request, errno)
	}
}

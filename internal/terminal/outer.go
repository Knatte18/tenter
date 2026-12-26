// Package terminal carries input, output and errors between a program and whoever runs it.
// The program gets a terminal of its own when it is run from one, and pipes otherwise,
// so that it never holds a file from outside.
// The outer terminal can be taken for the program and given back, any number of times.
package terminal

import (
	"io"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/term"
)

// Outer says which of the input, output and errors that this process was given are a terminal.
type Outer struct {
	// input is nil when input does not come from a terminal.
	input *os.File
	// output is set only when both input and output are terminals.
	output *os.File
	// takesErrors is set only when all three are terminals.
	takesErrors bool
}

// Look finds out which of the three are terminals.
func Look(input io.Reader, output, errors io.Writer) Outer {
	var found Outer
	found.input = asTerminal(input)
	if found.input != nil {
		found.output = asTerminal(output)
	}
	found.takesErrors = found.output != nil && asTerminal(errors) != nil
	return found
}

// IsTerminal reports whether stream is an open terminal.
func IsTerminal(stream any) bool {
	return asTerminal(stream) != nil
}

// asTerminal returns stream as an open terminal, and nil when it is anything else.
func asTerminal(stream any) *os.File {
	file, isFile := stream.(*os.File)
	if !isFile || !term.IsTerminal(int(file.Fd())) {
		return nil
	}
	return file
}

// isInForeground reports whether this process is in the group that the terminal of its input belongs to now.
// Any other process is stopped by the kernel when it reads or changes the terminal.
func (outer Outer) isInForeground() bool {
	var group int32
	err := control(outer.input, syscall.TIOCGPGRP, unsafe.Pointer(&group))
	return err == nil && int(group) == syscall.Getpgrp()
}

// windowSize is struct winsize from asm-generic/termios.h.
type windowSize struct {
	rows, columns uint16
	width, height uint16
}

// copySize gives the terminal to the window size of the outer terminal.
func (outer Outer) copySize(to *os.File) error {
	var size windowSize
	if err := control(outer.output, syscall.TIOCGWINSZ, unsafe.Pointer(&size)); err != nil {
		return err
	}
	return control(to, syscall.TIOCSWINSZ, unsafe.Pointer(&size))
}

// copySettings gives the terminal to the settings of the outer terminal, such as which key erases.
func (outer Outer) copySettings(to *os.File) error {
	var settings syscall.Termios
	if err := control(outer.input, syscall.TCGETS, unsafe.Pointer(&settings)); err != nil {
		return err
	}
	return control(to, syscall.TCSETS, unsafe.Pointer(&settings))
}

// control makes the system call ioctl on an open file, with an argument that the request reads or fills in.
func control(file *os.File, request uintptr, argument unsafe.Pointer) error {
	connection, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	err = connection.Control(func(number uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, number, request, uintptr(argument))
	})
	if err != nil {
		return err
	}
	if errno != 0 {
		return os.NewSyscallError("ioctl", errno)
	}
	return nil
}

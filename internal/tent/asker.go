// asker.go asks a program that replaced the tent's first one to end, from outside the tent.

package tent

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// asker can ask the program in a tent to end.
type asker struct {
	// first is the number of the tent's first process, which is bwrap's own and has the program as its only child.
	first int
	// file holds on to that process.
	file int
}

// holdAsker returns an asker for the tent whose first process has the number given. That process must be running.
func holdAsker(firstProcess int) (*asker, error) {
	file, err := unix.PidfdOpen(firstProcess, 0)
	if err != nil {
		return nil, fmt.Errorf("tenter cannot hold the first process of the tent: %w", err)
	}
	return &asker{first: firstProcess, file: file}, nil
}

// release lets go of the first process.
func (held *asker) release() {
	unix.Close(held.file)
}

// askWhen asks the program to end when asked is closed, until the function it returns is called.
func (held *asker) askWhen(asked <-chan struct{}) (stop func()) {
	stopped, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-asked:
			held.ask()
		case <-stopped:
		}
	}()
	return func() {
		close(stopped)
		<-done
	}
}

// ask sends SIGTERM to the program, unless it has ended.
func (held *asker) ask() {
	program := held.program()
	if program == 0 {
		return
	}
	file, err := unix.PidfdOpen(program, 0)
	if err != nil {
		return
	}
	defer unix.Close(file)
	// Either number can have gone to another process before this one was held.
	// While the first process is there, its number is its own, and so are its children.
	if held.program() == program && unix.PidfdSendSignal(held.file, 0, nil, 0) == nil {
		_ = unix.PidfdSendSignal(file, syscall.SIGTERM, nil, 0)
	}
}

// program returns the number of the program outside the tent, and 0 when it has ended.
func (held *asker) program() int {
	children, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", held.first, held.first))
	if err != nil {
		return 0
	}
	number, err := strconv.Atoi(strings.TrimSpace(string(children)))
	if err != nil {
		return 0
	}
	return number
}

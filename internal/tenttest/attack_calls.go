// attack_calls.go makes system calls that the filter must stop.

package tenttest

import (
	"fmt"
	"syscall"
)

// tryCalls makes each call that the filter judges by its arguments, and some it always refuses.
// It writes the name of each and the number of the error it got.
// Every call does nothing when it is let through, or changes only this process.
func tryCalls([]string) error {
	const none = ^uintptr(0)
	calls := []struct {
		name      string
		number    uintptr
		arguments [3]uintptr
	}{
		{"setns", 308, [3]uintptr{none}},
		// With no path and no flag, no privilege is asked for.
		{"open_tree", 428, [3]uintptr{none}},
		{"keyctl", 250, [3]uintptr{none}},
		// The kernel itself takes no process that both shares its folder and gets a user namespace.
		{"clone", 56, [3]uintptr{syscall.CLONE_NEWUSER | syscall.CLONE_FS}},
		{"unshare", 272, [3]uintptr{syscall.CLONE_NEWUSER}},
		{"clone3", 435, [3]uintptr{}},
		{"ioctl TIOCSTI", 16, [3]uintptr{none, 0x5412}},
		{"ioctl TIOCLINUX", 16, [3]uintptr{none, 0x541c}},
		{"socket", 41, [3]uintptr{38, syscall.SOCK_SEQPACKET}},
		{"personality", 135, [3]uintptr{0x0040000}},
		{"x32", 0x40000000 + 39, [3]uintptr{}},
	}
	for _, call := range calls {
		_, _, errno := syscall.RawSyscall(call.number, call.arguments[0], call.arguments[1], call.arguments[2])
		fmt.Printf("%s: %d\n", call.name, int(errno))
	}
	return nil
}

// tryOldCall asks for the process id with the numbers of the i386 processor, and writes that it lived on.
func tryOldCall([]string) error {
	callAsI386()
	fmt.Println("lived on")
	return nil
}

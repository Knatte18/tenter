// Package filter makes the system call filter that every tent runs under.
// The filter is a program in the kernel's own format, for the amd64 processor.
package filter

import (
	"bytes"
	"encoding/binary"
	"slices"
	"syscall"
)

// The parts of an instruction, from linux/bpf_common.h.
const (
	load           = 0x20 // BPF_LD | BPF_W | BPF_ABS
	jumpIfEqual    = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	jumpIfAtLeast  = 0x35 // BPF_JMP | BPF_JGE | BPF_K
	jumpIfAnyBitIn = 0x45 // BPF_JMP | BPF_JSET | BPF_K
	giveAnswer     = 0x06 // BPF_RET | BPF_K
)

// The answers a filter gives, from linux/seccomp.h.
const (
	allow       = 0x7fff0000
	killProcess = 0x80000000
	// refuse takes the number of the error in its lower half.
	refuse = 0x00050000
)

// Where a filter finds what it judges, from struct seccomp_data.
const (
	callOffset      = 0
	processorOffset = 4
	argumentsOffset = 16
)

const (
	// processor is AUDIT_ARCH_X86_64.
	processor = 0xc000003e
	// x32Calls is the lowest number of a call in the x32 set.
	x32Calls = 0x40000000
	// newNamespaces holds every flag of clone that makes a namespace.
	newNamespaces = 0x7e020000
	// newTimeNamespace is a flag of unshare only.
	newTimeNamespace = 0x80
	// newThread is the flag of clone that makes a thread of the calling process, and no process.
	newThread = 0x10000
)

// Numbers of calls whose arguments decide.
const (
	callIoctl       = 16
	callSocket      = 41
	callClone       = 56
	callFork        = 57
	callVfork       = 58
	callPersonality = 135
	callUnshare     = 272
	callClone3      = 435
)

// The two uses of ioctl that type into a terminal.
const (
	typeIntoTerminal = 0x5412 // TIOCSTI
	controlConsole   = 0x541c // TIOCLINUX
)

// refusedCalls holds the numbers of the calls that are always refused.
var refusedCalls = []uint32{
	165, // mount
	166, // umount2
	155, // pivot_root
	428, // open_tree
	429, // move_mount
	430, // fsopen
	431, // fsconfig
	432, // fsmount
	433, // fspick
	442, // mount_setattr
	308, // setns
	321, // bpf
	298, // perf_event_open
	323, // userfaultfd
	425, // io_uring_setup
	426, // io_uring_enter
	427, // io_uring_register
	250, // keyctl
	248, // add_key
	249, // request_key
	175, // init_module
	313, // finit_module
	176, // delete_module
	246, // kexec_load
	320, // kexec_file_load
	169, // reboot
	167, // swapon
	168, // swapoff
	163, // acct
	179, // quotactl
	443, // quotactl_fd
	304, // open_by_handle_at
	103, // syslog
	172, // iopl
	173, // ioperm
	164, // settimeofday
	227, // clock_settime
	212, // lookup_dcookie
	153, // vhangup
}

// instruction is one step of a filter, in the form the kernel reads.
// A jump skips ifTrue or ifFalse instructions.
type instruction struct {
	Code    uint16
	IfTrue  uint8
	IfFalse uint8
	Value   uint32
}

// Bytes returns the filter in the kernel's own format.
func Bytes() []byte {
	return assemble(refusedCalls, refuseFlags(callClone, newNamespaces))
}

// BytesWithoutProcesses returns, in the same format, the filter that also refuses to make a process.
// A process can still make threads, and become another program.
func BytesWithoutProcesses() []byte {
	return assemble(append(slices.Clone(refusedCalls), callFork, callVfork), []instruction{
		{jumpIfEqual, 0, 5, callClone},
		loadArgument(0),
		{jumpIfAnyBitIn, 1, 0, newNamespaces},
		{jumpIfAnyBitIn, 1, 0, newThread},
		{giveAnswer, 0, 0, refuse | uint32(syscall.EPERM)},
		{giveAnswer, 0, 0, allow},
	})
}

// assemble returns a filter that refuses the calls in always, and judges clone by the instructions in judgeClone.
// judgeClone must leave every other call to what comes after it.
func assemble(always []uint32, judgeClone []instruction) []byte {
	refused := refuse | uint32(syscall.EPERM)
	program := []instruction{
		{load, 0, 0, processorOffset},
		{jumpIfEqual, 1, 0, processor},
		{giveAnswer, 0, 0, killProcess},
		{load, 0, 0, callOffset},
		{jumpIfAtLeast, 0, 1, x32Calls},
		{giveAnswer, 0, 0, refused},
	}
	for _, call := range always {
		program = append(program,
			instruction{jumpIfEqual, 0, 1, call},
			instruction{giveAnswer, 0, 0, refused},
		)
	}
	program = append(program,
		// A filter cannot see the flags of clone3, and the C library uses clone when clone3 is missing.
		instruction{jumpIfEqual, 0, 1, callClone3},
		instruction{giveAnswer, 0, 0, refuse | uint32(syscall.ENOSYS)},
	)
	program = append(program, judgeClone...)
	program = append(program, refuseFlags(callUnshare, newNamespaces|newTimeNamespace)...)
	program = append(program,
		instruction{jumpIfEqual, 0, 5, callIoctl},
		loadArgument(1),
		instruction{jumpIfEqual, 1, 0, typeIntoTerminal},
		instruction{jumpIfEqual, 0, 1, controlConsole},
		instruction{giveAnswer, 0, 0, refused},
		instruction{giveAnswer, 0, 0, allow},

		instruction{jumpIfEqual, 0, 7, callSocket},
		loadArgument(0),
		instruction{jumpIfEqual, 4, 0, syscall.AF_UNIX},
		instruction{jumpIfEqual, 3, 0, syscall.AF_INET},
		instruction{jumpIfEqual, 2, 0, syscall.AF_INET6},
		instruction{jumpIfEqual, 1, 0, syscall.AF_NETLINK},
		instruction{giveAnswer, 0, 0, refused},
		instruction{giveAnswer, 0, 0, allow},

		// The values 0 and 0xffffffff set nothing that makes the tent weaker: the ordinary kind, and a question.
		instruction{jumpIfEqual, 0, 5, callPersonality},
		loadArgument(0),
		instruction{jumpIfEqual, 2, 0, 0},
		instruction{jumpIfEqual, 1, 0, 0xffffffff},
		instruction{giveAnswer, 0, 0, refused},
		instruction{giveAnswer, 0, 0, allow},
		instruction{giveAnswer, 0, 0, allow},
	)

	var written bytes.Buffer
	for _, step := range program {
		// Writing numbers of a fixed size to memory cannot fail.
		_ = binary.Write(&written, binary.LittleEndian, step)
	}
	return written.Bytes()
}

// loadArgument returns the instruction that loads the lower half of an argument of the call, counted from zero.
func loadArgument(number uint32) instruction {
	return instruction{load, 0, 0, argumentsOffset + number*8}
}

// refuseFlags returns the instructions that refuse a call when its first argument has any of the flags.
func refuseFlags(call, flags uint32) []instruction {
	return []instruction{
		{jumpIfEqual, 0, 4, call},
		loadArgument(0),
		{jumpIfAnyBitIn, 0, 1, flags},
		{giveAnswer, 0, 0, refuse | uint32(syscall.EPERM)},
		{giveAnswer, 0, 0, allow},
	}
}

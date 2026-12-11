//go:build linux && (amd64 || arm64)

// restrict_filter_linux.go builds the static seccomp filter every restricted process carries.
// It holds the small label-resolving assembler for classic BPF that the filter is written with.

package landlock

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// The offsets of a system call's fields in the data a seccomp filter reads.
const (
	seccompNumberOffset       = 0
	seccompArchitectureOffset = 4
	// The low 32-bit word of the first argument, on the little-endian amd64 and arm64.
	seccompFirstArgumentOffset = 16
)

// restrictionFilter returns the restriction's seccomp filter as a classic BPF program with no listener.
// It refuses with ENOSYS every system call of a foreign ABI, and clone3, so glibc and Go fall back to clone.
// Under filter's RefuseIOURingSetup it refuses io_uring_setup with ENOSYS too.
// It kills the process, running no signal handler, on a native prctl call whose option is ProbeOption.
// It allows every other call, connect included.
func restrictionFilter(filter Filter) []unix.SockFilter {
	var p filterProgram
	p.load(seccompArchitectureOffset)
	p.jumpIfEqual(nativeAuditArch, "", "refuse")
	p.load(seccompNumberOffset)
	if foreignSyscallBit != 0 {
		p.jumpIfSet(foreignSyscallBit, "refuse", "")
	}
	p.jumpIfEqual(unix.SYS_CLONE3, "refuse", "")
	if filter.RefuseIOURingSetup {
		p.jumpIfEqual(unix.SYS_IO_URING_SETUP, "refuse", "")
	}
	p.jumpIfEqual(unix.SYS_PRCTL, "", "allow")
	// prctl takes its option as an int, so the kernel reads the low word alone.
	p.load(seccompFirstArgumentOffset)
	p.jumpIfEqual(ProbeOption, "kill", "allow")
	p.label("refuse")
	p.ret(unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS))
	p.label("kill")
	// SECCOMP_RET_TRAP would not end a Go process by SIGSYS: its runtime catches the signal.
	p.ret(unix.SECCOMP_RET_KILL_PROCESS)
	p.label("allow")
	p.ret(unix.SECCOMP_RET_ALLOW)
	return p.assemble()
}

// filterProgram builds a classic BPF program whose jumps name labels, resolved once every label is placed.
// A jump target of "" is the next instruction, and every jump goes forward.
type filterProgram struct {
	instructions []unix.SockFilter
	labels       map[string]int
	jumps        []labelledJump
}

// labelledJump is the conditional jump at instruction index at, with the labels it goes to.
type labelledJump struct {
	at              int
	ifTrue, ifFalse string
}

// load loads the 32-bit word at offset of the system call's data.
func (p *filterProgram) load(offset uint32) {
	p.instructions = append(p.instructions, unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset})
}

// jumpIfEqual jumps to ifTrue when the loaded word equals value, else to ifFalse.
func (p *filterProgram) jumpIfEqual(value uint32, ifTrue, ifFalse string) {
	p.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, value, ifTrue, ifFalse)
}

// jumpIfSet jumps to ifTrue when the loaded word has a bit of mask set, else to ifFalse.
func (p *filterProgram) jumpIfSet(mask uint32, ifTrue, ifFalse string) {
	p.jump(unix.BPF_JMP|unix.BPF_JSET|unix.BPF_K, mask, ifTrue, ifFalse)
}

// jump appends the conditional jump code over value, whose offsets assemble resolves.
func (p *filterProgram) jump(code uint16, value uint32, ifTrue, ifFalse string) {
	p.jumps = append(p.jumps, labelledJump{at: len(p.instructions), ifTrue: ifTrue, ifFalse: ifFalse})
	p.instructions = append(p.instructions, unix.SockFilter{Code: code, K: value})
}

// ret ends the program with the seccomp action value.
func (p *filterProgram) ret(value uint32) {
	p.instructions = append(p.instructions, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: value})
}

// label names the next instruction.
func (p *filterProgram) label(name string) {
	if p.labels == nil {
		p.labels = map[string]int{}
	}
	p.labels[name] = len(p.instructions)
}

// assemble returns the program with every jump's offsets resolved.
// It panics on a label never placed or a jump that does not go forward within reach.
// Only a change to restrictionFilter causes either.
func (p *filterProgram) assemble() []unix.SockFilter {
	offset := func(at int, name string) uint8 {
		if name == "" {
			return 0
		}
		target, placed := p.labels[name]
		distance := target - at - 1
		if !placed || distance < 0 || distance > 255 {
			panic(fmt.Sprintf("tenter: the seccomp filter's jump at %d cannot reach %q", at, name))
		}
		return uint8(distance)
	}
	for _, jump := range p.jumps {
		p.instructions[jump.at].Jt = offset(jump.at, jump.ifTrue)
		p.instructions[jump.at].Jf = offset(jump.at, jump.ifFalse)
	}
	return p.instructions
}

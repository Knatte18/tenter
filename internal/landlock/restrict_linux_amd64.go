// restrict_linux_amd64.go names the native system call ABI of x86-64 for the restriction's seccomp filter.

package landlock

import "golang.org/x/sys/unix"

// nativeAuditArch is the architecture the seccomp filter sees for a system call of the native ABI.
const nativeAuditArch = unix.AUDIT_ARCH_X86_64

// foreignSyscallBit marks the number of an x32 system call, which shares the native architecture's value.
const foreignSyscallBit = 0x40000000

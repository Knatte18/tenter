// restrict_linux_arm64.go names the native system call ABI of arm64 for the restriction's seccomp filter.

package landlock

import "golang.org/x/sys/unix"

// nativeAuditArch is the architecture the seccomp filter sees for a system call of the native ABI.
const nativeAuditArch = unix.AUDIT_ARCH_AARCH64

// foreignSyscallBit marks the number of a foreign system call sharing the native architecture's value; arm64 has none.
const foreignSyscallBit = 0

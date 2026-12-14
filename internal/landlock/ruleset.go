// ruleset.go holds the Landlock ABI 9 filesystem rights, the Rule type and the TCP fence a restriction is built from.
// It also holds the Filter, what the seccomp filter refuses beyond what every restriction's filter refuses.

package landlock

// The Landlock ABI 9 filesystem rights, with the kernel header's bit for each.
const (
	AccessExecute    uint64 = 1 << 0
	AccessWriteFile  uint64 = 1 << 1
	AccessReadFile   uint64 = 1 << 2
	AccessReadDir    uint64 = 1 << 3
	AccessRemoveFile uint64 = 1 << 5
	AccessMakeSocket uint64 = 1 << 9
	AccessIoctlDev   uint64 = 1 << 15

	// AccessResolveUnix is LANDLOCK_ACCESS_FS_RESOLVE_UNIX, the right to connect to a unix socket file.
	// golang.org/x/sys defines no constant for it, so it carries the kernel header's value.
	AccessResolveUnix uint64 = 1 << 16

	// HandledAccess is every filesystem right Landlock ABI 9 defines, AccessResolveUnix included.
	// The ruleset handles no right of a later ABI, so a restriction behaves the same on every kernel from ABI 9.
	HandledAccess uint64 = 1<<17 - 1

	// AccessDirectoryOnly is every right that Landlock refuses on a rule whose path is not a directory.
	AccessDirectoryOnly uint64 = (1<<14 - 1) &^ (AccessExecute | AccessWriteFile | AccessReadFile)

	AccessRead     = AccessReadFile | AccessReadDir
	AccessReadExec = AccessRead | AccessExecute

	// AccessModifying is every handled right that lets a process change the filesystem:
	// all but reading, executing, device ioctl and connecting to a unix socket.
	AccessModifying = HandledAccess &^ (AccessRead | AccessExecute | AccessIoctlDev | AccessResolveUnix)
)

// Rule is one Landlock path rule of a ruleset.
type Rule struct {
	// Path is the absolute path the rule covers.
	Path string
	// Access is the mask of Landlock ABI 9 filesystem rights the rule grants.
	Access uint64
	// Source is a free-form label naming where the rule comes from; a rule built from a grant carries the grant's name.
	Source string
	// Dir reports whether Path is a directory, and not a single file.
	Dir bool
	// Listed marks a path read from its directory's listing when the start began.
	// Such a path may be gone, or name another entry, by the time the rule is opened, and the rule then grants nothing.
	// It names another entry when a link lies anywhere on it, or when it is a directory and Dir is unset or the reverse.
	// It also does when its file differs from a set Identity.
	Listed bool
	// NoLinks marks a Path that held no symbolic link, its last name included, when the rule was made.
	// Such a rule follows none.
	// A link on the path, or a directory or file where Dir says the other, fails the restriction.
	// Under Listed the rule grants nothing instead.
	// A rule without it follows every link.
	NoLinks bool
	// Identity is the file Path named when the rule was made, or zero for a rule that takes whatever Path names.
	// Only a Listed rule compares it.
	Identity FileIdentity
}

// FileIdentity names a file by its device and inode, which a rename keeps.
type FileIdentity struct {
	Device uint64
	Inode  uint64
}

// TCPFence is the Landlock TCP layer of a restriction.
type TCPFence int

const (
	// TCPUnfenced handles no network right, so the ruleset leaves every TCP bind and connect open.
	TCPUnfenced TCPFence = iota
	// TCPFenced handles binding and connecting TCP sockets and grants neither but the connects a port rule allows,
	// so a restricted process binds no TCP port and connects to none but those, on loopback included.
	TCPFenced
)

// Filter is what a restriction's seccomp filter refuses beyond what every restriction's filter refuses.
// The zero Filter refuses nothing more.
type Filter struct {
	// RefuseIOURingSetup refuses io_uring_setup with ENOSYS.
	// An io_uring worker runs a queued operation to its end in a frozen cgroup, so no freeze stops it.
	RefuseIOURingSetup bool
}

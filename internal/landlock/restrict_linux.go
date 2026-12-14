//go:build linux && (amd64 || arm64)

// restrict_linux.go asks the kernel for its Landlock ABI and applies the restriction to the calling process.
// It is built for amd64 and arm64 alone, the architectures whose native ABI the seccomp filter names.

package landlock

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"
)

// landlockRestrictSelfTsync is LANDLOCK_RESTRICT_SELF_TSYNC, which restricts every thread of the process.
// golang.org/x/sys v0.45.0 may lack it, so it carries the kernel header's value.
const landlockRestrictSelfTsync = 0x8

// pathBeneathAttrSize is the size of the kernel's packed `landlock_path_beneath_attr`.
// The struct holds a 64-bit mask and a 32-bit descriptor.
const pathBeneathAttrSize = 12

// The kernel header's values for a TCP port rule, which golang.org/x/sys v0.45.0 lacks.
const (
	// landlockRuleNetPort is LANDLOCK_RULE_NET_PORT, the rule type of a `landlock_net_port_attr`.
	landlockRuleNetPort = 2
	// netPortAttrSize is the size of the kernel's packed `landlock_net_port_attr`: a 64-bit mask and a 64-bit port.
	netPortAttrSize = 16
)

// procRoot is the proc filesystem the restriction lists the process's open descriptors through.
const procRoot = "/proc"

// seccompWayForward is the way past a kernel that refuses the restriction's seccomp filter.
const seccompWayForward = "way forward: boot a kernel of Linux 7.1 or later"

// LandlockABI asks the kernel for its Landlock ABI version.
// It answers the errno the kernel returns when Landlock is disabled or absent.
func LandlockABI() (int, error) {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0, errno
	}
	return int(abi), nil
}

// Restrict puts the calling process and all its threads under a restriction granting rules, which no process can lift.
// It first closes every descriptor the process inherited above standard error.
// A descriptor keeps the rights it was opened with after the restriction.
// It sets no_new_privs and applies a Landlock ruleset granting rules, with the signal and abstract-socket scopes.
// The ruleset carries the TCP layer tcp.
// Under TCPFenced the process may still connect to each of connectPorts; under TCPUnfenced they change nothing.
// It then installs the seccomp filter, which refuses clone3, every system call of a foreign ABI and what filter adds.
// The filter kills a process that calls prctl with ProbeOption.
// The order is fixed, since landlock_restrict_self refuses a thread without no_new_privs.
// It fails naming the path of a rule whose path cannot be opened.
// It fails the same way for a NoLinks rule whose path has since come to name another entry.
// A Listed rule whose path is gone or names another entry adds nothing instead.
func Restrict(rules []Rule, tcp TCPFence, filter Filter, connectPorts ...uint16) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := restrictLandlock(rules, tcp, connectPorts); err != nil {
		return err
	}
	return installFilter(filter)
}

// RestrictWithoutLandlock puts the calling process and all its threads under the seccomp filter alone.
// It applies no Landlock ruleset, so the process reaches every file its user can.
// It closes every descriptor the process inherited above standard error, sets no_new_privs and installs the filter.
// The filter refuses clone3, every system call of a foreign ABI and what filter adds.
// It also kills a process that calls prctl with ProbeOption.
func RestrictWithoutLandlock(filter Filter) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := closeInheritedDescriptors(); err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("tenter: set no_new_privs: %w", err)
	}
	return installFilter(filter)
}

// restrictLandlock closes the inherited descriptors, sets no_new_privs and applies a Landlock ruleset granting rules.
// The ruleset carries the TCP layer tcp, which under TCPFenced lets a process connect to each of connectPorts.
// The order is fixed, since landlock_restrict_self refuses a thread without no_new_privs.
func restrictLandlock(rules []Rule, tcp TCPFence, connectPorts []uint16) error {
	if err := closeInheritedDescriptors(); err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("tenter: set no_new_privs: %w", err)
	}
	rulesetFD, err := createRuleset(tcp)
	if err != nil {
		return err
	}
	defer unix.Close(rulesetFD)
	for _, rule := range rules {
		if err := addRule(rulesetFD, rule); err != nil {
			return err
		}
	}
	if tcp == TCPFenced {
		for _, port := range connectPorts {
			if err := addConnectPortRule(rulesetFD, port); err != nil {
				return err
			}
		}
	}
	// syscall.AllThreadsSyscall refuses in a caller built with cgo, so the kernel synchronises the threads.
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(rulesetFD), landlockRestrictSelfTsync, 0); errno != 0 {
		return fmt.Errorf("tenter: restrict the process with Landlock: %w", errno)
	}
	return nil
}

// closeInheritedDescriptors closes every open descriptor above standard error that is not close-on-exec.
// Go opens every descriptor of its own close-on-exec, so one without the flag came in through an exec.
// Every descriptor left is close-on-exec, so no program the process starts or becomes receives one.
func closeInheritedDescriptors() error {
	listed := filepath.Join(procRoot, "self", "fd")
	entries, err := os.ReadDir(listed)
	if err != nil {
		return fmt.Errorf("tenter: list the open descriptors in %s: %w", listed, err)
	}
	for _, entry := range entries {
		fd, err := strconv.Atoi(entry.Name())
		if err != nil || fd <= unix.Stderr {
			continue
		}
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		// The descriptor the listing read through is closed by now.
		if errors.Is(err, unix.EBADF) {
			continue
		}
		if err != nil {
			return fmt.Errorf("tenter: read the flags of descriptor %d: %w", fd, err)
		}
		if flags&unix.FD_CLOEXEC != 0 {
			continue
		}
		if err := unix.Close(fd); err != nil {
			return fmt.Errorf("tenter: close the inherited descriptor %d: %w", fd, err)
		}
	}
	return nil
}

// createRuleset creates a Landlock ruleset handling every ABI 9 filesystem right and the two scopes.
// Under TCPFenced it also handles binding and connecting TCP sockets, rights Landlock ABI 4 brought;
// under TCPUnfenced it handles no network right.
func createRuleset(tcp TCPFence) (int, error) {
	attr := unix.LandlockRulesetAttr{
		Access_fs: HandledAccess,
		Scoped:    unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL,
	}
	if tcp == TCPFenced {
		attr.Access_net = unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return 0, fmt.Errorf("tenter: create the Landlock ruleset: %w", errno)
	}
	return int(fd), nil
}

// openRulePath answers an O_PATH descriptor of rule's path.
// For a rule that follows no link it fails with ELOOP when a link lies anywhere on the path.
// A link put there since the path was resolved would carry the rule to its target, which no grant may cover.
func openRulePath(rule Rule) (int, error) {
	const flags = unix.O_PATH | unix.O_CLOEXEC
	if !rule.NoLinks && !rule.Listed {
		return unix.Open(rule.Path, flags, 0)
	}
	return unix.Openat2(unix.AT_FDCWD, rule.Path, &unix.OpenHow{Flags: flags, Resolve: unix.RESOLVE_NO_SYMLINKS})
}

// addRule adds rule to the ruleset, dropping the rights Landlock refuses on a path that is not a directory.
func addRule(rulesetFD int, rule Rule) error {
	parentFD, err := openRulePath(rule)
	if rule.Listed && (errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR)) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("tenter: open the path of a Landlock rule %s: %w", rule.Path, err)
	}
	defer unix.Close(parentFD)
	if rule.NoLinks || rule.Listed {
		var stat unix.Stat_t
		if err := unix.Fstat(parentFD, &stat); err != nil {
			return fmt.Errorf("tenter: read the type of the path of a Landlock rule %s: %w", rule.Path, err)
		}
		replaced := (stat.Mode&unix.S_IFMT == unix.S_IFDIR) != rule.Dir
		identity := FileIdentity{Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}
		if rule.Listed && (replaced || rule.Identity != FileIdentity{} && identity != rule.Identity) {
			return nil
		}
		if replaced {
			return fmt.Errorf("tenter: the path of a Landlock rule %s is no longer the kind of entry it was "+
				"when the start resolved it; start again", rule.Path)
		}
	}
	access := rule.Access
	if !rule.Dir {
		access &^= AccessDirectoryOnly
	}
	var attr [pathBeneathAttrSize]byte
	binary.NativeEndian.PutUint64(attr[0:8], access)
	binary.NativeEndian.PutUint32(attr[8:12], uint32(parentFD))
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rulesetFD), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&attr[0])), 0, 0, 0); errno != 0 {
		return fmt.Errorf("tenter: add the Landlock rule for %s: %w", rule.Path, errno)
	}
	return nil
}

// addConnectPortRule adds a rule to the ruleset, whose TCP layer is fenced, that lets a process connect to TCP port.
func addConnectPortRule(rulesetFD int, port uint16) error {
	var attr [netPortAttrSize]byte
	binary.NativeEndian.PutUint64(attr[0:8], unix.LANDLOCK_ACCESS_NET_CONNECT_TCP)
	binary.NativeEndian.PutUint64(attr[8:16], uint64(port))
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rulesetFD), landlockRuleNetPort,
		uintptr(unsafe.Pointer(&attr[0])), 0, 0, 0); errno != 0 {
		return fmt.Errorf("tenter: add the Landlock rule for TCP port %d: %w", port, errno)
	}
	return nil
}

// installFilter installs the restriction's seccomp filter, with what filter adds, on every thread of the process.
func installFilter(filter Filter) error {
	program := restrictionFilter(filter)
	fprog := unix.SockFprog{Len: uint16(len(program)), Filter: &program[0]}
	thread, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC,
		uintptr(unsafe.Pointer(&fprog)))
	if errno != 0 {
		return fmt.Errorf("tenter: install the seccomp filter: %w; %s", errno, seccompWayForward)
	}
	// A thread the filter could not reach is named by its id, with no errno.
	if thread != 0 {
		return fmt.Errorf("tenter: install the seccomp filter: thread %d refused it; %s", thread, seccompWayForward)
	}
	return nil
}

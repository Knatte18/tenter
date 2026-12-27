// sockets.go keeps every program in the tent from the sockets outside that no line opens, where the kernel can do that.

package inside

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	// connectToSocket is LANDLOCK_ACCESS_FS_RESOLVE_UNIX, the right to use a socket by its path.
	// A socket that a process under the same limits has made needs no such right.
	connectToSocket = 1 << 16
	// firstWithSockets is the first version of Landlock that has the right.
	firstWithSockets = 9
)

// limitSockets keeps this process, and all it starts, from the sockets outside that lie in none of folders.
// A folder that is gone is passed over. Nothing changes on a machine whose Landlock is missing or too old.
func limitSockets(folders []string) error {
	version, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 || version < firstWithSockets {
		return nil
	}
	limits := unix.LandlockRulesetAttr{Access_fs: connectToSocket | unix.LANDLOCK_ACCESS_FS_REFER}
	rules, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits), 0)
	if errno != 0 {
		return errno
	}
	defer unix.Close(int(rules))
	// Landlock always refuses to move a file to another folder, unless a rule allows it.
	if err := allowBelow(int(rules), "/", unix.LANDLOCK_ACCESS_FS_REFER); err != nil {
		return err
	}
	for _, folder := range folders {
		if err := allowBelow(int(rules), folder, connectToSocket); err != nil && !errors.Is(err, unix.ENOENT) {
			return err
		}
	}
	// The limits otherwise hold for one thread only, and any thread can start the program.
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rules, unix.LANDLOCK_RESTRICT_SELF_TSYNC, 0); errno != 0 {
		return errno
	}
	return nil
}

// allowBelow adds a rule to rules that gives rights in folder and all below it.
func allowBelow(rules int, folder string, rights uint64) error {
	opened, err := unix.Open(folder, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(opened)
	rule := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(opened)}
	_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rules), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&rule)), 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

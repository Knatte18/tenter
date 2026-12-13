//go:build linux

// namespace_linux.go sets up the namespaces the confined child runs in:
// the bring-up of lo, the interface check and the capability drop before an exec.
// It makes the child's mount namespace read-only outside the clones of the grants that change the filesystem.
// It also makes the read-only mounts, the pins, the private /proc and the private devpts instance there.
// It words a refusal the namespaces cause.
// It also holds the namespaces probe, run in a child of its own.
// The probe tries the bring-up of lo, the read-only root, a read-only mount and the private /proc.

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
)

// loopbackName is the name of the loopback interface, the one interface a new network namespace holds.
const loopbackName = "lo"

// runNamespacesProbe runs the namespaces probe's role, in the new namespaces its caller started it in.
// It brings lo up, then makes the steps of a start's mounts with two clones, of a directory and of a file:
// the directory of the running binary and the binary itself.
// It clones both, makes / read-only and attaches both clones back, then mounts the directory read-only.
// It then writes the probe's line, mounts a private /proc and writes the line of that.
// A failed step before the first line is printed at the mount point and answers exitRefused.
// A refused /proc mount writes its error alone on standard error and answers 0.
func runNamespacesProbe(at mountPoint) int {
	if err := bringUpLoopback(); err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: bring up lo in the probe's network namespace: %w", err))
	}
	// The directory exists, since the probe runs from it, and no variable of the caller's chooses it.
	self, err := os.Readlink("/proc/self/exe")
	if err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: find the running binary: %w", err))
	}
	dir := filepath.Dir(self)
	if err := makeRootReadOnlyAroundClones([]string{dir, self}, nil); err != nil {
		return fail(at, exitRefused, err)
	}
	if err := makeMounts(mountPlan{ReadOnly: []string{dir}}); err != nil {
		return fail(at, exitRefused, err)
	}
	fmt.Println(approval.NamespacesProbeLine)
	if err := mountPrivateProc(); err != nil {
		fmt.Fprintln(at.stderr, oneLine(err))
		return 0
	}
	fmt.Println(approval.ProcProbeLine)
	return 0
}

// mountPrivateProc mounts a new proc instance over /proc in the calling process's mount namespace.
// The instance belongs to the caller's PID namespace and lists that namespace's processes alone.
// The kernel refuses it in a user namespace whose /proc is partly overmounted.
// The new instance would show what the overmounts hide.
func mountPrivateProc() error {
	if err := unix.Mount("proc", "/proc", "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
		return fmt.Errorf("tenter: mount a private /proc in the program's mount namespace: %w", err)
	}
	return nil
}

// mountPrivateDevpts mounts a new devpts instance on /dev/pts in the calling process's mount namespace,
// and binds that instance's ptmx over /dev/ptmx.
// The instance holds only the pseudo-terminals opened through its own ptmx, which every uid may open.
// A new pseudo-terminal keeps the kernel's default mode 0600, so no other uid opens it.
// It then changes the working directory again by its path, so a directory under /dev/pts sits on the new instance.
func mountPrivateDevpts() error {
	err := unix.Mount("devpts", "/dev/pts", "devpts", unix.MS_NOSUID|unix.MS_NOEXEC, "newinstance,ptmxmode=0666")
	if err != nil {
		return fmt.Errorf("tenter: mount a private devpts instance on /dev/pts in the program's mount namespace: %w", err)
	}
	if err := unix.Mount("/dev/pts/ptmx", "/dev/ptmx", "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("tenter: bind the private devpts instance's /dev/pts/ptmx over /dev/ptmx "+
			"in the program's mount namespace: %w", err)
	}
	return changeToWorkingDirectoryAgain()
}

// readMountPlan reads the plan the parent writes on the mounts pipe, and closes the pipe.
func readMountPlan() (mountPlan, error) {
	pipe := os.NewFile(mountsDescriptor, "mounts pipe")
	defer pipe.Close()
	var plan mountPlan
	if err := json.NewDecoder(pipe).Decode(&plan); err != nil {
		return mountPlan{}, fmt.Errorf("tenter: read the read-only paths from tenter's parent: %w", err)
	}
	return plan, nil
}

// makeRootReadOnlyAroundClones makes every mount of the calling process's mount namespace read-only but clones.
// The paths of clones stay as writable as they were.
// It clones the tree at each of clones with every mount beneath it, then makes / read-only with every mount beneath it.
// It then attaches each clone back on its own path, in the order of clones.
// A clone keeps the flags its mounts had, so a mount made read-only before stays so.
// A path beneath another of clones follows it.
// The working directory stays on the read-only mount until it is changed again by its path.
// A path of clones that listed holds too is passed over once it is gone or is a link.
func makeRootReadOnlyAroundClones(clones, listed []string) error {
	type clonedTree struct {
		descriptor int
		path       string
	}
	trees := make([]clonedTree, 0, len(clones))
	defer func() {
		for _, tree := range trees {
			unix.Close(tree.descriptor)
		}
	}()
	passedOver := func(path string) bool {
		if !slices.Contains(listed, path) {
			return false
		}
		info, err := os.Lstat(path)
		return errors.Is(err, fs.ErrNotExist) || err == nil && info.Mode()&fs.ModeSymlink != 0
	}
	for _, path := range clones {
		if passedOver(path) {
			continue
		}
		descriptor, err := unix.OpenTree(unix.AT_FDCWD, path, unix.OPEN_TREE_CLONE|unix.AT_RECURSIVE|unix.O_CLOEXEC)
		// The path may have gone since the look above.
		if err != nil && passedOver(path) {
			continue
		}
		if err != nil {
			return fmt.Errorf("tenter: clone the tree at %s in the program's mount namespace: %w", path, err)
		}
		trees = append(trees, clonedTree{descriptor, path})
	}
	readOnly := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY}
	if err := unix.MountSetattr(unix.AT_FDCWD, "/", unix.AT_RECURSIVE, &readOnly); err != nil {
		return fmt.Errorf("tenter: mount / read-only in the program's mount namespace: %w", err)
	}
	for _, tree := range trees {
		err := unix.MoveMount(tree.descriptor, "", unix.AT_FDCWD, tree.path, unix.MOVE_MOUNT_F_EMPTY_PATH)
		if err != nil && !passedOver(tree.path) {
			return fmt.Errorf("tenter: attach the clone of %s back in the program's mount namespace: %w",
				tree.path, err)
		}
	}
	return nil
}

// makeMounts makes plan's pins and then its read-only mounts in the calling process's mount namespace.
// A pin binds a path over itself, so no process of the namespace can rename it, remove it or rename over it.
// A read-only mount binds a path over itself and makes it read-only with every mount beneath it.
// Every bind takes the mounts beneath its path along, since a bind of a tree holding a mount copied from the host must.
// It then changes the working directory again by its path, so the directory sits on the new mounts.
func makeMounts(plan mountPlan) error {
	for _, pin := range plan.Pins {
		if err := unix.Mount(pin, pin, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("tenter: pin %s in the program's mount namespace: %w", pin, err)
		}
	}
	readOnly := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY}
	for _, path := range plan.ReadOnly {
		if err := unix.Mount(path, path, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("tenter: mount %s read-only in the program's mount namespace: %w", path, err)
		}
		if err := unix.MountSetattr(unix.AT_FDCWD, path, unix.AT_RECURSIVE, &readOnly); err != nil {
			return fmt.Errorf("tenter: mount %s read-only in the program's mount namespace: %w", path, err)
		}
	}
	return changeToWorkingDirectoryAgain()
}

// changeToWorkingDirectoryAgain changes the working directory again by its path, so it sits on the mounts made since.
func changeToWorkingDirectoryAgain() error {
	dir, err := unix.Getwd()
	if err != nil {
		return fmt.Errorf("tenter: find the working directory in the program's mount namespace: %w", err)
	}
	if err := unix.Chdir(dir); err != nil {
		return fmt.Errorf("tenter: change to the working directory %s in the program's mount namespace: %w", dir, err)
	}
	return nil
}

// bringUpLoopback sets the loopback interface of the calling process's network namespace up.
func bringUpLoopback() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open a socket: %w", err)
	}
	defer unix.Close(socket)
	request, err := unix.NewIfreq(loopbackName)
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(socket, unix.SIOCGIFFLAGS, request); err != nil {
		return fmt.Errorf("read the flags of %s: %w", loopbackName, err)
	}
	request.SetUint16(request.Uint16() | unix.IFF_UP)
	if err := unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request); err != nil {
		return fmt.Errorf("set %s up: %w", loopbackName, err)
	}
	return nil
}

// interfaceNames answers the names of the interfaces in the calling process's network namespace, as netlink lists them.
func interfaceNames() ([]string, error) {
	table, err := syscall.NetlinkRIB(syscall.RTM_GETLINK, syscall.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	messages, err := syscall.ParseNetlinkMessage(table)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, message := range messages {
		if message.Header.Type != syscall.RTM_NEWLINK {
			continue
		}
		attributes, err := syscall.ParseNetlinkRouteAttr(&message)
		if err != nil {
			return nil, err
		}
		for _, attribute := range attributes {
			if attribute.Attr.Type == syscall.IFLA_IFNAME {
				names = append(names, string(bytes.TrimRight(attribute.Value, "\x00")))
			}
		}
	}
	return names, nil
}

// checkOnlyLoopback refuses names, the interfaces of the program's network namespace, unless they are lo alone.
func checkOnlyLoopback(names []string) error {
	if slices.Equal(names, []string{loopbackName}) {
		return nil
	}
	return fmt.Errorf("tenter: the program's network namespace holds the interfaces %q, where a new one holds %s alone",
		names, loopbackName)
}

// The securebits that keep an exec by uid 0 from granting capabilities, and lock that choice.
const (
	secureBitNoRoot       = 1 << 0
	secureBitNoRootLocked = 1 << 1
)

// clearCapabilitiesForExec makes the calling thread's next exec start the new image with no capability on any thread.
// It clears every capability set of the thread, the ambient and inheritable sets included.
// An exec by a uid other than 0 keeps those two sets and grants nothing else.
// On a thread running as uid 0 it first sets the securebits that keep an exec from granting every capability.
// The securebits pass to every process the new image starts.
func clearCapabilitiesForExec() error {
	if os.Getuid() == 0 {
		if err := unix.Prctl(unix.PR_SET_SECUREBITS, secureBitNoRoot|secureBitNoRootLocked, 0, 0, 0); err != nil {
			return fmt.Errorf("tenter: keep an exec by uid 0 from granting capabilities: %w", err)
		}
	}
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return fmt.Errorf("tenter: clear the ambient capabilities: %w", err)
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var cleared [2]unix.CapUserData
	if err := unix.Capset(&header, &cleared[0]); err != nil {
		return fmt.Errorf("tenter: drop the capabilities: %w", err)
	}
	return nil
}

// governedNamespace is a kind of namespace a start makes, with the settings that decide whether an unprivileged user may.
type governedNamespace struct {
	name string
	// settings names the settings, each in backticks, as a list closed with `and`.
	settings string
}

// The kinds of namespace a start makes.
var (
	userNamespace = governedNamespace{"user", "`kernel.unprivileged_userns_clone`, `user.max_user_namespaces` " +
		"and `kernel.apparmor_restrict_unprivileged_userns`"}
	mountNamespace   = governedNamespace{"mount", "`user.max_mnt_namespaces`"}
	networkNamespace = governedNamespace{"network", "`user.max_net_namespaces`"}
	pidNamespace     = governedNamespace{"PID", "`user.max_pid_namespaces`"}
)

// namespaceRefusal answers the failure err of step, a step of the start that needs the namespaces of namespaces.
// It names each of them with the settings by which the kernel or a security module refuses it to an unprivileged user.
func namespaceRefusal(step string, err error, namespaces ...governedNamespace) error {
	names := make([]string, len(namespaces))
	ways := make([]string, len(namespaces))
	for i, namespace := range namespaces {
		names[i] = namespace.name
		ways[i] = namespace.name + " namespaces through " + namespace.settings
	}
	return fmt.Errorf("tenter: %s: %w; the kernel or a security module refuses the program's %s namespace; "+
		"way forward: allow unprivileged %s", step, err, joinList(names, "or"), joinList(ways, "and"))
}

// joinList answers items separated by commas, with conjunction between the last two.
func joinList(items []string, conjunction string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + conjunction + " " + items[len(items)-1]
}

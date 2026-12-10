//go:build linux

// namespace_linux.go sets up the namespaces the confined child runs in:
// the clone attributes that create them, the bring-up of lo, the interface check and the capability drop before an exec.
// It makes the read-only mounts and pins in the child's mount namespace, and words a refusal the namespaces cause.

package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

// loopbackName is the name of the loopback interface, the one interface a new network namespace holds.
const loopbackName = "lo"

// namespaceAttributes answers the attributes that start the confined child in new namespaces.
// Its user, mount, network and PID namespaces are its own.
// The child maps its own user and group to themselves.
// It holds CAP_NET_ADMIN as an ambient capability, to bring lo up, and CAP_SYS_ADMIN, to mount in its mount namespace.
// It dies with SIGKILL when the thread that started it exits, and runs in a process group of its own.
func namespaceAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWNET | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SYS_ADMIN},
		Pdeathsig:   syscall.SIGKILL,
		Setpgid:     true,
	}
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

// makeMounts makes plan's pins and then its read-only mounts in the calling process's mount namespace.
// A pin binds a directory over itself, so no process of the namespace can rename it, remove it or rename over it.
// A read-only mount binds a path over itself and makes it read-only with every mount beneath it.
// Every bind takes the mounts beneath its path along, since a bind of a tree holding a mount copied from the host must.
// It then changes the working directory again by its path, so the directory sits on the new mounts.
func makeMounts(plan mountPlan) error {
	for _, pin := range plan.Pins {
		if err := unix.Mount(pin, pin, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("tenter: pin the directory %s in the program's mount namespace: %w", pin, err)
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

// namespaceRefusal answers the failure err of step, a step of the start that the program's namespaces decide.
// It names the settings by which the kernel or a security module refuses an unprivileged user namespace,
// and the setting that bounds mount namespaces.
func namespaceRefusal(step string, err error) error {
	return fmt.Errorf("tenter: %s: %w; the kernel or a security module refuses the program's namespaces; "+
		"way forward: allow unprivileged user namespaces through `kernel.unprivileged_userns_clone`, "+
		"`user.max_user_namespaces` and `kernel.apparmor_restrict_unprivileged_userns`, "+
		"and mount namespaces through `user.max_mnt_namespaces`", step, err)
}

//go:build linux

// namespace_linux.go sets up the namespaces the confined child runs in:
// the bring-up of lo, the interface check and the capability drop before an exec.
// It makes the child's mount namespace read-only outside the clones of the grants that change the filesystem.
// It also makes the read-only mounts, the pins, the private /proc and the private devpts instance there.
// It reaches each clone, pin and read-only path without following a symbolic link.
// It binds each pin and read-only path as an entry of the very directory the parent's watch holds.
// It then finds each directory the parent watches again, so no mount sits where the watch reports no change.
// It reads each path a type: file entry skipped again, so none that is a regular file by now stays writable.
// It mounts each private place as a tmpfs and binds the clones of what the policy names beneath it.
// It makes and pins the directories and links on the way to them.
// It words a refusal the namespaces cause.
// It also holds the namespaces probe, run in a child of its own.
// The probe tries the bring-up of lo, the read-only root, a read-only mount and the private /proc.

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/tenter"
)

// loopbackName is the name of the loopback interface, the one interface a new network namespace holds.
const loopbackName = "lo"

// runNamespacesProbe runs the namespaces probe's role, in the new namespaces its caller started it in.
// It brings lo up, then makes the steps of a start's mounts with two clones, of a directory and of a file:
// /dev and /dev/null.
// It clones both, makes / read-only and attaches both clones back, then mounts the directory read-only.
// It makes the same mounts whether or not the running binary's file was replaced or removed since it started.
// It then writes the probe's line, mounts a private /proc and writes the line of that.
// A failed step before the first line is printed at the mount point and answers exitRefused.
// A refused /proc mount writes its error alone on standard error and answers 0.
func runNamespacesProbe(at mountPoint) int {
	if err := bringUpLoopback(); err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: bring up lo in the probe's network namespace: %w", err))
	}
	// Both paths exist on an ordinary Linux system, and no variable of the caller's chooses them;
	// without them the probe fails.
	// The running binary's path is no choice: once an install renames a new file over it, no path reaches it.
	const dir, file = "/dev", "/dev/null"
	if err := makeRootReadOnlyAroundClones([]string{dir, file}, nil); err != nil {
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
// It follows no symbolic link to a path, so a link put on the way to one makes nothing it leads to writable.
// A listed path is passed over when it is gone, a link stands above it, or it holds another entry.
// A path named outright is passed over only for that last reason, and fails the clone for either of the other two.
// Every other path that cannot be reached fails.
func makeRootReadOnlyAroundClones(clones []string, listed map[string][]fileEntry) error {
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
	passedOver := func(path string, err error) bool {
		entries := listed[path]
		if len(entries) == 0 {
			return false
		}
		if errors.Is(err, errAnotherEntry) {
			return true
		}
		return entries[0].Listed &&
			(errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR))
	}
	for _, path := range clones {
		descriptor, err := cloneTreeAt(path, listed[path])
		if passedOver(path, err) {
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
		err := attachTreeAt(tree.descriptor, tree.path)
		if err != nil && !passedOver(tree.path, err) {
			return fmt.Errorf("tenter: attach the clone of %s back in the program's mount namespace: %w",
				tree.path, err)
		}
	}
	return nil
}

// openFollowingNoLink opens path, a clean absolute path, as an O_PATH descriptor with flags added.
// It follows no symbolic link: one anywhere on the way, the last element included, fails with ELOOP.
func openFollowingNoLink(path string, flags uint64) (int, error) {
	how := unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC | flags, Resolve: unix.RESOLVE_NO_SYMLINKS}
	return unix.Openat2(unix.AT_FDCWD, path, &how)
}

// cloneTree answers a detached clone of the tree at the descriptor at, with every mount beneath it.
func cloneTree(at int) (int, error) {
	return unix.OpenTree(at, "", unix.OPEN_TREE_CLONE|unix.AT_RECURSIVE|unix.AT_EMPTY_PATH|unix.O_CLOEXEC)
}

// attachTree mounts the detached tree on what the descriptor target names.
func attachTree(tree, target int) error {
	return unix.MoveMount(tree, "", target, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH)
}

// entryOf answers the entry the descriptor names.
func entryOf(descriptor int) (fileEntry, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(descriptor, &stat); err != nil {
		return fileEntry{}, err
	}
	return fileEntry{
		Dir:      stat.Mode&unix.S_IFMT == unix.S_IFDIR,
		Identity: tenter.FileIdentity{Device: uint64(stat.Dev), Inode: uint64(stat.Ino)},
	}, nil
}

// errAnotherEntry is the failure of a clone whose path holds an entry other than the ones listed there.
var errAnotherEntry = errors.New("another entry stands where the listed one was")

// cloneTreeAt answers a detached clone of the tree at path, reached without following a link.
// With listed, it fails with errAnotherEntry when the entry at path is none of them.
func cloneTreeAt(path string, listed []fileEntry) (int, error) {
	source, err := openFollowingNoLink(path, 0)
	if err != nil {
		return -1, err
	}
	defer unix.Close(source)
	if len(listed) > 0 {
		found, err := entryOf(source)
		if err != nil {
			return -1, err
		}
		if !slices.ContainsFunc(listed, found.isAs) {
			return -1, errAnotherEntry
		}
	}
	return cloneTree(source)
}

// attachTreeAt mounts the detached tree on path, reached without following a link.
func attachTreeAt(tree int, path string) error {
	target, err := openFollowingNoLink(path, 0)
	if err != nil {
		return err
	}
	defer unix.Close(target)
	return attachTree(tree, target)
}

// replacedDirectory is the refusal of a start at the directory it names, another file than the watch holds there.
// The watch reports no change to the mounts made in such a directory.
type replacedDirectory string

func (dir replacedDirectory) Error() string {
	return fmt.Sprintf("tenter: a process outside the start replaced the directory %s while the start was "+
		"being prepared, so the program is not started; start again", string(dir))
}

// openWatchedDirectory opens the directory dir, following no link.
// It refuses one that is another file than a watch of plan holds at dir.
// A directory at or below /proc is another file under a private /proc, and is not compared there.
func openWatchedDirectory(plan mountPlan, dir string) (int, error) {
	directory, err := openFollowingNoLink(dir, unix.O_DIRECTORY)
	if err != nil || plan.PrivateProc && liesAtOrBeneathPath(dir, "/proc") {
		return directory, err
	}
	found, err := entryOf(directory)
	replaced := func(watched watchedDirectory) bool {
		return watched.Path == dir && watched.Identity != found.Identity
	}
	if err == nil && slices.ContainsFunc(plan.Watched, replaced) {
		err = replacedDirectory(dir)
	}
	if err != nil {
		unix.Close(directory)
		return -1, err
	}
	return directory, nil
}

// openForBind opens path, which a bind is to cover, as an O_PATH descriptor, following no link.
// It opens path's directory as openWatchedDirectory does, and then path's name in that very directory.
// So no swap of a directory above path, put back later, leaves the bind on an entry the watch does not hold.
func openForBind(plan mountPlan, path string) (int, error) {
	directory, err := openWatchedDirectory(plan, filepath.Dir(path))
	if err != nil {
		return -1, err
	}
	defer unix.Close(directory)
	how := unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS}
	return unix.Openat2(directory, filepath.Base(path), &how)
}

// bindOverItself binds path, with every mount beneath it, over itself, reaching it as openForBind does under plan.
// With attr set, the bind and every mount beneath it take attr before the bind is attached.
func bindOverItself(plan mountPlan, path string, attr *unix.MountAttr) error {
	// The root can be neither renamed nor removed, and a mount over it would not reach the calling process's paths,
	// so it takes attr where it stands.
	if path == "/" {
		if attr == nil {
			return nil
		}
		return unix.MountSetattr(unix.AT_FDCWD, path, unix.AT_RECURSIVE, attr)
	}
	target, err := openForBind(plan, path)
	if err != nil {
		return err
	}
	defer unix.Close(target)
	tree, err := cloneTree(target)
	if err != nil {
		return err
	}
	defer unix.Close(tree)
	if attr != nil {
		if err := unix.MountSetattr(tree, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, attr); err != nil {
			return err
		}
	}
	return attachTree(tree, target)
}

// makeMounts makes plan's pins and then its read-only mounts in the calling process's mount namespace.
// A pin binds a path over itself, so no process of the namespace can rename it, remove it or rename over it.
// A read-only mount binds a path over itself and makes it read-only with every mount beneath it.
// Every bind takes the mounts beneath its path along, since a bind of a tree holding a mount copied from the host must.
// It follows no symbolic link to a path, so a link put on the way to one fails.
// Each bind refuses a directory of its path that is another file than plan's watch holds.
// It then changes the working directory again by its path, so the directory sits on the new mounts.
func makeMounts(plan mountPlan) error {
	for _, pin := range plan.Pins {
		if err := bindOverItself(plan, pin, nil); err != nil {
			return mountStepFailure("pin "+pin, err)
		}
	}
	readOnly := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY}
	for _, path := range plan.ReadOnly {
		if err := bindOverItself(plan, path, &readOnly); err != nil {
			return mountStepFailure("mount "+path+" read-only", err)
		}
	}
	return changeToWorkingDirectoryAgain()
}

// clonePrivateBinds answers a detached clone of the tree at each bind of private, by the bind's path.
// Each clone takes every mount beneath its path as the earlier mounts left it.
// A bind under noexec takes noexec on each of those mounts.
// It follows no symbolic link to a path.
// On a failure it closes the clones taken so far.
func clonePrivateBinds(private []grants.PrivateMount) (map[string]int, error) {
	clones := map[string]int{}
	noExec := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_NOEXEC}
	for _, place := range private {
		for _, bind := range place.Binds {
			tree, err := cloneTreeAt(bind.Path, nil)
			if err == nil && bind.NoExec {
				if err = unix.MountSetattr(tree, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, &noExec); err != nil {
					unix.Close(tree)
				}
			}
			if err != nil {
				for _, taken := range clones {
					unix.Close(taken)
				}
				return nil, mountStepFailure("clone "+bind.Path+" to bind it into the private place "+place.Path, err)
			}
			clones[bind.Path] = tree
		}
	}
	return clones, nil
}

// mountPrivatePlaces mounts each place of private, outermost first, attaching the clones clonePrivateBinds took.
// It closes every clone.
// It then changes the working directory again by its path, so a directory in a bind sits on the bind.
func mountPrivatePlaces(private []grants.PrivateMount, clones map[string]int) error {
	defer func() {
		for _, tree := range clones {
			unix.Close(tree)
		}
	}()
	for _, place := range private {
		if err := mountPrivatePlace(place, clones); err != nil {
			return err
		}
	}
	if len(private) == 0 {
		return nil
	}
	return changeToWorkingDirectoryAgain()
}

// privatePlaceModes maps each private place's name to the mode of its tmpfs root.
var privatePlaceModes = map[string]string{grants.PrivateTmp: "1777", grants.PrivateHome: "700"}

// mountPrivatePlace mounts a new tmpfs, nosuid and nodev, at place's path, reached without following a link.
// The tmpfs holds at most place's size, rounded up to whole pages, where it sets one.
// In it, it makes place's directories, the directory or empty file each made bind sits on, and place's links.
// It then attaches the clone of each bind, outermost first, and pins each directory it made, outermost first.
// It reaches every path in the tmpfs from the tmpfs's root, following no link.
func mountPrivatePlace(place grants.PrivateMount, clones map[string]int) error {
	target, err := openFollowingNoLink(place.Path, unix.O_DIRECTORY)
	if err != nil {
		return mountStepFailure("open the private place "+place.Path, err)
	}
	defer unix.Close(target)
	root, err := mountTmpfs(target, privatePlaceModes[place.Name], place.Size)
	if err != nil {
		return mountStepFailure("mount a tmpfs at the private place "+place.Path, err)
	}
	defer unix.Close(root)
	inPlace := func(path string) string { return strings.TrimPrefix(path, place.Path+"/") }
	for _, dir := range place.Dirs {
		if err := unix.Mkdirat(root, inPlace(dir), 0o755); err != nil {
			return mountStepFailure("make the directory "+dir+" in the private place "+place.Path, err)
		}
	}
	for _, bind := range place.Binds {
		if !bind.Made {
			continue
		}
		if err := makeBindTarget(root, inPlace(bind.Path), bind.Dir); err != nil {
			return mountStepFailure("make the place of the bind "+bind.Path+" in the private place "+place.Path, err)
		}
	}
	for _, link := range place.Links {
		if err := unix.Symlinkat(link.Target, root, inPlace(link.Path)); err != nil {
			return mountStepFailure("make the link "+link.Path+" in the private place "+place.Path, err)
		}
	}
	for _, bind := range place.Binds {
		if err := attachTreeBeneath(clones[bind.Path], root, inPlace(bind.Path)); err != nil {
			return mountStepFailure("bind "+bind.Path+" into the private place "+place.Path, err)
		}
	}
	for _, dir := range place.Dirs {
		if err := pinBeneath(root, inPlace(dir)); err != nil {
			return mountStepFailure("pin "+dir+" in the private place "+place.Path, err)
		}
	}
	return nil
}

// mountTmpfs mounts a new tmpfs, nosuid and nodev, with its root's mode set to mode, on what the descriptor target names.
// A size above 0 bounds the bytes the tmpfs holds, and a write past it fails with ENOSPC.
// It answers a descriptor of the tmpfs's root.
func mountTmpfs(target int, mode string, size uint64) (int, error) {
	context, err := unix.Fsopen("tmpfs", unix.FSOPEN_CLOEXEC)
	if err != nil {
		return -1, err
	}
	defer unix.Close(context)
	if err := unix.FsconfigSetString(context, "mode", mode); err != nil {
		return -1, err
	}
	if size > 0 {
		if err := unix.FsconfigSetString(context, "size", strconv.FormatUint(size, 10)); err != nil {
			return -1, err
		}
	}
	if err := unix.FsconfigCreate(context); err != nil {
		return -1, err
	}
	root, err := unix.Fsmount(context, unix.FSMOUNT_CLOEXEC, unix.MOUNT_ATTR_NOSUID|unix.MOUNT_ATTR_NODEV)
	if err != nil {
		return -1, err
	}
	if err := attachTree(root, target); err != nil {
		unix.Close(root)
		return -1, err
	}
	return root, nil
}

// openBeneath opens path, relative to the directory root, as an O_PATH descriptor with flags added.
// It follows no symbolic link and never leaves root.
func openBeneath(root int, path string, flags uint64) (int, error) {
	how := unix.OpenHow{
		Flags: unix.O_PATH | unix.O_CLOEXEC | flags, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	}
	return unix.Openat2(root, path, &how)
}

// makeBindTarget makes what a bind sits on at path, relative to the directory root.
// It makes a directory for a directory's bind, and an empty file for a file's.
func makeBindTarget(root int, path string, dir bool) error {
	if dir {
		return unix.Mkdirat(root, path, 0o755)
	}
	file, err := unix.Openat(root, path, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	return unix.Close(file)
}

// attachTreeBeneath mounts the detached tree on path, relative to the directory root, reached as openBeneath does.
func attachTreeBeneath(tree, root int, path string) error {
	target, err := openBeneath(root, path, 0)
	if err != nil {
		return err
	}
	defer unix.Close(target)
	return attachTree(tree, target)
}

// pinBeneath binds the directory at path, relative to the directory root, over itself with every mount beneath it.
// No process of the namespace can then rename or remove it.
func pinBeneath(root int, path string) error {
	target, err := openBeneath(root, path, unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer unix.Close(target)
	tree, err := cloneTree(target)
	if err != nil {
		return err
	}
	defer unix.Close(tree)
	return attachTree(tree, target)
}

// mountStepFailure answers the failure err of step, one of the mounts.
// The refusal of a replaced directory names its own cause and stays as it is.
func mountStepFailure(step string, err error) error {
	if errors.As(err, new(replacedDirectory)) {
		return err
	}
	return fmt.Errorf("tenter: %s in the program's mount namespace: %w", step, err)
}

// checkWatchedDirectories refuses when a watched directory of plan is now another file than the watch holds.
// It follows no link to a directory.
// A directory at or below /proc is another file under a private /proc, and is passed over there.
func checkWatchedDirectories(plan mountPlan) error {
	for _, watched := range plan.Watched {
		if plan.PrivateProc && liesAtOrBeneathPath(watched.Path, "/proc") {
			continue
		}
		directory, err := openWatchedDirectory(plan, watched.Path)
		if err != nil {
			return mountStepFailure("open the watched directory "+watched.Path, err)
		}
		unix.Close(directory)
	}
	return nil
}

// checkPathsSkippedByType refuses when a path of plan that a type: file entry skipped as no regular file is one now.
// Such a path changed while the start was being prepared, and the program could write the file.
// It follows no link, and refuses a path it cannot read but one that is gone.
// A path at or below /proc is another file under a private /proc, and is passed over there.
func checkPathsSkippedByType(plan mountPlan) error {
	for _, skipped := range plan.SkippedByType {
		if plan.PrivateProc && liesAtOrBeneathPath(skipped.Path, "/proc") {
			continue
		}
		var stat unix.Stat_t
		descriptor, err := openFollowingNoLink(skipped.Path, 0)
		if err == nil {
			err = unix.Fstat(descriptor, &stat)
			unix.Close(descriptor)
		}
		switch {
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
		case err != nil:
			return fmt.Errorf("tenter: the read-only path %s %s changed while the start was being prepared: %w; "+
				"start again", skipped.Name, skipped.Path, err)
		case stat.Mode&unix.S_IFMT == unix.S_IFREG:
			return fmt.Errorf("tenter: the read-only path %s %s became a regular file after type: file skipped it, "+
				"so the program is not started; start again", skipped.Name, skipped.Path)
		}
	}
	return nil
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

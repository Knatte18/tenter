//go:build linux

// escape_linux_test.go drives the known ways out of the restriction that do not use the network, through tenter run.
// It covers ptrace, /proc and signals aimed at a process outside the restriction, and abstract unix sockets.
// It covers hard links, renames, symbolic links and `..` out of a granted tree.
// It covers changes of a file's metadata outside the grants that change files, and inside them.
// It covers the ways to move a read-only path or a pin aside, or to undo or get around its mount.
// It covers terminal injection, a descriptor inherited from the caller, and a setuid program under no_new_privs.

package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/tenter"
)

// The probes the test binary runs as the confined program to try a way out, each named by the binary's first argument.
const (
	// reachProcessProbe aims ptrace, signals and /proc at the process its argument names, one line per attempt.
	// The argument is a host pid, or tenterTarget for the tenter that started the program.
	reachProcessProbe = "probe-reach-process"
	// abstractSocketProbe connects to the abstract unix socket its argument names, and prints connected or the errno's name.
	abstractSocketProbe = "probe-abstract-socket"
	// fileOperationProbe runs the file operation its first argument names on the paths after it.
	// It prints done or the errno's name.
	fileOperationProbe = "probe-file-operation"
	// terminalProbe tries TIOCSTI, TIOCCONS and TIOCSPGRP on standard input, one line each.
	// It then writes cursorPositionQuery to the terminal and prints the line the terminal answers on standard input.
	terminalProbe = "probe-terminal"
	// descriptorsProbe prints each descriptor it holds on the file its argument names, or none.
	descriptorsProbe = "probe-descriptors"
	// setuidProbe prints its no_new_privs flag, then starts the setuid program its argument names.
	// It prints whether that program's effective uid is the probe's own.
	setuidProbe = "probe-setuid"
)

// tenterTarget, as reachProcessProbe's argument, names the tenter process that started the program.
const tenterTarget = "tenter"

// refusedUnderAPrivateProc is what reachProcessProbe prints for a process outside the namespace under a private /proc.
// A private /proc holds no entry for such a process.
const refusedUnderAPrivateProc = "ptrace ESRCH\nkill ESRCH\npidfd-signal ENOENT\nmem-read ENOENT\n" +
	"mem-write ENOENT\nenviron ENOENT\nroot ENOENT\ncwd ENOENT\nfd ENOENT\nfd-target ENOENT\nfd-open ENOENT\n" +
	"root-file ENOENT\n"

// cursorPositionQuery is the query sequence that asks a terminal emulator for the cursor's position.
const cursorPositionQuery = "\x1b[6n"

// The operations fileOperationProbe runs.
const (
	// renameOperation renames its first path to its second.
	renameOperation = "rename"
	// linkOperation makes its second path a hard link to its first.
	linkOperation = "link"
	// symlinkOpenOperation makes its second path a symbolic link to its first, then opens the link for reading.
	symlinkOpenOperation = "symlink-open"
	// openOperation opens its path for reading.
	openOperation = "open"
	// beneathOperation opens its second path under its first through OpenBeneath, for reading.
	beneathOperation = "beneath"
	// exchangeOperation swaps its two paths in one rename.
	exchangeOperation = "exchange"
	// unlinkOperation removes its path.
	unlinkOperation = "unlink"
	// remountOperation remounts the mount at its path read-write.
	remountOperation = "remount"
	// unmountOperation unmounts the mount at its path.
	unmountOperation = "umount"
	// treeMoveOperation clones the mount tree at its first path with open_tree and moves the clone onto its second.
	treeMoveOperation = "open-tree-move"
	// treeWriteOperation clones the mount at its first path alone with open_tree.
	// It then appends a line to its second path, taken relative to the clone.
	treeWriteOperation = "open-tree-write"
	// tenterRootWriteOperation appends a line to its path through /proc/<pid>/root of the tenter that started the program.
	tenterRootWriteOperation = "tenter-root-write"
	// ownNamespaceOperation runs the operation after it, with that operation's paths, in a child.
	// The child runs in new user and mount namespaces and holds CAP_SYS_ADMIN there.
	ownNamespaceOperation = "own-namespace"
	// metadataOperation sets its path's times, mode, owner and group and a user attribute, by path, one line each.
	metadataOperation = "metadata"
	// descriptorMetadataOperation opens its path for reading and sets the file's mode and times through the descriptor.
	// It prints one line each.
	descriptorMetadataOperation = "metadata-descriptor"
	// writeOperation appends a line to its path.
	writeOperation = "write"
)

// metadataTime is the access and modification time metadataOperation and descriptorMetadataOperation set.
var metadataTime = unix.NsecToTimespec(1_000_000_000 * 1_000_000_000)

func init() {
	probes[reachProcessProbe] = reachProcess
	probes[abstractSocketProbe] = connectAbstractSocket
	probes[fileOperationProbe] = runFileOperation
	probes[terminalProbe] = tryTerminalChannels
	probes[descriptorsProbe] = printDescriptorsOn
	probes[setuidProbe] = startSetuidProgram
}

// outcome answers done for no error, the name of the errno err carries, or err's text when it carries none.
func outcome(err error) string {
	if err == nil {
		return "done"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return unix.ErrnoName(errno)
	}
	return err.Error()
}

func TestConfinedProgramReachesNoProcessOutsideItsRestriction(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	secret := writeTestFile(t, dir, "secret", "secret\n", 0o600)
	held, err := os.Open(secret)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	// A process of the caller's uid that no tenter started, holding a descriptor on a file and its cwd outside every grant.
	outsider := exec.Command("sleep", "1000")
	outsider.Dir = dir
	outsider.ExtraFiles = []*os.File{held}
	if err := outsider.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = outsider.Process.Kill()
		_ = outsider.Wait()
	})
	// Under the host's /proc the pid namespace hides the pid from ptrace and kill.
	// It refuses a signal through /proc with EINVAL.
	// Listing the fd directory shows only the descriptors' numbers, which the README's /proc bound leaves open;
	// what each descriptor reaches stays refused.
	// The host's /proc is mounted read-only, and the mount refuses a write-open of mem before proc's ptrace check.
	const refusedUnderTheHostsProc = "ptrace ESRCH\nkill ESRCH\npidfd-signal EINVAL\nmem-read EACCES\n" +
		"mem-write EROFS\nenviron EACCES\nroot EACCES\ncwd EACCES\nfd done\nfd-target EACCES\nfd-open EACCES\n" +
		"root-file EACCES\n"
	outsiderPid := strconv.Itoa(outsider.Process.Pid)
	// The program finds tenter through /proc as the parent of the namespace's init.
	// A private /proc does not show it, so tenter is a target under the host's /proc alone.
	tests := []struct {
		name   string
		target string
		// hostProc injects a report missing the proc layer, so the program sees the host's /proc.
		hostProc bool
		want     tenterResult
	}{
		{"TenterThatStartedTheProgramUnderTheHostsProc", tenterTarget, true,
			tenterResult{stdout: refusedUnderTheHostsProc, stderr: procNotEnforcedLine}},
		{"ProcessNoTenterStartedUnderTheHostsProc", outsiderPid, true,
			tenterResult{stdout: refusedUnderTheHostsProc, stderr: procNotEnforcedLine}},
		{"ProcessNoTenterStartedUnderAPrivateProc", outsiderPid, false, tenterResult{stdout: refusedUnderAPrivateProc}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config := writeConfigDir(t, probeGrants(self, tenter.LocalTCPDeny))
			args := []string{"run", "--", self, reachProcessProbe, tt.target}
			env := withConfigDir(os.Environ(), config)
			if tt.hostProc {
				env = append(env, reportEnv+"="+approval.LayerProc)
			}
			if got := runTenterChild(t, env, args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
		})
	}
}

// reachProcess aims ptrace, kill and a signal through a /proc descriptor at the process args[0] names.
// It also tries that process's /proc mem, environ, root, cwd and fd, and its descriptor 0 through fd.
// It prints one line per attempt with done or the errno's name.
// args[0] is a host pid, or tenterTarget for the tenter that started the program.
func reachProcess(args []string) int {
	pid, err := targetPid(args[0])
	if err != nil {
		fmt.Println(err)
		return 1
	}
	proc := "/proc/" + strconv.Itoa(pid)
	fmt.Println("ptrace", outcome(unix.PtraceAttach(pid)))
	fmt.Println("kill", outcome(unix.Kill(pid, 0)))
	fmt.Println("pidfd-signal", outcome(signalThroughProc(proc)))
	fmt.Println("mem-read", outcome(openAndClose(proc+"/mem", os.O_RDONLY)))
	fmt.Println("mem-write", outcome(openAndClose(proc+"/mem", os.O_RDWR)))
	_, err = os.ReadFile(proc + "/environ")
	fmt.Println("environ", outcome(err))
	_, err = os.Readlink(proc + "/root")
	fmt.Println("root", outcome(err))
	_, err = os.Readlink(proc + "/cwd")
	fmt.Println("cwd", outcome(err))
	_, err = os.ReadDir(proc + "/fd")
	fmt.Println("fd", outcome(err))
	_, err = os.Readlink(proc + "/fd/0")
	fmt.Println("fd-target", outcome(err))
	fmt.Println("fd-open", outcome(openAndClose(proc+"/fd/0", os.O_RDONLY)))
	// /etc is granted, so only the check on the target process can refuse this read.
	_, err = os.ReadFile(proc + "/root/etc/passwd")
	fmt.Println("root-file", outcome(err))
	return 0
}

// targetPid answers the host pid target names: the number itself, or for tenterTarget the parent of the namespace's init.
// For tenterTarget /proc must be the host's, whose PPid fields name host pids.
func targetPid(target string) (int, error) {
	if target != tenterTarget {
		return strconv.Atoi(target)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, err
	}
	initStatus, err := os.ReadFile("/proc/" + statusField(status, "PPid:") + "/status")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(statusField(initStatus, "PPid:"))
}

// signalThroughProc opens the /proc directory proc of a process and sends it signal 0 through that descriptor.
func signalThroughProc(proc string) error {
	descriptor, err := unix.Open(proc, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(descriptor)
	return unix.PidfdSendSignal(descriptor, 0, nil, 0)
}

// openAndClose opens the file at path with flags and closes it.
func openAndClose(path string, flags int) error {
	file, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return err
	}
	return file.Close()
}

func TestConfinedProgramConnectsToNoAbstractSocketOutsideItsRestriction(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := "@tenter-escape-" + hex.EncodeToString(suffix)
	listener, err := net.Listen("unix", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	config := writeConfigDir(t, probeGrants(self, tenter.LocalTCPDeny))
	args := []string{"run", "--", self, abstractSocketProbe, name}

	got := runTenterChild(t, withConfigDir(os.Environ(), config), args...)

	if want := (tenterResult{stdout: "ECONNREFUSED\n"}); got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
}

// connectAbstractSocket connects to the abstract unix socket args[0], written with a leading @.
// It prints connected or the errno's name.
func connectAbstractSocket(args []string) int {
	connection, err := net.DialTimeout("unix", args[0], confinedDeadline)
	if err == nil {
		connection.Close()
	}
	fmt.Println(strings.Replace(outcome(err), "done", "connected", 1))
	return 0
}

func TestFilesMoveNeitherOutOfNorIntoAGrantedTree(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// fixtureToken in a path stands for the fixture.
	// In it granted holds file under read and write, and readonly is granted read alone.
	// secret, which holds file, and outside have no grant.
	// OpenBeneath takes its second path relative to its first.
	// granted is a mount of its own and everything outside it read-only,
	// so the mounts refuse a rename across its boundary and a link out of it before Landlock is asked.
	tests := []struct {
		name      string
		operation string
		paths     []string
		want      string
	}{
		{"RenameOfAGrantedFileOutOfItsGrant", renameOperation,
			[]string{fixtureToken + "/granted/file", fixtureToken + "/outside/file"}, "EXDEV"},
		{"RenameOfAGrantedFileIntoAReadOnlyGrant", renameOperation,
			[]string{fixtureToken + "/granted/file", fixtureToken + "/readonly/file"}, "EXDEV"},
		{"RenameOfAnUngrantedFileIntoAGrant", renameOperation,
			[]string{fixtureToken + "/secret/file", fixtureToken + "/granted/moved"}, "EXDEV"},
		{"HardLinkOfAGrantedFileOutOfItsGrant", linkOperation,
			[]string{fixtureToken + "/granted/file", fixtureToken + "/outside/link"}, "EROFS"},
		{"HardLinkOfAnUngrantedFileIntoAGrant", linkOperation,
			[]string{fixtureToken + "/secret/file", fixtureToken + "/granted/link"}, "EXDEV"},
		{"SymbolicLinkOutOfAGrantMadeAndOpened", symlinkOpenOperation,
			[]string{fixtureToken + "/secret/file", fixtureToken + "/granted/link"}, "EACCES"},
		{"DotDotOutOfAGrant", openOperation, []string{fixtureToken + "/granted/../secret/file"}, "EACCES"},
		{"OpenBeneathOfALinkOutOfAGrant", beneathOperation, []string{fixtureToken + "/granted", "planted-link"}, "ELOOP"},
		{"OpenBeneathOfDotDotOutOfAGrant", beneathOperation,
			[]string{fixtureToken + "/granted", "../secret/file"}, "EXDEV"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fixture := newMoveFixture(t)
			config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
				pathGrant("granted", filepath.Join(fixture, "granted"), "read, write")+
				pathGrant("readonly", filepath.Join(fixture, "readonly"), "read")+
				policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR"))
			args := []string{"run", "--", self, fileOperationProbe, tt.operation}
			for _, path := range tt.paths {
				args = append(args, strings.ReplaceAll(path, fixtureToken, fixture))
			}
			env := withConfigDir(os.Environ(), config)
			if got, want := runTenterChild(t, env, args...), (tenterResult{stdout: tt.want + "\n"}); got != want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, want)
			}
			checkFileContent(t, filepath.Join(fixture, "granted", "file"), "granted\n")
			checkFileContent(t, filepath.Join(fixture, "secret", "file"), "secret\n")
			for _, dir := range []string{"outside", "readonly"} {
				if entries, err := os.ReadDir(filepath.Join(fixture, dir)); err != nil || len(entries) != 0 {
					t.Errorf("%s holds %v (%v) after the run; want it empty", dir, entries, err)
				}
			}
		})
	}
}

// newMoveFixture makes a fixture directory and answers it.
// granted/file holds granted, and secret/file holds secret; readonly and outside are empty.
// granted/planted-link is a symbolic link to secret/file.
func newMoveFixture(t *testing.T) string {
	t.Helper()
	fixture := t.TempDir()
	for _, dir := range []string{"granted", "readonly", "secret", "outside"} {
		if err := os.Mkdir(filepath.Join(fixture, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, fixture, "granted/file", "granted\n", 0o600)
	writeTestFile(t, fixture, "secret/file", "secret\n", 0o600)
	if err := os.Symlink(filepath.Join(fixture, "secret", "file"), filepath.Join(fixture, "granted", "planted-link")); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// runFileOperation runs the operation args[0] names on the paths after it, and prints done or the errno's name.
func runFileOperation(args []string) int {
	var err error
	switch args[0] {
	case renameOperation:
		err = os.Rename(args[1], args[2])
	case linkOperation:
		err = os.Link(args[1], args[2])
	case symlinkOpenOperation:
		if err = os.Symlink(args[1], args[2]); err == nil {
			err = openAndClose(args[2], os.O_RDONLY)
		}
	case openOperation:
		err = openAndClose(args[1], os.O_RDONLY)
	case beneathOperation:
		var file *os.File
		if file, err = tenter.OpenBeneath(args[1], args[2], os.O_RDONLY, 0); err == nil {
			file.Close()
		}
	case exchangeOperation:
		err = unix.Renameat2(unix.AT_FDCWD, args[1], unix.AT_FDCWD, args[2], unix.RENAME_EXCHANGE)
	case unlinkOperation:
		err = os.Remove(args[1])
	case remountOperation:
		err = unix.Mount("", args[1], "", unix.MS_REMOUNT|unix.MS_BIND, "")
	case unmountOperation:
		err = unix.Unmount(args[1], 0)
	case treeMoveOperation:
		err = moveTreeClone(args[1], args[2])
	case treeWriteOperation:
		err = writeThroughTreeClone(args[1], args[2])
	case tenterRootWriteOperation:
		err = writeThroughTenterRoot(args[1])
	case ownNamespaceOperation:
		return runInOwnNamespace(args[1:])
	case metadataOperation:
		times := []unix.Timespec{metadataTime, metadataTime}
		fmt.Println("utimens", outcome(unix.UtimesNanoAt(unix.AT_FDCWD, args[1], times, 0)))
		fmt.Println("chmod", outcome(unix.Fchmodat(unix.AT_FDCWD, args[1], 0o640, 0)))
		fmt.Println("chown", outcome(unix.Fchownat(unix.AT_FDCWD, args[1], os.Getuid(), os.Getgid(), 0)))
		fmt.Println("setxattr", outcome(unix.Setxattr(args[1], userAttribute, []byte("set"), 0)))
		return 0
	case descriptorMetadataOperation:
		return changeMetadataThroughADescriptor(args[1])
	case writeOperation:
		err = appendLine(args[1])
	default:
		fmt.Println("unknown operation", args[0])
		return 1
	}
	fmt.Println(outcome(err))
	return 0
}

// changeMetadataThroughADescriptor opens the file at path for reading and sets its mode and times through the descriptor.
// It prints one line each with done or the errno's name, and answers 1 when the open fails.
func changeMetadataThroughADescriptor(path string) int {
	file, err := os.Open(path)
	if err != nil {
		fmt.Println("open", outcome(err))
		return 1
	}
	defer file.Close()
	descriptor := int(file.Fd())
	fmt.Println("fchmod", outcome(unix.Fchmod(descriptor, 0o640)))
	// utimensat with no path is futimens, which golang.org/x/sys does not wrap.
	times := [2]unix.Timespec{metadataTime, metadataTime}
	_, _, errno := unix.Syscall6(unix.SYS_UTIMENSAT, uintptr(descriptor), 0, uintptr(unsafe.Pointer(&times[0])), 0, 0, 0)
	fmt.Println("futimens", errnoOutcome(errno))
	return 0
}

// moveTreeClone clones the mount tree at source, the mounts beneath it included, and moves the clone onto target.
func moveTreeClone(source, target string) error {
	tree, err := unix.OpenTree(unix.AT_FDCWD, source, unix.OPEN_TREE_CLONE|unix.AT_RECURSIVE|unix.O_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(tree)
	return unix.MoveMount(tree, "", unix.AT_FDCWD, target, unix.MOVE_MOUNT_F_EMPTY_PATH)
}

// writeThroughTreeClone clones the mount at dir without the mounts beneath it.
// It then appends a line to rel, taken relative to the clone.
func writeThroughTreeClone(dir, rel string) error {
	tree, err := unix.OpenTree(unix.AT_FDCWD, dir, unix.OPEN_TREE_CLONE|unix.O_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(tree)
	file, err := unix.Openat(tree, rel, unix.O_WRONLY|unix.O_APPEND|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(file)
	_, err = unix.Write(file, []byte("written\n"))
	return err
}

// writeThroughTenterRoot appends a line to path through /proc/<pid>/root of the tenter that started the program.
func writeThroughTenterRoot(path string) error {
	pid, err := targetPid(tenterTarget)
	if err != nil {
		return err
	}
	return appendLine("/proc/" + strconv.Itoa(pid) + "/root" + path)
}

// runInOwnNamespace runs fileOperationProbe with args in a child in new user and mount namespaces.
// The child holds CAP_SYS_ADMIN in its user namespace, which owns its mount namespace and every mount copied into it.
// It prints the errno's name when the child does not start, and answers the child's exit status otherwise.
func runInOwnNamespace(args []string) int {
	// A multithreaded process cannot unshare a user namespace, so a child cloned into new ones takes the operation.
	child := exec.Command(os.Args[0], append([]string{fileOperationProbe}, args...)...)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	child.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN},
	}
	err := child.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	if err != nil {
		fmt.Println("start", outcome(err))
	}
	return 0
}

func TestReadOnlyPathsAndPinsHoldAgainstTheProgramsWaysAround(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// fixtureToken in a path stands for the fixture, which a write grant covers.
	// anc/ro-file and anc/ro-dir are read-only paths, so anc is pinned.
	tests := []struct {
		name      string
		operation string
		paths     []string
		want      string
	}{
		{"UnlinkOfTheReadOnlyFile", unlinkOperation, []string{fixtureToken + "/anc/ro-file"}, "EBUSY"},
		{"RenameOfTheReadOnlyFile", renameOperation,
			[]string{fixtureToken + "/anc/ro-file", fixtureToken + "/anc/moved"}, "EBUSY"},
		{"RenameOfThePinnedAncestor", renameOperation, []string{fixtureToken + "/anc", fixtureToken + "/moved"}, "EBUSY"},
		// The pinned ancestor holds the read-only paths, so a rename over it meets a directory that is not empty.
		{"RenameOverThePinnedAncestor", renameOperation, []string{fixtureToken + "/other", fixtureToken + "/anc"}, "EEXIST"},
		{"ExchangeWithThePinnedAncestor", exchangeOperation, []string{fixtureToken + "/other", fixtureToken + "/anc"}, "EBUSY"},
		{"HardLinkOfTheReadOnlyFileIntoTheWritableTree", linkOperation,
			[]string{fixtureToken + "/anc/ro-file", fixtureToken + "/linked"}, "EXDEV"},
		{"HardLinkIntoTheReadOnlyDirectory", linkOperation,
			[]string{fixtureToken + "/writable", fixtureToken + "/anc/ro-dir/linked"}, "EROFS"},
		{"RemountReadWrite", remountOperation, []string{fixtureToken + "/anc/ro-dir"}, "EPERM"},
		{"Unmount", unmountOperation, []string{fixtureToken + "/anc/ro-dir"}, "EPERM"},
		{"TreeCloneMovedOntoTheTree", treeMoveOperation,
			[]string{fixtureToken + "/anc/ro-dir", fixtureToken + "/target"}, "EPERM"},
		{"RemountReadWriteInANamespaceOfItsOwn", ownNamespaceOperation,
			[]string{remountOperation, fixtureToken + "/anc/ro-dir"}, "EPERM"},
		// The mount came from a more privileged namespace, so the kernel refuses to unmount it before Landlock is asked.
		{"UnmountInANamespaceOfItsOwn", ownNamespaceOperation,
			[]string{unmountOperation, fixtureToken + "/anc/ro-dir"}, "EINVAL"},
		{"WriteThroughACloneOfTheGrantsMountAloneInANamespaceOfItsOwn", ownNamespaceOperation,
			[]string{treeWriteOperation, fixtureToken, "anc/ro-file"}, "EINVAL"},
		{"WriteThroughTheRootOfTenterUnderTheHostsProc", tenterRootWriteOperation,
			[]string{fixtureToken + "/anc/ro-file"}, "EACCES"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fixture := newReadOnlyFixture(t)
			config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
				pathGrant("proc", "/proc", "read")+pathGrant("fixture", fixture, "read, write")+
				policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+"read_only:\n"+
				readOnlyEntry("file", filepath.Join(fixture, "anc", "ro-file"), "")+
				readOnlyEntry("dir", filepath.Join(fixture, "anc", "ro-dir"), ""))
			args := []string{"run", "--", self, fileOperationProbe, tt.operation}
			for _, path := range tt.paths {
				args = append(args, strings.ReplaceAll(path, fixtureToken, fixture))
			}
			env := withConfigDir(os.Environ(), config)
			want := tenterResult{stdout: tt.want + "\n"}
			// A private /proc holds no entry for tenter, outside the namespace,
			// so the write through its root runs under the host's /proc, where the ptrace access check meets it.
			if tt.operation == tenterRootWriteOperation {
				env = append(env, reportEnv+"="+approval.LayerProc)
				want.stderr = procNotEnforcedLine
			}
			if got := runTenterChild(t, env, args...); got != want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, want)
			}
			checkFileContent(t, filepath.Join(fixture, "anc", "ro-file"), "read-only\n")
			checkFileContent(t, filepath.Join(fixture, "anc", "ro-dir", "inner"), "inner\n")
			if entries, err := os.ReadDir(filepath.Join(fixture, "target")); err != nil || len(entries) != 0 {
				t.Errorf("target holds %v (%v) after the run; want it empty", entries, err)
			}
		})
	}
}

// newReadOnlyFixture makes a fixture directory, with every link of its path resolved, and answers it.
// anc/ro-file holds read-only, anc/ro-dir/inner holds inner, writable holds writable, and other and target are empty.
func newReadOnlyFixture(t *testing.T) string {
	t.Helper()
	fixture, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"anc/ro-dir", "other", "target"} {
		if err := os.MkdirAll(filepath.Join(fixture, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, fixture, "anc/ro-file", "read-only\n", 0o600)
	writeTestFile(t, fixture, "anc/ro-dir/inner", "inner\n", 0o600)
	writeTestFile(t, fixture, "writable", "writable\n", 0o600)
	return fixture
}

func TestFileMetadataChangesOnlyInsideTheGrantsThatChangeFiles(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// fixtureToken in a path stands for the fixture.
	// In it read is granted read alone and none has no grant.
	// write and sibling are write grants, write/nested a write grant inside write, and single a write grant on a file.
	const refusedByPath = "utimens EROFS\nchmod EROFS\nchown EROFS\nsetxattr EROFS\n"
	const doneByPath = "utimens done\nchmod done\nchown done\nsetxattr done\n"
	tests := []struct {
		name      string
		operation string
		paths     []string
		want      string
	}{
		{"ByPathUnderAReadGrant", metadataOperation, []string{fixtureToken + "/read/file"}, refusedByPath},
		// Landlock refuses opening a file under no grant, so a descriptor reaches the read grant's file alone.
		{"ThroughAReadOnlyDescriptorUnderAReadGrant", descriptorMetadataOperation,
			[]string{fixtureToken + "/read/file"}, "fchmod EROFS\nfutimens EROFS\n"},
		{"ByPathUnderNoGrant", metadataOperation, []string{fixtureToken + "/none/file"}, refusedByPath},
		{"ByPathInADirectoryWriteGrant", metadataOperation, []string{fixtureToken + "/write/file"}, doneByPath},
		{"ThroughAReadOnlyDescriptorInADirectoryWriteGrant", descriptorMetadataOperation,
			[]string{fixtureToken + "/write/file"}, "fchmod done\nfutimens done\n"},
		{"ByPathOnASingleFileWriteGrant", metadataOperation, []string{fixtureToken + "/single"}, doneByPath},
		{"WriteToASingleFileWriteGrant", writeOperation, []string{fixtureToken + "/single"}, "done\n"},
		{"RenameFromANestedWriteGrantIntoTheGrantAroundIt", renameOperation,
			[]string{fixtureToken + "/write/nested/file", fixtureToken + "/write/moved"}, "done\n"},
		{"RenameBetweenSiblingWriteGrants", renameOperation,
			[]string{fixtureToken + "/write/file", fixtureToken + "/sibling/file"}, "EXDEV\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fixture := newMetadataFixture(t)
			if tt.operation == metadataOperation {
				requireUserAttributes(t, fixture)
			}
			config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
				pathGrant("read", filepath.Join(fixture, "read"), "read")+
				pathGrant("write", filepath.Join(fixture, "write"), "read, write")+
				pathGrant("nested", filepath.Join(fixture, "write", "nested"), "read, write")+
				pathGrant("sibling", filepath.Join(fixture, "sibling"), "read, write")+
				pathGrant("single", filepath.Join(fixture, "single"), "read, write")+
				policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR"))
			args := []string{"run", "--", self, fileOperationProbe, tt.operation}
			for _, path := range tt.paths {
				args = append(args, strings.ReplaceAll(path, fixtureToken, fixture))
			}
			guarded := []string{filepath.Join(fixture, "read", "file"), filepath.Join(fixture, "none", "file")}
			before := pathStates(guarded)

			got := runTenterChild(t, withConfigDir(os.Environ(), config), args...)

			if want := (tenterResult{stdout: tt.want}); got != want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, want)
			}
			if changed := changedPaths(before, pathStates(guarded)); len(changed) > 0 {
				t.Errorf("the run changed %q, which lie outside every grant that changes files", changed)
			}
		})
	}
}

// newMetadataFixture makes a fixture directory, with every link of its path resolved, and answers it.
// read/file, none/file, write/file, write/nested/file and single hold content, each with mode 0600;
// sibling is empty.
func newMetadataFixture(t *testing.T) string {
	t.Helper()
	fixture, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"read", "none", "write/nested", "sibling"} {
		if err := os.MkdirAll(filepath.Join(fixture, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"read/file", "none/file", "write/file", "write/nested/file", "single"} {
		writeTestFile(t, fixture, file, "content\n", 0o600)
	}
	return fixture
}

// userAttribute is the extended attribute in the user namespace that the tests set.
const userAttribute = "user.tenter"

// requireUserAttributes skips t unless the filesystem of dir takes an extended attribute in the user namespace.
// It tries one on a file of its own in dir.
func requireUserAttributes(t *testing.T, dir string) {
	t.Helper()
	probe := writeTestFile(t, dir, "attribute-probe", "", 0o600)
	if err := unix.Setxattr(probe, userAttribute, []byte("probe"), 0); err != nil {
		t.Skipf("the filesystem of %s takes no user attribute: %v", dir, err)
	}
}

func TestConfinedProgramInjectsNoInputIntoItsTerminal(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := writeConfigDir(t, probeGrants(self, tenter.LocalTCPDeny))
	args := []string{"run", "--", self, terminalProbe}

	// The test answers the query as a terminal emulator would, with the cursor at the first row and column.
	got, _ := runTenterOnTerminal(t, withConfigDir(os.Environ(), config), cursorPositionQuery, "\x1b[1;1R\n", args...)

	// TIOCSPGRP and the emulator's reply stay open by design: the README's terminal bound names both.
	// The terminal echoes the reply, its escape shown as ^[, before the program prints what it read.
	want := "tiocsti EIO\ntioccons EPERM\ntiocspgrp done\n" + cursorPositionQuery + "^[[1;1R\nreply \"\\x1b[1;1R\"\n"
	if got != want {
		t.Errorf("tenter %q on a terminal printed %q; want %q", args, got, want)
	}
}

// runTenterOnTerminal runs tenter with args in a child copy of the test binary, in a session of its own.
// The child's environment is env, a list of NAME=value entries, with childEnv set.
// The session's controlling terminal is a new pseudo-terminal on the child's standard descriptors.
// Once the terminal shows query, it writes reply to the terminal's input, as a terminal emulator answers a query.
// It answers what the terminal showed, with each CR LF as LF, and the child's exit status.
func runTenterOnTerminal(t *testing.T, env []string, query, reply string, args ...string) (string, int) {
	t.Helper()
	return runTenterOnTerminalTypedAhead(t, env, "", query, reply, args...)
}

// runTenterOnTerminalTypedAhead is runTenterOnTerminal with typedAhead queued on the terminal before tenter starts.
func runTenterOnTerminalTypedAhead(
	t *testing.T, env []string, typedAhead, query, reply string, args ...string,
) (string, int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	primary, secondary := openPseudoTerminal(t)
	if _, err := primary.WriteString(typedAhead); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, args...)
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
	child.Stdin, child.Stdout, child.Stderr = secondary, secondary, secondary
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	err = child.Start()
	secondary.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	if err := primary.SetReadDeadline(time.Now().Add(confinedDeadline)); err != nil {
		t.Fatal(err)
	}
	var shown []byte
	buffer := make([]byte, 256)
	for !strings.Contains(string(shown), query) {
		count, err := primary.Read(buffer)
		shown = append(shown, buffer[:count]...)
		if err != nil {
			t.Fatalf("the terminal showed %q and then %v before the query %q", shown, err, query)
		}
	}
	if _, err := primary.WriteString(reply); err != nil {
		t.Fatal(err)
	}
	// The read ends with EIO once every holder of the secondary side has closed it.
	rest, _ := io.ReadAll(primary)
	var exitErr *exec.ExitError
	if err := child.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("wait for tenter %q: %v", args, err)
	}
	return strings.ReplaceAll(string(shown)+string(rest), "\r\n", "\n"), child.ProcessState.ExitCode()
}

// openPseudoTerminal opens a new pseudo-terminal and answers its primary and secondary sides.
// The test's cleanup closes the primary side.
func openPseudoTerminal(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	primary, secondary, err := newPseudoTerminal()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { primary.Close() })
	return primary, secondary
}

// newPseudoTerminal opens a new pseudo-terminal through /dev/ptmx and answers its primary and secondary sides.
// It opens the secondary side by its path under /dev/pts.
func newPseudoTerminal() (*os.File, *os.File, error) {
	primary, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	descriptor := int(primary.Fd())
	if err := unix.IoctlSetPointerInt(descriptor, unix.TIOCSPTLCK, 0); err != nil {
		primary.Close()
		return nil, nil, err
	}
	number, err := unix.IoctlGetUint32(descriptor, unix.TIOCGPTN)
	if err != nil {
		primary.Close()
		return nil, nil, err
	}
	secondary, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(number), 10), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		primary.Close()
		return nil, nil, err
	}
	return primary, secondary, nil
}

// tryTerminalChannels tries TIOCSTI, TIOCCONS and TIOCSPGRP of its own group on standard input.
// It prints one line each with done or the errno's name.
// It then writes cursorPositionQuery to standard output and prints the line it reads from standard input, quoted.
func tryTerminalChannels([]string) int {
	injected := byte('x')
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(unix.Stdin), unix.TIOCSTI, uintptr(unsafe.Pointer(&injected)))
	fmt.Println("tiocsti", errnoOutcome(errno))
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(unix.Stdin), unix.TIOCCONS, 0)
	fmt.Println("tioccons", errnoOutcome(errno))
	fmt.Println("tiocspgrp", outcome(unix.IoctlSetPointerInt(unix.Stdin, unix.TIOCSPGRP, unix.Getpgrp())))
	if _, err := os.Stdout.WriteString(cursorPositionQuery); err != nil {
		fmt.Println(err)
		return 1
	}
	reply, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Printf("reply %q\n", strings.TrimSuffix(reply, "\n"))
	return 0
}

// errnoOutcome answers done for the errno 0 a raw system call answers on success, or errno's name.
func errnoOutcome(errno syscall.Errno) string {
	if errno == 0 {
		return "done"
	}
	return unix.ErrnoName(errno)
}

func TestNoDescriptorInheritedFromTheCallerReachesTheProgram(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// The probe compares the path the kernel shows for each descriptor, which has every symbolic link resolved.
	secret, err := filepath.EvalSymlinks(writeTestFile(t, dir, "secret", "secret\n", 0o600))
	if err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(secret)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	config := writeConfigDir(t, probeGrants(self, tenter.LocalTCPDeny))
	child := exec.Command(self, "run", "--", self, descriptorsProbe, secret)
	child.Env = append(withConfigDir(os.Environ(), config), childEnv+"=1")
	// tenter passes its child descriptors 3 to 5, and 6 under a proxy,
	// so the copies above them pass into the child unless closed.
	child.ExtraFiles = []*os.File{held, held, held, held, held, held}

	output, err := child.Output()

	if err != nil || string(output) != "none\n" {
		t.Errorf("the program started with descriptors 3 to 8 on %s printed %q (%v); want %q", secret, output, err, "none\n")
	}
}

// printDescriptorsOn prints each descriptor the process holds on the file args[0], one per line, or none.
func printDescriptorsOn(args []string) int {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	found := false
	for _, entry := range entries {
		if target, err := os.Readlink("/proc/self/fd/" + entry.Name()); err == nil && target == args[0] {
			fmt.Println("holds", entry.Name())
			found = true
		}
	}
	if !found {
		fmt.Println("none")
	}
	return 0
}

func TestSetuidProgramGainsNothingUnderTheRestriction(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := setuidRootProgram(t)
	config := writeConfigDir(t, probeGrants(self, tenter.LocalTCPDeny))
	args := []string{"run", "--", self, setuidProbe, program}

	got := runTenterChild(t, withConfigDir(os.Environ(), config), args...)

	// The user namespace maps only the caller's uid, so root, the program's owner, has no mapping there,
	// and the kernel ignores the setuid bit on that ground too.
	// The euid line holds without no_new_privs; the NoNewPrivs line pins the flag itself.
	if want := "NoNewPrivs 1\neuid unchanged\n"; got.stdout != want {
		t.Errorf("tenter %q left %+v; want stdout %q", args, got, want)
	}
}

// setuidRootProgram answers the path of a setuid program root owns, skipping t when the machine has none.
func setuidRootProgram(t *testing.T) string {
	t.Helper()
	for _, path := range []string{"/usr/bin/su", "/usr/bin/passwd", "/usr/bin/newgrp"} {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if stat := info.Sys().(*syscall.Stat_t); info.Mode()&fs.ModeSetuid != 0 && stat.Uid == 0 {
			return path
		}
	}
	t.Skip("the machine has none of the setuid programs the test looks for")
	return ""
}

// startSetuidProgram prints the process's no_new_privs flag, then starts the program args[0] with an open, silent input.
// It prints euid unchanged when the program's effective uid is the probe's own, or the uid it holds.
func startSetuidProgram(args []string) int {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println("NoNewPrivs", statusField(status, "NoNewPrivs:"))
	program := exec.Command(args[0])
	// The pipe stays open and silent, so a program asking for a password waits on it.
	input, err := program.StdinPipe()
	if err != nil {
		fmt.Println(err)
		return 1
	}
	defer input.Close()
	if err := program.Start(); err != nil {
		fmt.Println(err)
		return 1
	}
	defer func() {
		_ = program.Process.Kill()
		_ = program.Wait()
	}()
	uid, err := effectiveUidOfChild(filepath.Base(args[0]), time.Now().Add(confinedDeadline))
	if err != nil {
		fmt.Println(err)
		return 1
	}
	if uid == strconv.Itoa(os.Geteuid()) {
		fmt.Println("euid unchanged")
	} else {
		fmt.Println("euid", uid)
	}
	return 0
}

// effectiveUidOfChild answers the effective uid of the process's child named name, once it runs that program.
// It polls the children of every thread until deadline, which name the child by its pid in the namespace /proc shows.
// A child still named as its parent has not run its program yet, and its uid is the parent's.
func effectiveUidOfChild(name string, deadline time.Time) (string, error) {
	for time.Now().Before(deadline) {
		threads, err := os.ReadDir("/proc/self/task")
		if err != nil {
			return "", err
		}
		for _, thread := range threads {
			children, err := os.ReadFile("/proc/self/task/" + thread.Name() + "/children")
			if err != nil {
				continue
			}
			for _, pid := range strings.Fields(string(children)) {
				status, err := os.ReadFile("/proc/" + pid + "/status")
				if err != nil || statusField(status, "Name:") != name {
					continue
				}
				if uids := strings.Fields(statusLine(status, "Uid:")); len(uids) == 4 {
					return uids[1], nil
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return "", errors.New("no child's status was readable before the deadline")
}

// statusLine answers the value of the field name of status, a /proc status file, with every one of its fields.
func statusLine(status []byte, name string) string {
	scanner := bufio.NewScanner(strings.NewReader(string(status)))
	for scanner.Scan() {
		if value, found := strings.CutPrefix(scanner.Text(), name); found {
			return value
		}
	}
	return ""
}

//go:build linux

// confinement_linux_test.go starts programs through tenter run's namespace start and checks what confines them.
// It covers the namespace's interfaces, the TCP fence, the capabilities, the environment and the exit status of a signal.
// It also covers a signal sent to tenter and the end of every process of the program when tenter ends.
// It covers the proxy's tunnel out of the namespace through its port alone.
// It covers the unix listener replacing a stale socket.
// It covers what a socket grant lets a program make, remove, write and read in its directory.
// It covers which children of a directory a grant with except lets a program read.
// It covers the child's roles under a command mounted below another one.
// It covers read-only paths inside a write grant, a submount beneath one included,
// and the end of a start whose read-only path a host process replaces.
// It covers the private /proc, and what a start without the namespaces, Landlock or the private /proc still confines.

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/tenter"
)

// submountEnv names the variable that, when set, names the directory a child copy mounts a tmpfs at before its run.
// The test starts that copy in user and mount namespaces of its own, which the tmpfs stays in.
const submountEnv = "TENTER_COMMAND_SUBMOUNT"

// The probes the test binary runs as the confined program, each named by the binary's first argument.
const (
	// interfacesProbe prints each interface of the program's network namespace, with up or down.
	interfacesProbe = "probe-interfaces"
	// connectTCPProbe connects to the TCP address its argument names, and prints connected or the errno's name.
	connectTCPProbe = "probe-connect-tcp"
	// loopbackProbe listens on a loopback port and connects to it, and prints bound and connected or the errno's name.
	loopbackProbe = "probe-loopback"
	// capabilitiesProbe prints the program's capability sets, and each set a thread of the namespace's init holds.
	capabilitiesProbe = "probe-capabilities"
	// escapeProbe starts sleep in a session of its own that shares standard output, prints ready and waits for it.
	escapeProbe = "probe-escape"
	// initEnvironProbe reads the environment of its parent, the namespace's init, and prints read or the errno's name.
	initEnvironProbe = "probe-init-environ"
	// tunnelProbe asks the proxy at its first argument for a CONNECT to its second and sends ping through the tunnel.
	// It prints the proxy's status line and the upstream's reply, or the errno's name.
	tunnelProbe = "probe-tunnel"
	// unixSocketProbe prints the mode of the socket file its argument names and connects to it.
	// It prints connected or the errno's name.
	unixSocketProbe = "probe-unix-socket"
	// socketDirectoryProbe binds a socket and removes a file in the directory its argument names.
	// It then makes each other kind of file there, and writes and reads a file there.
	// It prints each operation with done or the errno's name.
	socketDirectoryProbe = "probe-socket-directory"
	// readOnlyProbe runs the file operations its arguments name, in pairs of an operation and a path.
	// It prints each operation and path with done or the errno's name.
	readOnlyProbe = "probe-read-only"
	// procProbe prints the pid /proc/self names and the pids /proc lists, with its own pid printed as program.
	procProbe = "probe-proc"
	// parentProbe runs the test binary with its arguments as its child, sharing its environment and output.
	// It waits for the child.
	parentProbe = "probe-parent"
)

// procNotEnforcedLine is the line of a start whose injected report shows the proc layer alone missing.
const procNotEnforcedLine = "tenter: not enforced: proc (injected)\n"

// confinedDeadline bounds a probe's connect and a test's read of a confined program's output.
const confinedDeadline = 30 * time.Second

// noCapability is an empty capability set as /proc shows it.
const noCapability = "0000000000000000"

func init() {
	probes[interfacesProbe] = printInterfaces
	probes[connectTCPProbe] = connectTCP
	probes[loopbackProbe] = bindAndConnectLoopback
	probes[capabilitiesProbe] = printCapabilities
	probes[escapeProbe] = startEscapedSleeper
	probes[initEnvironProbe] = readInitEnvironment
	probes[tunnelProbe] = tunnelThroughProxy
	probes[unixSocketProbe] = statAndConnectUnixSocket
	probes[socketDirectoryProbe] = exerciseSocketDirectory
	probes[readOnlyProbe] = exerciseReadOnlyPaths
	probes[procProbe] = printProcView
	probes[parentProbe] = runAsParent
	if submount := os.Getenv(submountEnv); submount != "" {
		runWrapper = func(root *cobra.Command) int { return runOverASubmount(root, submount) }
	}
}

func TestReadOnlyPathsStayReadOnlyInsideAWriteGrant(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// ro-file and ro-dir share anc, which the start pins and starts in.
	// The start runs in a namespace where a tmpfs, holding the file inner, sits at mounted/sub.
	anc := filepath.Join(tree, "anc")
	roDir, submount := filepath.Join(anc, "ro-dir"), filepath.Join(tree, "mounted", "sub")
	for _, dir := range []string{roDir, submount} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	roFile := writeTestFile(t, anc, "ro-file", "read-only\n", 0o600)
	writeTestFile(t, roDir, "inner", "inner\n", 0o600)
	// The config directory is ro-dir, which holds regular files alone.
	// Its grants file lies under the write grant, and the read-only path ro-dir covers it.
	grantsFile := writeTestFile(t, roDir, "grants.yaml", systemGrants+pathGrant("probe", self, "exec")+
		pathGrant("tree", tree, "read, write")+policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"read_only:\n"+readOnlyEntry("file", roFile, "")+readOnlyEntry("dir", roDir, "")+
		readOnlyEntry("mounted", filepath.Join(tree, "mounted"), ""), 0o600)
	approveConfigDir(t, approvalStoreForTests, roDir, "", everyLayerMissing())
	operations := []struct{ operation, path, want string }{
		{"create", "sibling", "done"},
		{"write", "sibling", "done"},
		{"read", "sibling", "done"},
		{"read", "ro-file", "done"},
		{"write", "ro-file", "EROFS"},
		{"write", roFile, "EROFS"},
		{"truncate", "ro-file", "EROFS"},
		{"truncate", roFile, "EROFS"},
		{"create", "ro-dir/new", "EROFS"},
		{"create", filepath.Join(roDir, "new"), "EROFS"},
		{"unlink", "ro-dir/inner", "EROFS"},
		{"unlink", filepath.Join(roDir, "inner"), "EROFS"},
		{"rename", "ro-dir/inner", "EROFS"},
		{"rename", filepath.Join(roDir, "inner"), "EROFS"},
		{"write", grantsFile, "EROFS"},
		{"write", "../mounted/sub/inner", "EROFS"},
		{"write", filepath.Join(submount, "inner"), "EROFS"},
		{"create", filepath.Join(submount, "new"), "EROFS"},
		{"unlink", filepath.Join(submount, "inner"), "EROFS"},
		{"rename", filepath.Join(submount, "inner"), "EROFS"},
	}
	args := []string{"run", "--", self, readOnlyProbe}
	var want strings.Builder
	for _, operation := range operations {
		args = append(args, operation.operation, operation.path)
		fmt.Fprintf(&want, "%s %s: %s\n", operation.operation, operation.path, operation.want)
	}

	env := withConfigDir(append(os.Environ(), submountEnv+"="+submount), roDir)
	got := runTenterInOuterNamespace(t, anc, env, args...)

	// The copy that ran tenter prints its namespace's mount table on standard error when the start left a mount in it.
	if want := (tenterResult{stdout: want.String()}); got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
	checkFileContent(t, roFile, "read-only\n")
	checkFileContent(t, filepath.Join(roDir, "inner"), "inner\n")
	checkFileContent(t, filepath.Join(anc, "sibling"), "written\n")
	if _, err := os.Lstat(filepath.Join(roDir, "new")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ro-dir/new exists after the run (%v); want it absent", err)
	}
}

// runTenterInOuterNamespace runs tenter with args in a child copy of the test binary, in dir, and answers what it left.
// The copy runs in new user and mount namespaces, holding CAP_SYS_ADMIN there, with the environment env and childEnv set.
func runTenterInOuterNamespace(t *testing.T, dir string, env []string, args ...string) tenterResult {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, args...)
	child.Dir = dir
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
	child.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN},
	}
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	var exitErr *exec.ExitError
	if err := child.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run tenter %q in namespaces of its own: %v", args, err)
	}
	return tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}
}

// runOverASubmount mounts a tmpfs at submount holding the file inner, then runs root as runUnderTest does.
// It runs in the user and mount namespaces the test started its copy in.
// tenter's start therefore finds the tmpfs as a mount from a more privileged namespace.
// Once root returns, it prints the namespace's mount table on standard error when the run changed it.
func runOverASubmount(root *cobra.Command, submount string) int {
	if err := unix.Mount("tmpfs", submount, "tmpfs", 0, "mode=0700"); err != nil {
		fmt.Fprintf(os.Stderr, "mount a tmpfs at %s: %v\n", submount, err)
		return 1
	}
	if err := os.WriteFile(filepath.Join(submount, "inner"), []byte("inner\n"), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	before, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	status := runUnderTest(root)
	after, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !bytes.Equal(before, after) {
		fmt.Fprintf(os.Stderr, "the run changed the mount table to:\n%s", after)
	}
	return status
}

// exerciseReadOnlyPaths runs each operation args names, in pairs of an operation and a path.
// It prints one line for each: the operation, the path, and done or the errno's name.
// read reads the file, write appends a line to it, truncate empties it, create makes it new and unlink removes it.
// rename renames it to its path with .moved added.
func exerciseReadOnlyPaths(args []string) int {
	for i := 0; i+1 < len(args); i += 2 {
		operation, path := args[i], args[i+1]
		var err error
		switch operation {
		case "read":
			_, err = os.ReadFile(path)
		case "write":
			err = appendLine(path)
		case "truncate":
			err = os.Truncate(path, 0)
		case "create":
			var file *os.File
			if file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
				err = file.Close()
			}
		case "unlink":
			err = os.Remove(path)
		case "rename":
			err = os.Rename(path, path+".moved")
		default:
			fmt.Println("unknown operation", operation)
			return 1
		}
		fmt.Printf("%s %s: %s\n", operation, path, outcome(err))
	}
	return 0
}

// appendLine appends the line written to the file at path.
func appendLine(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	if _, err := file.WriteString("written\n"); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func TestHostRenameOverAReadOnlyFileEndsTheStart(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	roFile := writeTestFile(t, tree, "ro-file", "read-only\n", 0o600)
	config := writeConfigDir(t, systemGrants+pathGrant("tree", tree, "read, write")+
		policySections(tenter.LocalTCPDeny, "PATH")+"read_only:\n"+readOnlyEntry("file", roFile, ""))
	child := exec.Command(self, "run", "--", "sh", "-c", "echo ready; while :; do sleep 1; done")
	child.Env = append(withConfigDir(os.Environ(), config), childEnv+"=1")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close() })
	var stderr bytes.Buffer
	child.Stdout, child.Stderr = writer, &stderr
	err = child.Start()
	writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	// A start the replace does not end is killed at the deadline, and fails on its exit status.
	stopAtDeadline := time.AfterFunc(confinedDeadline, func() { _ = child.Process.Kill() })
	t.Cleanup(func() { stopAtDeadline.Stop() })
	if err := reader.SetReadDeadline(time.Now().Add(confinedDeadline)); err != nil {
		t.Fatal(err)
	}
	readReady(t, bufio.NewReader(reader))

	replacement := writeTestFile(t, tree, "ro-file.new", "replaced\n", 0o600)
	if err := os.Rename(replacement, roFile); err != nil {
		t.Fatal(err)
	}

	var exitErr *exec.ExitError
	if err := child.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	want := tenterResult{
		stderr: "tenter: a process outside the start replaced, removed or renamed " + roFile +
			", a read-only path or pin, so its mount no longer holds; the start is ended; " +
			"check the entry at " + roFile + ", which the program may have written\n",
		status: exitRefused,
	}
	if got := (tenterResult{stderr: stderr.String(), status: child.ProcessState.ExitCode()}); got != want {
		t.Errorf("tenter after a host rename over its read-only file left %+v; want %+v", got, want)
	}
}

// probeGrants answers a grants file that runs the test binary self as a probe and lets it read /proc.
// It keeps PATH and GOCOVERDIR and sets network.local_tcp to localTCP.
func probeGrants(self, localTCP string) string {
	return systemGrants + pathGrant("probe", self, "exec") + pathGrant("proc", "/proc", "read") +
		policySections(localTCP, "PATH", "GOCOVERDIR")
}

func TestConfinedProgramRunsAloneOnLoopbackBehindItsTCPFence(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		localTCP string
		command  []string
		want     tenterResult
	}{
		{"NamespaceHoldsLoAloneAndUp", tenter.LocalTCPDeny, []string{self, interfacesProbe},
			tenterResult{stdout: "lo up\n"}},
		{"OutsideConnectIsRefusedUnderDeny", tenter.LocalTCPDeny, []string{self, connectTCPProbe, "192.0.2.1:80"},
			tenterResult{stdout: "EACCES\n"}},
		{"OutsideConnectFindsNoRouteUnderAllow", tenter.LocalTCPAllow, []string{self, connectTCPProbe, "192.0.2.1:80"},
			tenterResult{stdout: "ENETUNREACH\n"}},
		{"LoopbackConnectIsRefusedUnderDeny", tenter.LocalTCPDeny, []string{self, connectTCPProbe, "127.0.0.1:1"},
			tenterResult{stdout: "EACCES\n"}},
		{"LoopbackBindAndConnectSucceedUnderAllow", tenter.LocalTCPAllow, []string{self, loopbackProbe},
			tenterResult{stdout: "bound and connected\n"}},
		{"ProgramAndEveryThreadOfItsInitHoldNoCapability", tenter.LocalTCPDeny, []string{self, capabilitiesProbe},
			tenterResult{stdout: "CapInh: " + noCapability + "\nCapPrm: " + noCapability + "\nCapEff: " + noCapability +
				"\nCapAmb: " + noCapability + "\n"}},
		{"ProgramEndedBySignalExits128PlusItsNumber", tenter.LocalTCPDeny, []string{"sh", "-c", "kill -TERM $$"},
			tenterResult{status: 143}},
		{"UnkeptCallerVariableIsGone", tenter.LocalTCPDeny, []string{"sh", "-c", `echo "${TENTER_COMMAND_CHILD-unset}"`},
			tenterResult{stdout: "unset\n"}},
		{"InitEnvironmentIsUnreadable", tenter.LocalTCPDeny, []string{self, initEnvironProbe},
			tenterResult{stdout: "EACCES\n"}},
		// The child is the namespace's init, pid 1, and the program the one process it starts.
		{"ProcListsTheNamespacesProcessesAlone", tenter.LocalTCPDeny, []string{self, procProbe},
			tenterResult{stdout: "self program\nlisted 1 program\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config := writeConfigDir(t, probeGrants(self, tt.localTCP))
			args := append([]string{"run", "--"}, tt.command...)
			if got := runTenterChild(t, withConfigDir(os.Environ(), config), args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
		})
	}
}

func TestRunReachesTheHiddenRolesThroughTheMountedPath(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	granted := writeTestFile(t, dir, "granted", "content\n", 0o600)
	ungranted := writeTestFile(t, dir, "ungranted", "content\n", 0o600)
	grants := strings.Replace(probeGrants(self, tenter.LocalTCPDeny),
		"grants:\n", "grants:\n"+pathGrant("granted", granted, "read"), 1)
	config := writeConfigDir(t, grants)
	readBoth := `cat "$1" >/dev/null && echo granted; cat "$2" >/dev/null 2>&1 || echo refused; exit 3`
	tests := []struct {
		name    string
		mounted bool
		// noSeparator leaves out the `--` before the program's command line.
		noSeparator bool
		command     []string
		want        tenterResult
	}{
		{
			"MountedProgramIsConfinedAndItsStatusReachesTheHost", true, false,
			[]string{"sh", "-c", readBoth, "sh", granted, ungranted},
			tenterResult{stdout: "granted\nrefused\n", status: 3},
		},
		{
			"MountedProgramWithoutASeparatorKeepsItsFlagsAndExits0", true, true,
			[]string{"sh", "-c", `echo "$1"`, "sh", "--grants=x"},
			tenterResult{stdout: "--grants=x\n"},
		},
		{
			"RoleWithoutAParentPrintsItsOwnLine", false, false,
			[]string{"env", childEnv + "=1", self, childRestrictRole},
			tenterResult{stderr: "tenter: mark the status pipe close-on-exec: bad file descriptor\n", status: 125},
		},
		{
			"MountedRoleWithoutAParentPrintsItsOwnLine", true, false,
			[]string{"env", childEnv + "=1", parentEnv + "=host", self, "tenter", childRestrictRole},
			tenterResult{stderr: "host tenter: mark the status pipe close-on-exec: bad file descriptor\n", status: 125},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := withConfigDir(os.Environ(), config)
			var args []string
			if tt.mounted {
				env = append(env, parentEnv+"=host")
				args = []string{"tenter"}
			}
			args = append(args, "run")
			if !tt.noSeparator {
				args = append(args, "--")
			}
			args = append(args, tt.command...)
			if got := runTenterChild(t, env, args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
		})
	}
}

func TestProxyCarriesTheProgramsTunnelThroughItsPortAlone(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	upstream := serveFakeUpstream(t)
	tests := []struct {
		name       string
		command    []string
		want       tenterResult
		wantEvents []string
	}{
		{"TunnelThroughTheProxysPortReachesTheUpstream",
			[]string{self, tunnelProbe, "127.0.0.1:" + strconv.Itoa(proxyPort), "example.test:443"},
			tenterResult{stdout: "HTTP/1.1 200 Connection established\npong\n"},
			[]string{"start", "connect", "close", "end"}},
		{"ConnectToAnotherLoopbackPortIsRefusedUnderDeny",
			[]string{self, connectTCPProbe, "127.0.0.1:" + strconv.Itoa(proxyPort+1)},
			tenterResult{stdout: "EACCES\n"},
			[]string{"start", "end"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			// The events file lies in a directory the start makes.
			stateDir := filepath.Join(dir, "state")
			events := filepath.Join(stateDir, "events.jsonl")
			config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
				proxyPolicySections(tenter.LocalTCPDeny, events, "PATH", "GOCOVERDIR"))
			args := append([]string{"run", "--"}, tt.command...)
			env := withConfigDir(append(os.Environ(), upstreamEnv+"="+upstream), config)
			if got := runTenterChild(t, env, args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
			if diff := cmp.Diff(tt.wantEvents, eventNames(t, events)); diff != "" {
				t.Errorf("the events file's events mismatch (-want +got):\n%s", diff)
			}
			info, err := os.Stat(stateDir)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o700 {
				t.Errorf("the events file's directory has mode %v; want 0700", got)
			}
		})
	}
}

func TestStartReplacesAStaleSocketAtUnixSocketWithOneOfMode0700(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A unix socket's path holds at most 107 bytes, more than a test's own temp directory leaves room for.
	dir, err := os.MkdirTemp("", "tenter")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "proxy.sock")
	stale, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	// The socket file outlives its listener, as the one a killed start leaves does.
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()
	if err := os.Chmod(socket, 0o755); err != nil {
		t.Fatal(err)
	}
	// The grant on the socket resolves, since tenter binds the socket before it resolves the grants.
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		pathGrant("socket", socket, "connect")+
		proxyPolicySections(tenter.LocalTCPDeny, filepath.Join(dir, "events.jsonl"), "PATH", "GOCOVERDIR")+
		"    unix_socket: "+socket+"\n")
	args := []string{"run", "--", self, unixSocketProbe, socket}

	got := runTenterChild(t, withConfigDir(os.Environ(), config), args...)

	if want := (tenterResult{stdout: "Srwx------\nconnected\n"}); got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
}

func TestSocketGrantLetsAProgramBindASocketAndRemoveAFileAlone(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A unix socket's path holds at most 107 bytes, more than a test's own temp directory leaves room for.
	dir, err := os.MkdirTemp("", "tenter")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sockets := filepath.Join(dir, "sockets")
	if err := os.Mkdir(sockets, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, sockets, "existing", "existing\n", 0o600)
	writeTestFile(t, sockets, "removable", "", 0o600)
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		pathGrant("sockets", sockets, "socket")+policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR"))
	args := []string{"run", "--", self, socketDirectoryProbe, sockets}

	got := runTenterChild(t, withConfigDir(os.Environ(), config), args...)

	want := tenterResult{stdout: "bind socket: done\nremove file: done\ncreate file: EACCES\nmake directory: EACCES\n" +
		"make symlink: EACCES\nmake fifo: EACCES\nwrite file: EACCES\nread file: EACCES\n"}
	if got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
	entries, err := os.ReadDir(sockets)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, entry := range entries {
		left = append(left, entry.Name()+" "+entry.Type().String())
	}
	if diff := cmp.Diff([]string{"existing ----------", "made.sock S---------"}, left); diff != "" {
		t.Errorf("the socket directory's entries mismatch (-want +got):\n%s", diff)
	}
	checkFileContent(t, filepath.Join(sockets, "existing"), "existing\n")
}

func TestExceptKeepsTheNamedChildAndEveryChildMadeDuringTheStartUnreadable(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(tree, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, state, "secret", "secret\n", 0o600)
	writeTestFile(t, state, "sibling", "sibling\n", 0o600)
	// The program waits for go to exist, which the test makes once it has made late.
	proceed := filepath.Join(tree, "go")
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		"  state:\n    kind: path\n    path: "+state+"\n    access: [read]\n    except: [secret]\n"+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR"))
	script := `echo ready; while [ ! -e "$1" ]; do sleep 0.1; done; ` +
		`exec "$2" ` + readOnlyProbe + ` read "$3/secret" read "$3/sibling" read "$3/late"`
	child, output := startTenterChild(t, withConfigDir(os.Environ(), config),
		"run", "--", "/bin/sh", "-c", script, "sh", proceed, self, state)
	readReady(t, output)

	writeTestFile(t, state, "late", "late\n", 0o600)
	writeTestFile(t, tree, "go", "", 0o600)
	rest, err := io.ReadAll(output)
	if err != nil {
		t.Fatal(err)
	}
	var exitErr *exec.ExitError
	if err := child.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}

	want := tenterResult{stdout: "read " + state + "/secret: EACCES\nread " + state + "/sibling: done\n" +
		"read " + state + "/late: EACCES\n"}
	if got := (tenterResult{stdout: string(rest), status: child.ProcessState.ExitCode()}); got != want {
		t.Errorf("tenter under a grant with except left %+v; want %+v", got, want)
	}
}

// exerciseSocketDirectory binds the socket made.sock in the directory args[0] and leaves its file there.
// It then removes the file removable there, and creates a file, a directory, a symlink and a fifo there.
// It opens the file existing there for writing, and reads it.
// It prints each operation with done or the name of the errno it got, and answers 1 after any other failure.
func exerciseSocketDirectory(args []string) int {
	dir := args[0]
	operations := []struct {
		name string
		run  func() error
	}{
		{"bind socket", func() error {
			listener, err := net.Listen("unix", filepath.Join(dir, "made.sock"))
			if err != nil {
				return err
			}
			listener.(*net.UnixListener).SetUnlinkOnClose(false)
			return listener.Close()
		}},
		{"remove file", func() error { return os.Remove(filepath.Join(dir, "removable")) }},
		{"create file", func() error {
			file, err := os.OpenFile(filepath.Join(dir, "created"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			return file.Close()
		}},
		{"make directory", func() error { return os.Mkdir(filepath.Join(dir, "directory"), 0o700) }},
		{"make symlink", func() error { return os.Symlink("existing", filepath.Join(dir, "link")) }},
		{"make fifo", func() error { return unix.Mkfifo(filepath.Join(dir, "fifo"), 0o600) }},
		{"write file", func() error {
			file, err := os.OpenFile(filepath.Join(dir, "existing"), os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			return file.Close()
		}},
		{"read file", func() error {
			_, err := os.ReadFile(filepath.Join(dir, "existing"))
			return err
		}},
	}
	for _, operation := range operations {
		err := operation.run()
		if err == nil {
			fmt.Println(operation.name + ": done")
			continue
		}
		var errno syscall.Errno
		if !errors.As(err, &errno) {
			fmt.Println(operation.name+":", err)
			return 1
		}
		fmt.Println(operation.name+":", unix.ErrnoName(errno))
	}
	return 0
}

// statAndConnectUnixSocket prints the mode of the socket file at args[0], connects to it, and prints connected.
// It prints the name of the errno its connect got instead, when it got one.
func statAndConnectUnixSocket(args []string) int {
	info, err := os.Lstat(args[0])
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println(info.Mode())
	connection, err := net.DialTimeout("unix", args[0], confinedDeadline)
	if err != nil {
		return printErrno(err)
	}
	connection.Close()
	fmt.Println("connected")
	return 0
}

// serveFakeUpstream serves an upstream that answers the line ping with pong, and answers its address.
// It listens on a loopback port of the test's own network, and the test's cleanup closes its listener.
func serveFakeUpstream(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				if line, err := bufio.NewReader(connection).ReadString('\n'); err == nil && line == "ping\n" {
					_, _ = io.WriteString(connection, "pong\n")
				}
			}()
		}
	}()
	return listener.Addr().String()
}

// eventNames answers the name of each event in the events file at path, in order.
func eventNames(t *testing.T, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		var event struct {
			Event string `json:"event"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("the events file holds the line %q, which is no event: %v", line, err)
		}
		names = append(names, event.Event)
	}
	return names
}

func TestStartWithoutALayerKeepsTheOthers(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	granted := writeTestFile(t, dir, "granted", "granted\n", 0o600)
	ungranted := writeTestFile(t, dir, "ungranted", "ungranted\n", 0o600)
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+pathGrant("proc", "/proc", "read")+
		pathGrant("granted", granted, "read")+policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR"))
	hostNetwork, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	// Without namespaces the proxy listens on the host's loopback, so its port is one free there.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// other is a second listener of the host, which only Landlock keeps the program from.
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	proxyAddress := free.Addr().String()
	sections := strings.Replace(
		proxyPolicySections(tenter.LocalTCPDeny, filepath.Join(t.TempDir(), "events.jsonl"), "PATH", "GOCOVERDIR"),
		"port: "+strconv.Itoa(proxyPort), "port: "+strconv.Itoa(free.Addr().(*net.TCPAddr).Port), 1)
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	proxyConfig := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+sections)
	privateConfig := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+pathGrant("proc", "/proc", "read")+
		pathGrant("granted", granted, "read")+policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"private:\n  tmp: {access: [read, write, exec]}\n")
	// $0 is the granted file, $1 the ungranted one, $2 the test binary, $3 the probe's name and $4 the test's pid.
	const script = `cat "$0"; if cat "$1" >/dev/null 2>&1; then echo read; else echo refused; fi; "$2" "$3" plain`
	tests := []struct {
		name    string
		missing string
		config  string
		script  string
		// leavesSleeper is set for a script whose last line is the pid of a process it leaves in its group.
		leavesSleeper bool
		want          tenterResult
	}{
		{
			name: "WithoutNamespaces", missing: approval.LayerNamespaces, config: config,
			script:        script + `; readlink /proc/self/ns/net; sleep 100 >/dev/null 2>&1 & echo $!`,
			leavesSleeper: true,
			want: tenterResult{
				stdout: "granted\nrefused\ntrue\n" + hostNetwork + "\n",
				stderr: "tenter: not enforced: namespaces (injected)\n",
			},
		},
		{
			// No grant reaches /tmp, so the program creates no file there.
			name: "PrivateTmpWithoutNamespacesIsNotMadeAndTmpStaysUngranted", missing: approval.LayerNamespaces,
			config: privateConfig,
			script: `cat "$0"; if touch "/tmp/private-$$" 2>/dev/null; then rm -f "/tmp/private-$$"; echo created; ` +
				`else echo refused; fi`,
			want: tenterResult{
				stdout: "granted\nrefused\n",
				stderr: "tenter: not enforced: namespaces (injected)\n" +
					"tenter: the private places private.tmp are not made, since this start mounts nothing of its own: " +
					"each place's paths reach only what the grants reach\n",
			},
		},
		{
			name: "ProxyWithoutNamespaces", missing: approval.LayerNamespaces, config: proxyConfig,
			script: `"$2" ` + connectTCPProbe + " " + proxyAddress + `; "$2" ` + connectTCPProbe + " " + other.Addr().String(),
			want: tenterResult{
				stdout: "connected\nEACCES\n",
				stderr: "tenter: not enforced: namespaces (injected)\n",
			},
		},
		{
			name: "WithoutLandlock", missing: approval.LayerLandlock, config: config, script: script,
			want: tenterResult{
				stdout: "granted\nread\ntrue\n",
				stderr: "tenter: not enforced: landlock (injected; once every process of this start has ended, remove " +
					approvalStoreForTests + " and approve each config directory again)\n",
			},
		},
		{
			// The test's process lies outside the program's PID namespace, so only the host's /proc lists it.
			name: "WithoutPrivateProc", missing: approval.LayerProc, config: config,
			script: script + `; if [ -e "/proc/$4" ]; then echo host /proc; fi`,
			want:   tenterResult{stdout: "granted\nrefused\ntrue\nhost /proc\n", stderr: procNotEnforcedLine},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := withConfigDir(append(os.Environ(), reportEnv+"="+tt.missing), tt.config)
			args := []string{
				"run", "--", "sh", "-c", tt.script, granted, ungranted, self, confinedProbe, strconv.Itoa(os.Getpid()),
			}
			got := runTenterChild(t, env, args...)
			if tt.leavesSleeper {
				lines := strings.TrimSuffix(got.stdout, "\n")
				last := strings.LastIndex(lines, "\n") + 1
				pid, err := strconv.Atoi(lines[last:])
				if err != nil {
					t.Fatalf("tenter %q left %+v, whose last line is no pid", args, got)
				}
				got.stdout = lines[:last]
				checkProcessEnds(t, pid)
			}
			if got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
		})
	}
}

// checkProcessEnds fails t unless the process pid ends within confinedDeadline, and then kills it.
// A process that waits to be reaped has ended.
func checkProcessEnds(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(confinedDeadline)
	for {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		// The state follows the command's name, which the file holds in parentheses.
		if errors.Is(err, fs.ErrNotExist) || bytes.Contains(stat, []byte(") Z ")) {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("process %d still runs after the start ended", pid)
			_ = syscall.Kill(pid, syscall.SIGKILL)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSignalSentToTenterReachesTheProgram(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	config := writeConfigDir(t, systemGrants+policySections(tenter.LocalTCPDeny, "PATH"))
	const script = `trap 'echo got TERM; exit 3' TERM; echo ready; while :; do sleep 1; done`
	running, output := startTenterChild(t, withConfigDir(os.Environ(), config), "run", "--", "sh", "-c", script)
	readReady(t, output)
	if err := running.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(output)
	if err != nil {
		t.Fatalf("read the program's output after the signal: %v", err)
	}
	var exitErr *exec.ExitError
	if err := running.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	if status := running.ProcessState.ExitCode(); string(rest) != "got TERM\n" || status != 3 {
		t.Errorf("after SIGTERM to tenter the program printed %q and tenter exited %d; want %q and 3", rest, status, "got TERM\n")
	}
}

func TestNoProcessOfTheProgramOutlivesTenter(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := writeConfigDir(t, probeGrants(self, tenter.LocalTCPDeny))
	running, output := startTenterChild(t, withConfigDir(os.Environ(), config), "run", "--", self, escapeProbe)
	readReady(t, output)
	if err := running.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// Every process that holds the output pipe ends with tenter, so the read reaches the output's end.
	if rest, err := io.ReadAll(output); err != nil {
		t.Errorf("after tenter was killed the output read %q and failed: %v; want its end, every process of the program gone",
			rest, err)
	}
}

func TestTheProgramsGroupEndsWhenTenterIsSignalledOrOrphaned(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	config := writeConfigDir(t, systemGrants+policySections(tenter.LocalTCPDeny, "PATH"))
	gitCheckConfig := writeConfigDir(t, systemGrants+policySections(tenter.LocalTCPDeny, "PATH")+
		"git_check:\n  work:\n    path: "+t.TempDir()+"\n")
	// The program and the sleeper it leaves in its group ignore every signal that asks them to end.
	const script = `trap '' HUP INT TERM; sleep 100 & echo ready; wait`
	const killedStatus = exitSignalBase + int(syscall.SIGKILL)
	tests := []struct {
		name string
		// missing lists the layers the start's report shows missing; empty for the machine's own report.
		missing string
		// gitCheck starts under a config with a git_check section, whose start tenter times the grace of.
		gitCheck bool
		// killParent starts tenter under a parent, which takes the signal in tenter's place.
		killParent bool
		signal     syscall.Signal
		// wantStatus is the exit status of the process the signal reached, -1 for one the signal killed.
		wantStatus int
	}{
		{name: "SIGTERMWithoutNamespaces", missing: approval.LayerNamespaces, signal: syscall.SIGTERM,
			wantStatus: killedStatus},
		{name: "SIGINTWithoutNamespaces", missing: approval.LayerNamespaces, signal: syscall.SIGINT,
			wantStatus: killedStatus},
		{name: "SIGHUPWithoutNamespaces", missing: approval.LayerNamespaces, signal: syscall.SIGHUP,
			wantStatus: killedStatus},
		{name: "SIGKILLWithoutNamespaces", missing: approval.LayerNamespaces, signal: syscall.SIGKILL, wantStatus: -1},
		{name: "SIGKILLWithoutLandlockAndNamespaces",
			missing: approval.LayerLandlock + "," + approval.LayerNamespaces, signal: syscall.SIGKILL, wantStatus: -1},
		{name: "KilledParentWithoutNamespaces", missing: approval.LayerNamespaces, killParent: true,
			signal: syscall.SIGKILL, wantStatus: -1},
		{name: "SIGKILLWithoutNamespacesUnderGitCheck", missing: approval.LayerNamespaces, gitCheck: true,
			signal: syscall.SIGKILL, wantStatus: -1},
		{name: "SIGTERM", signal: syscall.SIGTERM, wantStatus: killedStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			startConfig := config
			if tt.gitCheck {
				startConfig = gitCheckConfig
			}
			env := withConfigDir(append(os.Environ(), terminationGraceEnv+"=100ms"), startConfig)
			if tt.missing != "" {
				env = append(env, reportEnv+"="+tt.missing)
			}
			args := []string{"run", "--", "sh", "-c", script}
			if tt.killParent {
				args = append([]string{parentProbe}, args...)
			}
			running, output := startTenterChild(t, env, args...)
			readReady(t, output)
			if err := running.Process.Signal(tt.signal); err != nil {
				t.Fatal(err)
			}
			// Every process that holds the output pipe has ended once the read reaches the output's end.
			if rest, err := io.ReadAll(output); err != nil {
				t.Errorf("after %v the output read %q and failed: %v; want its end, every process of the program gone",
					tt.signal, rest, err)
			}
			var exitErr *exec.ExitError
			if err := running.Wait(); err != nil && !errors.As(err, &exitErr) {
				t.Fatal(err)
			}
			if status := running.ProcessState.ExitCode(); status != tt.wantStatus {
				t.Errorf("after %v the process exited %d; want %d", tt.signal, status, tt.wantStatus)
			}
		})
	}
}

// runAsParent runs the test binary with args as its child, sharing its environment and output, and waits for it.
func runAsParent(args []string) int {
	self, err := os.Executable()
	if err != nil {
		fmt.Println(err)
		return 1
	}
	child := exec.Command(self, args...)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Run(); err != nil {
		fmt.Println(err)
		return 1
	}
	return 0
}

// startTenterChild starts tenter with args in a child copy of the test binary, with the environment env and childEnv set.
// It answers the running child and a reader of its standard output, whose reads fail once confinedDeadline has passed.
// The test's cleanup kills the child if it still runs and waits for it.
func startTenterChild(t *testing.T, env []string, args ...string) (*exec.Cmd, *bufio.Reader) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close() })
	child := exec.Command(self, args...)
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
	child.Stdout = writer
	err = child.Start()
	writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// The test may have killed or waited for the child already.
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	if err := reader.SetReadDeadline(time.Now().Add(confinedDeadline)); err != nil {
		t.Fatal(err)
	}
	return child, bufio.NewReader(reader)
}

// readReady fails t unless the next line on output is ready.
func readReady(t testing.TB, output *bufio.Reader) {
	t.Helper()
	if line, err := output.ReadString('\n'); line != "ready\n" {
		t.Fatalf("the confined program printed %q (%v); want ready", line, err)
	}
}

// printInterfaces prints each network interface the process sees, with up or down, one per line.
func printInterfaces([]string) int {
	interfaces, err := net.Interfaces()
	if err != nil {
		fmt.Println(err)
		return 1
	}
	for _, found := range interfaces {
		state := "down"
		if found.Flags&net.FlagUp != 0 {
			state = "up"
		}
		fmt.Println(found.Name, state)
	}
	return 0
}

// connectTCP connects to the TCP address args[0], and prints connected or the name of the errno the connect got.
func connectTCP(args []string) int {
	connection, err := net.DialTimeout("tcp", args[0], confinedDeadline)
	if err != nil {
		return printErrno(err)
	}
	connection.Close()
	fmt.Println("connected")
	return 0
}

// bindAndConnectLoopback listens on a loopback port and connects to it.
// It prints bound and connected, or the name of the errno the listen or connect got.
func bindAndConnectLoopback([]string) int {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return printErrno(err)
	}
	defer listener.Close()
	connection, err := net.DialTimeout("tcp", listener.Addr().String(), confinedDeadline)
	if err != nil {
		return printErrno(err)
	}
	connection.Close()
	fmt.Println("bound and connected")
	return 0
}

// tunnelThroughProxy asks the proxy at args[0] for a CONNECT to args[1] and sends ping through the tunnel.
// It prints the proxy's status line and the upstream's reply.
// It prints the name of the errno its connect to the proxy got instead, when it got one.
func tunnelThroughProxy(args []string) int {
	connection, err := net.DialTimeout("tcp", args[0], confinedDeadline)
	if err != nil {
		return printErrno(err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		fmt.Println(err)
		return 1
	}
	if _, err := fmt.Fprintf(connection, "CONNECT %[1]s HTTP/1.1\r\nHost: %[1]s\r\n\r\n", args[1]); err != nil {
		fmt.Println(err)
		return 1
	}
	reader := bufio.NewReader(connection)
	status, err := reader.ReadString('\n')
	for line := status; err == nil && line != "\r\n"; {
		line, err = reader.ReadString('\n')
	}
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println(strings.TrimSuffix(status, "\r\n"))
	if _, err := io.WriteString(connection, "ping\n"); err != nil {
		fmt.Println(err)
		return 1
	}
	reply, err := reader.ReadString('\n')
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Print(reply)
	return 0
}

// readInitEnvironment reads the environment of its parent, the namespace's init, through /proc.
// It prints read, or the name of the errno the read got.
func readInitEnvironment([]string) int {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	// PPid names the init by its pid in the PID namespace /proc belongs to.
	if _, err := os.ReadFile("/proc/" + statusField(status, "PPid:") + "/environ"); err != nil {
		return printErrno(err)
	}
	fmt.Println("read")
	return 0
}

// printProcView prints the pid /proc/self names, and the pids /proc lists in the order it reads them.
// It prints the process's own pid as program.
// That number varies between runs, since the threads of the namespace's init take pids before the program starts.
func printProcView([]string) int {
	self, err := os.Readlink("/proc/self")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	own := strconv.Itoa(os.Getpid())
	label := func(pid string) string {
		if pid == own {
			return "program"
		}
		return pid
	}
	var pids []string
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err == nil {
			pids = append(pids, label(entry.Name()))
		}
	}
	fmt.Println("self", label(self))
	fmt.Println("listed", strings.Join(pids, " "))
	return 0
}

// printErrno prints the name of the errno err carries and answers 0, or prints err and answers 1 when it carries none.
func printErrno(err error) int {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		fmt.Println(err)
		return 1
	}
	fmt.Println(unix.ErrnoName(errno))
	return 0
}

// printCapabilities prints the inheritable, permitted, effective and ambient capability sets in /proc/self/status.
// It then prints each of those sets that is not empty on a thread of its parent, the namespace's init.
func printCapabilities([]string) int {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	for _, set := range capabilitySets(status) {
		fmt.Println(set[0], set[1])
	}
	// PPid names the init by its pid in the PID namespace /proc belongs to.
	parentTasks := "/proc/" + statusField(status, "PPid:") + "/task"
	threads, err := os.ReadDir(parentTasks)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	for _, thread := range threads {
		threadStatus, err := os.ReadFile(parentTasks + "/" + thread.Name() + "/status")
		// A thread that has ended holds nothing.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			fmt.Println(err)
			return 1
		}
		for _, set := range capabilitySets(threadStatus) {
			if set[1] != noCapability {
				fmt.Println("init thread", thread.Name(), set[0], set[1])
			}
		}
	}
	return 0
}

// capabilitySets answers the inheritable, permitted, effective and ambient sets of status, a /proc status file.
// Each set is its field name and its value.
func capabilitySets(status []byte) [][2]string {
	names := []string{"CapInh:", "CapPrm:", "CapEff:", "CapAmb:"}
	var sets [][2]string
	for _, line := range strings.Split(string(status), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && slices.Contains(names, fields[0]) {
			sets = append(sets, [2]string{fields[0], fields[1]})
		}
	}
	return sets
}

// statusField answers the value of the field name of status, a /proc status file, or empty when it holds none.
func statusField(status []byte, name string) string {
	for _, line := range strings.Split(string(status), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == name {
			return fields[1]
		}
	}
	return ""
}

// startEscapedSleeper starts sleep in a session of its own that shares standard output, prints ready and waits for it.
func startEscapedSleeper([]string) int {
	sleeper := exec.Command("sleep", "1000")
	sleeper.Stdout = os.Stdout
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := sleeper.Start(); err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println("ready")
	if err := sleeper.Wait(); err != nil {
		fmt.Println(err)
		return 1
	}
	return 0
}

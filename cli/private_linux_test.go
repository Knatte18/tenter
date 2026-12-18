//go:build linux

// private_linux_test.go covers the private places of a start with namespaces.
// It covers a worker pair talking over a unix socket in the private /tmp, the host's /tmp left unseen.
// It covers a place's size refusing a write past it.
// It covers the private home holding only what its grants bind, with the refusals around a home inside /tmp.

package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/tenter"
)

// privatePlaceProbe runs the operations its arguments name, in order, and prints one line for each.
// An argument is an operation name, or a name and its argument after a colon, such as `read:/srv/file`.
const privatePlaceProbe = "probe-private-place"

// privatePlaceClientProbe connects to the unix socket its argument names, sends the byte x and expects the byte y back.
const privatePlaceClientProbe = "probe-private-place-client"

// privatePlaceReady is the line the hold operation prints before it waits for its standard input to close.
const privatePlaceReady = "ready"

// scriptBody is the content of a script that runs and succeeds.
const scriptBody = "#!/bin/sh\nexit 0\n"

func init() {
	probes[privatePlaceProbe] = runPrivatePlaceOperations
	probes[privatePlaceClientProbe] = exchangeByteWithServer
}

// runPrivatePlaceOperations runs each operation args name and prints its line, `<argument> = <result>`.
// The operations are:
// cwd, which answers the working directory;
// list:<dir>, the sorted names in dir;
// stat:<path>, read:<path>, write:<path> and exec:<path>, the file's trimmed content or done, ran or the errno's name;
// fill:<count>:<path>, which writes count bytes to the file path;
// connect:<path>, which connects to the unix socket at path;
// serve, which binds a unix socket at /tmp/MSBuild<pid> and answers a byte to a child process that connects;
// and hold, which prints the ready line and waits for standard input to close.
func runPrivatePlaceOperations(args []string) int {
	for _, argument := range args {
		operation, operand, _ := strings.Cut(argument, ":")
		if operation == "hold" {
			fmt.Println(privatePlaceReady)
			_, _ = io.Copy(io.Discard, os.Stdin)
			continue
		}
		fmt.Printf("%s = %s\n", argument, runPrivatePlaceOperation(operation, operand))
	}
	return 0
}

// runPrivatePlaceOperation answers the result of the operation named operation on operand.
func runPrivatePlaceOperation(operation, operand string) string {
	switch operation {
	case "cwd":
		directory, err := os.Getwd()
		if err != nil {
			return outcome(err)
		}
		return directory
	case "list":
		entries, err := os.ReadDir(operand)
		if err != nil {
			return outcome(err)
		}
		names := make([]string, len(entries))
		for i, entry := range entries {
			names[i] = entry.Name()
		}
		return strings.Join(names, " ")
	case "stat":
		_, err := os.Lstat(operand)
		return outcome(err)
	case "read":
		content, err := os.ReadFile(operand)
		if err != nil {
			return outcome(err)
		}
		return strings.TrimSuffix(string(content), "\n")
	case "write":
		return outcome(os.WriteFile(operand, []byte("written\n"), 0o600))
	case "fill":
		countText, path, _ := strings.Cut(operand, ":")
		count, err := strconv.Atoi(countText)
		if err != nil {
			return outcome(err)
		}
		return outcome(os.WriteFile(path, make([]byte, count), 0o600))
	case "exec":
		if err := exec.Command(operand).Run(); err != nil {
			return outcome(err)
		}
		return "ran"
	case "connect":
		connection, err := net.Dial("unix", operand)
		if err == nil {
			connection.Close()
		}
		return outcome(err)
	case "serve":
		return serveByteToChild()
	default:
		return "unknown operation"
	}
}

// serveByteToChild binds a unix socket at /tmp/MSBuild<pid> and starts a child process that connects to it.
// It answers the child's byte.
// It answers `exchanged <path>` once the child has exchanged its byte and exited with success.
func serveByteToChild() string {
	path := fmt.Sprintf("/tmp/MSBuild%d", os.Getpid())
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return outcome(err)
	}
	defer listener.Close()
	// The test binary is the program's own path, so the child starts the same file.
	child := exec.Command(os.Args[0], privatePlaceClientProbe, path)
	if err := child.Start(); err != nil {
		return outcome(err)
	}
	answered := answerByteOnce(listener)
	if answered != nil {
		_ = child.Process.Kill()
	}
	if err := errors.Join(answered, child.Wait()); err != nil {
		return outcome(err)
	}
	return "exchanged " + path
}

// answerByteOnce accepts one connection on listener, reads the byte x from it and answers the byte y.
func answerByteOnce(listener *net.UnixListener) error {
	if err := listener.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		return err
	}
	connection, err := listener.Accept()
	if err != nil {
		return err
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		return err
	}
	received := make([]byte, 1)
	if _, err := io.ReadFull(connection, received); err != nil {
		return err
	}
	if received[0] != 'x' {
		return fmt.Errorf("the child sent %q; want x", received)
	}
	_, err = connection.Write([]byte{'y'})
	return err
}

// exchangeByteWithServer connects to the unix socket at args[0], sends x and answers 0 once y comes back.
func exchangeByteWithServer(args []string) int {
	connection, err := net.DialTimeout("unix", args[0], confinedDeadline)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := connection.Write([]byte{'x'}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	reply := make([]byte, 1)
	if _, err := io.ReadFull(connection, reply); err != nil || reply[0] != 'y' {
		fmt.Fprintf(os.Stderr, "the server answered %q: %v\n", reply, err)
		return 1
	}
	return 0
}

// runPrivateStart runs tenter with args in a child copy of the test binary, from the directory dir.
// It answers what the run left.
// An empty dir keeps the test's working directory.
// When release is set, the program is one that prints privatePlaceReady and waits for its standard input to close:
// release runs once that line has come, and the standard input closes after it.
// Otherwise the program's standard input is closed at once.
func runPrivateStart(t *testing.T, env []string, dir string, release func(), args ...string) tenterResult {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, args...)
	child.Dir = dir
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
	var stderr bytes.Buffer
	child.Stderr = &stderr
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutPipe, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatalf("run tenter %q: %v", args, err)
	}
	stopAtDeadline := time.AfterFunc(confinedDeadline, func() { _ = child.Process.Kill() })
	defer stopAtDeadline.Stop()
	if release == nil {
		stdin.Close()
	}
	var stdout strings.Builder
	reader := bufio.NewReader(stdoutPipe)
	for {
		line, err := reader.ReadString('\n')
		stdout.WriteString(line)
		if release != nil && line == privatePlaceReady+"\n" {
			release()
			release = nil
			stdin.Close()
		}
		if err != nil {
			break
		}
	}
	stdin.Close()
	var exitErr *exec.ExitError
	if err := child.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run tenter %q: %v", args, err)
	}
	return tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}
}

// makeExecutableScript writes a script that succeeds at path, making the directories above it, and answers path.
func makeExecutableScript(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return writeTestFile(t, filepath.Dir(path), filepath.Base(path), scriptBody, 0o700)
}

// resolvedTempDirIn makes a directory under parent that t removes, and answers its path with every link resolved.
func resolvedTempDirIn(t *testing.T, parent, pattern string) string {
	t.Helper()
	dir, err := os.MkdirTemp(parent, pattern)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// directoryNames answers the sorted names in dir.
func directoryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

func TestStartUnderPrivateTmpLetsAWorkerPairExchangeAByteOverASocketInTmpAndHidesTheHostsTmp(t *testing.T) {
	requireRestriction(t)
	requireLayersBesideLandlock(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// No grant names this directory, so a private /tmp holds nothing of it.
	hostDir := resolvedTempDirIn(t, "/tmp", "private-tmp-host-*")
	hostSocket := listenUnixSocket(t, filepath.Join(hostDir, "host.sock"))
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"private:\n  tmp: {access: [read, write, exec, connect]}\n")
	args := []string{"run", "--", self, privatePlaceProbe, "serve", "connect:" + hostSocket}

	got := runPrivateStart(t, withConfigDir(os.Environ(), config), "", nil, args...)

	wantStdout := regexp.MustCompile(`^serve = exchanged (/tmp/MSBuild[0-9]+)\nconnect:` + regexp.QuoteMeta(hostSocket) +
		` = ENOENT\n$`)
	match := wantStdout.FindStringSubmatch(got.stdout)
	if match == nil || got.stderr != "" || got.status != 0 {
		t.Fatalf("tenter %q left %+v; want status 0, no error output and an output matching %s", args, got, wantStdout)
	}
	if _, err := os.Lstat(match[1]); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lstat of the program's socket %s on the host answered %v; want it absent", match[1], err)
	}
}

func TestStartUnderAPrivatePlaceWithASizeRefusesAWritePastItWithENOSPC(t *testing.T) {
	requireRestriction(t)
	requireLayersBesideLandlock(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"private:\n  tmp: {access: [read, write], size: 64KiB}\n")
	// The two files together pass the 65536 bytes the place holds, and the first alone stays under them.
	under, past := "fill:16384:/tmp/under", "fill:131072:/tmp/past"
	args := []string{"run", "--", self, privatePlaceProbe, under, past}

	got := runPrivateStart(t, withConfigDir(os.Environ(), config), "", nil, args...)

	want := tenterResult{stdout: under + " = done\n" + past + " = ENOSPC\n"}
	if got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
}

func TestStartUnderPrivateHomeShowsAHomeHoldingOnlyWhatItsGrantsBind(t *testing.T) {
	requireRestriction(t)
	requireLayersBesideLandlock(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		run  func(t *testing.T, self string)
	}{
		{"HomeBeneathNoGrantHoldsBindsAndLinksAlone", checkPrivateHomeHoldsOnlyItsBinds},
		{"HomeInsideAGrantUnderPrivateTmpReadsABoundGrantBeneathIt", checkPrivateHomeInsideAGrantUnderTmp},
		{"HomeAtTmpWithBothPlacesIsRefused", checkHomeAtTmpIsRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, self)
		})
	}
}

// checkPrivateHomeHoldsOnlyItsBinds runs a start under private.home from a bound grant beneath the home.
// It checks what the program sees of the home and what the host holds once the start has ended.
func checkPrivateHomeHoldsOnlyItsBinds(t *testing.T, self string) {
	t.Helper()
	home := resolvedTempDirIn(t, "", "private-home-*")
	work := filepath.Join(home, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, home, "secret", "secret\n", 0o600)
	readOnlyDir := filepath.Join(home, "ro")
	readOnlySub := filepath.Join(readOnlyDir, "sub")
	execDir := filepath.Join(home, "ex")
	readBeneathExec := filepath.Join(execDir, "rd")
	realDir, linkDir := filepath.Join(home, "real"), filepath.Join(home, "via")
	forbidden := filepath.Join(home, "pending")
	for _, dir := range []string{readOnlySub, readBeneathExec, realDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, readOnlyDir, "file.txt", "ro data\n", 0o600)
	scripts := []string{
		makeExecutableScript(t, filepath.Join(readOnlyDir, "script.sh")),
		makeExecutableScript(t, filepath.Join(readOnlySub, "script.sh")),
		makeExecutableScript(t, filepath.Join(readBeneathExec, "script.sh")),
	}
	linkedFile := writeTestFile(t, realDir, "data.txt", "via link\n", 0o600)
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	namedThroughLink := filepath.Join(linkDir, "data.txt")
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		pathGrant("work", work, "read, write")+pathGrant("ro", readOnlyDir, "read")+
		pathGrant("ex", execDir, "exec")+pathGrant("rd", readBeneathExec, "read")+
		pathGrant("linked", namedThroughLink, "read")+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"read_only:\n"+readOnlyEntry("sub", readOnlySub, "")+readOnlyEntry("pending", forbidden, "forbid")+
		"private:\n  home: {access: [read, write, exec]}\n")
	created := filepath.Join(home, "created")
	roFile := filepath.Join(readOnlyDir, "file.txt")
	args := []string{
		"run", "--", self, privatePlaceProbe,
		"write:" + created, "cwd", "list:..", "stat:" + filepath.Join(home, "secret"),
		"read:" + roFile, "write:" + roFile,
		"exec:" + scripts[0], "exec:" + scripts[1], "exec:" + scripts[2],
		"read:" + namedThroughLink, "hold",
	}
	env := append(withConfigDir(os.Environ(), config), "HOME="+home)
	hostFileMadeDuringTheStart := func() { writeTestFile(t, home, "pending", "host\n", 0o600) }

	got := runPrivateStart(t, env, work, hostFileMadeDuringTheStart, args...)

	want := tenterResult{stdout: strings.Join([]string{
		"write:" + created + " = done",
		"cwd = " + work,
		"list:.. = created ex real ro via work",
		"stat:" + filepath.Join(home, "secret") + " = ENOENT",
		"read:" + roFile + " = ro data",
		"write:" + roFile + " = EROFS",
		"exec:" + scripts[0] + " = EACCES",
		"exec:" + scripts[1] + " = EACCES",
		"exec:" + scripts[2] + " = ran",
		"read:" + namedThroughLink + " = via link",
		privatePlaceReady,
	}, "\n") + "\n"}
	if got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
	// The host's home keeps the file made during the start under its own name, and holds none the program made.
	wantNames := []string{"ex", "pending", "real", "ro", "secret", "via", "work"}
	if names := directoryNames(t, home); !slices.Equal(names, wantNames) {
		t.Errorf("the host's home holds %q after the start; want %q", names, wantNames)
	}
	checkFileContent(t, forbidden, "host\n")
	checkFileContent(t, linkedFile, "via link\n")
}

// checkPrivateHomeInsideAGrantUnderTmp runs a start under both places.
// The home lies inside a grant on a directory in /tmp.
// It checks that the program reads a grant bound beneath the home, and sees no other file of the host's home.
func checkPrivateHomeInsideAGrantUnderTmp(t *testing.T, self string) {
	t.Helper()
	base := resolvedTempDirIn(t, "/tmp", "private-home-in-tmp-*")
	home := filepath.Join(base, "home")
	data := filepath.Join(home, "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, data, "file.txt", "bound data\n", 0o600)
	writeTestFile(t, home, "secret", "secret\n", 0o600)
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		pathGrant("base", base, "read")+pathGrant("data", data, "read")+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"private:\n  tmp: {access: [read, write, exec, connect]}\n  home: {access: [read, write, exec]}\n")
	file := filepath.Join(data, "file.txt")
	args := []string{"run", "--", self, privatePlaceProbe, "cwd", "read:" + file, "list:.."}
	env := append(withConfigDir(os.Environ(), config), "HOME="+home)

	got := runPrivateStart(t, env, data, nil, args...)

	want := tenterResult{stdout: "cwd = " + data + "\nread:" + file + " = bound data\nlist:.. = data\n"}
	if got != want {
		t.Errorf("tenter %q left %+v; want %+v", args, got, want)
	}
}

// checkHomeAtTmpIsRefused runs a start under both places with HOME naming /tmp and checks its refusal.
func checkHomeAtTmpIsRefused(t *testing.T, self string) {
	t.Helper()
	config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"private:\n  tmp: {access: [read, write, exec, connect]}\n  home: {access: [read, write, exec]}\n")
	args := []string{"run", "--", self, privatePlaceProbe, "cwd"}
	env := append(withConfigDir(os.Environ(), config), "HOME=/tmp")

	got := runPrivateStart(t, env, "", nil, args...)

	const wantLine = "tenter: private.home asks for a private home at /tmp, "
	if got.status != exitRefused || got.stdout != "" || !strings.Contains(got.stderr, wantLine) ||
		!strings.Contains(got.stderr, "the path of the private /tmp; way forward: set HOME to another directory") {
		t.Errorf("tenter %q left %+v; want status %d, no output and the line %q refusing the home", args, got, exitRefused, wantLine)
	}
}

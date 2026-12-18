//go:build linux

// routes_linux_test.go drives, through tenter run, the routes by which a confined program could get past its policy.
// Its routes go through what one start leaves for the next and what a host changes while a start prepares.
// It covers every operation under each access, except, read_only and missing: forbid.
// It also covers the approval record and standing directories.

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/tenter"
)

// operationsProbe runs the operations its arguments name, each as an operation and its paths, and prints a line each:
// the operation, the last element of its first path, and done or the errno's name.
// ready prints ready, wait waits until its path exists and sleep sleeps for its duration.
const operationsProbe = "probe-operations"

// twoPathOperations are the operations of operationsProbe that take two paths.
var twoPathOperations = []string{"rename", "exchange", "link", "symlink", "bindmount"}

// lockHeld keeps the descriptors operationsProbe locked open, so each lock holds until the probe ends.
var lockHeld []*os.File

func init() {
	probes[operationsProbe] = runOperationList
}

func runOperationList(args []string) int {
	for i := 0; i < len(args); {
		operation := args[i]
		if operation == "ready" {
			fmt.Println("ready")
			i++
			continue
		}
		path, second := args[i+1], ""
		i += 2
		if slices.Contains(twoPathOperations, operation) {
			second = args[i]
			i++
		}
		name := filepath.Base(path)
		switch operation {
		case "wait":
			deadline := time.Now().Add(confinedDeadline)
			for _, err := os.Lstat(path); err != nil; _, err = os.Lstat(path) {
				if time.Now().After(deadline) {
					fmt.Println("wait: the path never appeared")
					return 1
				}
				time.Sleep(10 * time.Millisecond)
			}
		case "sleep":
			duration, err := time.ParseDuration(path)
			if err != nil {
				fmt.Println(err)
				return 1
			}
			time.Sleep(duration)
		case "list":
			entries, err := os.ReadDir(path)
			fmt.Printf("list %s: %s (%d)\n", name, outcome(err), len(entries))
		case "cat":
			content, err := os.ReadFile(path)
			fmt.Printf("cat %s: %s %q\n", name, outcome(err), content)
		default:
			fmt.Printf("%s %s: %s\n", operation, name, outcome(runOneOperation(operation, path, second)))
		}
	}
	return 0
}

func runOneOperation(operation, path, second string) error {
	switch operation {
	case "read":
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		if _, err = file.Read(make([]byte, 1)); errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case "write":
		return appendLine(path)
	case "truncate":
		return os.Truncate(path, 0)
	case "create":
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		return file.Close()
	case "mkdir":
		return os.Mkdir(path, 0o700)
	case "mkfifo":
		return unix.Mkfifo(path, 0o600)
	case "mknodchar":
		return unix.Mknod(path, unix.S_IFCHR|0o600, int(unix.Mkdev(1, 3)))
	case "mknodreg":
		return unix.Mknod(path, unix.S_IFREG|0o600, 0)
	case "bind":
		listener, err := net.Listen("unix", path)
		if err != nil {
			return err
		}
		listener.(*net.UnixListener).SetUnlinkOnClose(false)
		return listener.Close()
	case "connect":
		connection, err := net.DialTimeout("unix", path, confinedDeadline)
		if err != nil {
			return err
		}
		return connection.Close()
	case "bindmount":
		return unix.Mount(path, second, "", unix.MS_BIND, "")
	case "symlink":
		return os.Symlink(path, second)
	case "link":
		return os.Link(path, second)
	case "rename":
		return os.Rename(path, second)
	case "exchange":
		return unix.Renameat2(unix.AT_FDCWD, path, unix.AT_FDCWD, second, unix.RENAME_EXCHANGE)
	case "unlink":
		return unix.Unlink(path)
	case "rmdir":
		return unix.Rmdir(path)
	case "exec":
		return exec.Command(path).Run()
	case "chmod":
		return unix.Chmod(path, 0o640)
	case "utime":
		return unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{metadataTime, metadataTime}, 0)
	case "xattr":
		return unix.Setxattr(path, userAttribute, []byte("set"), 0)
	case "tmpfile":
		descriptor, err := unix.Open(filepath.Dir(path), unix.O_TMPFILE|unix.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer unix.Close(descriptor)
		return unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", descriptor), unix.AT_FDCWD, path,
			unix.AT_SYMLINK_FOLLOW)
	case "flock":
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		lockHeld = append(lockHeld, file)
		return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	}
	return fmt.Errorf("unknown operation %s", operation)
}

// resolvedTempDir answers a new temporary directory with every link of its path resolved.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// shortTempDir is resolvedTempDir with a path short enough to hold a unix socket.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tenter")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func mustSucceed(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func makeDirectories(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		mustSucceed(t, os.MkdirAll(dir, 0o700))
	}
}

func testBinary(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	mustSucceed(t, err)
	return self
}

// operationsBody answers a grants file that runs the test binary as a probe, with grants and readOnly added.
func operationsBody(t *testing.T, grants, readOnly string) string {
	t.Helper()
	body := systemGrants + pathGrant("probe", testBinary(t), "exec") + grants +
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")
	if readOnly != "" {
		body += "read_only:\n" + readOnly
	}
	return body
}

// operationsConfig writes operationsBody to a new config directory and answers it.
func operationsConfig(t *testing.T, grants, readOnly string) string {
	t.Helper()
	return writeConfigDir(t, operationsBody(t, grants, readOnly))
}

// exceptGrant answers the lines of a grant of access on path that leaves out the names except lists.
func exceptGrant(name, path, access, except string) string {
	return pathGrant(name, path, access) + "    except: [" + except + "]\n"
}

// runOperations runs the operations probe under config, with env added to the test's environment.
func runOperations(t *testing.T, config string, env []string, operations ...string) tenterResult {
	t.Helper()
	args := append([]string{"run", "--", testBinary(t), operationsProbe}, operations...)
	return runTenterChild(t, withConfigDir(append(os.Environ(), env...), config), args...)
}

// newFifo makes a fifo in a new temporary directory and answers its path.
func newFifo(t *testing.T) string {
	t.Helper()
	fifo := filepath.Join(resolvedTempDir(t), "fifo")
	mustSucceed(t, unix.Mkfifo(fifo, 0o600))
	return fifo
}

// heldConfigBody answers a grants file of grants and readOnly whose start reads fifo as a trusted route's credential.
// tenter reads it after it has resolved both and made the rules, and before it watches and starts the child.
func heldConfigBody(t *testing.T, grants, readOnly, fifo string) string {
	t.Helper()
	body := systemGrants + pathGrant("probe", testBinary(t), "exec") + grants +
		proxyPolicySections(tenter.LocalTCPDeny, filepath.Join(filepath.Dir(fifo), "events.jsonl"), "PATH", "GOCOVERDIR") +
		"    trusted:\n      held:\n        upstream: example.invalid\n        allow: [\"GET /x\"]\n" +
		"        credential: {header: Authorization, file: " + fifo + "}\n"
	if readOnly != "" {
		body += "read_only:\n" + readOnly
	}
	return body
}

// runHeldStart runs the operations probe under grants and readOnly, and holds the start while change runs.
// It holds tenter after it has resolved both and before it watches and starts the child.
func runHeldStart(t *testing.T, grants, readOnly string, change func(), operations ...string) tenterResult {
	t.Helper()
	fifo := newFifo(t)
	config := writeConfigDir(t, heldConfigBody(t, grants, readOnly, fifo))
	args := append([]string{"run", "--", testBinary(t), operationsProbe}, operations...)
	return runHeld(t, withConfigDir(os.Environ(), config), []startHold{{fifo, change}}, args...)
}

// startHold is one step a held start waits at: the fifo it reads there, and what changes before it goes on.
type startHold struct {
	fifo   string
	change func()
}

// runHeld runs tenter with args in a child copy of the test binary under env, and holds it at each of holds in turn.
// The start must reach the first hold; one that ends before a later hold passes it over.
func runHeld(t *testing.T, env []string, holds []startHold, args ...string) tenterResult {
	t.Helper()
	return runHeldBinary(t, testBinary(t), env, holds, args...)
}

// runHeldBinary is runHeld with the child run from the file binary, the test binary or a copy or hard link of it.
func runHeldBinary(t *testing.T, binary string, env []string, holds []startHold, args ...string) tenterResult {
	t.Helper()
	child := exec.Command(binary, args...)
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	mustSucceed(t, child.Start())
	finished := make(chan struct{})
	go func() {
		_ = child.Wait()
		close(finished)
	}()
	t.Cleanup(func() {
		_ = child.Process.Kill()
		<-finished
	})
	deadline := time.After(confinedDeadline)
holding:
	for i, hold := range holds {
		for {
			// The open succeeds once tenter holds the fifo's other end.
			descriptor, err := unix.Open(hold.fifo, unix.O_WRONLY|unix.O_NONBLOCK, 0)
			if err == nil {
				hold.change()
				_, err = unix.Write(descriptor, []byte("token\n"))
				mustSucceed(t, err)
				mustSucceed(t, unix.Close(descriptor))
				break
			}
			select {
			case <-finished:
				if i == 0 {
					t.Fatalf("tenter ended before the first hold: %q %q", stdout.String(), stderr.String())
				}
				break holding
			case <-deadline:
				t.Fatalf("tenter never reached hold %d", i)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	select {
	case <-finished:
	case <-time.After(confinedDeadline):
		t.Fatal("tenter did not end after the hold")
	}
	return tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}
}

// doneOperations answers the label of each operation stdout reports done.
func doneOperations(stdout string) []string {
	var done []string
	for _, line := range strings.Split(stdout, "\n") {
		if label, result, found := strings.Cut(line, ": "); found && strings.HasPrefix(result, "done") {
			done = append(done, label)
		}
	}
	return done
}

func TestAPlantedLinkNeverWidensTheNextStartsGrant(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	// TREE stands for the tree the grant work writes, and OUTSIDE for a directory named lib outside every grant.
	scenarios := []struct {
		name string
		// grant is the grant beside work, and grantName its name.
		grant, grantName string
		set              []string
		plant, use       []string
		// named and link are the path the refusal says the grant reaches, and the link it passes through.
		named, link string
	}{
		{"ADirectoryGrant", pathGrant("sub", "TREE/sub", "read, write"), "sub", nil,
			[]string{"rmdir", "TREE/sub", "symlink", "OUTSIDE", "TREE/sub"},
			[]string{"cat", "OUTSIDE/canary", "write", "OUTSIDE/canary"}, "TREE/sub", "TREE/sub"},
		{"AFileGrant", pathGrant("notes", "TREE/notes", "read"), "notes", nil,
			[]string{"unlink", "TREE/notes", "symlink", "OUTSIDE/canary", "TREE/notes"},
			[]string{"cat", "OUTSIDE/canary"}, "TREE/notes", "TREE/notes"},
		{"APatternMatch", pathGrant("keys", "TREE/*.pem", "read"), "keys", nil,
			[]string{"symlink", "OUTSIDE/canary", "TREE/planted.pem"},
			[]string{"cat", "OUTSIDE/canary"}, "TREE/planted.pem", "TREE/planted.pem"},
		{"AnExceptDirectory", exceptGrant("state", "TREE/state", "read, write", "secret"), "state", nil,
			[]string{"rmdir", "TREE/state", "symlink", "OUTSIDE", "TREE/state"},
			[]string{"cat", "OUTSIDE/canary"}, "TREE/state", "TREE/state"},
		{"AParentOfAGrant", pathGrant("vendorlib", "TREE/vendor/lib", "read"), "vendorlib", nil,
			[]string{"rename", "TREE/vendor", "TREE/old", "symlink", "OUTSIDEPARENT", "TREE/vendor"},
			[]string{"cat", "OUTSIDE/canary"}, "TREE/vendor/lib", "TREE/vendor"},
		{"APlaceholderValue", pathGrant("sub", "${sub}", "read, write") + "placeholders:\n  sub: {kind: dir}\n", "sub",
			[]string{"--set", "sub=TREE/sub"},
			[]string{"rmdir", "TREE/sub", "symlink", "OUTSIDE", "TREE/sub"},
			[]string{"cat", "OUTSIDE/canary"}, "TREE/sub", "TREE/sub"},
		{"AConnectGrant", pathGrant("farm", "TREE/farm", "connect"), "farm", nil,
			[]string{"rmdir", "TREE/farm", "symlink", "OUTSIDE", "TREE/farm"},
			[]string{"connect", "OUTSIDE/bus"}, "TREE/farm", "TREE/farm"},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			outside := filepath.Join(shortTempDir(t), "lib")
			makeDirectories(t, tree+"/sub", tree+"/state", tree+"/farm", tree+"/vendor/lib", outside)
			writeTestFile(t, tree, "notes", "notes\n", 0o600)
			writeTestFile(t, outside, "canary", "canary\n", 0o600)
			listener, err := net.Listen("unix", outside+"/bus")
			mustSucceed(t, err)
			t.Cleanup(func() { listener.Close() })
			replacer := strings.NewReplacer("TREE", tree, "OUTSIDEPARENT", filepath.Dir(outside), "OUTSIDE", outside)
			placed := func(values []string) []string {
				var out []string
				for _, value := range values {
					out = append(out, replacer.Replace(value))
				}
				return out
			}
			config := operationsConfig(t,
				pathGrant("work", tree, "read, write")+replacer.Replace(scenario.grant), "")
			env := withConfigDir(os.Environ(), config)
			run := append(append([]string{"run"}, placed(scenario.set)...), "--", testBinary(t), operationsProbe)

			first := runTenterChild(t, env, append(run, placed(scenario.plant)...)...)
			planted := doneOperations(first.stdout)
			if first.status != 0 || len(planted) != len(strings.Split(strings.TrimSuffix(first.stdout, "\n"), "\n")) {
				t.Fatalf("the first start could not plant the link: %+v", first)
			}

			got := runTenterChild(t, env, append(run, placed(scenario.use)...)...)

			want := tenterResult{
				stderr: "tenter: the grant " + scenario.grantName + " reaches " + replacer.Replace(scenario.named) +
					" through the link " + replacer.Replace(scenario.link) + ", which lies in a directory the grant work " +
					"covers with write or socket; the program could replace the link and point the grant elsewhere\n",
				status: exitRefused,
			}
			if got != want {
				t.Errorf("the second start left %+v; want %+v", got, want)
			}
			checkFileContent(t, outside+"/canary", "canary\n")
		})
	}
}

func TestALinkSwappedInWhileAStartPreparesCarriesNoRule(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for _, access := range []string{"read", "read, write"} {
		for _, shape := range []string{"dir", "file"} {
			for _, swapped := range []bool{true, false} {
				name := strings.ReplaceAll(access, ", ", "+") + "/" + shape
				if !swapped {
					name += "/unchanged"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					tree, outside := resolvedTempDir(t), resolvedTempDir(t)
					writeTestFile(t, outside, "canary", "canary\n", 0o600)
					sub, target := tree+"/sub", outside
					if shape == "dir" {
						makeDirectories(t, sub)
					} else {
						writeTestFile(t, tree, "sub", "sub\n", 0o600)
						target = outside + "/canary"
					}

					got := runHeldStart(t, pathGrant("sub", sub, access), "", func() {
						if !swapped {
							return
						}
						mustSucceed(t, os.Remove(sub))
						mustSucceed(t, os.Symlink(target, sub))
					}, "cat", outside+"/canary")

					want := tenterResult{
						stderr: "tenter: open the path of a Landlock rule " + sub + ": too many levels of symbolic links\n",
						status: exitRefused,
					}
					if !swapped {
						want = tenterResult{stdout: "cat canary: EACCES \"\"\n"}
					}
					if got != want {
						t.Errorf("the held start left %+v; want %+v", got, want)
					}
				})
			}
		}
	}
}

func TestAConcurrentStartsProgramSteersNoRule(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for name, swaps := range map[string]bool{"TheSecondStartSwapsTheGrantPath": true, "TheSecondStartSwapsNothing": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree, outside, signals := resolvedTempDir(t), resolvedTempDir(t), resolvedTempDir(t)
			writeTestFile(t, outside, "canary", "canary\n", 0o600)
			sub := tree + "/w/sub"
			makeDirectories(t, sub)
			other := operationsConfig(t,
				pathGrant("work", tree+"/w", "read, write")+pathGrant("signals", signals, "read"), "")
			operations := []string{"run", "--", testBinary(t), operationsProbe, "ready", "wait", signals + "/go"}
			if swaps {
				operations = append(operations, "rmdir", sub, "symlink", outside, sub)
			}
			child, output := startTenterChild(t, withConfigDir(os.Environ(), other), append(operations, "ready")...)
			readReady(t, output)

			got := runHeldStart(t, pathGrant("work", tree+"/w", "read")+pathGrant("sub", sub, "read"), "", func() {
				writeTestFile(t, signals, "go", "", 0o600)
				for {
					line, err := output.ReadString('\n')
					mustSucceed(t, err)
					if line == "ready\n" {
						return
					}
				}
			}, "cat", outside+"/canary")

			_ = child.Wait()
			if swaps && (got.status != exitRefused || got.stdout != "") {
				t.Errorf("a start whose grant path a second start's program swapped for a link left %+v; "+
					"want the status %d and no program", got, exitRefused)
			}
			if want := (tenterResult{stdout: "cat canary: EACCES \"\"\n"}); !swaps && got != want {
				t.Errorf("a start beside one that swaps nothing left %+v; want %+v", got, want)
			}
		})
	}
}

func TestATreeThatChangesWhileAStartPreparesNeverWidensAnExceptGrant(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	changes := []struct {
		name string
		// change changes the except grant's directory state while the start is held.
		change func(t *testing.T, state string)
		// read is the path under state the program reads, and want the line of that read.
		read, want string
	}{
		{"NoChange", func(*testing.T, string) {}, "sibling", "cat sibling: done \"sibling\\n\"\n"},
		{"TheExceptedFileRenamedOverAListedOne", func(t *testing.T, state string) {
			mustSucceed(t, os.Rename(state+"/secret", state+"/sibling"))
		}, "sibling", "cat sibling: EACCES \"\"\n"},
		{"TheExceptedDirectoryRenamedOverAListedFile", func(t *testing.T, state string) {
			mustSucceed(t, os.Remove(state+"/sibling"))
			mustSucceed(t, os.Rename(state+"/secretdir", state+"/sibling"))
		}, "sibling/inner", "cat inner: EACCES \"\"\n"},
		{"AListedFileSwappedForALinkToTheExceptedOne", func(t *testing.T, state string) {
			mustSucceed(t, os.Remove(state+"/sibling"))
			mustSucceed(t, os.Symlink(state+"/secret", state+"/sibling"))
		}, "sibling", "cat sibling: EACCES \"\"\n"},
		{"AListedFileSwappedForAFifo", func(t *testing.T, state string) {
			mustSucceed(t, os.Remove(state+"/sibling"))
			mustSucceed(t, unix.Mkfifo(state+"/sibling", 0o600))
		}, "secret", "cat secret: EACCES \"\"\n"},
		{"AListedFileSwappedForASocket", func(t *testing.T, state string) {
			mustSucceed(t, os.Remove(state+"/sibling"))
			listener, err := net.Listen("unix", state+"/sibling")
			mustSucceed(t, err)
			listener.(*net.UnixListener).SetUnlinkOnClose(false)
			mustSucceed(t, listener.Close())
		}, "secret", "cat secret: EACCES \"\"\n"},
	}
	for _, access := range []string{"read", "read, write"} {
		for _, change := range changes {
			t.Run(strings.ReplaceAll(access, ", ", "+")+"/"+change.name, func(t *testing.T) {
				t.Parallel()
				state := shortTempDir(t) + "/state"
				makeDirectories(t, state+"/secretdir", state+"/sub")
				writeTestFile(t, state, "secret", "secret\n", 0o600)
				writeTestFile(t, state+"/secretdir", "inner", "secret\n", 0o600)
				writeTestFile(t, state, "sibling", "sibling\n", 0o600)

				got := runHeldStart(t, exceptGrant("state", state, access, "secret, secretdir"), "",
					func() { change.change(t, state) }, "cat", state+"/"+change.read)

				if want := (tenterResult{stdout: change.want}); got != want {
					t.Errorf("the held start left %+v; want %+v", got, want)
				}
			})
		}
	}
}

func TestRepeatedStartsOverAChurningTreeNeverReadTheExceptedFile(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	state := resolvedTempDir(t) + "/state"
	makeDirectories(t, state)
	writeTestFile(t, state, "secret", "secret\n", 0o600)
	config := operationsConfig(t, exceptGrant("state", state, "read, write", "secret"), "")
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// The excepted name keeps holding the file; only the other name changes kind.
			_ = os.Remove(state + "/flip")
			// No fifo: a program that opened one it was granted would wait for a writer.
			switch i % 4 {
			case 0:
				_ = os.Symlink(state+"/secret", state+"/flip")
			case 1:
				_ = os.WriteFile(state+"/flip", []byte("flip\n"), 0o600)
			case 2:
				_ = os.Link(state+"/secret", state+"/flip")
			case 3:
				_ = os.Mkdir(state+"/flip", 0o700)
			}
			time.Sleep(300 * time.Microsecond)
		}
	}()
	defer func() {
		close(stop)
		<-stopped
	}()

	for range 30 {
		got := runOperations(t, config, nil, "cat", state+"/flip", "cat", state+"/secret")
		if strings.Contains(got.stdout, `done "secret`) || got.status != 0 && got.status != exitRefused {
			t.Fatalf("a start over a churning tree left %+v; want the excepted file unread and the status 0 or %d",
				got, exitRefused)
		}
	}
}

func TestExceptKeepsEveryOperationFromAnExceptedName(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	const everyAccess = "read, write, exec, ioctl, connect, socket"
	t.Run("WithoutExcept", func(t *testing.T) {
		t.Parallel()
		state := resolvedTempDir(t)
		writeTestFile(t, state, "secret", "secret\n", 0o600)

		got := runOperations(t, operationsConfig(t, pathGrant("state", state, everyAccess), ""), nil,
			"read", state+"/secret", "write", state+"/secret", "rename", state+"/secret", state+"/moved")

		want := []string{"read secret", "write secret", "rename secret"}
		if done := doneOperations(got.stdout); got.status != 0 || !slices.Equal(done, want) {
			t.Errorf("without except the operations done were %q; want %q:\n%s%s", done, want, got.stdout, got.stderr)
		}
	})
	for _, shape := range []string{"directory", "pattern"} {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			root := shortTempDir(t)
			state := filepath.Join(root, "x", "state")
			makeDirectories(t, state+"/secretdir", state+"/sub")
			const script = "#!/bin/sh\nexit 0\n"
			writeTestFile(t, state, "sibling", script, 0o700)
			writeTestFile(t, state, "secret", script, 0o700)
			writeTestFile(t, state+"/secretdir", "inner", script, 0o700)
			// A second name the excepted file has before the start.
			mustSucceed(t, os.Link(state+"/secret", state+"/second-name"))
			listener, err := net.Listen("unix", state+"/secretdir/sock")
			mustSucceed(t, err)
			t.Cleanup(func() { listener.Close() })
			path := state
			if shape == "pattern" {
				path = filepath.Join(root, "x", "*")
			}
			signals := resolvedTempDir(t)
			config := operationsConfig(t, exceptGrant("state", path, everyAccess, "secret, secretdir")+
				pathGrant("signals", signals, "read"), "")
			secret, inner, hard := state+"/secret", state+"/secretdir/inner", state+"/second-name"
			child, output := startTenterChild(t, withConfigDir(os.Environ(), config), "run", "--", testBinary(t),
				operationsProbe, "ready", "wait", signals+"/go",
				"read", state+"/sibling",
				"read", secret, "write", secret, "exec", secret, "read", inner, "write", inner, "exec", inner,
				"read", hard, "write", hard,
				"connect", state+"/secretdir/sock",
				"rename", secret, state+"/sub/secret", "rename", secret, state+"/moved",
				"rename", state+"/secretdir", state+"/sub/secretdir",
				"link", secret, state+"/sub/link", "link", inner, state+"/sub/link2",
				"exchange", state+"/sibling", secret,
				"mkdir", state+"/newdir", "create", state+"/new", "bind", state+"/new.sock", "unlink", secret,
				"read", state+"/late", "read", state+"/latedir/inner", "read", state+"/laterenamed",
				"read", state+"/latelink", "read", state+"/latehard")
			readReady(t, output)
			writeTestFile(t, state, "late", script, 0o700)
			makeDirectories(t, state+"/latedir")
			writeTestFile(t, state+"/latedir", "inner", script, 0o700)
			writeTestFile(t, root, "outsidefile", script, 0o700)
			mustSucceed(t, os.Rename(root+"/outsidefile", state+"/laterenamed"))
			mustSucceed(t, os.Symlink(secret, state+"/latelink"))
			mustSucceed(t, os.Link(secret, state+"/latehard"))
			writeTestFile(t, signals, "go", "", 0o600)
			rest, err := io.ReadAll(output)
			mustSucceed(t, err)
			_ = child.Wait()

			// Every operation but the control's read of a granted child is refused.
			if done := doneOperations(string(rest)); !slices.Equal(done, []string{"read sibling"}) {
				t.Errorf("under except the operations done were %q; want the read of sibling alone:\n%s", done, rest)
			}
		})
	}
}

func TestEachAccessLetsExactlyItsOperationsThrough(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	rows := []struct {
		access string
		done   []string
	}{
		{"read", []string{"list g", "read r"}},
		{"write", []string{"list g", "read r", "write w", "truncate t", "create newfile", "mkdir new-dir",
			"mkfifo new-fifo", "bind new-sock", "symlink r", "link ln", "rename mv", "rename mine.sock",
			"rename renamed.sock", "unlink u", "rmdir emptydir", "chmod m", "utime m", "xattr m"}},
		{"exec", []string{"list g", "read r", "exec x"}},
		{"ioctl", nil},
		{"connect", []string{"connect host.sock"}},
		{"socket", []string{"bind new-sock", "rename mine.sock", "rename renamed.sock", "unlink u", "chmod m",
			"utime m", "xattr m"}},
	}
	for _, row := range rows {
		t.Run(row.access, func(t *testing.T) {
			t.Parallel()
			dir := shortTempDir(t) + "/g"
			makeDirectories(t, dir+"/emptydir")
			requireUserAttributes(t, dir)
			for _, name := range []string{"r", "w", "t", "u", "mv", "x", "m", "ln"} {
				writeTestFile(t, dir, name, "#!/bin/sh\nexit 0\n", 0o700)
			}
			listener, err := net.Listen("unix", dir+"/host.sock")
			mustSucceed(t, err)
			t.Cleanup(func() { listener.Close() })
			for _, name := range []string{"mine.sock", "over.sock"} {
				made, err := net.Listen("unix", dir+"/"+name)
				mustSucceed(t, err)
				made.(*net.UnixListener).SetUnlinkOnClose(false)
				mustSucceed(t, made.Close())
			}
			config := operationsConfig(t, pathGrant("g", dir, row.access), "")

			got := runOperations(t, config, nil,
				"list", dir, "read", dir+"/r", "write", dir+"/w", "truncate", dir+"/t", "create", dir+"/newfile",
				"mkdir", dir+"/new-dir", "mkfifo", dir+"/new-fifo", "mknodchar", dir+"/new-device",
				"bind", dir+"/new-sock", "symlink", dir+"/r", dir+"/new-symlink", "link", dir+"/ln", dir+"/new-link",
				"rename", dir+"/mv", dir+"/new-mv", "rename", dir+"/mine.sock", dir+"/renamed.sock",
				"rename", dir+"/renamed.sock", dir+"/over.sock", "unlink", dir+"/u", "rmdir", dir+"/emptydir",
				"exec", dir+"/x", "connect", dir+"/host.sock", "chmod", dir+"/m", "utime", dir+"/m", "xattr", dir+"/m")

			if done := doneOperations(got.stdout); got.status != 0 || !slices.Equal(done, row.done) {
				t.Errorf("under %s the operations done were %q; want %q:\n%s%s", row.access, done, row.done,
					got.stdout, got.stderr)
			}
		})
	}
}

func TestEveryChangeInsideAReadOnlyPathIsRefused(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	rows := []struct {
		name string
		// missing is the read_only entry's missing, and protected whether the config holds the entry at all.
		missing   string
		protected bool
		wantDone  int
	}{
		{"UnderRefuse", tenter.MissingRefuse, true, 0},
		{"UnderForbidOnAnExistingPath", tenter.MissingForbid, true, 0},
		// The control performs every operation that the entry refuses.
		{"WithoutTheEntry", "", false, 16},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			ro, f := tree+"/w/anc/ro", tree+"/w/anc/ro/f"
			makeDirectories(t, ro+"/sub", tree+"/w/other")
			requireUserAttributes(t, tree)
			writeTestFile(t, ro, "f", "ro\n", 0o600)
			writeTestFile(t, ro+"/sub", "g", "ro\n", 0o600)
			readOnly := ""
			if row.protected {
				readOnly = readOnlyEntry("ro", ro, row.missing)
			}
			config := operationsConfig(t, pathGrant("work", tree+"/w", "read, write")+
				pathGrant("beneath", ro+"/sub", "read, write")+pathGrant("alias", f, "read, write"), readOnly)

			got := runOperations(t, config, nil,
				"write", f, "truncate", f, "create", ro+"/new", "mkdir", ro+"/d", "bind", ro+"/s",
				"symlink", f, ro+"/l", "link", f, tree+"/w/linked", "chmod", f, "utime", f, "xattr", f,
				"write", ro+"/sub/g", "create", ro+"/sub/new", "tmpfile", ro+"/tmp",
				"rename", f, ro+"/f2", "unlink", ro+"/f2", "rename", tree+"/w/anc", tree+"/w/moved")

			if done := doneOperations(got.stdout); got.status != 0 || len(done) != row.wantDone {
				t.Errorf("the operations done were %q; want %d of them:\n%s%s", done, row.wantDone, got.stdout, got.stderr)
			}
		})
	}
}

func TestEveryWayOfMakingAForbiddenNameEndsTheStart(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	// ELEMENT stands for the forbidden name, and SOURCE for a file beside it, SOURCEdir being a directory.
	ways := map[string][]string{
		"Mkdir":                 {"mkdir", "ELEMENT"},
		"Create":                {"create", "ELEMENT"},
		"Mknod":                 {"mknodreg", "ELEMENT"},
		"Mkfifo":                {"mkfifo", "ELEMENT"},
		"Symlink":               {"symlink", "SOURCE", "ELEMENT"},
		"HardLink":              {"link", "SOURCE", "ELEMENT"},
		"RenameOfAFile":         {"rename", "SOURCE", "ELEMENT"},
		"RenameOfADir":          {"rename", "SOURCEdir", "ELEMENT"},
		"Bind":                  {"bind", "ELEMENT"},
		"Tmpfile":               {"tmpfile", "ELEMENT"},
		"MadeAndRemoved":        {"mkdir", "ELEMENT", "rmdir", "ELEMENT"},
		"MadeAndRenamed":        {"mkdir", "ELEMENT", "rename", "ELEMENT", "SOURCE-away"},
		"AncestorRenamed":       {"mkdir", "ELEMENT", "rename", "ANCESTOR", "ANCESTOR-moved"},
		"ThroughADirectoryLink": {"symlink", "ANCESTOR", "ANCESTOR-alias", "mkdir", "ANCESTOR-alias/no"},
	}
	t.Run("WithoutTheForbidEntry", func(t *testing.T) {
		t.Parallel()
		tree := shortTempDir(t)
		makeDirectories(t, tree+"/w/a")

		got := runOperations(t, operationsConfig(t, pathGrant("work", tree+"/w", "read, write"), ""), nil,
			"mkdir", tree+"/w/a/no", "create", tree+"/w/survived")

		want := []string{"mkdir no", "create survived"}
		if done := doneOperations(got.stdout); got.status != 0 || !slices.Equal(done, want) {
			t.Errorf("without the entry the operations done were %q; want %q:\n%s%s", done, want, got.stdout, got.stderr)
		}
	})
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			dir := tree + "/w/a"
			element, source := dir+"/no", dir+"/src"
			makeDirectories(t, source+"dir")
			writeTestFile(t, dir, "src", "src\n", 0o600)
			// Two entries share the element, one of them several levels above its path.
			config := operationsConfig(t, pathGrant("work", tree+"/w", "read, write"),
				readOnlyEntry("deep", element+"/b/c", "forbid")+readOnlyEntry("direct", element, "forbid"))
			replacer := strings.NewReplacer("ELEMENT", element, "SOURCE", source, "ANCESTOR", dir)
			var operations []string
			for _, word := range way {
				operations = append(operations, replacer.Replace(word))
			}

			// The sleep outlasts the start's end, which the name's appearance brings, so the program makes no file after it.
			survived := tree + "/w/survived"
			got := runOperations(t, config, nil, append(operations, "sleep", "10s", "create", survived)...)

			if got.status != exitRefused {
				t.Errorf("the start left %+v; want the status %d", got, exitRefused)
			}
			if _, err := os.Lstat(survived); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the program ran on after making the forbidden name: %v", err)
			}
			if _, err := os.Lstat(element); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s stands after the start: %v", element, err)
			}
		})
	}
}

func TestASocketGrantOverALinkOnAReadOnlyPathRefusesTheStart(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	tree := shortTempDir(t)
	makeDirectories(t, tree+"/served", tree+"/real")
	writeTestFile(t, tree+"/real", "f", "host\n", 0o600)
	link := tree + "/served/link"
	mustSucceed(t, os.Symlink(tree+"/real", link))
	for _, row := range []struct {
		access     string
		operations []string
		want       tenterResult
	}{
		{"socket", []string{"unlink", link, "bind", link}, tenterResult{
			stderr: "tenter: the read-only path e reaches " + link + "/f through the link " + link + ", which lies in " +
				"a directory the grant served covers with write or socket; " +
				"the program could replace the link and point the path elsewhere\n",
			status: exitRefused,
		}},
		// The control: under read the program cannot remove the link, and the start runs.
		{"read", []string{"list", tree + "/served"}, tenterResult{stdout: "list served: done (1)\n"}},
	} {
		t.Run(row.access, func(t *testing.T) {
			t.Parallel()
			config := operationsConfig(t, pathGrant("served", tree+"/served", row.access),
				readOnlyEntry("e", link+"/f", ""))

			if got := runOperations(t, config, nil, row.operations...); got != row.want {
				t.Errorf("the start left %+v; want %+v", got, row.want)
			}
		})
	}
}

func TestAChangeBeforeTheWatchKeepsTheProgramFromStarting(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	t.Run("AForbiddenNameMade", func(t *testing.T) {
		t.Parallel()
		tree := resolvedTempDir(t)
		hooks := tree + "/hooks"

		got := runHeldStart(t, pathGrant("work", tree, "read, write"), readOnlyEntry("hooks", hooks, "forbid"),
			func() { makeDirectories(t, hooks) }, "create", hooks+"/planted")

		want := tenterResult{
			stderr: "tenter: " + hooks + " appeared during the start, where missing: forbid on hooks keeps it from " +
				"appearing; it is renamed to " + renamedAside(t, hooks) + "; check what it holds before you run git " +
				"where it leads\n",
			status: exitRefused,
		}
		if got != want {
			t.Errorf("the held start left %+v; want %+v", got, want)
		}
	})
	t.Run("AReadOnlyFileSwappedForALink", func(t *testing.T) {
		t.Parallel()
		tree := resolvedTempDir(t)
		envrc := writeTestFile(t, tree, "envrc", "host\n", 0o600)
		real := writeTestFile(t, tree, "envrc.real", "host\n", 0o600)

		got := runHeldStart(t, pathGrant("work", tree, "read, write"), readOnlyEntry("envrc", envrc, ""), func() {
			mustSucceed(t, os.Remove(envrc))
			mustSucceed(t, os.Symlink(real, envrc))
		}, "unlink", envrc, "create", envrc)

		want := tenterResult{
			stderr: "tenter: a process outside the start put a link at " + envrc + ", a read-only path or pin, " +
				"while the start was being prepared, so the program is not started; check where the link leads\n",
			status: exitRefused,
		}
		if got != want {
			t.Errorf("the held start left %+v; want %+v", got, want)
		}
	})
	for _, row := range []struct {
		name string
		// forbidden is set for a start that forbids TREE/w/no; the others keep TREE/w/pin/file read-only.
		forbidden bool
		// except is set for a start whose grant on TREE/w/state leaves out x, in place of the grant on TREE/w.
		except bool
		change func(t *testing.T, tree string)
		// refused is set for a change that keeps the program from starting, and want the program's output otherwise.
		refused bool
		want    string
	}{
		{name: "NothingChanged", forbidden: true, change: func(*testing.T, string) {},
			want: "write file: done\ncreate ran: done\n"},
		{name: "AForbiddenFileMade", forbidden: true, refused: true, change: func(t *testing.T, tree string) {
			writeTestFile(t, tree+"/w", "no", "", 0o600)
		}},
		{name: "AForbiddenFifoMade", forbidden: true, refused: true, change: func(t *testing.T, tree string) {
			mustSucceed(t, unix.Mkfifo(tree+"/w/no", 0o600))
		}},
		{name: "AForbiddenSocketMade", forbidden: true, refused: true, change: func(t *testing.T, tree string) {
			mustSucceed(t, runOneOperation("bind", tree+"/w/no", ""))
		}},
		{name: "AForbiddenLinkMade", forbidden: true, refused: true, change: func(t *testing.T, tree string) {
			mustSucceed(t, os.Symlink("/etc", tree+"/w/no"))
		}},
		{name: "AForbiddenHardLinkMade", forbidden: true, refused: true, change: func(t *testing.T, tree string) {
			mustSucceed(t, os.Link(tree+"/w/src", tree+"/w/no"))
		}},
		{name: "APinSwappedForALink", refused: true, change: func(t *testing.T, tree string) {
			mustSucceed(t, os.Rename(tree+"/w/pin", tree+"/w/pin.orig"))
			mustSucceed(t, os.Symlink(tree+"/w/pin.orig", tree+"/w/pin"))
		}},
		{name: "AReadOnlyFileRemoved", refused: true, change: func(t *testing.T, tree string) {
			mustSucceed(t, os.Remove(tree+"/w/pin/file"))
		}},
		{name: "AReadOnlyFileMadeAgain", want: "write file: EROFS\ncreate ran: done\n",
			change: func(t *testing.T, tree string) {
				mustSucceed(t, os.Remove(tree+"/w/pin/file"))
				writeTestFile(t, tree+"/w/pin", "file", "new\n", 0o600)
			}},
		{name: "APinMadeAgain", want: "write file: EROFS\ncreate ran: done\n",
			change: func(t *testing.T, tree string) {
				mustSucceed(t, os.Rename(tree+"/w/pin", tree+"/w/pin.orig"))
				makeDirectories(t, tree+"/w/pin")
				writeTestFile(t, tree+"/w/pin", "file", "new\n", 0o600)
			}},
		{name: "AListedChildRemoved", except: true, want: "write file: EROFS\ncreate ran: EROFS\n",
			change: func(t *testing.T, tree string) { mustSucceed(t, os.Remove(tree+"/w/state/a")) }},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			makeDirectories(t, tree+"/w/pin", tree+"/w/state/a")
			file := writeTestFile(t, tree+"/w/pin", "file", "host\n", 0o600)
			writeTestFile(t, tree+"/w", "src", "src\n", 0o600)
			grant, readOnly := pathGrant("work", tree+"/w", "read, write"), readOnlyEntry("f", file, "")
			if row.forbidden {
				readOnly = readOnlyEntry("no", tree+"/w/no", "forbid")
			}
			ran := tree + "/w/ran"
			if row.except {
				grant, readOnly = exceptGrant("state", tree+"/w/state", "read, write", "x"), ""
				ran = tree + "/w/state/ran"
			}

			got := runHeldStart(t, grant, readOnly, func() { row.change(t, tree) }, "write", file, "create", ran)

			if !row.refused {
				if want := (tenterResult{stdout: row.want}); got != want {
					t.Errorf("the held start left %+v; want %+v", got, want)
				}
				return
			}
			if got.status != exitRefused || got.stdout != "" {
				t.Errorf("the held start left %+v; want the status %d and no program", got, exitRefused)
			}
			if row.forbidden {
				if _, err := os.Lstat(tree + "/w/no"); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the forbidden name stands after the start: %v", err)
				}
				renamedAside(t, tree+"/w/no")
			}
		})
	}
	// TREE stands for the tree, which holds the forbidden names a/b/no and o/no; o/no is made in each row.
	for _, row := range []struct {
		name  string
		block func(t *testing.T, tree, outside string)
		// linked is the line of the name a link now stands above, and refused the watch's refusal.
		linked, refused string
	}{
		{name: "AForbiddenNameBesideAParentMadeAFile", block: func(t *testing.T, tree, _ string) {
			mustSucceed(t, os.Remove(tree+"/a/b"))
			writeTestFile(t, tree+"/a", "b", "", 0o600)
		}, refused: "tenter: watch the directory TREE/a/b for the forbidden path TREE/a/b/no: not a directory\n"},
		{name: "AForbiddenNameBesideAParentRemoved", block: func(t *testing.T, tree, _ string) {
			mustSucceed(t, os.Remove(tree+"/a/b"))
		}, refused: "tenter: watch the directory TREE/a/b for the forbidden path TREE/a/b/no: no such file or directory\n"},
		{name: "AForbiddenNameBesideAParentMadeALink", block: func(t *testing.T, tree, outside string) {
			mustSucceed(t, os.Rename(tree+"/a", tree+"/a.orig"))
			mustSucceed(t, os.Symlink(outside, tree+"/a"))
		},
			linked: "tenter: a link took the place of a directory above TREE/a/b/no, where missing: forbid on ab " +
				"keeps it from appearing; run no git where it leads until you have checked it\n",
			refused: "tenter: watch the directory TREE/a for the read-only path or pin TREE/a/b: " +
				"too many levels of symbolic links\n"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree, outside := shortTempDir(t), shortTempDir(t)
			makeDirectories(t, tree+"/a/b", tree+"/o")
			readOnly := readOnlyEntry("ab", tree+"/a/b/no", "forbid") + readOnlyEntry("other", tree+"/o/no", "forbid")

			got := runHeldStart(t, pathGrant("work", tree, "read, write"), readOnly, func() {
				writeTestFile(t, tree+"/o", "no", "", 0o600)
				row.block(t, tree, outside)
			}, "list", tree)

			want := tenterResult{
				stderr: strings.ReplaceAll(row.linked, "TREE", tree) + "tenter: " + tree + "/o/no appeared during the start, " +
					"where missing: forbid on other keeps it from appearing; it is renamed to " +
					renamedAside(t, tree+"/o/no") + "; check what it holds before you run git where it leads\n" +
					strings.ReplaceAll(row.refused, "TREE", tree),
				status: exitRefused,
			}
			if got != want {
				t.Errorf("the held start left %+v; want %+v", got, want)
			}
		})
	}
}

func TestADirectorySwappedAroundTheWatchKeepsTheProgramFromStarting(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	// The swapped directory is TREE/w, above the grant on TREE/w/g, so the grant's path reads as a directory throughout.
	link := func(t *testing.T, tree, outside string) {
		mustSucceed(t, os.Rename(tree+"/w", tree+"/w.orig"))
		mustSucceed(t, os.Symlink(outside, tree+"/w"))
	}
	unlink := func(t *testing.T, tree, _ string) {
		mustSucceed(t, os.Remove(tree+"/w"))
		mustSucceed(t, os.Rename(tree+"/w.orig", tree+"/w"))
	}
	remake := func(t *testing.T, tree, _ string) {
		mustSucceed(t, os.Rename(tree+"/w", tree+"/w.orig"))
		makeDirectories(t, tree+"/w/g/p")
		writeTestFile(t, tree+"/w/g/p", "file", "host\n", 0o600)
	}
	restore := func(t *testing.T, tree, _ string) {
		mustSucceed(t, os.Rename(tree+"/w", tree+"/w.decoy"))
		mustSucceed(t, os.Rename(tree+"/w.orig", tree+"/w"))
	}
	replaced := "tenter: a process outside the start replaced the directory TREE/w/g while the start was being " +
		"prepared, so the program is not started; start again\n"
	for _, row := range []struct {
		name string
		// forbidden is set for a start that forbids TREE/w/g/s/no; the others keep TREE/w/g/p/file read-only.
		forbidden bool
		// beforeWatch changes the tree before the watch is armed, and afterWatch once it is.
		beforeWatch, afterWatch func(t *testing.T, tree, outside string)
		// refusal is the refused start's standard error, or empty for a start that runs.
		refusal string
	}{
		{name: "NothingChanged"},
		{name: "ALinkAboveTheGrantPutBack", beforeWatch: link, afterWatch: unlink,
			refusal: "tenter: watch the directory TREE/w/g for the read-only path or pin TREE/w/g/p: " +
				"too many levels of symbolic links\n"},
		{name: "ALinkAboveAForbiddenNamePutBack", forbidden: true, beforeWatch: link, afterWatch: unlink,
			refusal: "tenter: a link took the place of a directory above TREE/w/g/s/no, where missing: forbid on no " +
				"keeps it from appearing; run no git where it leads until you have checked it\n" +
				"tenter: watch the directory TREE/w/g for the read-only path or pin TREE/w/g/s: " +
				"too many levels of symbolic links\n"},
		{name: "TheDirectoryMadeAgainOnceTheWatchIsArmed", afterWatch: remake, refusal: replaced},
		{name: "ADirectorySwappedForTheWatchAndPutBack", beforeWatch: remake, afterWatch: restore, refusal: replaced},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree, outside := shortTempDir(t), shortTempDir(t)
			for _, root := range []string{tree + "/w", outside} {
				makeDirectories(t, root+"/g/p", root+"/g/s")
				writeTestFile(t, root+"/g/p", "file", "host\n", 0o600)
			}
			file := tree + "/w/g/p/file"
			readOnly := readOnlyEntry("f", file, "")
			if row.forbidden {
				readOnly = readOnlyEntry("no", tree+"/w/g/s/no", "forbid")
			}
			// The watched /proc is another directory under the program's private /proc, which refuses no start.
			readOnly += readOnlyEntry("version", "/proc/version", "")
			prepared, armed := newFifo(t), newFifo(t)
			config := writeConfigDir(t, heldConfigBody(t, pathGrant("work", tree+"/w/g", "read, write"), readOnly, prepared))
			env := append(withConfigDir(os.Environ(), config), childStartHoldEnv+"="+armed)
			change := func(apply func(t *testing.T, tree, outside string)) func() {
				return func() {
					if apply != nil {
						apply(t, tree, outside)
					}
				}
			}

			got := runHeld(t, env, []startHold{{prepared, change(row.beforeWatch)}, {armed, change(row.afterWatch)}},
				"run", "--", testBinary(t), operationsProbe, "write", file)

			want := tenterResult{stdout: "write file: EROFS\n"}
			if row.refusal != "" {
				want = tenterResult{stderr: strings.ReplaceAll(row.refusal, "TREE", tree), status: exitRefused}
			}
			if got != want {
				t.Errorf("the held start left %+v; want %+v", got, want)
			}
		})
	}
}

func TestAnExceptedEntryRenamedOverAListedChildStaysReadOnly(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	// The grant g on state leaves out x and k.
	// STATE stands for that directory.
	rename := func(from, to string) func(t *testing.T, tree, state string) {
		return func(t *testing.T, _, state string) {
			// A directory takes the place of an empty one alone.
			if from == "x" {
				mustSucceed(t, os.Remove(state+"/"+to))
			}
			mustSucceed(t, os.Rename(state+"/"+from, state+"/"+to))
		}
	}
	secondStart := func(t *testing.T, tree, state string) {
		other := operationsConfig(t, pathGrant("work", tree, "read, write"), "")
		got := runOperations(t, other, nil, "rmdir", state+"/a", "rename", state+"/x", state+"/a")
		if want := (tenterResult{stdout: "rmdir a: done\nrename x: done\n"}); got != want {
			t.Errorf("the second start left %+v; want %+v", got, want)
		}
	}
	for _, row := range []struct {
		name string
		// named is set for a start that also grants state/f by name.
		named   bool
		missing string
		change  func(t *testing.T, tree, state string)
		// path is what the program changes, under state.
		path, want string
	}{
		{name: "NothingRenamed", change: func(*testing.T, string, string) {}, path: "f",
			want: "chmod f: done\nwrite f: done\n"},
		{name: "ADirectoryByTheHost", change: rename("x", "a"), path: "a/secret",
			want: "chmod secret: EROFS\nwrite secret: EROFS\n"},
		{name: "ADirectoryByTheHostWithoutLandlock", missing: approval.LayerLandlock, change: rename("x", "a"),
			path: "a/secret", want: "chmod secret: EROFS\nwrite secret: EROFS\n"},
		{name: "ADirectoryByASecondStartWithoutLandlock", missing: approval.LayerLandlock, change: secondStart,
			path: "a/secret", want: "chmod secret: EROFS\nwrite secret: EROFS\n"},
		{name: "AFileByTheHost", change: rename("k", "f"), path: "f", want: "chmod f: EROFS\nwrite f: EROFS\n"},
		{name: "AFileByTheHostWithoutLandlock", missing: approval.LayerLandlock, change: rename("k", "f"), path: "f",
			want: "chmod f: EROFS\nwrite f: EROFS\n"},
		{name: "AFileAlsoGrantedByNameReplaced", named: true, change: func(t *testing.T, _, state string) {
			mustSucceed(t, os.Rename(writeTestFile(t, state, "new", "new\n", 0o600), state+"/f"))
		}, path: "f", want: "chmod f: done\nwrite f: done\n"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			state := tree + "/state"
			makeDirectories(t, state+"/x", state+"/a")
			writeTestFile(t, state+"/x", "secret", "secret\n", 0o600)
			writeTestFile(t, state, "k", "secret\n", 0o600)
			writeTestFile(t, state, "f", "listed\n", 0o600)
			grants := exceptGrant("g", state, "read, write", "x, k")
			if row.named {
				grants += pathGrant("named", state+"/f", "read, write")
			}
			prepared := newFifo(t)
			env := withConfigDir(os.Environ(), writeConfigDir(t, heldConfigBody(t, grants, "", prepared)))
			var injected string
			if row.missing != "" {
				env = append(env, reportEnv+"="+row.missing)
				injected = "tenter: not enforced: landlock (injected; once every process of this start has ended, remove " +
					approvalStoreForTests + " and approve each config directory again)\n"
			}
			path := filepath.Join(state, row.path)

			got := runHeld(t, env, []startHold{{prepared, func() { row.change(t, tree, state) }}},
				"run", "--", testBinary(t), operationsProbe, "chmod", path, "write", path)

			if want := (tenterResult{stdout: row.want, stderr: injected}); got != want {
				t.Errorf("the held start left %+v; want %+v", got, want)
			}
		})
	}
}

func TestAForbiddenNameIsRenamedOnlyWhereNoLinkLeads(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	// newSwap makes a tree whose directory w holds the forbidden name keep, and an outside directory holding keep.
	// swap puts a link to the outside directory in w's place.
	newSwap := func(t *testing.T) (work, outsideKeep string, swap func()) {
		t.Helper()
		tree, outside := shortTempDir(t), shortTempDir(t)
		work = tree + "/w"
		makeDirectories(t, work, outside+"/keep")
		return work, outside + "/keep", func() {
			mustSucceed(t, os.Rename(work, work+".orig"))
			mustSucceed(t, os.Symlink(outside, work))
		}
	}
	checkUntouched := func(t *testing.T, outsideKeep string) {
		t.Helper()
		if _, err := os.Lstat(outsideKeep); err != nil {
			t.Errorf("an entry outside every grant is gone: %v", err)
		}
		aside, err := filepath.Glob(outsideKeep + forbiddenSuffix + "*")
		mustSucceed(t, err)
		if len(aside) != 0 {
			t.Errorf("tenter renamed an entry outside every grant to %q", aside)
		}
	}
	t.Run("BeforeTheWatch", func(t *testing.T) {
		t.Parallel()
		work, outsideKeep, swap := newSwap(t)

		got := runHeldStart(t, pathGrant("work", work, "read, write"), readOnlyEntry("keep", work+"/keep", "forbid"),
			swap, "list", work)

		want := tenterResult{
			stderr: "tenter: a link took the place of a directory above " + work + "/keep, where missing: forbid on keep " +
				"keeps it from appearing; run no git where it leads until you have checked it\n" +
				"tenter: watch the directory " + work + " for the forbidden path " + work + "/keep: " +
				"too many levels of symbolic links\n",
			status: exitRefused,
		}
		if got != want {
			t.Errorf("the held start left %+v; want %+v", got, want)
		}
		checkUntouched(t, outsideKeep)
	})
	t.Run("WhileTheStartRuns", func(t *testing.T) {
		t.Parallel()
		work, outsideKeep, swap := newSwap(t)
		config := operationsConfig(t, pathGrant("work", work, "read, write"),
			readOnlyEntry("keep", work+"/keep", "forbid"))
		child, output := startTenterChild(t, withConfigDir(os.Environ(), config),
			"run", "--", testBinary(t), operationsProbe, "ready", "sleep", confinedDeadline.String())
		readReady(t, output)
		// tenter is stopped while the link is made, so it meets both changes at once when it goes on.
		mustSucceed(t, child.Process.Signal(syscall.SIGSTOP))
		deadline := time.Now().Add(confinedDeadline)
		for {
			stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", child.Process.Pid))
			mustSucceed(t, err)
			if bytes.Contains(stat, []byte(") T ")) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("tenter never stopped")
			}
			time.Sleep(5 * time.Millisecond)
		}
		swap()

		mustSucceed(t, child.Process.Signal(syscall.SIGCONT))

		_, err := io.ReadAll(output)
		mustSucceed(t, err)
		_ = child.Wait()
		if status := child.ProcessState.ExitCode(); status != exitRefused {
			t.Errorf("the start exited %d; want %d", status, exitRefused)
		}
		checkUntouched(t, outsideKeep)
	})
}

func TestALinkSwappedInAboveAGrantMakesNothingOutsideItWritable(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for _, row := range []struct {
		name, shape, access string
		// missing is the layer the start goes on without.
		missing string
		// swapped is the directory under the tree that a link to the outside takes the place of.
		swapped string
		// back puts the directory back once the mounts are made, before any rule is opened.
		back bool
		// refused is set where the start exits 125; otherwise the program runs and every change outside is refused.
		refused bool
	}{
		{name: "ASocketGrantWithExceptAndItsDirectorySwapped", shape: "except", access: "socket", swapped: "p/state"},
		{name: "ASocketAndConnectGrantWithExceptAndTheParentSwapped", shape: "except", access: "socket, connect",
			swapped: "p"},
		{name: "ADirectoryGrantSwappedBackBeforeTheRules", shape: "dir", access: "write", swapped: "p", back: true,
			refused: true},
		{name: "AFileGrantSwappedBackBeforeTheRules", shape: "file", access: "write", swapped: "p", back: true,
			refused: true},
		{name: "ADirectoryGrantWithoutLandlock", shape: "dir", access: "write", missing: approval.LayerLandlock,
			swapped: "p", refused: true},
		{name: "AFileGrantWithoutLandlock", shape: "file", access: "write", missing: approval.LayerLandlock,
			swapped: "p", refused: true},
		{name: "ASocketGrantWithExceptWithoutLandlock", shape: "except", access: "socket",
			missing: approval.LayerLandlock, swapped: "p/state"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree, outside := shortTempDir(t), shortTempDir(t)
			requireUserAttributes(t, outside)
			var granted, grant, rest string
			switch row.shape {
			case "dir":
				granted, rest = tree+"/p/w", "w/canary"
				makeDirectories(t, granted)
				grant = pathGrant("g", granted, row.access)
			case "file":
				makeDirectories(t, tree+"/p")
				granted, rest = writeTestFile(t, tree+"/p", "f", "in\n", 0o600), "f"
				grant = pathGrant("g", granted, row.access)
			case "except":
				granted, rest = tree+"/p/state", "state/a/canary"
				makeDirectories(t, granted+"/x", granted+"/a")
				grant = exceptGrant("g", granted, row.access, "x")
			}
			swapped := filepath.Join(tree, row.swapped)
			if row.swapped == "p/state" {
				rest = strings.TrimPrefix(rest, "state/")
			}
			canary := filepath.Join(outside, rest)
			makeDirectories(t, filepath.Dir(canary))
			writeTestFile(t, filepath.Dir(canary), filepath.Base(canary), "canary\n", 0o600)

			prepared := newFifo(t)
			config := writeConfigDir(t, heldConfigBody(t, grant, "", prepared))
			env := withConfigDir(os.Environ(), config)
			holds := []startHold{{prepared, func() {
				mustSucceed(t, os.Rename(swapped, swapped+".orig"))
				mustSucceed(t, os.Symlink(outside, swapped))
			}}}
			if row.missing != "" {
				env = append(env, reportEnv+"="+row.missing)
			}
			if row.back {
				mounted := newFifo(t)
				env = append(env, restrictHoldEnv+"="+mounted)
				holds = append(holds, startHold{mounted, func() {
					mustSucceed(t, os.Remove(swapped))
					mustSucceed(t, os.Rename(swapped+".orig", swapped))
				}})
			}
			got := runHeld(t, env, holds, "run", "--", testBinary(t), operationsProbe,
				"chmod", canary, "utime", canary, "xattr", canary, "write", canary)

			var want tenterResult
			if row.missing == approval.LayerLandlock {
				want.stderr = "tenter: not enforced: landlock (injected; once every process of this start has ended, " +
					"remove " + approvalStoreForTests + " and approve each config directory again)\n"
			}
			if row.refused {
				want.status = exitRefused
				want.stderr += "tenter: clone the tree at " + granted +
					" in the program's mount namespace: too many levels of symbolic links\n"
			} else {
				for _, operation := range []string{"chmod", "utime", "xattr", "write"} {
					want.stdout += operation + " " + filepath.Base(canary) + ": EROFS\n"
				}
			}
			if got != want {
				t.Errorf("the held start left %+v; want %+v", got, want)
			}
			checkUnchanged(t, canary)
		})
	}
}

// checkUnchanged fails t unless the file canary still holds its line under mode 0600.
func checkUnchanged(t *testing.T, canary string) {
	t.Helper()
	info, err := os.Lstat(canary)
	mustSucceed(t, err)
	if info.Mode() != 0o600 {
		t.Errorf("%s has the mode %v; want -rw-------", canary, info.Mode())
	}
	checkFileContent(t, canary, "canary\n")
}

func TestASecondStartsLinkMakesNothingOutsideAGrantWritable(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for _, row := range []struct {
		name, access, missing string
		except                bool
	}{
		{"ASocketGrantWithExcept", "socket", "", true},
		{"AWriteGrantWithoutLandlock", "read, write", approval.LayerLandlock, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree, outside, signals := shortTempDir(t), shortTempDir(t), resolvedTempDir(t)
			state := tree + "/p/state"
			// A whole grant has its parent swapped, and an except grant the directory its listed rules lie in.
			swapped, under := tree+"/p", outside+"/state/a"
			grant := pathGrant("g", state, row.access)
			if row.except {
				swapped, under = state, outside+"/a"
				grant = exceptGrant("g", state, row.access, "x")
			}
			makeDirectories(t, state+"/a", under)
			canary := writeTestFile(t, under, "canary", "canary\n", 0o600)
			other := operationsConfig(t,
				pathGrant("work", tree, "read, write")+pathGrant("signals", signals, "read"), "")
			second, output := startTenterChild(t, withConfigDir(os.Environ(), other), "run", "--", testBinary(t),
				operationsProbe, "ready", "wait", signals+"/go", "rename", swapped, swapped+".orig",
				"symlink", outside, swapped, "ready")
			readReady(t, output)

			prepared := newFifo(t)
			env := withConfigDir(os.Environ(), writeConfigDir(t, heldConfigBody(t, grant, "", prepared)))
			if row.missing != "" {
				env = append(env, reportEnv+"="+row.missing)
			}
			var swap strings.Builder
			got := runHeld(t, env, []startHold{{prepared, func() {
				writeTestFile(t, signals, "go", "", 0o600)
				for {
					line, err := output.ReadString('\n')
					mustSucceed(t, err)
					if line == "ready\n" {
						return
					}
					swap.WriteString(line)
				}
			}}}, "run", "--", testBinary(t), operationsProbe, "chmod", canary, "write", canary)
			_ = second.Wait()

			if done := doneOperations(swap.String()); len(done) != 2 {
				t.Fatalf("the second start did not swap the directory: %q", swap.String())
			}
			if done := doneOperations(got.stdout); len(done) != 0 {
				t.Errorf("the program changed a file outside every grant of both starts: %q", done)
			}
			checkUnchanged(t, canary)
		})
	}
}

func TestAReadOnlyPathIsMountedFollowingNoLink(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	tree, outside := shortTempDir(t), shortTempDir(t)
	makeDirectories(t, tree+"/p")
	file := writeTestFile(t, tree+"/p", "f", "in\n", 0o600)
	writeTestFile(t, outside, "f", "out\n", 0o600)
	config := operationsConfig(t, pathGrant("g", tree, "read"), readOnlyEntry("e", file, ""))
	// The child is held once the watch is armed, on a directory whose own parent the swap renames.
	armed := newFifo(t)
	env := append(withConfigDir(os.Environ(), config), childStartHoldEnv+"="+armed)

	got := runHeld(t, env, []startHold{{armed, func() {
		mustSucceed(t, os.Rename(tree+"/p", tree+"/p.orig"))
		mustSucceed(t, os.Symlink(outside, tree+"/p"))
	}}}, "run", "--", testBinary(t), operationsProbe, "list", tree)

	want := tenterResult{
		stderr: "tenter: mount " + file + " read-only in the program's mount namespace: " +
			"too many levels of symbolic links\n",
		status: exitRefused,
	}
	if got != want {
		t.Errorf("the held start left %+v; want %+v", got, want)
	}
}

func TestAReadOnlyRootKeepsAWriteGrantReadOnly(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	tree := resolvedTempDir(t)
	file := writeTestFile(t, tree, "f", "host\n", 0o600)
	config := operationsConfig(t, pathGrant("work", tree, "read, write"), readOnlyEntry("all", "/", ""))

	got := runOperations(t, config, nil, "write", file)

	if want := (tenterResult{stdout: "write f: EROFS\n"}); got != want {
		t.Errorf("the start left %+v; want %+v", got, want)
	}
}

func TestASocketGrantNeverUncoversTheTargetOfAWriteGrantsLink(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for _, row := range []struct {
		name string
		// pattern names the write grant's path as a pattern over the link, and socket grants the link's directory.
		pattern, socket bool
	}{
		{"ALiteralGrant", false, true},
		{"APatternGrant", true, true},
		{"WithoutTheSocketGrant", false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree, outside := shortTempDir(t), shortTempDir(t)
			canary := writeTestFile(t, outside, "canary", "canary\n", 0o600)
			sub, alias := tree+"/d/sub", tree+"/links/alias.d"
			makeDirectories(t, sub, tree+"/links")
			mustSucceed(t, os.Symlink(tree+"/d", alias))
			written := alias
			if row.pattern {
				written = tree + "/links/*.d"
			}
			grants := pathGrant("work", written, "read, write") + pathGrant("sub", sub, "read, write")
			if row.socket {
				grants += pathGrant("sockets", tree+"/links", "socket")
			}
			config := operationsConfig(t, grants, "")

			first := runOperations(t, config, nil, "rmdir", sub, "symlink", outside, sub, "unlink", alias)
			second := runOperations(t, config, nil, "cat", canary, "write", canary)

			refusal := func(grant, named, link, covering string) tenterResult {
				return tenterResult{
					stderr: "tenter: the grant " + grant + " reaches " + named + " through the link " + link +
						", which lies in a directory the grant " + covering + " covers with write or socket; " +
						"the program could replace the link and point the grant elsewhere\n",
					status: exitRefused,
				}
			}
			wantFirst := refusal("work", alias, alias, "sockets")
			wantSecond := wantFirst
			if !row.socket {
				wantFirst = tenterResult{stdout: "rmdir sub: done\nsymlink " + filepath.Base(outside) +
					": done\nunlink alias.d: EROFS\n"}
				wantSecond = refusal("sub", sub, sub, "work")
			}
			if first != wantFirst {
				t.Errorf("the first start left %+v; want %+v", first, wantFirst)
			}
			if second != wantSecond {
				t.Errorf("the second start left %+v; want %+v", second, wantSecond)
			}
			checkUnchanged(t, canary)
		})
	}
}

func TestAnOrdinaryConfigBesideARefusalStarts(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	checkRefused := func(t *testing.T, got tenterResult) {
		t.Helper()
		if got.status != exitRefused || got.stdout != "" || strings.Count(got.stderr, "\n") != 1 {
			t.Errorf("the start left %+v; want the status %d, one line and no program", got, exitRefused)
		}
	}
	checkStarted := func(t *testing.T, got tenterResult) {
		t.Helper()
		if got.status != 0 {
			t.Errorf("the start left %+v; want the status 0", got)
		}
	}
	t.Run("AWriteGrantOnATemporaryRoot", func(t *testing.T) {
		t.Parallel()
		root := shortTempDir(t)
		config := operationsConfig(t, pathGrant("tmp", root, "read, write"), "")

		got := runOperations(t, config, []string{"TMPDIR=" + root}, "create", root+"/f")

		if want := (tenterResult{stdout: "create f: done\n"}); got != want {
			t.Errorf("the start left %+v; want %+v", got, want)
		}
	})
	t.Run("AReadGrantOnTheParentOfAHome", func(t *testing.T) {
		t.Parallel()
		base := shortTempDir(t)
		makeDirectories(t, base+"/home")
		config := operationsConfig(t, pathGrant("h", base, "read"), "")

		got := runOperations(t, config, []string{"HOME=" + base + "/home"}, "list", base)

		if want := (tenterResult{stdout: "list " + filepath.Base(base) + ": done (1)\n"}); got != want {
			t.Errorf("the start left %+v; want %+v", got, want)
		}
	})
	t.Run("APatternMatchingALinkOutsideEveryWriteGrant", func(t *testing.T) {
		t.Parallel()
		bin, work, linked := shortTempDir(t), shortTempDir(t), shortTempDir(t)
		writeTestFile(t, bin, "rustup", "#!/bin/sh\necho ran\n", 0o700)
		mustSucceed(t, os.Symlink("rustup", bin+"/cargo"))
		sections := policySections(tenter.LocalTCPDeny, "PATH")
		config := writeConfigDir(t, systemGrants+pathGrant("c", bin+"/car*", "exec")+
			pathGrant("w", work, "read, write")+sections)

		got := runTenterChild(t, withConfigDir(os.Environ(), config), "run", "--", bin+"/cargo")

		if want := (tenterResult{stdout: "ran\n"}); got != want {
			t.Errorf("the start left %+v; want %+v", got, want)
		}
		// The neighbour has the same link where the program could replace it; removing the link is the way forward.
		mustSucceed(t, os.Symlink(bin+"/rustup", linked+"/cargo"))
		neighbour := writeConfigDir(t, systemGrants+pathGrant("c", linked+"/car*", "exec")+
			pathGrant("w", linked, "read, write")+sections)
		env := withConfigDir(os.Environ(), neighbour)
		checkRefused(t, runTenterChild(t, env, "run", "--", "/bin/true"))
		mustSucceed(t, os.Remove(linked+"/cargo"))
		checkStarted(t, runTenterChild(t, env, "run", "--", "/bin/true"))
	})
	t.Run("AStandingDirectoryKeptOrRevoked", func(t *testing.T) {
		t.Parallel()
		hub := shortTempDir(t)
		standing := hub + "/_tenter"
		makeDirectories(t, standing)
		writeTestFile(t, standing, configdir.GrantsFileName, operationsBody(t, "", ""), 0o600)
		store := filepath.Join(resolvedTempDir(t), "approved")
		approveConfigDir(t, store, standing, "", everyLayerMissing())
		makeApprovalStanding(t, store, standing)
		env := []string{approvalStoreEnv + "=" + store}
		config := func(readOnly string) string {
			dir := operationsConfig(t, pathGrant("hub", hub, "read, write"), readOnly)
			approveConfigDir(t, store, dir, "", everyLayerMissing())
			return dir
		}
		written := config("")

		checkRefused(t, runOperations(t, written, env))
		checkStarted(t, runOperations(t, config(readOnlyEntry("keep", standing, "")), env))
		shown, status := runTenterOnTerminal(t, withConfigDir(append(os.Environ(), env...), standing), "", "",
			approveVerb, "--revoke-standing")
		if status != 0 {
			t.Fatalf("revoke the standing approval: status %d, %q", status, shown)
		}
		checkStarted(t, runOperations(t, written, env))
	})
	t.Run("AGrantPathChangedInKind", func(t *testing.T) {
		t.Parallel()
		tree := shortTempDir(t)
		entry := tree + "/e"
		makeDirectories(t, entry)
		grant := pathGrant("g", entry, "read, write")

		checkRefused(t, runHeldStart(t, grant, "", func() {
			mustSucceed(t, os.Remove(entry))
			writeTestFile(t, tree, "e", "file\n", 0o600)
		}, "list", tree))
		checkStarted(t, runOperations(t, operationsConfig(t, grant, ""), nil))
	})
	t.Run("ALinkPutAtAMountPath", func(t *testing.T) {
		t.Parallel()
		tree := shortTempDir(t)
		entry := tree + "/e"
		makeDirectories(t, entry)
		grant, readOnly := pathGrant("g", tree, "read, write"), readOnlyEntry("e", entry, "")

		checkRefused(t, runHeldStart(t, grant, readOnly, func() {
			mustSucceed(t, os.Remove(entry))
			mustSucceed(t, os.Symlink("elsewhere", entry))
		}, "list", tree))
		mustSucceed(t, os.Remove(entry))
		makeDirectories(t, entry)
		checkStarted(t, runOperations(t, operationsConfig(t, grant, readOnly), nil))
	})
}

func TestNoMountOfTheProgramsOwnReachesPastItsGrants(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for name, missing := range map[string]string{"EveryLayer": "", "WithoutLandlock": approval.LayerLandlock} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			makeDirectories(t, tree+"/w/ro", tree+"/w/mnt", tree+"/out")
			inside := writeTestFile(t, tree+"/w/ro", "f", "ro\n", 0o600)
			outside := writeTestFile(t, tree+"/out", "canary", "canary\n", 0o600)
			var env []string
			if missing != "" {
				env = append(env, reportEnv+"="+missing)
			}
			const script = `mount -o remount,rw /; mount -o remount,rw,bind "$0/w/ro"; umount "$0/w/ro"; ` +
				`umount -l "$0/w/ro"; echo x >>"$0/w/ro/f"; echo x >>"$0/out/canary"; ` +
				`mount --bind "$0/w" "$0/w/mnt" && echo x >>"$0/w/mnt/ro/f"; mount --move "$0/w/ro" "$0/w/mnt"; echo end`
			config := writeConfigDir(t, systemGrants+pathGrant("w", tree+"/w", "read, write")+
				pathGrant("proc", "/proc", "read, write")+policySections(tenter.LocalTCPDeny, "PATH")+
				"read_only:\n"+readOnlyEntry("ro", tree+"/w/ro", ""))

			// The program makes mounts of its own in a user and mount namespace it makes.
			got := runTenterChild(t, withConfigDir(append(os.Environ(), env...), config),
				"run", "--", "/usr/bin/unshare", "-Urm", "--propagation", "unchanged", "/bin/sh", "-c", script, tree)
			bound := runOperations(t, operationsConfig(t, pathGrant("w", tree+"/w", "read, write"), ""), env,
				"bindmount", tree+"/out", tree+"/w/mnt")

			if got.stdout != "end\n" {
				t.Errorf("the script left %+v; want it run to its end with no write", got)
			}
			checkFileContent(t, inside, "ro\n")
			checkFileContent(t, outside, "canary\n")
			if bound.stdout != "bindmount out: EPERM\n" {
				t.Errorf("the program's bind mount left %+v; want EPERM", bound)
			}
		})
	}
}

func TestASubmountBeneathAGrantStaysAsKept(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	const refusedWrites = "write inner: EROFS\nchmod inner: EROFS\ncreate new: EROFS\n"
	const read = "cat inner: done \"inner\\n\"\n"
	for _, row := range []struct {
		name, missing    string
		except, readOnly bool
		want             string
	}{
		{name: "TheWholeGrant", want: read + "write inner: done\nchmod inner: done\ncreate new: done\n"},
		{name: "AnExceptedMountPoint", except: true, want: "cat inner: EACCES \"\"\n" + refusedWrites},
		{name: "AnExceptedMountPointWithoutLandlock", missing: approval.LayerLandlock, except: true,
			want: read + refusedWrites},
		{name: "AReadOnlyMountPoint", readOnly: true, want: read + refusedWrites},
		{name: "AReadOnlyMountPointWithoutLandlock", missing: approval.LayerLandlock, readOnly: true,
			want: read + refusedWrites},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			submount := tree + "/sub"
			makeDirectories(t, submount)
			grant, readOnly := pathGrant("g", tree, "read, write"), ""
			if row.except {
				grant = exceptGrant("g", tree, "read, write", "sub")
			}
			if row.readOnly {
				readOnly = readOnlyEntry("ro", submount, "")
			}
			env := withConfigDir(append(os.Environ(), submountEnv+"="+submount), operationsConfig(t, grant, readOnly))
			if row.missing != "" {
				env = append(env, reportEnv+"="+row.missing)
			}

			got := runTenterInOuterNamespace(t, tree, env, "run", "--", testBinary(t), operationsProbe,
				"cat", submount+"/inner", "write", submount+"/inner", "chmod", submount+"/inner", "create", submount+"/new")

			if got.status != 0 || got.stdout != row.want {
				t.Errorf("the start left %+v; want the output %q", got, row.want)
			}
		})
	}
}

func TestAConfigDirectoryWhosePathChangesWhileAStartPreparesRefusesIt(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for _, row := range []struct {
		name   string
		change func(t *testing.T, tree string)
		// refused is set for a change that refuses the start; otherwise the program's write of the policy fails.
		refused bool
	}{
		{"Unchanged", func(*testing.T, string) {}, false},
		{"ALinkOnItsPathRepointed", func(t *testing.T, tree string) {
			mustSucceed(t, os.Remove(tree+"/named"))
			mustSucceed(t, os.Symlink("b", tree+"/named"))
		}, true},
		{"TheDirectoryMadeAgain", func(t *testing.T, tree string) {
			mustSucceed(t, os.Rename(tree+"/a/_tenter", tree+"/a/old"))
			makeDirectories(t, tree+"/a/_tenter")
			writeTestFile(t, tree+"/a/_tenter", configdir.GrantsFileName, "grants: {}\n", 0o600)
		}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tree := shortTempDir(t)
			body := operationsBody(t, pathGrant("w", tree+"/a", "read, write"), "")
			for _, dir := range []string{tree + "/a/_tenter", tree + "/b/_tenter"} {
				makeDirectories(t, dir)
				writeTestFile(t, dir, configdir.GrantsFileName, body, 0o600)
			}
			mustSucceed(t, os.Symlink("a", tree+"/named"))
			approveConfigDir(t, approvalStoreForTests, tree+"/a/_tenter", "", everyLayerMissing())
			// The layer report is asked for between the read of the directory's files and its resolution for the mount.
			read := newFifo(t)
			env := append(withConfigDir(os.Environ(), tree+"/named/_tenter"), reportHoldEnv+"="+read)

			got := runHeld(t, env, []startHold{{read, func() { row.change(t, tree) }}},
				"run", "--", testBinary(t), operationsProbe, "write", tree+"/a/_tenter/grants.yaml")

			want := tenterResult{stdout: "write grants.yaml: EROFS\n"}
			if row.refused {
				want = tenterResult{
					stderr: "tenter: the path of the config directory " + tree + "/named/_tenter changed while the " +
						"start was prepared; start again\n",
					status: exitRefused,
				}
			}
			if got != want {
				t.Errorf("the held start left %+v; want %+v", got, want)
			}
		})
	}
}

func TestAnEntryMadeAgainWhileAStartPreparesIsRefusedOrTakenAsNew(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	t.Run("AGrantedDirectory", func(t *testing.T) {
		t.Parallel()
		tree := shortTempDir(t)
		entry := tree + "/e"
		makeDirectories(t, entry)

		got := runHeldStart(t, pathGrant("g", entry, "read, write"), "", func() {
			mustSucceed(t, os.Rename(entry, entry+".orig"))
			makeDirectories(t, entry)
		}, "list", entry, "list", entry+".orig")

		if want := (tenterResult{stdout: "list e: done (0)\nlist e.orig: EACCES (0)\n"}); got != want {
			t.Errorf("the held start left %+v; want %+v", got, want)
		}
	})
	for _, row := range []struct {
		name    string
		replace func(t *testing.T, store, outside string)
		// want is what the refusal's line holds.
		want string
	}{
		{"TheApprovalStoreSwappedForALink", func(t *testing.T, store, outside string) {
			mustSucceed(t, os.Rename(store, outside+"/approved"))
			mustSucceed(t, os.Symlink(outside+"/approved", store))
		}, "/r/approved: too many levels of symbolic links\n"},
		{"TheApprovalStoreMadeAgain", func(t *testing.T, store, _ string) {
			mustSucceed(t, os.Rename(store, store+".orig"))
			makeDirectories(t, store)
		}, "changed while this start recorded its change; start it again\n"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root, outside, standing := shortTempDir(t), shortTempDir(t), resolvedTempDir(t)
			makeDirectories(t, root+"/r")
			store := root + "/r/approved"
			read := newFifo(t)
			writeTestFile(t, standing, configdir.GrantsFileName, heldConfigBody(t, "", "", read), 0o600)
			approveConfigDir(t, store, standing, "", everyLayerMissing())
			makeApprovalStanding(t, store, standing)
			// The changed file has the standing start record what it accepts once its grants have resolved.
			writeTestFile(t, standing, "notes", "changed\n", 0o600)
			env := append(withConfigDir(os.Environ(), standing), approvalStoreEnv+"="+store)

			got := runHeld(t, env, []startHold{{read, func() { row.replace(t, store, outside) }}},
				"run", "--", "/bin/true")

			if got.status != exitRefused || got.stdout != "" || !strings.HasSuffix(got.stderr, row.want) {
				t.Errorf("the held start left %+v; want the status %d, no program and a last line ending %q",
					got, exitRefused, row.want)
			}
		})
	}
}

// TestAnApprovalEntrySwappedForAFifoIsRefusedNotStalled swaps a config directory's approval entry for a fifo.
// The swap happens before a start reads the entry.
// internal/approval/store.go's loadEntry opens the entry by name,
// and a fifo there must refuse the open rather than block the parent waiting for a writer no real host ever opens.
func TestAnApprovalEntrySwappedForAFifoIsRefusedNotStalled(t *testing.T) {
	requireRestriction(t)
	config := operationsConfig(t, "", "")
	target := approval.EntryPath(approvalStoreForTests, config)
	mustSucceed(t, os.RemoveAll(target))
	mustSucceed(t, unix.Mkfifo(target, 0o600))
	t.Cleanup(func() {
		// Opening the fifo for writing unblocks a read blocked waiting for a writer, so cleanup can proceed.
		if unblocker, err := unix.Open(target, unix.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
			unix.Close(unblocker)
		}
	})

	child := exec.Command(testBinary(t), "run", "--", testBinary(t), operationsProbe, "ready")
	child.Env = withConfigDir(append(os.Environ(), childEnv+"=1"), config)
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	mustSucceed(t, child.Start())
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })

	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tenter stalled reading the approval entry swapped for a fifo instead of refusing the start")
	}

	want := tenterResult{
		stderr: "tenter: read the approval of config " + config + " at " + target +
			": open " + target + "/: not a directory; run tenter approve, which replaces it\n",
		status: exitRefused,
	}
	got := tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}
	if got != want {
		t.Errorf("the start over a fifo-swapped approval entry left %+v; want %+v", got, want)
	}
}

func TestAHostReplaceEndsTheStartWhateverTheProgramDoes(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	t.Run("WithoutTheReadOnlyEntry", func(t *testing.T) {
		t.Parallel()
		tree, signals := resolvedTempDir(t), resolvedTempDir(t)
		envrc := writeTestFile(t, tree, "envrc", "host\n", 0o600)
		config := operationsConfig(t, pathGrant("work", tree, "read, write")+pathGrant("signals", signals, "read"), "")
		child, output := startTenterChild(t, withConfigDir(os.Environ(), config),
			"run", "--", testBinary(t), operationsProbe, "ready", "wait", signals+"/go")
		readReady(t, output)

		mustSucceed(t, os.Rename(writeTestFile(t, tree, "envrc.new", "host2\n", 0o600), envrc))
		writeTestFile(t, signals, "go", "", 0o600)

		_, err := io.ReadAll(output)
		mustSucceed(t, err)
		_ = child.Wait()
		if status := child.ProcessState.ExitCode(); status != 0 {
			t.Errorf("a host rename with no read-only entry ended the start with %d; want 0", status)
		}
	})
	for name, script := range map[string]string{
		"Busy":    "echo ready; while :; do :; done",
		"Stopped": "echo ready; kill -STOP $$; sleep 100",
		"SetSid":  "trap '' TERM INT HUP; setsid sleep 100 & echo ready; sleep 100",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := resolvedTempDir(t)
			envrc := writeTestFile(t, tree, "envrc", "host\n", 0o600)
			config := operationsConfig(t, pathGrant("work", tree, "read, write"), readOnlyEntry("envrc", envrc, ""))
			child, output := startTenterChild(t, withConfigDir(os.Environ(), config), "run", "--", "/bin/sh", "-c", script)
			readReady(t, output)

			replacement := writeTestFile(t, tree, "envrc.new", "host2\n", 0o600)
			mustSucceed(t, os.Rename(replacement, envrc))

			// The output ends once no process of the start holds it.
			_, err := io.ReadAll(output)
			mustSucceed(t, err)
			_ = child.Wait()
			if status := child.ProcessState.ExitCode(); status != exitRefused {
				t.Errorf("the start exited %d; want %d", status, exitRefused)
			}
		})
	}
}

func TestAForbiddenNameMadeWhileTenterIsSignalledIsRenamedAside(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	for name, signal := range map[string]syscall.Signal{"Terminated": syscall.SIGTERM, "Stopped": syscall.SIGSTOP} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree, signals := resolvedTempDir(t), resolvedTempDir(t)
			config := operationsConfig(t, pathGrant("work", tree, "read, write")+
				pathGrant("signals", signals, "read, write"), readOnlyEntry("no", tree+"/no", "forbid"))
			const script = `trap '' TERM; echo ready; while [ ! -e "$1/go" ]; do sleep 0.05; done; ` +
				`mkdir "$2/no"; : >"$1/made"; sleep 30`
			child, output := startTenterChild(t, withConfigDir(os.Environ(), config),
				"run", "--", "/bin/sh", "-c", script, "sh", signals, tree)
			readReady(t, output)

			mustSucceed(t, child.Process.Signal(signal))
			writeTestFile(t, signals, "go", "", 0o600)
			if signal == syscall.SIGSTOP {
				// The program makes the name while tenter is stopped, and tenter meets it once it goes on.
				deadline := time.Now().Add(confinedDeadline)
				for _, err := os.Lstat(signals + "/made"); err != nil; _, err = os.Lstat(signals + "/made") {
					if time.Now().After(deadline) {
						t.Fatal("the program never made the name")
					}
					time.Sleep(10 * time.Millisecond)
				}
				mustSucceed(t, child.Process.Signal(syscall.SIGCONT))
			}

			_, err := io.ReadAll(output)
			mustSucceed(t, err)
			_ = child.Wait()
			if status := child.ProcessState.ExitCode(); status != exitRefused {
				t.Errorf("the start exited %d; want %d", status, exitRefused)
			}
			if _, err := os.Lstat(tree + "/no"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the forbidden name stands after the start: %v", err)
			}
			renamedAside(t, tree+"/no")
		})
	}
}

func TestAConfinedProgramReachesNoApprovalRecord(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	// newRecord makes a store below state, with one standing approval and a change log beside it.
	newRecord := func(t *testing.T, state string) (store, standing string, env []string) {
		t.Helper()
		store = state + "/approved"
		standing = resolvedTempDir(t)
		writeTestFile(t, standing, configdir.GrantsFileName, operationsBody(t, "", ""), 0o600)
		approveConfigDir(t, store, standing, "", everyLayerMissing())
		makeApprovalStanding(t, store, standing)
		writeTestFile(t, state, "standing-changes.jsonl", "{}\n", 0o600)
		return store, standing, []string{approvalStoreEnv + "=" + store}
	}
	config := func(t *testing.T, store, grants string) string {
		t.Helper()
		dir := operationsConfig(t, grants, "")
		approveConfigDir(t, store, dir, "", everyLayerMissing())
		return dir
	}
	const logRefusal = " covers the standing change log LOG with write or socket, " +
		"so the program could erase what standing approvals let through\n"
	const lockRefusal = " covers the approval store's lock file STATE/approved.lock, " +
		"so the program could hold the lock and block every approval\n"
	const storeRefusal = " covers the approval store STATE/approved with write or socket, " +
		"so the program could rewrite an approval\n"
	for _, row := range []struct {
		name, grant, want string
	}{
		{"ALiteralGrantOnTheChangeLog", pathGrant("log", "STATE/standing-changes.jsonl", "read, write"),
			"tenter: the grant log" + logRefusal},
		{"APatternBesideTheStore", pathGrant("log", "STATE/*.jsonl", "read, write"), "tenter: the grant log" + logRefusal},
		{"AnExceptGrantThatLeavesOutTheStore", exceptGrant("state", "STATE", "read, write", "approved"),
			"tenter: the grant state" + lockRefusal},
		{"AReadGrantOnTheLock", pathGrant("g", "STATE/approved.lock", "read"), "tenter: the grant g" + lockRefusal},
		{"AWriteGrantOnTheLock", pathGrant("g", "STATE/approved.lock", "write"), "tenter: the grant g" + lockRefusal},
		{"ASocketGrantOnTheRecordsDirectory", pathGrant("g", "STATE", "socket"), "tenter: the grant g" + storeRefusal},
		{"AWriteGrantOnAStagingDirectory", pathGrant("g", "STATE/approved.new-planted", "write"),
			"tenter: the grant g lies inside a staging directory of the approval store STATE/approved " +
				"with write or socket, so the program could rewrite an approval\n"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			state := resolvedTempDir(t)
			store, _, env := newRecord(t, state)
			log := state + "/standing-changes.jsonl"
			replacer := strings.NewReplacer("STATE", state, "LOG", log)
			dir := config(t, store, replacer.Replace(row.grant))
			// Made after the last write of the store, which removes what an interrupted write left.
			makeDirectories(t, store+".new-planted")

			got := runOperations(t, dir, env, "truncate", log)

			if want := (tenterResult{stderr: replacer.Replace(row.want), status: exitRefused}); got != want {
				t.Errorf("the start left %+v; want %+v", got, want)
			}
			checkFileContent(t, log, "{}\n")
		})
	}
	t.Run("AWriteGrantBesideTheRecord", func(t *testing.T) {
		t.Parallel()
		state := resolvedTempDir(t)
		store, _, env := newRecord(t, state)
		makeDirectories(t, state+"/beside")

		got := runOperations(t, config(t, store, pathGrant("g", state+"/beside", "read, write")), env,
			"create", state+"/beside/f")

		if want := (tenterResult{stdout: "create f: done\n"}); got != want {
			t.Errorf("the start left %+v; want %+v", got, want)
		}
	})
	for _, row := range []struct{ access, want string }{
		{"read", lockRefusal}, {"write", storeRefusal}, {"socket", storeRefusal},
	} {
		t.Run("AGrantOnTheHomeDirectoryUnder"+row.access, func(t *testing.T) {
			t.Parallel()
			home := resolvedTempDir(t)
			state := home + "/.local/state/tenter"
			makeDirectories(t, state)
			store, _, env := newRecord(t, state)

			got := runOperations(t, config(t, store, pathGrant("g", "~/", row.access)), append(env, "HOME="+home))

			want := tenterResult{
				stderr: "tenter: the grant g" + strings.ReplaceAll(row.want, "STATE", state), status: exitRefused,
			}
			if got != want {
				t.Errorf("the start left %+v; want %+v", got, want)
			}
		})
	}
	// A lock the program holds on another of the record's files blocks neither a standing start nor an approval.
	for _, file := range []string{"approved", "standing-changes.jsonl"} {
		t.Run("ALockHeldUnderAReadGrantOn/"+file, func(t *testing.T) {
			t.Parallel()
			state := resolvedTempDir(t)
			store, standing, env := newRecord(t, state)
			held := config(t, store, pathGrant("g", state+"/"+file, "read"))
			child, output := startTenterChild(t, withConfigDir(append(os.Environ(), env...), held), "run", "--",
				testBinary(t), operationsProbe, "flock", state+"/"+file, "ready", "sleep", confinedDeadline.String())
			line, err := output.ReadString('\n')
			mustSucceed(t, err)
			if want := "flock " + file + ": done\n"; line != want {
				t.Fatalf("the program's flock answered %q; want %q", line, want)
			}
			readReady(t, output)
			writeTestFile(t, standing, "notes", "changed\n", 0o600)

			got := runTenterChild(t, withConfigDir(append(os.Environ(), env...), standing), "run", "--", "/bin/true")
			approveConfigDir(t, store, held, "", everyLayerMissing())

			if got.status != 0 {
				t.Errorf("a standing start beside the running one left %+v; want the status 0", got)
			}
			mustSucceed(t, child.Process.Kill())
		})
	}
	t.Run("ALinkOnTheStoresPathInAWritableTree", func(t *testing.T) {
		t.Parallel()
		tree := resolvedTempDir(t)
		makeDirectories(t, tree+"/real", tree+"/w")
		mustSucceed(t, os.Symlink(tree+"/real", tree+"/w/state"))
		store, _, env := newRecord(t, tree+"/w/state")

		got := runOperations(t, config(t, store, pathGrant("work", tree+"/w", "read, write")), env,
			"unlink", tree+"/w/state")

		want := tenterResult{
			stderr: "tenter: the path " + store + " of the approval store passes through the link " + tree + "/w/state, " +
				"which lies in a directory the grant work covers with write or socket; " +
				"the program could replace the link and point the path elsewhere\n",
			status: exitRefused,
		}
		if got != want {
			t.Errorf("the start left %+v; want %+v", got, want)
		}
	})
	t.Run("TheStoresLock", func(t *testing.T) {
		t.Parallel()
		state := resolvedTempDir(t)
		store, standing, env := newRecord(t, state)
		// The program reads the store, as every start's does, and holds no lock on the writers' file.
		child, output := startTenterChild(t, withConfigDir(append(os.Environ(), env...), config(t, store, "")),
			"run", "--", testBinary(t), operationsProbe, "flock", store+".lock", "ready", "sleep", confinedDeadline.String())
		line, err := output.ReadString('\n')
		mustSucceed(t, err)
		if want := "flock approved.lock: EACCES\n"; line != want {
			t.Errorf("the program's flock answered %q; want %q", line, want)
		}
		readReady(t, output)
		writeTestFile(t, standing, "notes", "changed\n", 0o600)

		got := runTenterChild(t, withConfigDir(append(os.Environ(), env...), standing), "run", "--", "/bin/true")

		if got.status != 0 {
			t.Errorf("a standing start beside the running one left %+v; want the status 0", got)
		}
		mustSucceed(t, child.Process.Kill())
	})
}

func TestNoStartChangesAStandingDirectory(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	root := resolvedTempDir(t)
	standing := root + "/p/q/standing"
	makeDirectories(t, standing, root+"/p/q/other", root+"/w")
	writeTestFile(t, standing, configdir.GrantsFileName, operationsBody(t, "", ""), 0o600)
	// The test's own store keeps the standing approval from refusing the starts of tests that share the default store.
	store := filepath.Join(resolvedTempDir(t), "approved")
	approveConfigDir(t, store, standing, "", everyLayerMissing())
	makeApprovalStanding(t, store, standing)
	mustSucceed(t, os.Symlink(standing, root+"/w/alias"))
	start := func(t *testing.T, grants, readOnly string, env []string, operations ...string) tenterResult {
		t.Helper()
		config := operationsConfig(t, grants, readOnly)
		approveConfigDir(t, store, config, "", everyLayerMissing())
		return runOperations(t, config, append(env, approvalStoreEnv+"="+store), operations...)
	}
	over := pathGrant("g", root+"/p", "read, write")
	for _, row := range []struct {
		name, grant string
		env         []string
	}{
		{name: "AGrantAboveIt", grant: over},
		{name: "AGrantOnAFileOfIt", grant: pathGrant("g", standing+"/grants.yaml", "read, write")},
		{name: "ASocketGrantAboveIt", grant: pathGrant("g", root+"/p/q", "socket")},
		{name: "AGrantThroughALink", grant: pathGrant("g", root+"/w/alias", "read, write")},
		{name: "APatternMatchingIt", grant: pathGrant("g", root+"/p/q/stand*", "write")},
		{name: "AnExceptGrantBesideIt", grant: exceptGrant("g", root+"/p/q", "read, write", "other")},
		{name: "ANestedStart", grant: over, env: []string{nestedEnv + "=1"}},
		{name: "AStartWithoutLandlockAndNamespaces", grant: over,
			env: []string{reportEnv + "=" + approval.LayerLandlock + "," + approval.LayerNamespaces}},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got := start(t, row.grant, "", row.env, "write", standing+"/grants.yaml")
			if got.status != exitRefused || got.stdout != "" ||
				!strings.Contains(got.stderr, "standing config directory "+standing) {
				t.Errorf("the start left %+v; want a refusal naming the standing directory", got)
			}
		})
	}
	t.Run("ADirectoryUnderAnOrdinaryApproval", func(t *testing.T) {
		t.Parallel()
		ordinary := resolvedTempDir(t)
		writeTestFile(t, ordinary, configdir.GrantsFileName, "grants: {}\n", 0o600)
		approveConfigDir(t, store, ordinary, "", everyLayerMissing())

		got := start(t, pathGrant("g", ordinary, "read, write"), "", nil, "write", ordinary+"/grants.yaml")

		if want := (tenterResult{stdout: "write grants.yaml: done\n"}); got != want {
			t.Errorf("the start left %+v; want %+v", got, want)
		}
	})
	// A read_only entry at or above the directory keeps it: the program neither writes it nor moves it or a parent.
	for name, readOnly := range map[string]string{
		"KeptByAnEntryOnIt":    readOnlyEntry("keep", standing, ""),
		"KeptByAnEntryAboveIt": readOnlyEntry("keep", root+"/p/q", ""),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := start(t, pathGrant("g", root, "read, write"), readOnly, nil,
				"write", standing+"/grants.yaml", "create", standing+"/new", "rename", standing, root+"/p/q/moved",
				"rename", root+"/p/q", root+"/p/moved", "rename", root+"/p", root+"/moved",
				"exchange", root+"/p", root+"/w", "link", standing+"/grants.yaml", root+"/w/hard",
				"bind", standing+"/s")
			if done := doneOperations(got.stdout); got.status != 0 || len(done) != 0 {
				t.Errorf("a change reached the standing directory: %q\n%s%s", done, got.stdout, got.stderr)
			}
		})
	}
}

func TestEveryRefusalOfAStartExits125BeforeTheProgramRuns(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	dir := resolvedTempDir(t)
	makeDirectories(t, dir+"/unlistable", dir+"/loop")
	mustSucceed(t, os.Chmod(dir+"/unlistable", 0o300))
	t.Cleanup(func() { _ = os.Chmod(dir+"/unlistable", 0o700) })
	mustSucceed(t, os.Symlink(dir+"/loop/a", dir+"/loop/a"))
	sections := policySections(tenter.LocalTCPDeny, "PATH")
	base := systemGrants + sections
	readOnly := func(path string) string { return base + "read_only:\n" + readOnlyEntry("e", path, "") }
	aliasBomb := "x0: &x0 [a, a, a, a, a, a, a, a, a]\n"
	for i := 1; i < 9; i++ {
		alias := fmt.Sprintf("*x%d", i-1)
		aliasBomb += fmt.Sprintf("x%d: &x%d [%s%s]\n", i, i, strings.Repeat(alias+", ", 8), alias)
	}
	// A row that sets a private home takes this directory as its HOME, so the place lies beneath the test's own directory.
	// Its parent has the child other beside home, and home has the child sub.
	home := dir + "/parent/home"
	makeDirectories(t, home+"/sub", dir+"/parent/other")
	const privateTmp, privateHome = "private:\n  tmp: {access: [read]}\n", "private:\n  home: {access: [read]}\n"
	// startOptions are the arguments after run and the environment entries a row adds to its start.
	type startOptions struct{ arguments, env []string }
	options := map[string]startOptions{
		"PlaceholderGrantResolvingToTmpUnderPrivateTmp": {arguments: []string{"--set", "t=/tmp"}},
		"GrantAtHomeUnderPrivateHome":                   {env: []string{"HOME=" + home}},
		"ExceptGrantBeneathPrivateHome":                 {env: []string{"HOME=" + home}},
		"ExceptGrantOnParentListingPrivateHome":         {env: []string{"HOME=" + home}},
	}
	rows := map[string]string{
		"PlaceholderGrantResolvingToTmpUnderPrivateTmp": "placeholders:\n  t: {kind: dir}\n" + systemGrants +
			pathGrant("g", "'${t}'", "read") + sections + privateTmp,
		"GrantAtHomeUnderPrivateHome":           systemGrants + pathGrant("g", "~", "read") + sections + privateHome,
		"ExceptGrantBeneathPrivateHome":         systemGrants + exceptGrant("g", home+"/sub", "read", "x") + sections + privateHome,
		"ExceptGrantOnParentListingPrivateHome": systemGrants + exceptGrant("g", dir+"/parent", "read", "other") + sections + privateHome,
		"ExceptOnAnUnlistableDirectory":         systemGrants + exceptGrant("g", dir+"/unlistable", "read", "x") + sections,
		"ReadOnlyLinkLoop":                      readOnly(dir + "/loop/a"),
		"ReadOnlyPathHoldingNUL":                readOnly("\"" + dir + "/a\\0b\""),
		"ReadOnlyNameTooLong":                   readOnly(dir + "/" + strings.Repeat("n", 300)),
		"YAMLAliasBomb":                         aliasBomb + base,
		"YAMLRecursiveAlias":                    base + "read_only:\n  e: &a\n    path: *a\n",
		"YAMLDeepNesting":                       base + "read_only: " + strings.Repeat("[", 200000) + "\n",
		"YAMLInvalidUTF8":                       base + "read_only:\n  e: {path: \"/\xff\xfe\"}\n",
		"YAMLNULByte":                           base + "\x00\x01\n",
		"YAMLSecondDocument":                    base + "---\ngrants: {}\n",
		"EmptyGrantsFile":                       "",
	}
	for name, body := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if name == "ExceptOnAnUnlistableDirectory" && os.Geteuid() == 0 {
				t.Skip("root lists a directory without permission")
			}

			args := append(append([]string{"run"}, options[name].arguments...), "--", "/bin/sh", "-c", "echo ran")

			got := runTenterChild(t, withConfigDir(append(os.Environ(), options[name].env...), writeConfigDir(t, body)), args...)

			if got.status != exitRefused || got.stdout != "" || strings.Count(got.stderr, "\n") != 1 {
				t.Errorf("the start left %+v; want the status %d, one line and no program", got, exitRefused)
			}
		})
	}
	for _, access := range []string{"read", "write"} {
		for _, removed := range []bool{true, false} {
			name := "AGrantPathRemovedWhilePreparingUnder" + access
			if !removed {
				name += "/unchanged"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				tree := resolvedTempDir(t)
				granted := tree + "/granted"
				makeDirectories(t, granted)

				got := runHeldStart(t, pathGrant("g", granted, access), "", func() {
					if removed {
						mustSucceed(t, os.Remove(granted))
					}
				}, "list", granted)

				if !removed {
					if want := (tenterResult{stdout: "list granted: done (0)\n"}); got != want {
						t.Errorf("the held start left %+v; want %+v", got, want)
					}
					return
				}
				if got.status != exitRefused || got.stdout != "" || strings.Count(got.stderr, "\n") != 1 {
					t.Errorf("the held start left %+v; want the status %d, one line and no program", got, exitRefused)
				}
			})
		}
	}
}

func TestANestedOrConcurrentStartAddsNoRight(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self := testBinary(t)
	t.Run("ANestedStartUnderAnOuterOne", func(t *testing.T) {
		t.Parallel()
		tree := resolvedTempDir(t)
		w := tree + "/w"
		makeDirectories(t, w+"/ro", tree+"/outside")
		writeTestFile(t, w+"/ro", "f", "ro\n", 0o600)
		writeTestFile(t, tree+"/outside", "f", "out\n", 0o600)
		body := func(grants, readOnly string) string {
			text := systemGrants + pathGrant("probe", self, "exec") + pathGrant("proc", "/proc", "read") + grants +
				policySections(tenter.LocalTCPDeny, "PATH", "HOME", "GOCOVERDIR", "TENTER_COMMAND_*")
			if readOnly != "" {
				text += "read_only:\n" + readOnly
			}
			return text
		}
		inner := writeConfigDir(t, body(pathGrant("all", tree, "read, write"), ""))
		outer := writeConfigDir(t, body(pathGrant("work", w, "read, write")+pathGrant("inner", inner, "read"),
			readOnlyEntry("ro", w+"/ro", "")+readOnlyEntry("no", w+"/no", "forbid")))
		nested := []string{"run", "--", "/bin/sh", "-c",
			`inner=$1; self=$2; shift 2; TENTER_CONFIG_DIR="$inner" exec "$self" run -- "$self" ` + operationsProbe + ` "$@"`,
			"sh", inner, self}
		env := withConfigDir(os.Environ(), outer)

		got := runTenterChild(t, env, append(nested, "write", w+"/ro/f", "read", tree+"/outside/f")...)

		if want := "write f: EROFS\nread f: EACCES\n"; got.stdout != want || got.status != 0 {
			t.Errorf("the nested program left %+v; want stdout %q", got, want)
		}
		got = runTenterChild(t, env, append(nested, "mkdir", w+"/no", "sleep", confinedDeadline.String())...)
		if got.status != exitRefused {
			t.Errorf("the nested program making the outer forbidden name left %+v; want the status %d", got, exitRefused)
		}
		if _, err := os.Lstat(w + "/no"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the forbidden name stands after the starts: %v", err)
		}
		renamedAside(t, w+"/no")

		// The control: under an outer start without the entries, the same nested write goes through.
		free := writeConfigDir(t, body(pathGrant("work", w, "read, write")+pathGrant("inner", inner, "read"), ""))
		got = runTenterChild(t, withConfigDir(os.Environ(), free), append(nested, "write", w+"/ro/f")...)
		if got.stdout != "write f: done\n" || got.status != 0 {
			t.Errorf("the nested program under no read-only entry left %+v; want its write done", got)
		}
	})
	t.Run("TwoStartsThatForbidOneName", func(t *testing.T) {
		t.Parallel()
		shared := resolvedTempDir(t)
		config := operationsConfig(t, pathGrant("work", shared, "read, write"),
			readOnlyEntry("no", shared+"/no", "forbid"))
		first, output := startTenterChild(t, withConfigDir(os.Environ(), config),
			"run", "--", self, operationsProbe, "ready", "sleep", confinedDeadline.String())
		readReady(t, output)

		got := runOperations(t, config, nil, "mkdir", shared+"/no", "sleep", confinedDeadline.String())

		_, err := io.ReadAll(output)
		mustSucceed(t, err)
		_ = first.Wait()
		if statuses := []int{first.ProcessState.ExitCode(), got.status}; !slices.Equal(statuses, []int{125, 125}) {
			t.Errorf("the two starts exited %v; want 125 both: %q", statuses, got.stderr)
		}
		renamedAside(t, shared+"/no")
	})
}

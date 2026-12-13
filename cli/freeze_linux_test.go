//go:build linux

// freeze_linux_test.go drives `tenter freeze` against live git_check starts.
// Each test runs the verb in a child copy of the test binary beside starts whose programs count in a file of their tree,
// so a frozen start shows as a counter that stops.

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/templates"
)

// The probes the freeze tests start as programs of a start, or on the host.
const (
	requestHoldProbeName = "probe-request-hold"
	plantOnIndexLockName = "probe-plant-on-index-lock"
	sharedWriteProbeName = "probe-write-through-shared-mapping"
	lockExclusiveName    = "probe-lock-exclusive"
)

func init() {
	probes[requestHoldProbeName] = requestHoldProbe
	probes[plantOnIndexLockName] = plantOnIndexLock
	probes[sharedWriteProbeName] = writeThroughSharedMapping
	probes[lockExclusiveName] = lockExclusive
}

// lockExclusive takes the exclusive lock of the file args[0] without waiting, as a start registering takes it.
// It prints the outcome and answers 0 for a lock taken.
func lockExclusive(args []string) int {
	file, err := os.Open(args[0])
	if err == nil {
		defer file.Close()
		err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	}
	fmt.Println(outcome(err))
	if err != nil {
		return 1
	}
	return 0
}

// requestHoldProbe connects to the socket args[0] and asks to hold its start, naming the command cgroup args[1].
// It prints the refusal's line and answers 0 for a refusal, and answers 1 for a hold taken and 2 for any other failure.
func requestHoldProbe(args []string) int {
	held, err := requestHold(args[0], holdRequest{Cgroup: args[1]})
	var refused *holdRefused
	switch {
	case errors.As(err, &refused):
		fmt.Println(refused.line)
		return 0
	case err != nil:
		fmt.Println(err)
		return 2
	}
	held.connection.Close()
	return 1
}

// plantOnIndexLock arms a watch for names created in the git directory args[0], and prints ready.
// It blocks until index.lock is reported.
// It then plants a git directory at args[1]/.git whose config runs the hook args[2].
func plantOnIndexLock(args []string) int {
	gitDir, plantDir, hook := args[0], args[1], args[2]
	descriptor, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err == nil {
		_, err = unix.InotifyAddWatch(descriptor, gitDir, unix.IN_CREATE)
	}
	if err != nil {
		fmt.Println(outcome(err))
		return 1
	}
	fmt.Println("ready")
	buffer := make([]byte, 4096)
	for found := false; !found; {
		count, err := unix.Read(descriptor, buffer)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			fmt.Println(outcome(err))
			return 1
		}
		for events := buffer[:count]; len(events) >= unix.SizeofInotifyEvent; {
			var name string
			_, _, name, events = nextInotifyEvent(events)
			found = found || name == "index.lock"
		}
	}
	planted := filepath.Join(plantDir, ".git")
	err = os.MkdirAll(filepath.Join(planted, "objects"), 0o700)
	if err == nil {
		err = os.MkdirAll(filepath.Join(planted, "refs"), 0o700)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(planted, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(planted, "config"), []byte("[core]\n\tfsmonitor = "+hook+"\n"), 0o600)
	}
	fmt.Printf("plant: %s\n", outcome(err))
	if err != nil {
		return 1
	}
	return 0
}

// writeThroughSharedMapping maps the file args[0] with MAP_SHARED and changes its first byte through the mapping.
// Such a write raises no inotify event.
func writeThroughSharedMapping(args []string) int {
	file, err := os.OpenFile(args[0], os.O_RDWR, 0)
	if err != nil {
		fmt.Println(outcome(err))
		return 1
	}
	defer file.Close()
	mapping, err := unix.Mmap(int(file.Fd()), 0, 1, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		fmt.Println(outcome(err))
		return 1
	}
	mapping[0] = '{'
	if err := unix.Munmap(mapping); err != nil {
		fmt.Println(outcome(err))
		return 1
	}
	return 0
}

// requireGit skips t when git is not on PATH.
func requireGit(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
}

// newFreezeRoot answers a new directory with every link resolved.
// Its cleanup gives each directory below it the owner's bits back, so a directory a test made unreadable is removed.
func newFreezeRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, _ error) error {
			if entry != nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	return root
}

// freezeTemplates answers the minimal template, and the same without its read_only and git_check sections.
func freezeTemplates(t *testing.T) (protected, unprotected string) {
	t.Helper()
	minimal, _ := templates.Lookup("minimal")
	return string(minimal), withoutGitEntries(t, string(minimal))
}

// withoutReadOnlyEntries answers content, a template, without its read_only section and with its git_check section.
// A host git run that writes a git path the section keeps read-only would end the start at the read-only watch.
func withoutReadOnlyEntries(t *testing.T, content string) string {
	t.Helper()
	start := strings.Index(content, "\nread_only:\n")
	gitCheck := strings.Index(content, "\ngit_check:\n")
	if start < 0 || gitCheck < start {
		t.Fatal("the template holds no read_only section before its git_check section")
	}
	return content[:start] + content[gitCheck:]
}

// withProbeGrant answers template with an exec grant on the test binary, which the programs below run as their probe.
func withProbeGrant(template string) string {
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return strings.Replace(template, "\ngrants:\n", "\ngrants:\n"+pathGrant("probe", self, "exec"), 1)
}

// countingStart is a start whose program counts in a file of its tree until a stop file appears.
type countingStart struct {
	watchedStart
	// dir is the directory the program counts in.
	dir string
}

// startCounting starts a start under template whose program runs preamble, prints ready, and counts in rel below work.
// It returns once the program has counted.
func startCounting(t *testing.T, template, root, work, rel, preamble string, env ...string) countingStart {
	t.Helper()
	shellDir, dir := "$0", work
	if rel != "" {
		shellDir, dir = "$0/"+rel, filepath.Join(work, rel)
	}
	script := preamble + "\necho ready\ni=0\nwhile [ ! -e \"" + shellDir + "/stop\" ]; do i=$((i+1)); echo $i >\"" +
		shellDir + "/counter\"; sleep 0.02; done\nexit 0\n"
	start := startWatchedStart(t, template, root, work, script, env...)
	readReady(t, start.output)
	counting := countingStart{watchedStart: start, dir: dir}
	waitForCounter(t, counting.counter())
	return counting
}

// counter answers the file the program counts in.
func (start countingStart) counter() string {
	return filepath.Join(start.dir, "counter")
}

// end has the program stop counting and answers the start's exit status.
func (start countingStart) end(t *testing.T) int {
	t.Helper()
	if err := os.WriteFile(filepath.Join(start.dir, "stop"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return start.wait(t)
}

// readCounter answers the number in the file path, or -1 where the file is missing or a write of it is half done.
func readCounter(path string) int {
	body, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	value, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil {
		return -1
	}
	return value
}

// settledCounter answers the number in the file path, waiting out a half written one.
func settledCounter(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if value := readCounter(path); value >= 0 {
			return value
		}
		if time.Now().After(deadline) {
			t.Fatalf("the counter %s holds no number", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForCounter returns once the counter at path holds a number.
func waitForCounter(t *testing.T, path string) {
	t.Helper()
	settledCounter(t, path)
}

// assertCounterMoves fails t unless the counter at path moves within confinedDeadline.
func assertCounterMoves(t *testing.T, path string) {
	t.Helper()
	first := settledCounter(t, path)
	deadline := time.Now().Add(confinedDeadline)
	for settledCounter(t, path) == first {
		if time.Now().After(deadline) {
			t.Fatalf("the counter %s stays at %d; want it to move", path, first)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// assertCounterStopped fails t when the counter at path moves across 300 ms.
func assertCounterStopped(t *testing.T, path string) {
	t.Helper()
	before := settledCounter(t, path)
	time.Sleep(300 * time.Millisecond)
	if after := settledCounter(t, path); after != before {
		t.Errorf("the counter %s moved from %d to %d; want it stopped", path, before, after)
	}
}

// runFreezeVerb runs `tenter freeze -C tree -- command` in a child copy of the test binary.
// Its environment is the one host git runs in for root, then env.
func runFreezeVerb(t testing.TB, root string, env []string, tree string, command ...string) tenterResult {
	t.Helper()
	args := append([]string{freezeVerb, "-C", tree, "--"}, command...)
	return runTenterChild(t, append(hostGitEnvironment(root), env...), args...)
}

// assertNotRenamed fails t unless path exists and no entry beside it is a rename of it.
func assertNotRenamed(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s: %v; want it at its name", path, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(path)+forbiddenSuffix) {
			t.Errorf("%s is renamed to %s; want it left at its name", path, entry.Name())
		}
	}
}

// waitForFile returns once the file at path exists, and fails t at confinedDeadline.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(confinedDeadline)
	for {
		if _, err := os.Lstat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not appear", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitForFrozen returns once the cgroup.events of the cgroup dir shows it frozen, and fails t at confinedDeadline.
func waitForFrozen(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(confinedDeadline)
	for {
		body, err := os.ReadFile(filepath.Join(dir, "cgroup.events"))
		if err == nil && strings.Contains(string(body), "frozen 1") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the cgroup %s did not freeze", dir)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFreezeRunsHostGitOnlyOnceEveryMatchingStartIsFrozenAndChecked(t *testing.T) {
	requireRestriction(t)
	requireGit(t)
	t.Parallel()
	protected, unprotected := freezeTemplates(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("AHostGitRunPlantsNothingBeforeTheStartThawsAndTheWatchRenamesThePlant", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		script := fmt.Sprintf(`exec %q %s "$0/.git" "$0/plant" "$1"`, self, plantOnIndexLockName)
		start := startWatchedStart(t, withProbeGrant(protected), root, work, script)
		readReady(t, start.output)

		got := runFreezeVerb(t, root, nil, work, "sh", "-c", "touch f; git status --short; git add -A")
		status := start.wait(t)

		if got.status != 0 {
			t.Errorf("the verb exited with %d and %q; want 0", got.status, got.stderr)
		}
		if status != exitRefused {
			t.Errorf("the start exited with %d and %q; want %d", status, start.stderr.String(), exitRefused)
		}
		renamedAside(t, filepath.Join(work, "plant", ".git"))
		if _, err := os.Lstat(start.canary); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the canary %s: %v; want no such file", start.canary, err)
		}
	})
	t.Run("ACounterStopsWhileTheCommandRunsAndMovesAgainAfterIt", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startCounting(t, protected, root, work, "", "")
		before, after := filepath.Join(root, "before"), filepath.Join(root, "after")
		script := `cat "$1" >"$3"; sleep 0.3; cat "$1" >"$4"`

		got := runFreezeVerb(t, root, nil, work, "sh", "-c", script, "sh", start.counter(), "", before, after)

		if got.status != 0 {
			t.Fatalf("the verb exited with %d and %q; want 0", got.status, got.stderr)
		}
		first, second := readCounter(before), readCounter(after)
		if first < 1 || first != second {
			t.Errorf("the counter read %d, then %d across the command's sleep; want one number, from 1 on", first, second)
		}
		assertCounterMoves(t, start.counter())
		if status := start.end(t); status != 0 {
			t.Errorf("the start exited with %d; want 0", status)
		}
	})
	t.Run("ACommandThatWritesTheConfigDoesNotEndTheStart", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startCounting(t, withoutReadOnlyEntries(t, protected), root, work, "", "")

		got := runFreezeVerb(t, root, nil, work, "git", "config", "--local", "freeze.test", "x")
		status := start.end(t)

		if got.status != 0 || status != 0 {
			t.Errorf("the verb exited with %d and %q, the start with %d and %q; want 0 and 0",
				got.status, got.stderr, status, start.stderr.String())
		}
		assertNotRenamed(t, filepath.Join(work, ".git", "config"))
	})
	t.Run("ACommandWhoseInterpreterIsMissingExits127WithItsExecLine", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startCounting(t, protected, root, work, "", "")
		script := writeTestFile(t, root, "script", "#!"+filepath.Join(root, "missing")+"\n", 0o700)

		got := runFreezeVerb(t, root, nil, work, script)

		want := tenterResult{stderr: "tenter: exec " + script + ": no such file or directory\n", status: exitNotFound}
		if got != want {
			t.Errorf("the verb left %+v; want %+v", got, want)
		}
		assertCounterMoves(t, start.counter())
		if status := start.end(t); status != 0 {
			t.Errorf("the start exited with %d; want 0", status)
		}
	})
	t.Run("AHoldBeginningAfterTheProgramExitedIsHeldPastTheStopWait", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startWatchedStart(t, withoutReadOnlyEntries(t, protected), root, work,
			`echo ready; read line <"$2"; touch "$0/exited"; exit 0`,
			firstStopDelayEnv+"=1500ms")
		readReady(t, start.output)
		_, entry := registrationNaming(t, work)
		releaseFifo(t, start.fifo)
		waitForFile(t, filepath.Join(work, "exited"))
		events := filepath.Join(root, "events")

		got := runFreezeVerb(t, root, []string{firstStopDelayEnv + "=1500ms"}, work,
			"sh", "-c", `cp "$1/cgroup.events" "$2"; git config --local freeze.test x; sleep 3`, "sh", entry.Cgroup, events)
		status := start.wait(t)

		if body, err := os.ReadFile(events); err != nil || !strings.Contains(string(body), "frozen 1") {
			t.Errorf("the cgroup.events the command copied are %q (%v); want frozen 1", body, err)
		}
		if got.status != 0 || status != 0 {
			t.Errorf("the verb exited with %d and %q, the start with %d and %q; want 0 and 0",
				got.status, got.stderr, status, start.stderr.String())
		}
		assertNotRenamed(t, filepath.Join(work, ".git", "config"))
	})
	t.Run("AVerbKilledMidCommandThawsTheStartAndTheCommandIsGone", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startCounting(t, protected, root, work, "", "")
		pidFile := filepath.Join(root, "pid")
		verb := exec.Command(self, freezeVerb, "-C", work, "--", "sh", "-c", `echo $$ >"$0"; sleep 60`, pidFile)
		verb.Env = append(hostGitEnvironment(root), childEnv+"=1")
		if err := verb.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = verb.Process.Kill() })
		waitForFile(t, pidFile)
		time.Sleep(50 * time.Millisecond)
		body, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		assertCounterStopped(t, start.counter())

		_ = verb.Process.Kill()
		_ = verb.Wait()

		assertCounterMoves(t, start.counter())
		if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && !strings.Contains(string(stat), ") Z ") {
			t.Errorf("the command's process %d lives: %s", pid, stat)
		}
		if status := start.end(t); status != 0 {
			t.Errorf("the start exited with %d; want 0", status)
		}
	})
	t.Run("AProgramOfAStartWithNamespacesIsRefusedAndTheCounterNeverStops", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		first := startCounting(t, protected, root, work, "", "")
		_, entry := registrationNaming(t, work)
		second := newRepository(t, root, "second")
		grants := withProbeGrant(unprotected)
		grants = strings.Replace(grants, "\ngrants:\n", "\ngrants:\n"+pathGrant("socket", entry.Socket, "connect"), 1)
		script := fmt.Sprintf(`exec %q %s %q %q`, self, requestHoldProbeName, entry.Socket, filepath.Join(root, "x"))
		start := startWatchedStart(t, grants, newFreezeRoot(t), second, script)

		output, _ := io.ReadAll(start.output)
		status := start.wait(t)

		if !strings.HasPrefix(string(output), "tenter: the git check's watcher refuses") || status != 0 {
			t.Errorf("the probe printed %q and exited with %d; want a refusal and 0", output, status)
		}
		assertCounterMoves(t, first.counter())
		first.end(t)
	})
	t.Run("AHostProbeNamingACgroupAboveItsOwnIsRefusedAndTheCounterNeverStops", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		first := startCounting(t, protected, root, work, "", "")
		_, entry := registrationNaming(t, work)
		own, err := cgroup.OwnDirectory()
		if err != nil {
			t.Fatal(err)
		}

		got := runTenterChild(t, os.Environ(), requestHoldProbeName, entry.Socket, filepath.Dir(own))

		if got.status != 0 || !strings.Contains(got.stdout, "not below the cgroup") {
			t.Errorf("the probe left %+v; want a refusal naming a cgroup that is not below the peer's", got)
		}
		assertCounterMoves(t, first.counter())
		first.end(t)
	})
	t.Run("AHostProbeInATenterCgroupIsRefusedWithALineNamingIt", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		first := startCounting(t, protected, root, work, "", "")
		_, entry := registrationNaming(t, work)
		own, err := cgroup.OwnDirectory()
		if err != nil {
			t.Fatal(err)
		}
		tenterGroup := filepath.Join(own, "tenter-"+strconv.FormatInt(time.Now().UnixNano(), 16))
		file, err := cgroup.Create(tenterGroup)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close(); _ = cgroup.Remove(tenterGroup) })
		commandGroup := filepath.Join(tenterGroup, "freeze-probe")
		commandFile, err := cgroup.Create(commandGroup)
		if err != nil {
			t.Fatal(err)
		}
		commandFile.Close()
		probe := exec.Command(self, requestHoldProbeName, entry.Socket, commandGroup)
		probe.Env = append(os.Environ(), childEnv+"=1")
		probe.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(file.Fd())}

		output, err := probe.Output()

		if err != nil || !strings.Contains(string(output), tenterGroup) {
			t.Errorf("the probe printed %q (%v); want a refusal naming %s", output, err, tenterGroup)
		}
		assertCounterMoves(t, first.counter())
		first.end(t)
	})
	t.Run("AStartAtAGitlinkPathIsFrozenAndOneBelowTheWorkTreeWithNoneIsNot", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		main := newRepository(t, root, "main")
		nested := newRepository(t, main, "sub")
		hostGit(t, root, "-C", main, "add", "sub")
		other := filepath.Join(main, "other")
		if err := os.Mkdir(other, 0o700); err != nil {
			t.Fatal(err)
		}
		linked := startCounting(t, protected, newFreezeRoot(t), nested, "", "")
		unlinked := startCounting(t, protected, newFreezeRoot(t), other, "", "")
		out := func(name string) string { return filepath.Join(root, name) }
		script := `cat "$1" >"$3"; cat "$2" >"$4"; sleep 0.4; cat "$1" >"$5"; cat "$2" >"$6"`

		got := runFreezeVerb(t, root, nil, main, "sh", "-c", script, "sh", linked.counter(), unlinked.counter(),
			out("l1"), out("u1"), out("l2"), out("u2"))

		if got.status != 0 {
			t.Fatalf("the verb exited with %d and %q; want 0", got.status, got.stderr)
		}
		if a, b := readCounter(out("l1")), readCounter(out("l2")); a != b {
			t.Errorf("the counter at the gitlink path read %d, then %d; want it stopped", a, b)
		}
		if a, b := readCounter(out("u1")), readCounter(out("u2")); a == b {
			t.Errorf("the counter below the work tree read %d twice; want it moving", a)
		}
		linked.end(t)
		unlinked.end(t)
	})
	t.Run("AStartHoldingTheHooksPathOfTheRepositoryIsFrozenThroughTheRedirectPath", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		main := newRepository(t, root, "main")
		area := filepath.Join(root, "area")
		hooks := filepath.Join(area, "hooks")
		if err := os.MkdirAll(hooks, 0o700); err != nil {
			t.Fatal(err)
		}
		hostGit(t, root, "-C", main, "config", "core.hooksPath", hooks)
		// The watcher records a redirect path only where its start can write it.
		writable := strings.Replace(protected, "\ngrants:\n", "\ngrants:\n"+pathGrant("hooks", hooks, "read, write"), 1)
		first := startCounting(t, writable, newFreezeRoot(t), main, "", "")
		second := startCounting(t, protected, newFreezeRoot(t), area, "", "")
		before, after := filepath.Join(root, "before"), filepath.Join(root, "after")

		got := runFreezeVerb(t, root, nil, main, "sh", "-c", `cat "$1" >"$2"; sleep 0.4; cat "$1" >"$3"`, "sh",
			second.counter(), before, after)

		if got.status != 0 {
			t.Fatalf("the verb exited with %d and %q; want 0", got.status, got.stderr)
		}
		if a, b := readCounter(before), readCounter(after); a != b {
			t.Errorf("the counter of the start holding the hooks path read %d, then %d; want it stopped", a, b)
		}
		first.end(t)
		second.end(t)
	})
	t.Run("AGitSplitIndexEndsTheStartAtTheReleaseAndTheVerbPrintsItsLine", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startCounting(t, protected, root, work, "", "")

		got := runFreezeVerb(t, root, nil, work, "git", "update-index", "--split-index")
		status := start.wait(t)

		if got.status != 0 || !strings.Contains(got.stderr, "git update-index --no-split-index") {
			t.Errorf("the verb left %+v; want 0 and the re-record's split-index line", got)
		}
		if status != exitRefused {
			t.Errorf("the start exited with %d and %q; want %d", status, start.stderr.String(), exitRefused)
		}
		assertNotRenamed(t, filepath.Join(work, ".git", "index"))
	})
}

func TestFreezeWithNoMatchingStartRunsTheCommandWithoutTheRegistrationLock(t *testing.T) {
	t.Parallel()
	// The verb takes a registration directory of its own, which no other test's start or verb locks.
	registrations := t.TempDir()
	lock := writeTestFile(t, registrations, registrationLockName, "", 0o600)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	got := runTenterChild(t, append(os.Environ(), registrationDirectoryEnv+"="+registrations),
		freezeVerb, "-C", t.TempDir(), "--", self, lockExclusiveName, lock)

	if want := (tenterResult{stdout: "done\n"}); got != want {
		t.Errorf("the verb left %+v; want %+v, the command taking the lock a registering start takes", got, want)
	}
}

func TestFreezeRefusesWith125AndRunsNoCommand(t *testing.T) {
	requireRestriction(t)
	requireGit(t)
	t.Parallel()
	protected, _ := freezeTemplates(t)

	t.Run("AFreezePastItsTimeoutThawsTheStart", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		env := []string{holdTimeoutEnv + "=500ms", holdCheckDelayEnv + "=2s"}
		start := startCounting(t, protected, root, work, "", "", env...)
		marker := filepath.Join(root, "marker")

		got := runFreezeVerb(t, root, env, work, "touch", marker)

		if got.status != exitRefused || !strings.Contains(got.stderr, "failed") {
			t.Errorf("the verb left %+v; want %d and a line saying the freeze failed", got, exitRefused)
		}
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the marker %s: %v; want no command run", marker, err)
		}
		assertCounterMoves(t, start.counter())
		start.end(t)
	})
	t.Run("AChangeTheProgramMakesWhileATimedOutCheckStillRunsIsWatched", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		env := []string{holdTimeoutEnv + "=500ms", holdCheckDelayEnv + "=2s"}
		// The directory appears while the check runs on the thawed start, and the plant in it once the check has ended.
		script := `echo ready; read line <"$2"; mkdir "$0/new"; sleep 3; ` +
			`mkdir "$0/new/.git" && echo '[core]' >"$0/new/.git/config"; sleep 3; touch "$0/survived"`
		start := startWatchedStart(t, protected, root, work, script, env...)
		readReady(t, start.output)

		got := runFreezeVerb(t, root, env, work, "true")
		releaseFifo(t, start.fifo)
		status := start.wait(t)

		if got.status != exitRefused {
			t.Errorf("the verb left %+v; want %d", got, exitRefused)
		}
		if status != exitRefused {
			t.Errorf("the start exited with %d and %q; want %d", status, start.stderr.String(), exitRefused)
		}
		if _, err := os.Lstat(filepath.Join(work, "survived")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the program's survived file: %v; want the watch to end the start at the plant", err)
		}
	})
	t.Run("ALockFileInTheMatchedRepositoryRefusesTheFreeze", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startCounting(t, protected, root, work, "", `exec 3>"$0/.git/index.lock"`)
		marker := filepath.Join(root, "marker")

		got := runFreezeVerb(t, root, nil, work, "touch", marker)

		if got.status != exitRefused || !strings.Contains(got.stderr, filepath.Join(work, ".git", "index.lock")) {
			t.Errorf("the verb left %+v; want %d and a line naming the lock file", got, exitRefused)
		}
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the marker %s: %v; want no command run", marker, err)
		}
		assertCounterMoves(t, start.counter())
		start.end(t)
	})
	t.Run("ALockFileInTheGitDirectoryOfAVerbJoiningAFreezeUnderWayRefusesThatVerb", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		area := filepath.Join(root, "area")
		if err := os.Mkdir(area, 0o700); err != nil {
			t.Fatal(err)
		}
		joined := newRepository(t, area, "joined")
		lockFile := writeTestFile(t, filepath.Join(joined, ".git"), "index.lock", "", 0o600)
		// The start can write the joined repository outside its tree, so the freeze's own look leaves its git directory out.
		writable := strings.Replace(protected, "\ngrants:\n", "\ngrants:\n"+pathGrant("area", area, "read, write"), 1)
		start := startCounting(t, writable, root, work, "", "", holdCheckDelayEnv+"=2s")
		_, entry := registrationNaming(t, work)
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		first := exec.Command(self, freezeVerb, "-C", work, "--", "true")
		first.Env = append(hostGitEnvironment(root), childEnv+"=1")
		if err := first.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = first.Process.Kill() })
		waitForFrozen(t, entry.Cgroup)
		// The look follows the freeze at once, and the check waits out its delay after the look.
		time.Sleep(200 * time.Millisecond)
		marker := filepath.Join(root, "marker")

		got := runFreezeVerb(t, root, nil, joined, "touch", marker)

		if got.status != exitRefused || !strings.Contains(got.stderr, lockFile) {
			t.Errorf("the joining verb left %+v; want %d and a line naming %s", got, exitRefused, lockFile)
		}
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the marker %s: %v; want no command run", marker, err)
		}
		if err := first.Wait(); err != nil {
			t.Errorf("the first verb ended with %v; want it to run its command", err)
		}
		assertCounterMoves(t, start.counter())
		start.end(t)
	})
	t.Run("ATenterKilledBeforeItsCheckLeavesAnOrphanedStart", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		start := startWatchedStart(t, protected, root, work, `echo ready; read line <"$2"; exit 0`)
		readReady(t, start.output)
		file, entry := registrationNaming(t, work)
		_ = start.child.Process.Kill()
		_ = start.child.Wait()
		marker := filepath.Join(root, "marker")

		got := runFreezeVerb(t, root, nil, work, "touch", marker)

		if got.status != exitRefused || !strings.Contains(got.stderr, file) {
			t.Errorf("the verb left %+v; want %d and a line naming %s", got, exitRefused, file)
		}
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the marker %s: %v; want no command run", marker, err)
		}
		if err := cgroup.Kill(entry.Cgroup); err != nil {
			t.Fatal(err)
		}
		// The watcher ends on its closed channel and removes its socket, so the socket may be gone.
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(entry.Socket); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := cgroup.Remove(entry.Cgroup); err != nil {
			t.Fatal(err)
		}
		if again := runFreezeVerb(t, root, nil, work, "touch", marker); again.status != 0 {
			t.Errorf("the verb run once the start is cleared left %+v; want 0", again)
		}
		if _, err := os.Lstat(marker); err != nil {
			t.Errorf("the marker %s: %v; want the command run", marker, err)
		}
	})
	t.Run("AFreezeCheckThatCannotSettleAPathRefuses", func(t *testing.T) {
		t.Parallel()
		root := newFreezeRoot(t)
		work := newRepository(t, root, "main")
		out := filepath.Join(work, "vendor", "out")
		if err := os.MkdirAll(out, 0o700); err != nil {
			t.Fatal(err)
		}
		narrow := strings.Replace(protected, "    path: \"${workdir}\"\n    access: [read, write]\n",
			"    path: \"${workdir}\"\n    access: [read]\n", 1)
		narrow = strings.Replace(narrow, "\ngrants:\n", "\ngrants:\n"+pathGrant("out", out, "read, write"), 1)
		start := startCounting(t, narrow, root, work, "vendor/out", "")
		marker := filepath.Join(root, "marker")
		vendor := filepath.Join(work, "vendor")
		if err := os.Chmod(vendor, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(vendor, 0o700) })

		got := runFreezeVerb(t, root, nil, work, "touch", marker)

		if got.status != exitRefused || !strings.Contains(got.stderr, vendor) || !strings.Contains(got.stderr, "make it readable or remove it") {
			t.Errorf("the verb left %+v; want %d and a line naming %s", got, exitRefused, vendor)
		}
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the marker %s: %v; want no command run", marker, err)
		}
		if err := os.Chmod(vendor, 0o700); err != nil {
			t.Fatal(err)
		}
		start.end(t)
	})
}

func TestFindingsDuringAStartAreRenamedBeforeAFreezeCommandRuns(t *testing.T) {
	requireRestriction(t)
	requireGit(t)
	t.Parallel()
	protected, _ := freezeTemplates(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		// prepare builds the row's tree and answers the program's script and the paths its change leaves at their names.
		prepare func(t *testing.T, root, work string) (script string, changed []string)
		// wantLine is a text the verb's standard error must hold, for a change the watch never sees.
		wantLine string
	}{
		{"ADirectoryTurnedUnreadable", func(t *testing.T, _, work string) (string, []string) {
			if err := os.Mkdir(filepath.Join(work, "sub"), 0o700); err != nil {
				t.Fatal(err)
			}
			return `chmod 000 "$0/sub"; echo ready; read line <"$2"`, []string{filepath.Join(work, "sub")}
		}, "sub"},
		{"ANewLinkOutOfTheTree", func(t *testing.T, _, work string) (string, []string) {
			// A link into a .git leads where the program can write, which the snapshot refuses.
			return `ln -s "$0/.git/refs" "$0/escape"; echo ready; read line <"$2"`, []string{filepath.Join(work, "escape")}
		}, ""},
		{"ASplitIndex", func(t *testing.T, _, work string) (string, []string) {
			return `cd "$0" && git update-index --split-index; echo ready; read line <"$2"`,
				[]string{filepath.Join(work, ".git", "index")}
		}, ""},
		{"ARecordedConfigWrittenThroughASharedMapping", func(t *testing.T, _, work string) (string, []string) {
			newRepository(t, work, "sub")
			config := filepath.Join(work, "sub", ".git", "config")
			return fmt.Sprintf(`%q %s %q; echo ready; read line <"$2"`, self, sharedWriteProbeName, config), []string{config}
		}, "sub"},
		{"ADeepTreeHoldingAPlantMovedInAtOnce", func(t *testing.T, _, work string) (string, []string) {
			script := `mkdir -p "$0/stage/a/b/c/d/.git" && echo '[core]' >"$0/stage/a/b/c/d/.git/config" && mv "$0/stage/a" "$0/deep"
echo ready; read line <"$2"`
			return script, []string{filepath.Join(work, "stage", "a", "b", "c", "d", ".git"), filepath.Join(work, "deep", "b", "c", "d", ".git")}
		}, ""},
		{"AGitlinkToANestedRepositoryPresentAtTheSnapshot", func(t *testing.T, root, work string) (string, []string) {
			nested := newRepository(t, work, "sub")
			head, err := exec.Command("git", "-C", nested, "rev-parse", "HEAD").Output()
			if err != nil {
				t.Fatal(err)
			}
			script := fmt.Sprintf(`cd "$0" && git update-index --add --cacheinfo 160000,%s,sub; echo ready; read line <"$2"`,
				strings.TrimSpace(string(head)))
			return script, []string{filepath.Join(nested, ".git")}
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := newFreezeRoot(t)
			work := newRepository(t, root, "main")
			script, changed := tt.prepare(t, root, work)
			start := startWatchedStart(t, withProbeGrant(protected), root, work, script)
			// The watch may kill the program for its change before it prints ready, so either answer says the change is made.
			_, _ = start.output.ReadString('\n')
			marker := filepath.Join(root, "marker")
			check := `M="$1"; shift
for p in "$@"; do if [ -e "$p" ]; then echo present >"$M"; git status >/dev/null 2>&1; exit 0; fi; done
echo gone >"$M"; git status >/dev/null 2>&1; exit 0`

			got := runFreezeVerb(t, root, nil, work, append([]string{"sh", "-c", check, "sh", marker}, changed...)...)
			status := start.wait(t)

			if body, err := os.ReadFile(marker); err != nil || string(body) != "gone\n" {
				t.Errorf("the marker holds %q (%v); want gone, the change renamed before the command ran", body, err)
			}
			if got.status != 0 {
				t.Errorf("the verb exited with %d and %q; want 0", got.status, got.stderr)
			}
			if status != exitRefused {
				t.Errorf("the start exited with %d and %q; want %d", status, start.stderr.String(), exitRefused)
			}
			if tt.wantLine != "" && !strings.Contains(got.stderr, tt.wantLine) {
				t.Errorf("the verb's standard error is %q; want the finding's line naming %s", got.stderr, tt.wantLine)
			}
		})
	}
}

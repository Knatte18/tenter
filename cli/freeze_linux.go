//go:build linux

// freeze_linux.go is `tenter freeze` and its client side of the watcher's hold service.
// The verb finds the registered starts that can write what its command reads and holds each frozen and checked.
// It runs the command in a cgroup of its own outside every start, and releases the holds once the command has ended.

package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/tenter"
)

// registrationWait is the most the verb waits for the registration lock of a start whose watcher answers no hold.
const registrationWait = 2 * time.Second

// registrationPoll is the interval at which the verb tries that lock.
const registrationPoll = 50 * time.Millisecond

// errNoWatcher is the failure of a hold on a start whose watcher refuses the connection, is ending, or misses its answer.
var errNoWatcher = errors.New("the start's watcher takes no hold")

// errWatcherDied is the failure of a hold whose connection ended before the watcher answered.
var errWatcherDied = errors.New("the start's watcher closed its connection before it answered")

// holdRefused is the failure of a hold the watcher refused.
type holdRefused struct {
	// line is the refusal's line.
	line string
	// lines are the lines of the findings the freeze check made before the refusal.
	lines []string
}

// Error answers the refusal's line.
func (refused *holdRefused) Error() string {
	return refused.line
}

// heldStart is a hold the watcher took, which lasts until its connection closes.
type heldStart struct {
	connection *net.UnixConn
	reader     *bufio.Reader
	// lines are the lines of the findings the freeze check made, for the verb to print.
	lines []string
}

// matchedStart is a registered start the verb holds.
type matchedStart struct {
	// file is the start's registration file.
	file  string
	entry registration
	// gitDirs are the git directory and the common directory of the verb's repository, which the hold names.
	gitDirs []string
}

// activeHold is a hold the verb keeps while its command runs.
type activeHold struct {
	start matchedStart
	held  *heldStart
	// released is set once the verb has closed the write side of the connection.
	released atomic.Bool
	// answer carries the lines of the release's answer; it is ready once the watcher answered or died.
	answer chan []string
}

// exchange sends request on the socket and reads the answer, both under a deadline of wait.
// It answers the open connection, which the caller closes unless it keeps the hold.
func exchange(socket string, request holdRequest, wait time.Duration) (*net.UnixConn, *bufio.Reader, holdAnswer, error) {
	connection, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, nil, holdAnswer{}, fmt.Errorf("%w: %w", errNoWatcher, err)
	}
	fail := func(err error) (*net.UnixConn, *bufio.Reader, holdAnswer, error) {
		connection.Close()
		if os.IsTimeout(err) {
			return nil, nil, holdAnswer{}, fmt.Errorf("%w: %w", errNoWatcher, err)
		}
		return nil, nil, holdAnswer{}, fmt.Errorf("%w: %w", errWatcherDied, err)
	}
	_ = connection.SetDeadline(time.Now().Add(wait))
	if err := writeJSONLine(connection, request); err != nil {
		return fail(err)
	}
	reader := bufio.NewReader(connection)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return fail(err)
	}
	var answer holdAnswer
	if err := json.Unmarshal(line, &answer); err != nil {
		return fail(err)
	}
	_ = connection.SetDeadline(time.Time{})
	return connection, reader, answer, nil
}

// requestRedirectPaths answers the redirect paths the watcher at socket records.
func requestRedirectPaths(socket string) ([]string, error) {
	connection, _, answer, err := exchange(socket, holdRequest{Kind: pathsKind}, requestWait)
	if err != nil {
		return nil, err
	}
	connection.Close()
	if answer.Refusal != "" {
		return nil, &holdRefused{line: answer.Refusal}
	}
	return answer.RedirectPaths, nil
}

// requestHold asks the watcher at socket to hold its start frozen and checked, and waits for the answer.
// It answers the hold, which lasts until its connection closes.
// A refused hold fails with a *holdRefused.
// A watcher that refuses the connection or is ending fails with errNoWatcher.
// So does one that misses its deadline of holdTimeout and 2 seconds.
// One whose connection ends before it answers fails with errWatcherDied.
func requestHold(socket string, request holdRequest) (*heldStart, error) {
	request.Kind = holdKind
	connection, reader, answer, err := exchange(socket, request, holdTimeout+requestWait)
	if err != nil {
		return nil, err
	}
	switch {
	case answer.Ending:
		connection.Close()
		return nil, errNoWatcher
	case answer.Refusal != "":
		connection.Close()
		return nil, &holdRefused{line: answer.Refusal, lines: answer.Lines}
	}
	return &heldStart{connection: connection, reader: reader, lines: answer.Lines}, nil
}

// watchHold keeps the hold held: it reads the connection until the watcher answers the release, or dies.
// A watcher whose connection ends without that answer has died and left the start frozen.
// The start's cgroup is then killed.
func watchHold(start matchedStart, held *heldStart) *activeHold {
	hold := &activeHold{start: start, held: held, answer: make(chan []string, 1)}
	go func() {
		var answer holdAnswer
		line, err := held.reader.ReadBytes('\n')
		if err == nil {
			err = json.Unmarshal(line, &answer)
		}
		if err != nil {
			_ = cgroup.Kill(start.entry.Cgroup)
		}
		hold.answer <- answer.Lines
		held.connection.Close()
	}()
	return hold
}

// release closes the write side of the hold's connection, waits for the watcher's answer and answers its lines.
func (hold *activeHold) release() []string {
	hold.released.Store(true)
	_ = hold.held.connection.CloseWrite()
	return <-hold.answer
}

// readRegistrations answers each start registered in registrations, in the order of the files' names.
func readRegistrations(registrations string) ([]matchedStart, error) {
	entries, err := os.ReadDir(registrations)
	if err != nil {
		return nil, fmt.Errorf("tenter: list the registration directory %s: %w", registrations, err)
	}
	var starts []matchedStart
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		file := filepath.Join(registrations, entry.Name())
		body, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("tenter: read the registration file %s: %w", file, err)
		}
		var registered registration
		if err := json.Unmarshal(body, &registered); err != nil {
			return nil, fmt.Errorf("tenter: decode the registration file %s: %w", file, err)
		}
		starts = append(starts, matchedStart{file: file, entry: registered})
	}
	return starts, nil
}

// matchStarts answers the starts registered in registrations that can write what a command run in dir reads.
// The caller holds the directory's lock shared.
// The matched paths are dir, the git directory and the common directory it lies in,
// and the redirect paths that the watcher of each start whose trees hold dir answers.
// A start matches when a matched path lies in one of its trees or under one of its write grants.
// It also matches when one of its trees or write grants lies at or below a gitlink path in dir's repository index.
// An index that cannot be read makes every start whose tree or write grant lies below the work tree match.
func matchStarts(registrations string, dir string) ([]matchedStart, error) {
	repository, err := tenter.LocateGitRepository(dir)
	if err != nil {
		return nil, fmt.Errorf("tenter: find the git repository of %s: %w", dir, err)
	}
	starts, err := readRegistrations(registrations)
	if err != nil {
		return nil, err
	}
	var gitDirs []string
	for _, gitDir := range []string{repository.GitDir, repository.CommonDir} {
		if gitDir != "" && !slices.Contains(gitDirs, gitDir) {
			gitDirs = append(gitDirs, gitDir)
		}
	}
	matchedPaths := append([]string{dir}, gitDirs...)
	for _, start := range starts {
		if !slices.ContainsFunc(start.entry.Trees, func(tree string) bool { return liesAtOrBeneathPath(dir, tree) }) {
			continue
		}
		// A watcher that answers no paths request is judged by its start's own match, or at its hold.
		if paths, err := requestRedirectPaths(start.entry.Socket); err == nil {
			matchedPaths = append(matchedPaths, paths...)
		}
	}
	var gitlinkPaths []string
	indexUnreadable := false
	if repository.WorkTree != "" {
		gitlinks, err := tenter.ReadGitIndexGitlinks(filepath.Join(repository.GitDir, "index"))
		if err != nil {
			indexUnreadable = true
		}
		for _, gitlink := range gitlinks {
			gitlinkPaths = append(gitlinkPaths, filepath.Join(repository.WorkTree, gitlink))
		}
	}
	var matched []matchedStart
	for _, start := range starts {
		roots := slices.Concat(start.entry.Trees, start.entry.Writes)
		covers := slices.ContainsFunc(matchedPaths, func(path string) bool {
			return slices.ContainsFunc(roots, func(root string) bool { return liesAtOrBeneathPath(path, root) })
		})
		leads := slices.ContainsFunc(roots, func(root string) bool {
			return slices.ContainsFunc(gitlinkPaths, func(gitlink string) bool { return liesAtOrBeneathPath(root, gitlink) }) ||
				(indexUnreadable && liesAtOrBeneathPath(root, repository.WorkTree))
		})
		if covers || leads {
			start.gitDirs = gitDirs
			matched = append(matched, start)
		}
	}
	return matched, nil
}

// lockRegistrations takes the shared lock of the registration directory's lock file.
// It answers nil for a directory that does not exist or holds no lock file, in which no start has registered.
func lockRegistrations(registrations string) (*os.File, error) {
	file, err := os.Open(filepath.Join(registrations, registrationLockName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tenter: open the lock of the registration directory %s: %w", registrations, err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_SH); err != nil {
		file.Close()
		return nil, fmt.Errorf("tenter: lock the registration directory %s: %w", registrations, err)
	}
	return file, nil
}

// judgeByRegistration judges a start whose watcher answers no hold by its registration file's lock.
// It tries a shared lock of the file every registrationPoll for up to registrationWait.
// A file gone, or removed by the time the lock is held, means the start ended and was checked: it answers nil.
// A file still there is an orphaned or unsettled start.
// A lock still held is a check that has not ended or a stopped process.
func judgeByRegistration(start matchedStart) error {
	file, err := os.Open(start.file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("tenter: open the registration file %s: %w", start.file, err)
	}
	defer file.Close()
	trees := strings.Join(start.entry.Trees, ", ")
	deadline := time.Now().Add(registrationWait)
	for {
		err := unix.Flock(int(file.Fd()), unix.LOCK_SH|unix.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return fmt.Errorf("tenter: lock the registration file %s: %w", start.file, err)
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("tenter: the registration file %s of the start with the trees %s is still locked after %s, "+
				"so the start's check has not ended or tenter %d or its watcher %d is stopped; "+
				"continue a stopped one with SIGCONT, or run the command again once that start has ended",
				start.file, trees, registrationWait, start.entry.TenterPid, start.entry.WatcherPid)
		}
		time.Sleep(registrationPoll)
	}
	if _, err := os.Stat(start.file); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("tenter: the start with the trees %s, registration file %s and cgroup %s is orphaned or unsettled; "+
		"check the trees, write 1 to %s, clear what keeps a task in it, such as a hung mount, when the start is unsettled, "+
		"and then, once %s shows it unpopulated, remove the registration file, its socket and the cgroup directory",
		trees, start.file, start.entry.Cgroup, filepath.Join(start.entry.Cgroup, "cgroup.kill"),
		filepath.Join(start.entry.Cgroup, "cgroup.events"))
}

// removeStartCgroup removes the start's cgroup directory dir, which holds no process once the start's watcher has ended.
// It answers the line of a directory it cannot remove.
func removeStartCgroup(dir string) []error {
	if err := cgroup.Remove(dir); err != nil {
		return []error{fmt.Errorf("tenter: remove the start's cgroup %s: %w", dir, err)}
	}
	return nil
}

// exitStatusOf answers the exit status of state, a process that has ended: its own, or 128 plus its signal's number.
func exitStatusOf(state *os.ProcessState) int {
	wait := state.Sys().(syscall.WaitStatus)
	if wait.Signaled() {
		return exitSignalBase + int(wait.Signal())
	}
	return wait.ExitStatus()
}

// commandIn answers the command that runs the program at path, with the command line command, in dir.
// It has the verb's environment and standard streams.
func commandIn(path string, command []string, dir string) *exec.Cmd {
	child := exec.Command(path)
	child.Args = command
	child.Dir = dir
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	return child
}

// runFreeze runs command in dir with every start that can write what it reads frozen and checked.
// It answers the exit status the verb takes.
// That is the command's, 127 or 126 for a command it cannot run, or 125 for a refusal, which runs no command.
// With no matching start it releases the registration directory's lock and runs the command directly.
// Otherwise it makes the command's cgroup below its own and asks for a hold on each matching start.
// It runs the command there once every start is held or passed over, and releases the holds when the command ends.
// The command starts in the cgroup as the freeze command role, which then execs it.
func runFreeze(dir string, command []string, at mountPoint) int {
	resolved, err := filepath.Abs(dir)
	if err == nil {
		resolved, err = filepath.EvalSymlinks(resolved)
	}
	if err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: resolve the directory %s: %w", dir, err))
	}
	program := command[0]
	if strings.Contains(program, "/") && !filepath.IsAbs(program) {
		program = filepath.Join(resolved, program)
	}
	path, err := lookUpProgram(program)
	if err != nil {
		return fail(at, programFailureStatus(err), fmt.Errorf("tenter: %w", err))
	}
	registrations := registrationDirectoryPath()
	lock, err := lockRegistrations(registrations)
	if err != nil {
		return fail(at, exitRefused, err)
	}
	var starts []matchedStart
	if lock != nil {
		defer lock.Close()
		if starts, err = matchStarts(registrations, resolved); err != nil {
			return fail(at, exitRefused, err)
		}
	}
	if len(starts) == 0 {
		// A start registering while the command runs then waits for no lock of the verb's.
		if lock != nil {
			lock.Close()
		}
		return runDirectly(path, command, resolved, at)
	}
	own, err := cgroup.OwnDirectory()
	if err != nil {
		return fail(at, exitRefused, freezeCgroupRefusal("find the verb's own cgroup", err))
	}
	random := make([]byte, 8)
	// crypto/rand's Read never fails.
	_, _ = rand.Read(random)
	commandCgroup := filepath.Join(own, "freeze-"+hex.EncodeToString(random))
	cgroupFile, err := cgroup.Create(commandCgroup)
	if err != nil {
		return fail(at, exitRefused, freezeCgroupRefusal("create the command's cgroup "+commandCgroup, err))
	}
	defer cgroupFile.Close()
	// A watcher that released the command's cgroup removed it; every other path leaves it to the verb.
	defer func() { _ = cgroup.Remove(commandCgroup) }()

	var holds []*activeHold
	releaseAll := func() {
		for _, hold := range holds {
			for _, line := range hold.release() {
				at.printLine(errors.New(line))
			}
		}
	}
	refuse := func(err error) int {
		releaseAll()
		return fail(at, exitRefused, err)
	}
	for _, start := range starts {
		held, err := requestHold(start.entry.Socket, holdRequest{Cgroup: commandCgroup, GitDirs: start.gitDirs})
		var refused *holdRefused
		switch {
		case err == nil:
			for _, line := range held.lines {
				at.printLine(errors.New(line))
			}
			holds = append(holds, watchHold(start, held))
		case errors.As(err, &refused):
			for _, line := range refused.lines {
				at.printLine(errors.New(line))
			}
			return refuse(refused)
		default:
			// A watcher that died after it froze the start leaves it frozen.
			if errors.Is(err, errWatcherDied) {
				_ = cgroup.Kill(start.entry.Cgroup)
			}
			if err := judgeByRegistration(start); err != nil {
				return refuse(err)
			}
		}
	}
	// Every start is held or passed over.
	lock.Close()

	// The role execs the command once it runs in the cgroup:
	// a failed start is then the cgroup's, and a failed exec the command's.
	// /proc/self/exe runs the image this process runs, even when its file has been replaced since the start.
	child := commandIn("/proc/self/exe", at.roleCommand(freezeCommandRole, append([]string{path}, command...)...), resolved)
	child.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(cgroupFile.Fd())}
	if err := child.Start(); err != nil {
		return refuse(freezeCgroupRefusal("start the command in the cgroup "+commandCgroup, err))
	}
	_ = child.Wait()
	status := exitStatusOf(child.ProcessState)
	// What the command left running ends here, so no process of it runs on after the release.
	_ = cgroup.Kill(commandCgroup)
	releaseAll()
	return status
}

// freezeCgroupRefusal answers the refusal of a verb that cannot make or use its command's cgroup.
func freezeCgroupRefusal(step string, err error) error {
	return fmt.Errorf("tenter: %s: %w; way forward: run the verb where its own cgroup is writable "+
		"and the host's seccomp profile allows clone3", step, err)
}

// runFreezeCommand runs the program at args[0] with the command line args[1:] in place of this process.
// The program keeps the process's environment, working directory and cgroup.
// It answers only when the exec fails, with the exec's line:
// 127 for a program or interpreter that does not exist, else 126.
func runFreezeCommand(args []string, at mountPoint) int {
	err := syscall.Exec(args[0], args[1:], os.Environ())
	return fail(at, programFailureStatus(err), fmt.Errorf("tenter: exec %s: %w", args[0], err))
}

// runDirectly runs the program at path with the command line command in dir, outside every start.
// It answers the command's exit status, or the status of a failure to run it.
func runDirectly(path string, command []string, dir string, at mountPoint) int {
	child := commandIn(path, command, dir)
	if err := child.Start(); err != nil {
		return fail(at, programFailureStatus(err), fmt.Errorf("tenter: %w", err))
	}
	_ = child.Wait()
	return exitStatusOf(child.ProcessState)
}

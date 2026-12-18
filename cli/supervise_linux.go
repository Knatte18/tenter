//go:build linux

// supervise_linux.go is the parent's side of a start.
// It starts the confined child in new user, mount, network and PID namespaces.
// A start that goes on without the namespaces layer keeps the child in the caller's own.
// It hands the child the paths to keep writable when it makes every other mount read-only.
// It also hands it the read-only paths and pins to mount, whether to mount a private /proc, and the checked policy.
// It tells it whether to mount a private devpts instance, and which directories the read-only watch holds.
// It hands it the plan of each private place, and adds each place's Landlock rule to the policy it hands.
// It then forwards signals to the child, follows the child's reports and exits as the child ends.
// While the child runs, the death of tenter's own parent counts as a SIGTERM to tenter.
// Under network.access proxy it serves the proxy meanwhile.
// Before the child starts it records the git places of the grants file's git_check trees.
// It ends the start when a host process replaces a read-only path or pin.
// It also ends it when a forbidden path appears.
// It ends it through a pidfd of the child that reaches the program's group without the namespaces layer too.
// Under a git_check entry it starts the child in a cgroup of the start's own, below tenter's own cgroup.
// It ends that start through the cgroup's kill.
// It times that start's termination grace itself, and kills the cgroup once the grace passes.
// It starts the git check's watcher before the child, and a finding during the start ends it.
// Once the start has ended it kills the cgroup and waits for the watcher.
// It then renames aside each forbidden path that exists, then what the git check finds changed.

package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/tenter"
)

// The descriptors the child inherits from its parent, the first above standard error.
const (
	// specDescriptor is the read end of the pipe the parent writes the child's spec to.
	specDescriptor = 3
	// statusDescriptor is the write end of the pipe the child reports on.
	statusDescriptor = 4
	// mountsDescriptor is the read end of the pipe the parent writes the child's mount plan to.
	mountsDescriptor = 5
	// listenerDescriptor is the child's end of the socket pair it passes the proxy's listener on.
	// The child inherits it under network.access proxy alone.
	listenerDescriptor = 6
)

// The reports the child writes on the status pipe, one line each.
const (
	// reportFailed opens the report of a failure before the program starts.
	// The exit status the child chose follows it, and then the line the parent prints.
	reportFailed = "failed"
	// reportStarted reports that the program has started.
	reportStarted = "started"
	// reportStopped reports that the program has stopped.
	reportStopped = "stopped"
)

// forwardedSignals are the signals the parent forwards to the child, which relays each to the program's group.
// SIGCHLD, SIGURG and SIGPIPE are left out: they reach the parent from its own child, Go's runtime and its sockets.
var forwardedSignals = []os.Signal{
	syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGUSR2,
	syscall.SIGWINCH, syscall.SIGCONT, syscall.SIGTSTP,
}

// continueInBackgroundSignal stands in for SIGCONT when tenter is continued without the terminal's foreground.
// The child continues the program's group on it without handing the group the foreground.
// It is a real-time signal above those the C library reserves, so no forwarded signal shares it.
const continueInBackgroundSignal = syscall.Signal(40)

// parentDeathSignal is the signal tenter has the kernel send it when the thread that started tenter exits.
// That thread can exit while its process lives on, so the signal alone does not say that the parent died.
// It is a real-time signal that is not forwarded, so no SIGTERM sent to tenter is taken for it.
const parentDeathSignal = syscall.Signal(41)

// endStartSignal is the signal that has a child without namespaces kill the program's process group.
// It is a real-time signal above parentDeathSignal, which no forwarded signal shares and the parent never forwards.
// The child subscribes to it once it has restricted itself, and Go's runtime drops it before then.
const endStartSignal = syscall.Signal(42)

// endStartWait is how long endStart waits for the child to exit before it sends SIGKILL through the pidfd.
const endStartWait = 2 * time.Second

// endStartPoll is the interval at which endStart looks for the child's exit and, without namespaces, signals it again.
const endStartPoll = 50 * time.Millisecond

// childSpec is what the parent hands the child: all the child needs to restrict itself and start the program.
type childSpec struct {
	// Rules are the Landlock rules the grants give.
	Rules []tenter.Rule
	// TCPFence is the Landlock TCP layer the network section asks for.
	TCPFence tenter.TCPFence
	// TCPConnectPorts are the ports the TCP layer still lets the program connect to: the proxy's, under a proxy.
	TCPConnectPorts []uint16
	// Environment is the program's whole environment, as NAME=value entries.
	Environment []string
	// Program is the path of the program the lookup on PATH found.
	Program string
	// Args is the program's command line, its name included.
	Args []string
	// Foreground reports whether tenter's standard input is a terminal whose foreground group is tenter's.
	// The child cannot see tenter's group from inside its PID namespace.
	Foreground bool
	// WithoutLandlock is set when the child restricts itself with the seccomp filter alone.
	WithoutLandlock bool
	// WithoutNamespaces is set for a child in no namespaces of its own.
	// Such a child kills what is left of the program's group when the program ends.
	WithoutNamespaces bool
	// TerminationGrace is how long the program may run on after SIGHUP, SIGINT or SIGTERM before its group is killed.
	TerminationGrace time.Duration
	// ParentTimesGrace is set when the parent times the termination grace and kills the start's cgroup once it passes.
	// The child then keeps no grace timer of its own until its parent has died.
	ParentTimesGrace bool
	// Filter is what the child's seccomp filter refuses beyond what every restriction's filter refuses.
	// A git_check start's refuses io_uring_setup.
	Filter landlock.Filter
}

// mountPlan is what the parent hands the child's first role to make in the program's mount namespace.
type mountPlan struct {
	// WithoutNamespaces is set for a child in no namespaces of its own, which sets up neither lo nor a mount.
	WithoutNamespaces bool
	// Clones are the paths the child keeps as writable as they were when it makes every other mount read-only, sorted.
	Clones []string
	// Listed maps each clone's path to what tenter found there when it was resolved.
	// An entry comes from a directory's listing, or from a rule naming the path outright with no listing covering it.
	// The child passes over a listed entry that is gone or holds another entry.
	// One named outright passes over only holding another entry, and refuses the start on being gone instead.
	Listed map[string][]fileEntry
	// Watched are the directories the read-only watch holds, each of which the child finds again once it has mounted.
	Watched []watchedDirectory
	// PrivateProc is set when the child mounts a new proc instance of its PID namespace over /proc.
	PrivateProc bool
	// Pins are the paths the child binds over themselves, outermost first.
	Pins []string
	// ReadOnly are the paths the child mounts read-only with every mount beneath them, outermost first.
	ReadOnly []string
	// SkippedByType are the paths type: file entries skipped, which the child refuses as regular files by then.
	SkippedByType []tenter.SkippedReadOnlyPath
	// PrivateDevpts is set when the child mounts a new devpts instance on /dev/pts and binds its ptmx over /dev/ptmx.
	PrivateDevpts bool
	// Private are the private places the child mounts, outermost first, each with its binds, directories and links.
	Private []grants.PrivateMount
}

// fileEntry is which file a path named, whether it was a directory, and whether that was read from a listing.
type fileEntry struct {
	Dir bool
	// Listed marks an entry read from a directory's listing.
	// Such an entry is passed over once it is gone or holds another entry, rather than refusing the start.
	// A path named outright passes over only the latter.
	Listed   bool
	Identity tenter.FileIdentity
}

// isAs reports whether found, the entry at a path, is listed, the one read there: of the same kind,
// and the same file where listed names one.
func (found fileEntry) isAs(listed fileEntry) bool {
	return found.Dir == listed.Dir && (listed.Identity == tenter.FileIdentity{} || found.Identity == listed.Identity)
}

// watchedDirectory is a directory the read-only watch holds: its path, and the file it was when the watch was added.
type watchedDirectory struct {
	Path     string
	Identity tenter.FileIdentity
}

// mountPlanOf answers the mount plan of plan: its pins, the paths of its mounts and the paths it skipped by type.
func mountPlanOf(plan tenter.ReadOnlyPlan) mountPlan {
	readOnly := make([]string, 0, len(plan.Mounts))
	for _, mount := range plan.Mounts {
		readOnly = append(readOnly, mount.Path)
	}
	return mountPlan{Pins: plan.Pins, ReadOnly: readOnly, SkippedByType: plan.SkippedByType}
}

// clonedGrantPaths answers the paths the child keeps writable, sorted.
// Each is the path of one of rules that grants a right to change the filesystem, a directory or a regular file.
// A path beneath another of them is left out.
// A write to a device, fifo or socket is no write to its mount, so a rule on one needs no clone.
// A path that cannot be read fails, naming the rule's source.
// A link now in the place of a NoLinks or Listed rule's path is left out, for the rule's open to meet.
// A Listed rule's path that is gone is left out as well.
func clonedGrantPaths(rules []tenter.Rule) ([]string, error) {
	var paths []string
	for _, rule := range rules {
		if rule.Access&landlock.AccessModifying == 0 {
			continue
		}
		stat := os.Stat
		if rule.NoLinks || rule.Listed {
			stat = os.Lstat
		}
		info, err := stat(rule.Path)
		if rule.Listed && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("tenter: find the type of %s, the path of the grant %s: %w", rule.Path, rule.Source, err)
		}
		if info.IsDir() || info.Mode().IsRegular() {
			paths = append(paths, rule.Path)
		}
	}
	slices.Sort(paths)
	var outermost []string
	for _, path := range paths {
		beneath := func(outer string) bool { return path == outer || strings.HasPrefix(path, outer+"/") }
		// A path sorts after every path above it.
		if !slices.ContainsFunc(outermost, beneath) {
			outermost = append(outermost, path)
		}
	}
	return outermost, nil
}

// listedEntries answers what tenter found at each modifying rule's path when it resolved the grant.
// An entry is a Listed (except-child) rule's own entry, or an outright-named rule's own identity.
// An outright-named entry applies only where no Listed rule also covers its path.
// A path both an outright-named rule and a Listed rule cover is left out.
// The outright rule grants whatever stands there regardless.
func listedEntries(rules []tenter.Rule) map[string][]fileEntry {
	listed := map[string][]fileEntry{}
	named := map[string]fileEntry{}
	for _, rule := range rules {
		switch {
		case rule.Access&landlock.AccessModifying == 0:
		case rule.Listed:
			listed[rule.Path] = append(listed[rule.Path], fileEntry{Dir: rule.Dir, Listed: true, Identity: rule.Identity})
		default:
			named[rule.Path] = fileEntry{Dir: rule.Dir, Identity: rule.Identity}
		}
	}
	for path, entry := range named {
		if _, shared := listed[path]; shared {
			delete(listed, path)
			continue
		}
		listed[path] = []fileEntry{entry}
	}
	return listed
}

// privatePlaceRules answers the Landlock rule of each place of private on its tmpfs root, with the place's access.
// Landlock applies a rule beneath its path across mount points, so the rule also reaches every bind in the place.
func privatePlaceRules(private []grants.PrivateMount) []tenter.Rule {
	rules := make([]tenter.Rule, 0, len(private))
	for _, place := range private {
		rules = append(rules, tenter.Rule{
			Path: place.Path, Access: place.Access, Source: "the private place " + place.Path, Dir: true, NoLinks: true,
		})
	}
	return rules
}

// checkWorkingDirectoryInPrivatePlaces refuses a working directory in the tmpfs of a place of private beneath no bind.
// The program would find nothing there of the directory it was started in.
func checkWorkingDirectoryInPrivatePlaces(private []grants.PrivateMount) error {
	workDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("tenter: find the working directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		return fmt.Errorf("tenter: resolve the working directory %s: %w", workDir, err)
	}
	if place, alone := grants.LiesInPrivatePlaceAlone(resolved, private); alone {
		return fmt.Errorf("tenter: the working directory %s lies in the private place %s beneath no grant, "+
			"so the program would start where nothing of it is; "+
			"way forward: start in a directory a grant beneath the place names, or outside the place", workDir, place)
	}
	return nil
}

// rulesReachDevpts reports whether one of rules reaches /dev/pts.
// A rule reaches it when its path lies at, beneath or above /dev/pts with read-file, write-file or device ioctl rights.
// A rule on /dev/pts/ptmx does not.
func rulesReachDevpts(rules []tenter.Rule) (bool, error) {
	for _, rule := range rules {
		reaches, err := grants.ReachesDevpts(rule.Path, rule.Access)
		if err != nil || reaches {
			return reaches, err
		}
	}
	return false, nil
}

// childExit is how the child ended: its state, or the error the wait for it answered.
type childExit struct {
	state *os.ProcessState
	err   error
}

// startedChild is how the start of the child went, as startAndWait reports it.
// At most one of startErr and pidfdErr is set; with neither, pidfd is a pidfd of the running child.
type startedChild struct {
	// startErr is the error of the start itself.
	startErr error
	// pidfdErr is the refusal of the pidfd open that followed a successful start; the child was killed and reaped.
	pidfdErr error
	// pidfd is a pidfd of the child, which the receiver closes.
	pidfd int
}

// pidfdOpenRefusal answers the error of a failed pidfd open of the confined child.
// It adds a way forward where errno has one.
func pidfdOpenRefusal(err error) error {
	refusal := fmt.Errorf("tenter: open a pidfd of the confined child: %w", err)
	switch {
	case errors.Is(err, unix.EMFILE):
		return fmt.Errorf("%w; way forward: raise the process's limit on open files", refusal)
	// A kernel before 5.3 answers ENOSYS, and a container's seccomp profile EPERM.
	case errors.Is(err, unix.ENOSYS), errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w; way forward: run tenter where the kernel allows pidfd_open", refusal)
	}
	return refusal
}

func init() {
	realConfinement.inotifyAddWatch = unix.InotifyAddWatch
	realConfinement.startGitWatcher = startGitWatcher
}

// gitWatcher is tenter's end of a running git watcher process.
// A test builds one with every field but findings and lines set.
type gitWatcher struct {
	// reports carries what the watcher reports, and closes once the watcher's channel closes.
	reports <-chan gitWatchReport
	// stop tells the watcher that the program has ended.
	stop func()
	// kill ends the watcher with SIGKILL.
	kill func()
	// stopWait is the most finish waits for the watcher to end after stop.
	stopWait time.Duration
	// entries are the names of the git_check entries, for the lines.
	entries []string
	// pid is the watcher process's pid, which the start's registration records, or 0 for a watcher that is no process.
	pid int
	// lastStop asks the watcher whether it may end; a nil lastStop has finish kill a watcher that outlasts stopWait.
	lastStop func()
	// record is the latest encoded record the watcher handed, or nil while it handed none.
	record []byte
	// live counts the holds the watcher reported accepted and not yet released.
	live int
	// passedOver are the paths the watcher's re-record passed over.
	passedOver []string
	// findings are the findings received so far.
	findings []tenter.GitFinding
	// lines are the lines received so far, and the stopped-watch line where the watcher was found stopped.
	lines []error
}

// keep adds what report carries to the findings and lines received so far.
// It keeps the latest record the watcher handed and counts the live holds from the held and released reports.
// It also gathers the paths the watcher passed over.
func (watcher *gitWatcher) keep(report gitWatchReport) {
	watcher.findings = append(watcher.findings, report.findings...)
	if report.line != nil {
		watcher.lines = append(watcher.lines, report.line)
	}
	if report.held {
		watcher.live++
	}
	if report.released && watcher.live > 0 {
		watcher.live--
	}
	if report.record != nil {
		watcher.record = report.record
	}
	watcher.passedOver = append(watcher.passedOver, report.passedOver...)
}

// finish tells the watcher to stop, and receives its last reports until its channel closes.
// The wait of stopWait counts only time in which no hold is live.
// It stops on a report of a hold and goes on after the last release.
// When it has passed, finish sends the watcher a last stop, which it answers by ending or by saying that a hold is live.
// A watcher that says so is waited for as above.
// A watcher that answers the last stop neither by ending nor by an answer within stopWait is killed.
// So is one that outlasts the wait where lastStop is nil; finish then keeps the line of a stopped watch.
// It answers every line and every finding received, in the order received.
func (watcher *gitWatcher) finish() ([]error, []tenter.GitFinding) {
	watcher.stop()
	remaining := watcher.stopWait
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	counting, countingSince := true, time.Now()
	asked := false
	// follow stops the count while a hold is live and goes on with it once none is.
	follow := func() {
		switch {
		case counting && !asked && watcher.live > 0:
			counting = false
			timer.Stop()
			remaining -= time.Since(countingSince)
		case !counting && !asked && watcher.live == 0:
			counting, countingSince = true, time.Now()
			timer.Reset(remaining)
		}
	}
	follow()
	for open := true; open; {
		select {
		case report, received := <-watcher.reports:
			if !received {
				open = false
				break
			}
			watcher.keep(report)
			if asked && report.stopAnswer == stopAnswerHeld {
				timer.Stop()
				asked, counting, remaining = false, false, watcher.stopWait
			}
			follow()
		case <-timer.C:
			if asked || watcher.lastStop == nil {
				watcher.kill()
				watcher.lines = append(watcher.lines, gitWatchStoppedLine(watcher.entries))
				open = false
				break
			}
			asked, counting = true, false
			watcher.lastStop()
			timer.Reset(watcher.stopWait)
		}
	}
	return watcher.lines, watcher.findings
}

// startCgroup is the cgroup a git_check start runs its program in, below tenter's own cgroup.
type startCgroup struct {
	// dir is the cgroup's directory.
	dir string
	// file is the directory opened, which the start of the child hands clone3.
	file *os.File
}

// createStartCgroup creates the cgroup tenter-<16 random hex digits> below parent, tenter's own cgroup's directory.
// A cgroup that cannot be created refuses the start, naming its path and the way forward.
func createStartCgroup(parent string) (*startCgroup, error) {
	random := make([]byte, 8)
	// crypto/rand's Read never fails.
	_, _ = rand.Read(random)
	dir := filepath.Join(parent, "tenter-"+hex.EncodeToString(random))
	file, err := cgroup.Create(dir)
	if err != nil {
		return nil, cgroupRefusal("create the start's cgroup "+dir, err)
	}
	return &startCgroup{dir: dir, file: file}, nil
}

// settleStartCgroup kills the start's cgroup at dir and waits for it to hold no process.
// It answers the line of a cgroup still holding a process, which stays.
// The directory stays too, for a hold on a start whose program has ended; removeStartCgroup removes it.
func settleStartCgroup(dir string) []error {
	if err := cgroup.Kill(dir); err != nil {
		return []error{fmt.Errorf("tenter: the start is unsettled, since the kill of its cgroup %s failed: %w; "+
			"a process of the program may still run, so the cgroup stays; "+
			"run no git in the git_check trees until it holds no process", dir, err)}
	}
	return nil
}

// registrationOf answers the registration of start, whose cgroup is the directory cgroupDir.
// The watcher's pid is watcherPid.
// The socket sits beside the registration file and takes the cgroup's base name.
func registrationOf(start preparedStart, cgroupDir string, watcherPid int) registration {
	entry := registration{
		Cgroup:     cgroupDir,
		Socket:     filepath.Join(start.registrations, filepath.Base(cgroupDir)+".sock"),
		TenterPid:  os.Getpid(),
		WatcherPid: watcherPid,
	}
	for _, tree := range start.gitCheck {
		entry.Trees = append(entry.Trees, tree.Path)
	}
	write := tenter.GrantAccess([]string{"write"})
	for _, grant := range start.resolved {
		if grant.Access&write == write {
			entry.Writes = append(entry.Writes, grant.Path)
		}
	}
	return entry
}

// temporaryDirectoryVariable names the variable through which a nested start gives the program its private /tmp.
const temporaryDirectoryVariable = "TMPDIR"

// nestedPrivateTmpLine answers the line of a nested start that made dir for the private /tmp.
func nestedPrivateTmpLine(dir string) error {
	return fmt.Errorf("tenter: this start mounts nothing of its own, so private.tmp is the directory %s, "+
		"which it made, names in %s and removes once its program has ended", dir, temporaryDirectoryVariable)
}

// removeTemporaryDirectory removes dir and everything in it.
// A directory beneath it that the program left without write or search permission is made 0700 first.
func removeTemporaryDirectory(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	// The walk visits a directory before it lists it, so each listing follows the change of mode.
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// startConfined starts program, with the command line command, as start prepared it.
// It answers the exit status tenter takes, with the error to print when the start failed.
// A failure of the proxy that leaves the run going is printed at the mount point.
// A nested start serves no proxy: its program reaches the outer start's.
// A nested start under private.tmp makes a new directory with mode 0700 under /tmp as the outer start shows it.
// It adds one rule on it with the place's access, sets TMPDIR to it whatever env keeps or sets, and prints one line.
// It removes the directory once the child has ended, and prints a line when the removal fails.
// A nested tenter that is killed with SIGKILL leaves the directory in place.
// With namespaces and Landlock it has the child mount a private devpts instance when a rule reaches /dev/pts.
// With namespaces it has the child mount start's private places, and with Landlock adds each place's rule to spec.
// It refuses a working directory in a private place beneath no bind.
// A refusal before the child starts renames aside each of start's forbidden paths that exists, with a line for each.
func startConfined(
	start preparedStart, program string, command []string, steps confinement, at mountPoint,
) (int, error) {
	network := start.policy.Network
	spec := childSpec{
		Rules:             start.rules,
		TCPFence:          network.TCPFence(),
		TCPConnectPorts:   network.TCPConnectPorts(),
		Environment:       tenter.ProgramEnvironment(os.Environ(), start.policy.Env, network),
		Program:           program,
		Args:              command,
		Foreground:        holdsTerminalForeground(),
		WithoutLandlock:   start.withoutLandlock,
		WithoutNamespaces: start.withoutNamespaces,
		TerminationGrace:  steps.terminationGrace,
		ParentTimesGrace:  len(start.gitCheck) > 0,
		Filter:            landlock.Filter{RefuseIOURingSetup: len(start.gitCheck) > 0},
	}
	var proxy *proxyPlan
	if network.Proxy != nil && !start.nested {
		proxy = newProxyPlan(*network.Proxy, start, at)
	}
	mounts := mountPlanOf(start.readOnly)
	mounts.WithoutNamespaces = start.withoutNamespaces
	mounts.PrivateProc = !start.withoutPrivateProc
	refuse := func(err error) (int, error) {
		printForbiddenRenames(start.readOnly.Forbidden, at)
		return exitRefused, err
	}
	isPrivateTmp := func(place grants.PrivatePlace) bool { return place.Name == grants.PrivateTmp }
	if tmp := slices.IndexFunc(start.private, isPrivateTmp); start.nested && tmp >= 0 {
		place := start.private[tmp]
		dir, err := os.MkdirTemp(place.Path, "tenter-")
		if err != nil {
			return refuse(fmt.Errorf("tenter: make the directory this nested start gives its program for private.tmp "+
				"under %s: %w", place.Path, err))
		}
		defer func() {
			if err := removeTemporaryDirectory(dir); err != nil {
				at.printLine(fmt.Errorf("tenter: remove %s, the directory this nested start made for private.tmp: %w", dir, err))
			}
		}()
		at.printLine(nestedPrivateTmpLine(dir))
		madePlace := grants.PrivateMount{Name: place.Name, Path: dir, Access: place.Access}
		spec.Rules = append(slices.Clone(spec.Rules), privatePlaceRules([]grants.PrivateMount{madePlace})...)
		spec.Environment = append(slices.DeleteFunc(spec.Environment, func(entry string) bool {
			return strings.HasPrefix(entry, temporaryDirectoryVariable+"=")
		}), temporaryDirectoryVariable+"="+dir)
	}
	if !start.withoutNamespaces {
		clones, err := clonedGrantPaths(start.rules)
		if err != nil {
			return refuse(err)
		}
		mounts.Clones = clones
		mounts.Listed = listedEntries(start.rules)
		// Without Landlock the program reaches every pseudo-terminal of the user, as it reaches every other file.
		if !start.withoutLandlock {
			if mounts.PrivateDevpts, err = rulesReachDevpts(start.rules); err != nil {
				return refuse(err)
			}
		}
		// The program starts from this working directory, so a relative path of its own is named from there.
		// The joined path is not cleaned, since a `..` after a link leads from the link's target.
		located := program
		if !filepath.IsAbs(located) {
			directory, err := os.Getwd()
			if err != nil {
				return refuse(fmt.Errorf("tenter: find the working directory: %w", err))
			}
			located = directory + "/" + located
		}
		named := append(slices.Clone(start.named), located)
		mounts.Private, err = grants.PlanPrivateMounts(
			start.private, start.resolved, start.readOnly.Mounts, start.readable, named)
		if err != nil {
			return refuse(err)
		}
		if err := checkWorkingDirectoryInPrivatePlaces(mounts.Private); err != nil {
			return refuse(err)
		}
		// The place rules join the restriction alone: no clone, mount or check above reads them.
		if !start.withoutLandlock {
			spec.Rules = append(slices.Clone(spec.Rules), privatePlaceRules(mounts.Private)...)
		}
	}
	return superviseChild(spec, start, mounts, proxy, steps, at)
}

// superviseChild starts the running binary again as the confined child, through steps' start, and hands it spec.
// Before the start it records the git places of start's git_check trees.
// It arms a watch on each path the git check judges.
// A record that fails, and a watch refused at an inotify limit, answer exitRefused.
// It then watches the directories of start's read-only mounts and pins, and those of its watched forbidden paths.
// A watch the kernel refuses answers exitRefused.
// So does a change made to those paths between their resolution and the watch, before any child starts.
// It hands the child the watched directories in mounts.
// A refusal before the child starts renames aside each of start's forbidden paths that exists, with a line for each.
// With a git_check tree it creates the start's cgroup below start's cgroup parent, in which the child starts.
// A cgroup that cannot be created answers exitRefused.
// It then starts the git check's watcher through steps before the child, handing it the record and the cgroup.
// A watcher that fails to start answers exitRefused.
// It then registers the start in start's registration directory, before the child starts.
// A registration that fails ends the watcher, removes the cgroup and answers exitRefused.
// The registration's lock is held through the check after the start.
// The registration is then removed, unless the start is unsettled, in which case the file stays.
// Once the start has ended, however it ended, it kills the cgroup and waits up to cgroup.KillWait for it to empty.
// A cgroup still holding a process then leaves the start unsettled with a line, and stays.
// It then has the watcher stop and receives its last reports, waiting for it as gitWatcher.finish does.
// Once the watcher has ended, an emptied cgroup is removed.
// It then renames aside each of start's forbidden paths that exists.
// It then checks the git_check trees against their record, renaming aside what the program wrote or changed.
// The record is the latest one the watcher handed, else the snapshot.
// The check passes over a path at or below a name the watcher renamed to, and each path its re-record passed over.
// A path renamed aside, a watcher line or the cgroup's line makes the answer exitRefused.
// So does a path it cannot check or rename.
// The lines run: the forbidden paths', the cgroup's and the watcher's.
// The git check's lines for the watcher's findings follow, and then its own.
// The last of them is the error it answers, and the others are printed at at.
// Otherwise it answers as superviseWatchedChild does.
// With proxy, it writes the start event once the start is registered, before the child starts.
// It writes the end event, with the status it answers, once every check after the start has settled that status.
func superviseChild(
	spec childSpec, start preparedStart, mounts mountPlan, proxy *proxyPlan, steps confinement, at mountPoint,
) (status int, err error) {
	var gitRecord *tenter.GitRecord
	var events *os.File
	refuse := func(err error) (int, error) {
		printForbiddenRenames(start.readOnly.Forbidden, at)
		return exitRefused, err
	}
	if len(start.gitCheck) > 0 {
		descriptor, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
		if err != nil {
			return refuse(watchRefusal("open an inotify instance for the git check's watch", err))
		}
		events = os.NewFile(uintptr(descriptor), "git check events")
		defer events.Close()
		addWatch := gitAddWatch(descriptor, steps.inotifyAddWatch)
		gitRecord, err = tenter.SnapshotGitPlaces(start.gitCheck, start.resolved, start.readOnly.Mounts, addWatch)
		if err != nil {
			return refuse(err)
		}
	}
	watch, err := watchReadOnlyPaths(start.readOnly)
	if err != nil {
		return refuse(err)
	}
	defer watch.close()
	mounts.Watched = watch.watchedDirectories()
	if changed := changesBeforeTheWatch(start.readOnly); len(changed) > 0 {
		for _, line := range changed[:len(changed)-1] {
			at.printLine(line)
		}
		return exitRefused, changed[len(changed)-1]
	}
	var group *startCgroup
	var watcher *gitWatcher
	var registered *registeredStart
	if events != nil {
		if group, err = createStartCgroup(start.cgroupParent); err != nil {
			return refuse(err)
		}
		defer group.file.Close()
		appearing := slices.DeleteFunc(slices.Clone(start.readOnly.Forbidden), func(element tenter.ForbiddenPath) bool {
			return !element.Watched
		})
		if watcher, err = steps.startGitWatcher(at, gitRecord, appearing, group.dir, events); err != nil {
			// No process has started in the cgroup.
			_ = cgroup.Remove(group.dir)
			return refuse(fmt.Errorf("tenter: start the git check's watcher: %s", strings.TrimPrefix(err.Error(), "tenter: ")))
		}
		if registered, err = registerStart(start.registrations, registrationOf(start, group.dir, watcher.pid)); err != nil {
			watcher.kill()
			// No process has started in the cgroup.
			_ = cgroup.Remove(group.dir)
			return refuse(err)
		}
	}
	if proxy != nil {
		// A start event that cannot be written leaves the writer failed, which ends the start once the child has started.
		_ = proxy.events.Start(tenter.NetworkAccessProxy, proxy.policy.Untrusted.Mode, proxy.policy.Untrusted.Ports)
		// tenter exits with its status whether or not the event records it.
		defer func() { _ = proxy.events.End(status) }()
	}
	status, err = superviseWatchedChild(spec, watch, watcher, group, mounts, proxy, steps, at)
	// Every process of the start ends here: the cgroup's kill ends a git_check start's, a PID namespace's end the rest.
	var settled []error
	if group != nil {
		settled = settleStartCgroup(group.dir)
	}
	var lines []error
	var handed []string
	var watcherFindings []tenter.GitFinding
	checked := gitRecord
	if watcher != nil {
		lines, watcherFindings = watcher.finish()
		for _, found := range watcherFindings {
			if found.Aside != "" {
				handed = append(handed, found.Aside)
			}
		}
		handed = append(handed, watcher.passedOver...)
		if watcher.record != nil {
			latest := new(tenter.GitRecord)
			if err := latest.UnmarshalBinary(watcher.record); err != nil {
				lines = append(lines, fmt.Errorf("tenter: decode the record the git check's watcher handed: %w", err))
			} else {
				checked = latest
			}
		}
	}
	// The watcher has ended, so no hold meets the cgroup any more.
	var removed []error
	if group != nil && len(settled) == 0 {
		removed = removeStartCgroup(group.dir)
	}
	lines = append(slices.Concat(renameForbiddenAside(start.readOnly.Forbidden), settled, removed), lines...)
	lines = append(lines, gitCheckLines(watcherFindings)...)
	if checked != nil {
		lines = append(lines, gitCheckLines(tenter.CheckGitPlaces(checked, handed, renameAsideBeneath))...)
	}
	if registered != nil {
		if err := registered.release(len(settled) == 0); err != nil {
			lines = append(lines, err)
		}
	}
	if len(lines) == 0 {
		return status, err
	}
	if err != nil {
		at.printLine(err)
	}
	for _, line := range lines[:len(lines)-1] {
		at.printLine(line)
	}
	return exitRefused, lines[len(lines)-1]
}

// superviseWatchedChild starts the running binary again as the confined child under watch, and hands it spec.
// The child's command line reaches its role through at's path.
// It hands the child mounts, the plan of the start's pins and mounts, to make before the child restricts itself.
// With proxy, it receives the proxy's listener from the child.
// It serves the listener through steps' proxy network until the child exits.
// Once the program has started, it forwards each forwarded signal to the child until the child exits.
// While the child runs, the death of tenter's own parent counts as a SIGTERM to tenter, which it forwards too.
// Unless mounts is without namespaces the child starts in new ones and dies by SIGKILL with tenter;
// without, it leads a process group and gets SIGTERM when tenter dies, so it can end the program's group.
// With group, the child starts inside that cgroup through clone3, and every end of the start kills the cgroup.
// tenter then times the termination grace from the first ending signal it relays, and kills the cgroup once it passes.
// A refused start answers exitRefused.
// With group its line names the cgroup and the way forward.
// Otherwise, with namespaces, its line names the settings by which the kernel or a security module refuses them.
// A failure the child reports answers the status the child chose, with the child's line.
// A host process that replaces a read-only path or pin ends the start and answers exitRefused, naming the path.
// So does a forbidden path that appears, naming the path and the entries that forbid it.
// Without group it ends the start through a pidfd of the child, which it opens once the child has started.
// A pidfd that cannot be opened kills the child and answers exitRefused with the open's line, as no refused namespace.
// The watcher's channel closing before the child exits ends the start, and the watcher's reports are kept on it.
// Once the proxy serves, an event it cannot write ends the start, the start event included.
// After the proxy has stopped, the start then answers exitRefused with that write's line;
// the error the start would answer otherwise is printed at at first.
// Otherwise it answers the child's exit status, or 128 plus the number of the signal that ended the child.
func superviseWatchedChild(
	spec childSpec, watch *replaceWatch, watcher *gitWatcher, group *startCgroup, mounts mountPlan, proxy *proxyPlan,
	steps confinement, at mountPoint,
) (int, error) {
	namespaces := !mounts.WithoutNamespaces
	channels, err := openChildChannels(proxy != nil)
	if err != nil {
		return exitRefused, err
	}
	// /proc/self/exe runs the image this process runs, even when its file has been replaced since the start.
	child := exec.Command("/proc/self/exe")
	child.Args = at.roleCommand(childRole)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	child.ExtraFiles = channels.childEnds
	// A namespace's init ignores SIGTERM until it installs a handler, so only a child without namespaces takes it.
	child.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM, Setpgid: true}
	if namespaces {
		child.SysProcAttr = approval.NamespaceAttributes()
	}
	if group != nil {
		// The child is born inside the cgroup, so no process of the program ever lives outside it.
		child.SysProcAttr.UseCgroupFD = true
		child.SysProcAttr.CgroupFD = int(group.file.Fd())
	}
	if proxy != nil {
		child.Args = append(child.Args, strconv.Itoa(proxy.policy.Port))
	}

	signals := make(chan os.Signal, len(forwardedSignals)+1)
	signal.Notify(signals, append([]os.Signal{parentDeathSignal}, forwardedSignals...)...)
	defer signal.Stop(signals)
	started := make(chan startedChild)
	exited := make(chan childExit, 1)
	go startAndWait(child, steps.startChild, started, exited)
	begun := <-started
	channels.closeChildEnds()
	if begun.startErr != nil || begun.pidfdErr != nil {
		channels.closeParentEnds()
		if proxy != nil {
			stopProxy(nil, proxy)
		}
		if begun.pidfdErr != nil {
			return exitRefused, begun.pidfdErr
		}
		if group != nil {
			return exitRefused, cgroupRefusal("start the confined child in the cgroup "+group.dir, begun.startErr)
		}
		if !namespaces {
			return exitRefused, fmt.Errorf("tenter: start the confined child: %w", begun.startErr)
		}
		return exitRefused, namespaceRefusal("start the confined child in new user, mount, network and PID namespaces",
			begun.startErr, userNamespace, mountNamespace, networkNamespace, pidNamespace)
	}
	defer unix.Close(begun.pidfd)
	ending := startEnding{end: func() { endStartThrough(child.Process, begun.pidfd, namespaces) }}
	if group != nil {
		ending = startEnding{
			// The kill's wait runs on, and the cgroup's kill once the child has exited settles the start.
			end:        func() { endStartThroughCgroup(group.dir, child.Process, begun.pidfd, namespaces) },
			timesGrace: true,
			grace:      spec.TerminationGrace,
		}
	}
	if spec.Foreground {
		// The program's group holds the terminal's foreground from its start.
		// tenter, in a background group then, takes the foreground back and writes its line without being stopped.
		signal.Ignore(syscall.SIGTTOU)
	}
	// A child that ends before it reads the mount plan or the spec reports its own end,
	// so a failed write needs no report of its own.
	_ = json.NewEncoder(channels.mounts).Encode(mounts)
	channels.mounts.Close()
	_ = json.NewEncoder(channels.spec).Encode(spec)
	channels.spec.Close()
	var server *tenter.ProxyServer
	if proxy != nil {
		if server, err = serveProxy(channels.listener, proxy, steps.proxyNetwork); err != nil {
			// The child holds no proxy to serve its program, so it never starts the program.
			_ = child.Process.Kill()
			<-exited
			channels.status.Close()
			stopProxy(nil, proxy)
			return exitRefused, err
		}
	}
	var eventsLost <-chan struct{}
	if proxy != nil {
		eventsLost = proxy.events.Lost()
	}
	status, err := relayUntilChildExits(
		child.Process, ending, spec.Foreground, readReports(channels.status), signals, watch, watcher, eventsLost, exited)
	if proxy == nil {
		return status, err
	}
	stopProxy(server, proxy)
	if failure := proxy.events.Failure(); failure != nil {
		if err != nil {
			at.printLine(err)
		}
		return exitRefused, fmt.Errorf("%w; the start is ended, since the proxy records no event after one it cannot write",
			failure)
	}
	return status, err
}

// childChannels are the pipes, and under network.access proxy the socket pair, that the parent shares with the child.
type childChannels struct {
	// spec is the write end of the pipe the parent writes the child's spec to.
	spec *os.File
	// status is the read end of the pipe the child reports on.
	status *os.File
	// mounts is the write end of the pipe the parent writes the child's mount plan to.
	mounts *os.File
	// listener is the parent's end of the socket pair the child passes the proxy's listener on, or nil without a proxy.
	listener *os.File
	// childEnds are the child's ends, which it inherits from specDescriptor on, in that order.
	childEnds []*os.File
}

// openChildChannels opens the pipes the parent shares with the child, and the socket pair as well when withProxy holds.
func openChildChannels(withProxy bool) (childChannels, error) {
	specReader, specWriter, err := os.Pipe()
	if err != nil {
		return childChannels{}, fmt.Errorf("tenter: make the pipe to the confined child: %w", err)
	}
	statusReader, statusWriter, err := os.Pipe()
	if err != nil {
		specReader.Close()
		specWriter.Close()
		return childChannels{}, fmt.Errorf("tenter: make the pipe from the confined child: %w", err)
	}
	mountsReader, mountsWriter, err := os.Pipe()
	if err != nil {
		for _, end := range []*os.File{specReader, specWriter, statusReader, statusWriter} {
			end.Close()
		}
		return childChannels{}, fmt.Errorf("tenter: make the mounts pipe to the confined child: %w", err)
	}
	channels := childChannels{
		spec: specWriter, status: statusReader, mounts: mountsWriter,
		childEnds: []*os.File{specReader, statusWriter, mountsReader},
	}
	if !withProxy {
		return channels, nil
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		channels.closeChildEnds()
		channels.closeParentEnds()
		return childChannels{}, fmt.Errorf("tenter: make the socket pair to the confined child: %w", err)
	}
	channels.listener = os.NewFile(uintptr(pair[0]), "proxy listener socket")
	channels.childEnds = append(channels.childEnds, os.NewFile(uintptr(pair[1]), "child's proxy listener socket"))
	return channels, nil
}

// closeChildEnds closes the parent's copies of the child's ends,
// so each of the parent's ends sees the child's end close once the child has closed its own.
func (channels childChannels) closeChildEnds() {
	for _, end := range channels.childEnds {
		end.Close()
	}
}

// closeParentEnds closes the parent's ends.
func (channels childChannels) closeParentEnds() {
	channels.spec.Close()
	channels.status.Close()
	channels.mounts.Close()
	if channels.listener != nil {
		channels.listener.Close()
	}
}

// startingParent is the pid of tenter's parent when tenter started.
var startingParent = os.Getppid()

// signalOnParentDeath has the kernel send tenter parentDeathSignal when the thread that started tenter exits.
// The setting belongs to the calling thread, and holds until that thread exits or clears it.
// A parent that died before the call left tenter with another parent, and tenter then sends itself SIGTERM.
func signalOnParentDeath() {
	// The call refuses only a signal number outside the valid range.
	_ = unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(parentDeathSignal), 0, 0, 0)
	if os.Getppid() != startingParent {
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}
}

// parentDied reports whether tenter's parent has died, as asked on a parentDeathSignal.
// A parent outside tenter's PID namespace reads as pid 0 before and after its death, so it counts as dead.
func parentDied() bool {
	return startingParent == 0 || os.Getppid() != startingParent
}

// startAndWait starts child with start and sends the start's outcome on started.
// Once the child has started it opens a pidfd of it, before the wait below can reap it, and sends the pidfd.
// A pidfd that cannot be opened has the child killed and reaped, and the open's refusal sent in its place.
// It then waits for the child and sends how it ended on exited.
// The kernel sends the child's death signal when the thread that started the child exits.
// The goroutine therefore keeps that thread locked to itself, and alive, until the child has exited.
// Tenter's own parent-death signal is set on the same thread, and only while the child runs.
func startAndWait(
	child *exec.Cmd, start func(*exec.Cmd) error, started chan<- startedChild, exited chan<- childExit,
) {
	runtime.LockOSThread()
	if err := start(child); err != nil {
		started <- startedChild{startErr: err}
		return
	}
	pidfd, err := unix.PidfdOpen(child.Process.Pid, 0)
	if err != nil {
		_ = child.Process.Kill()
		_ = child.Wait()
		started <- startedChild{pidfdErr: pidfdOpenRefusal(err)}
		return
	}
	signalOnParentDeath()
	started <- startedChild{pidfd: pidfd}
	err = child.Wait()
	// Cleared before the exit is sent: once signals are no longer caught, parentDeathSignal would kill the process.
	_ = unix.Prctl(unix.PR_SET_PDEATHSIG, 0, 0, 0, 0)
	exited <- childExit{state: child.ProcessState, err: err}
}

// endStart ends the start through pidfd, a pidfd of the child that it owns and closes when it returns.
// The caller hands it a duplicate, so a goroutine still polling never meets a closed or reused descriptor number.
// With namespaces it sends SIGKILL to the child, the namespace's init.
// Without them it sends the child SIGCONT and then endStartSignal, since the program can stop the child.
// It sends both again at each poll, since the child subscribes to endStartSignal late and a program can stop it again.
// It polls the pidfd every endStartPoll and returns once the child has exited.
// Past endStartWait it sends SIGKILL through the pidfd, which without namespaces reaches the child alone.
func endStart(pidfd int, namespaces bool) {
	defer unix.Close(pidfd)
	deadline := time.Now().Add(endStartWait)
	for {
		signals := []syscall.Signal{syscall.SIGCONT, endStartSignal}
		if namespaces {
			signals = []syscall.Signal{syscall.SIGKILL}
		}
		for _, sent := range signals {
			// ESRCH answers a child that has exited.
			if errors.Is(unix.PidfdSendSignal(pidfd, sent, nil, 0), unix.ESRCH) {
				return
			}
		}
		pollFds := []unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}}
		if ready, _ := unix.Poll(pollFds, int(endStartPoll.Milliseconds())); ready > 0 {
			return
		}
		if !time.Now().Before(deadline) {
			_ = unix.PidfdSendSignal(pidfd, syscall.SIGKILL, nil, 0)
			return
		}
	}
}

// endStartThrough ends the start through a duplicate of pidfd, a pidfd of child, without blocking.
// A duplicate that cannot be made, past the process's limit on open files, has it kill child directly.
func endStartThrough(child *os.Process, pidfd int, namespaces bool) {
	duplicate, err := unix.FcntlInt(uintptr(pidfd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		_ = child.Kill()
		return
	}
	go endStart(duplicate, namespaces)
}

// cgroupKillFailed reports whether err, the answer of cgroup.Kill of the cgroup at dir, leaves its processes alive.
// A cgroup that still holds a process after the wait or whose directory is gone is no such failure.
func cgroupKillFailed(dir string, err error) bool {
	if err == nil || errors.Is(err, cgroup.ErrPopulated) {
		return false
	}
	_, statErr := os.Stat(dir)
	return !errors.Is(statErr, fs.ErrNotExist)
}

// endStartThroughCgroup ends the start by killing the cgroup at dir, without blocking.
// A kill that fails before it acts has it end the start through a duplicate of pidfd, a pidfd of child, instead.
// The duplicate is made at once, since the kill outlives the caller's pidfd.
func endStartThroughCgroup(dir string, child *os.Process, pidfd int, namespaces bool) {
	duplicate, duplicateErr := unix.FcntlInt(uintptr(pidfd), unix.F_DUPFD_CLOEXEC, 0)
	go func() {
		failed := cgroupKillFailed(dir, cgroup.Kill(dir))
		switch {
		case duplicateErr != nil:
			if failed {
				_ = child.Kill()
			}
		case failed:
			endStart(duplicate, namespaces)
		default:
			unix.Close(duplicate)
		}
	}()
}

// startEnding is how tenter itself ends a start: on a watch's cause, or once the termination grace it times passes.
type startEnding struct {
	// end ends the start without blocking.
	end func()
	// timesGrace is set when tenter times the termination grace and ends the start through end once it passes.
	timesGrace bool
	// grace is the termination grace tenter times.
	grace time.Duration
}

// holdsTerminalWithNoProcess reports whether the terminal on standard input has a foreground group with no process left.
func holdsTerminalWithNoProcess() bool {
	group, err := unix.IoctlGetInt(unix.Stdin, unix.TIOCGPGRP)
	return err == nil && group > 0 && errors.Is(syscall.Kill(-group, 0), syscall.ESRCH)
}

// relayUntilChildExits forwards each signal on signals to child and acts on each report on reports.
// It holds the signals that arrive before the program starts, and forwards them once it has.
// It takes parentDeathSignal as SIGTERM when tenter's parent has died, and drops it otherwise.
// It returns once the child has exited and its reports have ended.
// When foreground holds, a SIGCONT of the stopped program gives it the foreground only when tenter holds it.
// Any other SIGCONT leaves the foreground where it was.
// A SIGCONT that leaves the program without the foreground reaches the child as continueInBackgroundSignal.
// A stop report, when foreground holds, stops tenter with the program.
// It first takes the terminal's foreground back when the program was last continued with it.
// A failure report makes its status and line the answer.
// An error of watch ends the start through ending.
// That error is a host replace of a read-only path or pin, or a forbidden path appearing.
// Under ending's grace it ends the start through ending once that grace has passed after the first ending signal relayed.
// Without namespaces or a cgroup, ending's end reaches the program's group, where a kill of child would reach it alone.
// When foreground holds, the child relays endStart's SIGCONT as a continue that hands the group the terminal.
// So once the child has exited, the relay takes the terminal's foreground back if its foreground group has no process.
// That error, with exitRefused, is then the answer, over a failure report and the child's exit status.
// So is the error of a replace made before the child's end that arrives only after it.
// It keeps each report of watcher, unless nil, on it.
// A report ends the start the watcher itself ends, which counts as an end through ending for the foreground above.
// The first report also has tenter end the start through ending, since the watcher's own kill may have failed.
// The watcher's channel closing before tenter has told it to stop ends the start through ending.
// It then keeps the stopped-watch line.
// eventsLost closing, as the proxy's events fail, ends the start through ending; the caller answers for that end.
// Otherwise it answers the child's exit status, or 128 plus the number of the signal that ended the child.
func relayUntilChildExits(
	child *os.Process, ending startEnding, foreground bool, reports <-chan string, signals <-chan os.Signal,
	watch *replaceWatch, watcher *gitWatcher, eventsLost <-chan struct{}, exited <-chan childExit,
) (int, error) {
	replaced := watch.replacements()
	var watcherReports <-chan gitWatchReport
	if watcher != nil {
		watcherReports = watcher.reports
	}
	startEnded := false
	var failureStatus int
	var failure error
	// replacement is the error of a host replace, kept apart so that no failure report overwrites it.
	var replacement error
	var ended *childExit
	// The program's group takes the foreground at its start when tenter holds it.
	programInForeground := foreground
	programStarted := false
	programStopped := false
	var held []os.Signal
	// graceEnded fires once the grace tenter times has passed after the first ending signal; nil before that signal.
	var graceEnded <-chan time.Time
	graceStarted := false
	forward := func(received os.Signal) {
		if ending.timesGrace && !graceStarted &&
			slices.ContainsFunc(endingSignals, func(ends syscall.Signal) bool { return ends == received }) {
			graceStarted = true
			graceEnded = time.After(ending.grace)
		}
		if foreground && received == syscall.SIGCONT {
			// While the program runs in the foreground, tenter's group is a background group.
			// Only a continue of the stopped program, which tenter stopped with, tells where the shell put it.
			if programStopped {
				programInForeground = holdsTerminalForeground()
				programStopped = false
			}
			if !programInForeground {
				received = continueInBackgroundSignal
			}
		}
		// A child that has exited takes no signal, and its exit ends the loop.
		_ = child.Signal(received)
	}
	for reports != nil || ended == nil {
		select {
		case received := <-signals:
			if received == parentDeathSignal {
				// A thread of a living parent exited; the setting stays armed for the parent's death.
				if !parentDied() {
					continue
				}
				received = syscall.SIGTERM
			}
			// The child relays signals only once the program has started.
			if !programStarted {
				held = append(held, received)
				continue
			}
			forward(received)
		case report, open := <-reports:
			if !open {
				reports = nil
				continue
			}
			kind, rest, _ := strings.Cut(report, " ")
			switch kind {
			case reportFailed:
				failureStatus, failure = parseFailureReport(rest)
			case reportStarted:
				programStarted = true
				for _, received := range held {
					forward(received)
				}
				held = nil
			case reportStopped:
				programStopped = true
				if foreground {
					stopWithProgram(programInForeground)
				}
			}
		case <-graceEnded:
			ending.end()
			startEnded = true
			graceEnded = nil
		case err := <-replaced:
			ending.end()
			startEnded = true
			replacement = err
			replaced = nil
		case <-eventsLost:
			ending.end()
			startEnded = true
			eventsLost = nil
		case report, open := <-watcherReports:
			endedBefore := startEnded
			if !open {
				startEnded = true
				watcherReports = nil
				watcher.lines = append(watcher.lines, gitWatchStoppedLine(watcher.entries))
				ending.end()
				continue
			}
			watcher.keep(report)
			// A report of the hold service alone is no cause to end the start.
			if len(report.findings) == 0 && report.line == nil {
				continue
			}
			startEnded = true
			// A watcher whose kill failed before it acted reports that and leaves the start running.
			if !endedBefore {
				ending.end()
			}
		case exit := <-exited:
			ended = &exit
		}
	}
	// A report the watcher made as the child exited may not have reached the loop.
	for drained := watcherReports == nil; !drained; {
		select {
		case report, open := <-watcherReports:
			if !open {
				startEnded = true
				watcher.lines = append(watcher.lines, gitWatchStoppedLine(watcher.entries))
				drained = true
				break
			}
			watcher.keep(report)
			if len(report.findings) > 0 || report.line != nil {
				startEnded = true
			}
		default:
			drained = true
		}
	}
	if programInForeground || (foreground && startEnded && holdsTerminalWithNoProcess()) {
		takeTerminalForeground()
	}
	// A replace made as the child exited may not have reached the loop.
	if replacement == nil {
		replacement = watch.lastReplacement()
	}
	if replacement != nil {
		return exitRefused, replacement
	}
	if failure != nil {
		return failureStatus, failure
	}
	return childExitStatus(*ended)
}

// parseFailureReport answers the exit status and the line that text, the rest of a failure report, carries.
// The child writes every report itself, so text without an exit status is a defect of tenter's own.
func parseFailureReport(text string) (int, error) {
	statusText, line, _ := strings.Cut(text, " ")
	status, err := strconv.Atoi(statusText)
	if err != nil {
		panic(fmt.Sprintf("tenter: the confined child reported the failure %q, which holds no exit status", text))
	}
	return status, errors.New(line)
}

// childExitStatus answers the exit status exit stands for: the child's own, or 128 plus the number of its signal.
func childExitStatus(exit childExit) (int, error) {
	if exit.state == nil {
		return exitRefused, fmt.Errorf("tenter: wait for the confined child: %w", exit.err)
	}
	wait := exit.state.Sys().(syscall.WaitStatus)
	if wait.Signaled() {
		return exitSignalBase + int(wait.Signal()), nil
	}
	return wait.ExitStatus(), nil
}

// readReports answers a channel carrying each line the child writes on the status pipe pipe.
// The channel closes, and pipe with it, once every process holding the pipe's write end has closed it.
func readReports(pipe *os.File) <-chan string {
	reports := make(chan string)
	go func() {
		defer close(reports)
		defer pipe.Close()
		scanner := bufio.NewScanner(pipe)
		for scanner.Scan() {
			reports <- scanner.Text()
		}
	}()
	return reports
}

// holdsTerminalForeground reports whether tenter's standard input is a terminal whose foreground group is tenter's.
func holdsTerminalForeground() bool {
	group, err := unix.IoctlGetInt(unix.Stdin, unix.TIOCGPGRP)
	return err == nil && group == unix.Getpgrp()
}

// takeTerminalForeground makes tenter's process group the foreground group of the terminal on standard input.
// A refusal leaves the foreground where it is, for the caller's shell to set when it next takes the terminal.
func takeTerminalForeground() {
	_ = unix.IoctlSetPointerInt(unix.Stdin, unix.TIOCSPGRP, unix.Getpgrp())
}

// stopWithProgram stops tenter with the stopped program.
// When programInForeground holds, it first takes the terminal's foreground back from the program's group.
// The caller's shell sees tenter stop as it would see the program stop, and continues tenter to continue the program.
func stopWithProgram(programInForeground bool) {
	if programInForeground {
		takeTerminalForeground()
	}
	// A process may always stop itself.
	_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
}

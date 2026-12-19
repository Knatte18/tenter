//go:build linux

// supervise_linux_test.go covers the start's refusals and endings that need no namespace.
// These are the approval check, the starts without missing layers and a namespace start the kernel refuses.
// So is the refusal of a grant on a process's /proc entry, and the paths a start keeps writable.
// They also include a namespace holding more than lo, and the watch events that end a start.
// They cover the end that reaches a child role subscribing late to the end signal.
// They also cover the git check watcher's refusals, lost events and stop that never comes.
// They cover a git_check start's cgroup, whose kill ends a process that left the program's group before the check.

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/tenter"
)

func TestStartChecksTheApprovalBeforeTheConfigAndStartsWithoutMissingLayers(t *testing.T) {
	t.Parallel()
	closed := func(string) string { return systemGrants + policySections(tenter.LocalTCPDeny, "PATH") }
	proxied := func(events string) string {
		return systemGrants + proxyPolicySections(tenter.LocalTCPDeny, events, "PATH")
	}
	required := func(events string) string { return "required: true\n" + proxied(events) }
	everyMissing, everyEnforced := everyLayerMissing(), injectedReport("")
	storeStep := "; once every process of this start has ended, remove " + approvalStoreForTests +
		" and approve each config directory again"
	notApproved := func(config, _ string) string {
		return "tenter: config " + config + " is not approved; run tenter approve from a terminal outside tenter\n"
	}
	line := func(text string) func(string, string) string {
		return func(string, string) string { return text + "\n" }
	}
	ownEntry := "/proc/" + strconv.Itoa(os.Getpid())
	// Every row injects a report, so none depends on what the machine enforces.
	const noConfinement = "landlock,namespaces"
	tests := []struct {
		name string
		// grants answers the grants file's body, given the file a proxy would write its events to.
		grants func(events string) string
		// approved is the report of the config directory's approval, or nil for no approval.
		approved *approval.Report
		// changed appends a line to the grants file after the approval.
		changed bool
		// missing lists the layers the start's report shows missing.
		missing    string
		wantStatus int
		wantStderr func(config, events string) string
		// opensEvents marks a row whose start gets as far as opening the events file.
		opensEvents bool
	}{
		{
			name: "NoEntryExits125", grants: proxied, missing: noConfinement,
			wantStatus: exitRefused, wantStderr: notApproved,
		},
		{
			name: "ChangedFileExits125", grants: proxied, approved: &everyMissing, changed: true, missing: noConfinement,
			wantStatus: exitRefused, wantStderr: notApproved,
		},
		{
			name: "LayerEnforcedAtApprovalAndMissingNowExits125", grants: proxied, approved: &everyEnforced,
			missing: "terminal", wantStatus: exitRefused,
			wantStderr: func(config, _ string) string {
				return "tenter: terminal was enforced when config " + config +
					" was approved and is missing now; run tenter approve\n"
			},
		},
		{
			name: "NotApprovedRefusesBeforeABadGrantsFile", grants: func(string) string { return "grants: [\n" },
			missing: noConfinement, wantStatus: exitRefused, wantStderr: notApproved,
		},
		{
			name: "LayerMissingAtApprovalAndEnforcedNowPasses", grants: closed, approved: &everyMissing,
			missing:    noConfinement,
			wantStderr: line("tenter: not enforced: landlock (injected" + storeStep + "), namespaces (injected)"),
		},
		{
			name: "EveryLayerMissingPrintsOneLineAndStarts", grants: closed, approved: &everyMissing,
			missing: "landlock,namespaces,proc,terminal",
			wantStderr: line("tenter: not enforced: landlock (injected" + storeStep + "), namespaces (injected), " +
				"proc (injected), terminal (injected" + storeStep + ")"),
		},
		{
			name: "RequiredRefusesAfterTheApprovalCheck", grants: required, approved: &everyMissing,
			missing: "landlock,namespaces,proc,terminal", wantStatus: exitRefused,
			wantStderr: line("tenter: the grants file sets required: true, and a layer is missing: " +
				"landlock (injected), namespaces (injected), proc (injected), terminal (injected); " +
				"way forward: restore the layer, or drop required: true and approve again"),
		},
		{
			name: "RequiredUnapprovedRefusesAsNotApproved", grants: required, missing: noConfinement,
			wantStatus: exitRefused, wantStderr: notApproved,
		},
		{
			name: "LocalTCPAllowWithoutNamespacesExits125",
			grants: func(events string) string {
				return systemGrants + proxyPolicySections(tenter.LocalTCPAllow, events, "PATH")
			},
			approved: &everyMissing, missing: "namespaces", wantStatus: exitRefused,
			wantStderr: line("tenter: network.local_tcp: allow needs the program's own loopback, " +
				"and the namespaces layer is missing; " +
				"way forward: set network.local_tcp: deny and approve again, or allow unprivileged user namespaces"),
		},
		{
			name: "ProtectedFileWithoutNamespacesExits125",
			grants: func(events string) string {
				return systemGrants + pathGrant("events", filepath.Dir(events), "write") +
					proxyPolicySections(tenter.LocalTCPDeny, events, "PATH") +
					"read_only:\n" + readOnlyEntry("events", events, "")
			},
			approved: &everyMissing, missing: "namespaces", wantStatus: exitRefused,
			wantStderr: func(_, events string) string {
				return "tenter: not enforced: namespaces (injected)\n" +
					"tenter: the grant events covers the events file " + events +
					" with write, so the program could rewrite it\n"
			},
			opensEvents: true,
		},
		{
			// The grant on pid 1, whose name sorts first, passes.
			name: "GrantOnAProcessEntryUnderAPrivateProcExits125",
			grants: func(string) string {
				return systemGrants + pathGrant("init", "/proc/1", "read") + pathGrant("own", ownEntry, "read") +
					policySections(tenter.LocalTCPDeny, "PATH")
			},
			approved: &everyMissing, missing: "terminal", wantStatus: exitRefused,
			wantStderr: line("tenter: not enforced: terminal (injected" + storeStep + ")\n" +
				"tenter: the grant own resolves to " + ownEntry + ", and the program's private /proc holds no entry " +
				"for the pid " + strconv.Itoa(os.Getpid()) + "; way forward: grant /proc itself, " +
				"or a path under /proc that passes through no per-process link"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			config, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			events := filepath.Join(dir, "events.jsonl")
			body := tt.grants(events)
			writeTestFile(t, config, configdir.GrantsFileName, body, 0o600)
			if tt.approved != nil {
				approveConfigDir(t, approvalStoreForTests, config, "", *tt.approved)
			}
			if tt.changed {
				writeTestFile(t, config, configdir.GrantsFileName, body+"# changed\n", 0o600)
			}
			env := withConfigDir(append(os.Environ(), reportEnv+"="+tt.missing), config)

			got := runTenterChild(t, env, "run", "--", "/bin/true")

			if want := (tenterResult{stderr: tt.wantStderr(config, events), status: tt.wantStatus}); got != want {
				t.Errorf("tenter run left %+v; want %+v", got, want)
			}
			if _, err := os.Lstat(events); !tt.opensEvents && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the events file exists after the run (%v); want it absent", err)
			}
		})
	}
}

func TestRefusedNamespaceStartExits125WithOneLine(t *testing.T) {
	t.Parallel()
	refused := confinement{startChild: func(*exec.Cmd) error { return syscall.EPERM }}
	var stderr bytes.Buffer
	command := Command()
	command.SetErr(&stderr)
	spec := childSpec{Program: "/bin/true", Args: []string{"true"}}
	status, err := superviseChild(spec, preparedStart{}, mountPlan{}, nil, refused, newMountPoint(command, command))
	const want = "tenter: start the confined child in new user, mount, network and PID namespaces: operation not permitted; " +
		"the kernel or a security module refuses the program's user, mount, network or PID namespace; " +
		"way forward: allow unprivileged user namespaces through `kernel.unprivileged_userns_clone`, " +
		"`user.max_user_namespaces` and `kernel.apparmor_restrict_unprivileged_userns`, " +
		"mount namespaces through `user.max_mnt_namespaces`, network namespaces through `user.max_net_namespaces` " +
		"and PID namespaces through `user.max_pid_namespaces`"
	if status != exitRefused || err == nil || oneLine(err) != want {
		t.Errorf("superviseChild() with a refused start = %d, %v; want %d and %q", status, err, exitRefused, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("superviseChild() with a refused start printed %q; want the refusal left to its caller", stderr.String())
	}
}

func TestGitWatchRefusalsAndLostEventsEndTheStartWith125(t *testing.T) {
	t.Parallel()
	own, err := cgroup.OwnDirectory()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		// refuseWatches makes every add of an inotify watch answer ENOSPC.
		refuseWatches bool
		// watcherFails is the error the start of the watcher answers, or nil for a watcher that starts.
		watcherFails error
		// watcherReports are the reports the stub watcher makes at once.
		watcherReports []gitWatchReport
		// watcherStops makes the stub watcher close its channel when told to stop; otherwise it ignores the stop.
		watcherStops bool
		// plant makes the start's child create sub/.git in the tree, which the stub watcher does not report.
		plant       bool
		wantStarted bool
		wantKills   int32
		// wantStderr and wantErr are the lines printed and the error answered; {root} stands for the tree's path.
		wantStderr func(root string) string
		wantErr    func(t *testing.T, root string) string
	}{
		{
			name: "AnInotifyLimitRefusesTheSnapshotBeforeTheChildStarts", refuseWatches: true,
			wantErr: func(_ *testing.T, root string) string {
				return "tenter: watch the directory " + root + " of a git check tree: no space left on device; " +
					"way forward: raise `fs.inotify.max_user_watches` or `fs.inotify.max_user_instances`, " +
					"or name a narrower git_check path"
			},
		},
		{
			name: "AWatcherThatFailsToStartRefusesTheStartBeforeTheChildStarts", watcherFails: errors.New("tenter: no room"),
			wantErr: func(*testing.T, string) string { return "tenter: start the git check's watcher: no room" },
		},
		{
			name:           "ALostEventPrintsItsLineBeforeTheLinesOfTheCheckThatStillRuns",
			watcherReports: []gitWatchReport{{line: gitWatchLostLine([]string{"workdir"})}}, watcherStops: true,
			plant: true, wantStarted: true,
			wantStderr: func(string) string { return gitWatchLostLine([]string{"workdir"}).Error() + "\n" },
			wantErr: func(t *testing.T, root string) string {
				path := filepath.Join(root, "sub", ".git")
				return strings.TrimSuffix(gitCheckLine(path, renamedAside(t, path)), "\n")
			},
		},
		{
			name:        "AWatcherThatIgnoresTheStopIsKilledAndItsWatchCountsAsStopped",
			wantStarted: true, wantKills: 1,
			wantErr: func(*testing.T, string) string { return gitWatchStoppedLine([]string{"workdir"}).Error() },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			var started atomic.Bool
			var kills atomic.Int32
			steps := confinement{
				startChild: func(command *exec.Cmd) error {
					started.Store(true)
					if tt.plant {
						if err := os.MkdirAll(filepath.Join(root, "sub", ".git"), 0o700); err != nil {
							return err
						}
					}
					command.Path, command.Args = "/bin/sh", []string{"sh", "-c", "exit 0"}
					return command.Start()
				},
				inotifyAddWatch: unix.InotifyAddWatch,
				startGitWatcher: func(mountPoint, *tenter.GitRecord, []tenter.ForbiddenPath, string, *os.File) (*gitWatcher, error) {
					if tt.watcherFails != nil {
						return nil, tt.watcherFails
					}
					channel := make(chan gitWatchReport, len(tt.watcherReports))
					for _, report := range tt.watcherReports {
						channel <- report
					}
					var closeOnce sync.Once
					return &gitWatcher{
						reports: channel,
						stop: func() {
							if tt.watcherStops {
								closeOnce.Do(func() { close(channel) })
							}
						},
						kill:     func() { kills.Add(1) },
						stopWait: 50 * time.Millisecond,
						entries:  []string{"workdir"},
					}, nil
				},
			}
			if tt.refuseWatches {
				steps.inotifyAddWatch = func(int, string, uint32) (int, error) { return 0, unix.ENOSPC }
			}
			grant := tenter.PathGrant{Name: "tree", Path: root, Named: root, Access: tenter.GrantAccess([]string{"write"}), Dir: true}
			start := preparedStart{
				gitCheck: []tenter.GitCheckTree{{Name: "workdir", Path: root}}, resolved: []tenter.PathGrant{grant},
				cgroupParent: own, registrations: registrationDirectoryForTests,
			}
			var stderr bytes.Buffer
			command := Command()
			command.SetErr(&stderr)
			spec := childSpec{Program: "/bin/true", Args: []string{"true"}}

			status, err := superviseChild(spec, start, mountPlan{WithoutNamespaces: true}, nil, steps, newMountPoint(command, command))

			if status != exitRefused {
				t.Errorf("superviseChild() answered the status %d; want %d", status, exitRefused)
			}
			if got, want := errorText(err), tt.wantErr(t, root); got != want {
				t.Errorf("superviseChild() answered the error %q; want %q", got, want)
			}
			var wantStderr string
			if tt.wantStderr != nil {
				wantStderr = tt.wantStderr(root)
			}
			if stderr.String() != wantStderr {
				t.Errorf("superviseChild() printed %q; want %q", stderr.String(), wantStderr)
			}
			if started.Load() != tt.wantStarted {
				t.Errorf("the child started = %t; want %t", started.Load(), tt.wantStarted)
			}
			if got := kills.Load(); got != tt.wantKills {
				t.Errorf("the stub watcher was killed %d times; want %d", got, tt.wantKills)
			}
		})
	}
}

func TestAGitCheckStartKillsAProcessThatLeftTheProgramsGroupBeforeTheCheckAndRemovesItsCgroup(t *testing.T) {
	t.Parallel()
	own, err := cgroup.OwnDirectory()
	if err != nil {
		t.Fatal(err)
	}
	ownMembership, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	pidFile, cgroupFile := filepath.Join(state, "pid"), filepath.Join(state, "cgroup")
	// The child closes the pipes it inherits from tenter, which the process that leaves would otherwise hold open.
	// That process leaves the program's group and session, records its cgroup and its pid, and sleeps.
	// The child exits once the pid is recorded.
	const script = `exec 3<&- 4>&- 5<&-
setsid sh -c 'cat /proc/self/cgroup >"$1" && echo $$ >"$0.tmp" && mv "$0.tmp" "$0" && exec sleep 60' "$0" "$1" &
until [ -e "$0" ]; do sleep 0.01; done`
	var stateAtStop string
	steps := confinement{
		startChild: func(command *exec.Cmd) error {
			command.Path, command.Args = "/bin/sh", []string{"sh", "-c", script, pidFile, cgroupFile}
			return command.Start()
		},
		inotifyAddWatch: unix.InotifyAddWatch,
		startGitWatcher: func(mountPoint, *tenter.GitRecord, []tenter.ForbiddenPath, string, *os.File) (*gitWatcher, error) {
			channel := make(chan gitWatchReport)
			return &gitWatcher{
				reports: channel,
				// tenter tells the watcher to stop once the start is ended, and runs the check once the watcher has ended.
				stop: func() {
					stateAtStop = processStateOf(pidFile)
					close(channel)
				},
				kill:     func() {},
				stopWait: confinedDeadline,
				entries:  []string{"workdir"},
			}, nil
		},
	}
	grant := tenter.PathGrant{Name: "tree", Path: root, Named: root, Access: tenter.GrantAccess([]string{"write"}), Dir: true}
	start := preparedStart{
		gitCheck: []tenter.GitCheckTree{{Name: "workdir", Path: root}}, resolved: []tenter.PathGrant{grant},
		cgroupParent: own, registrations: registrationDirectoryForTests,
	}
	var stderr bytes.Buffer
	command := Command()
	command.SetErr(&stderr)
	spec := childSpec{Program: "/bin/true", Args: []string{"true"}}

	status, err := superviseChild(spec, start, mountPlan{WithoutNamespaces: true}, nil, steps, newMountPoint(command, command))

	if status != 0 || err != nil || stderr.Len() != 0 {
		t.Errorf("superviseChild() = %d, %v and printed %q; want 0, no error and nothing printed", status, err, stderr.String())
	}
	if stateAtStop != "dead" {
		t.Errorf("the process that left the program's group was %s when the watcher was told to stop; want dead",
			stateAtStop)
	}
	membership, err := os.ReadFile(cgroupFile)
	if err != nil {
		t.Fatal(err)
	}
	ownPath, escapedPath := unifiedCgroupPath(string(ownMembership)), unifiedCgroupPath(string(membership))
	name, below := strings.CutPrefix(escapedPath, strings.TrimSuffix(ownPath, "/")+"/")
	if !below || !strings.HasPrefix(name, "tenter-") || strings.Contains(name, "/") {
		t.Fatalf("the process that left the program's group ran in the cgroup %s; want a tenter- cgroup directly below %s",
			escapedPath, ownPath)
	}
	if _, err := os.Lstat(filepath.Join(own, name)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the start's cgroup %s after the start: %v; want it removed", filepath.Join(own, name), err)
	}
}

// unifiedCgroupPath answers the cgroup v2 path membership, the content of a /proc/<pid>/cgroup, names.
func unifiedCgroupPath(membership string) string {
	for _, line := range strings.Split(membership, "\n") {
		if path, unified := strings.CutPrefix(line, "0::"); unified {
			return path
		}
	}
	return ""
}

// processStateOf answers dead for the process whose pid the file pidFile holds when it is gone or a zombie.
// A zombie holds no live task.
// It answers running otherwise.
// It answers the failure of a read for a file it cannot read.
func processStateOf(pidFile string) string {
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		return err.Error()
	}
	stat, err := os.ReadFile("/proc/" + strings.TrimSpace(string(pid)) + "/stat")
	if errors.Is(err, fs.ErrNotExist) {
		return "dead"
	}
	if err != nil {
		return err.Error()
	}
	// The state follows the command name, which the last parenthesis closes.
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) > 0 && fields[0] == "Z" {
		return "dead"
	}
	return "running"
}

func TestCheckOnlyLoopbackRefusesANamespaceHoldingMore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		names   []string
		wantErr string
	}{
		{"LoAlonePasses", []string{"lo"}, ""},
		{"AnotherInterfaceIsRefused", []string{"lo", "eth0"},
			`tenter: the program's network namespace holds the interfaces ["lo" "eth0"], where a new one holds lo alone`},
		{"NoInterfaceIsRefused", nil,
			`tenter: the program's network namespace holds the interfaces [], where a new one holds lo alone`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := checkOnlyLoopback(tt.names)
			if got := errorText(err); got != tt.wantErr {
				t.Errorf("checkOnlyLoopback(%q) = %q; want %q", tt.names, got, tt.wantErr)
			}
		})
	}
}

func TestClonedGrantPathsAreTheOutermostDirectoriesAndFilesOfTheGrantsThatChangeFiles(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"tree/nested", "tree-sibling", "read", "sockets"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	inTree := writeTestFile(t, dir, "tree/file", "", 0o600)
	single := writeTestFile(t, dir, "single", "", 0o600)
	write, socket := tenter.GrantAccess([]string{"write"}), tenter.GrantAccess([]string{"socket"})
	link := filepath.Join(dir, "listed-link")
	if err := os.Symlink(filepath.Join(dir, "read"), link); err != nil {
		t.Fatal(err)
	}
	rules := []tenter.Rule{
		{Path: filepath.Join(dir, "listed-gone"), Access: write, Source: "listed-gone", Listed: true},
		{Path: link, Access: write, Source: "listed-link", Listed: true},
		// A link now in the place of a resolved path is left to the rule's own refusal.
		{Path: link, Access: write, Source: "resolved-link", Dir: true, NoLinks: true},
		{Path: filepath.Join(dir, "tree", "nested"), Access: write, Source: "nested", Dir: true},
		{Path: filepath.Join(dir, "tree"), Access: write, Source: "tree", Dir: true},
		{Path: filepath.Join(dir, "tree"), Access: write, Source: "tree-again", Dir: true},
		{Path: inTree, Access: write, Source: "file-in-tree"},
		{Path: filepath.Join(dir, "tree-sibling"), Access: write, Source: "sibling", Dir: true},
		{Path: filepath.Join(dir, "read"), Access: tenter.GrantAccess([]string{"read", "exec", "ioctl", "connect"}),
			Source: "read", Dir: true},
		{Path: filepath.Join(dir, "sockets"), Access: socket, Source: "sockets", Dir: true},
		{Path: single, Access: write, Source: "single"},
		{Path: "/dev/null", Access: write, Source: "dev-null"},
	}

	got, err := clonedGrantPaths(rules)

	want := []string{filepath.Join(dir, "single"), filepath.Join(dir, "sockets"), filepath.Join(dir, "tree"),
		filepath.Join(dir, "tree-sibling")}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("clonedGrantPaths() = %q, %v; want %q", got, err, want)
	}
}

func TestWatchEventsEndTheStartForAWatchedNameOrALostEvent(t *testing.T) {
	t.Parallel()
	watch := &replaceWatch{
		watched: map[int32]map[string]string{1: {"config": "/r/config"}},
		forbidden: map[int32]map[string]tenter.ForbiddenPath{2: {"commondir": {
			Element: "/r/.git/commondir", Names: []string{"git-commondir", "other"}, Watched: true,
		}}},
		paths: []string{"/r", "/r/.git/commondir", "/r/config"},
	}
	tests := []struct {
		name    string
		events  []byte
		wantErr string
	}{
		{"AnUnwatchedNameEndsNothing", inotifyEvent(1, unix.IN_CREATE, "other"), ""},
		{"AWatchedNameEndsTheStart", inotifyEvent(1, unix.IN_MOVED_TO, "config"),
			"tenter: a process outside the start replaced, removed or renamed /r/config, " +
				"a read-only path or pin, so its mount no longer holds; the start is ended; " +
				"check the entry at /r/config, which the program may have written"},
		{"ALostEventEndsTheStart", inotifyEvent(-1, unix.IN_Q_OVERFLOW, ""),
			"tenter: the watch on the read-only paths and pins lost events, " +
				"so a process outside the start may have replaced one; the start is ended; " +
				"check each of /r, /r/.git/commondir, /r/config"},
		{"AForbiddenElementAppearingEndsTheStart", inotifyEvent(2, unix.IN_MOVED_TO, "commondir"),
			"tenter: /r/.git/commondir appeared inside the start, where missing: forbid on git-commondir, other " +
				"keeps it from appearing; the start is ended"},
		{"AnUnforbiddenNameAppearingBesideAForbiddenOneEndsNothing", inotifyEvent(2, unix.IN_CREATE, "commondir.tmp"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := errorText(watch.replacedIn(tt.events)); got != tt.wantErr {
				t.Errorf("replacedIn() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

func TestLastReplacementAnswersAReplaceMadeBeforeIt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		remove bool
		// wantErr is the line, with {path} standing for the watched path; empty for no replace.
		wantErr string
	}{
		{"ARemovedPathIsAnswered", true,
			"tenter: a process outside the start replaced, removed or renamed {path}, " +
				"a read-only path or pin, so its mount no longer holds; the start is ended; " +
				"check the entry at {path}, which the program may have written"},
		{"AnUntouchedPathAnswersNothing", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config")
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			watch, err := watchReadOnlyPaths(tenter.ReadOnlyPlan{Pins: []string{path}})
			if err != nil {
				t.Fatal(err)
			}
			defer watch.close()
			if tt.remove {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			want := strings.ReplaceAll(tt.wantErr, "{path}", path)
			if got := errorText(watch.lastReplacement()); got != want {
				t.Errorf("lastReplacement() = %q; want %q", got, want)
			}
		})
	}
}

// lateSubscriberProbe prints ready, reads one byte from standard input, and only then subscribes to endStartSignal.
// It exits 0 on that signal.
const lateSubscriberProbe = "probe-late-subscriber"

func init() {
	probes[lateSubscriberProbe] = subscribeToTheEndAfterAByte
}

// subscribeToTheEndAfterAByte runs lateSubscriberProbe.
func subscribeToTheEndAfterAByte([]string) int {
	fmt.Println("ready")
	if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
		return 1
	}
	ends := make(chan os.Signal, 1)
	signal.Notify(ends, endStartSignal)
	<-ends
	return 0
}

func TestEndStartWithoutNamespacesReachesAChildThatSubscribesLate(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	probe := exec.Command(self, lateSubscriberProbe)
	stdin, err := probe.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := probe.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := probe.Start(); err != nil {
		t.Fatal(err)
	}
	// An end that never reaches the probe leaves it waiting, and fails on its exit status.
	stopAtDeadline := time.AfterFunc(confinedDeadline, func() { _ = probe.Process.Kill() })
	t.Cleanup(func() { stopAtDeadline.Stop() })
	readReady(t, bufio.NewReader(stdout))
	pidfd, err := unix.PidfdOpen(probe.Process.Pid, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pidfd)
	duplicate, err := unix.FcntlInt(uintptr(pidfd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}

	go endStart(duplicate, false)
	// The probe subscribes only once it has read the byte, so the first signals meet no subscriber.
	time.Sleep(100 * time.Millisecond)
	if _, err := stdin.Write([]byte{'x'}); err != nil {
		t.Fatal(err)
	}

	if err := probe.Wait(); err != nil {
		t.Errorf("the probe ended with %v; want exit status 0, not a kill", err)
	}
}

// failingEventsFile fails every write, as a full disk under the events file does.
type failingEventsFile struct{}

func (failingEventsFile) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// logOnlyProxyPlan answers the plan of a proxy that tunnels to port 443 and logs no budget.
// It writes its events to out and prints its failures at at.
func logOnlyProxyPlan(out io.Writer, at mountPoint) *proxyPlan {
	events := tenter.NewEventWriter(out, time.Now, "")
	return &proxyPlan{
		policy: tenter.ProxyPolicy{Port: proxyPort, Untrusted: tenter.UntrustedPolicy{Ports: []int{443}, Mode: "log"}},
		events: events, budget: tenter.NewBudgetCounter(tenter.ProxyBudgets{}, nil, events), at: at,
	}
}

func TestALostProxyEventEndsTheStartWith125(t *testing.T) {
	t.Parallel()
	steps := confinement{
		startChild: func(command *exec.Cmd) error {
			// The child closes its end of the listener's socket pair, so no proxy serves, and runs until it is ended.
			command.Path, command.Args = "/bin/sh", []string{"sh", "-c", "exec 6<&-; exec sleep 60"}
			return command.Start()
		},
	}
	var stderr bytes.Buffer
	command := Command()
	command.SetErr(&stderr)
	at := newMountPoint(command, command)
	spec := childSpec{Program: "/bin/true", Args: []string{"true"}}

	status, err := superviseChild(spec, preparedStart{}, mountPlan{WithoutNamespaces: true},
		logOnlyProxyPlan(failingEventsFile{}, at), steps, at)

	const want = "tenter: write the start event: disk full; " +
		"the start is ended, since the proxy records no event after one it cannot write"
	if status != exitRefused || errorText(err) != want {
		t.Errorf("superviseChild() = %d, %q; want %d and %q", status, errorText(err), exitRefused, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("superviseChild() printed %q; want nothing", stderr.String())
	}
}

func TestProxyEndEventCarriesTheStatusOfAStartAForbiddenPathRefused(t *testing.T) {
	t.Parallel()
	forbidden := filepath.Join(t.TempDir(), "planted")
	steps := confinement{
		startChild: func(command *exec.Cmd) error {
			// No watch covers the path, so the program exits 0 and the check after the start finds the path.
			command.Path, command.Args = "/bin/sh", []string{"sh", "-c", `exec 6<&-; mkdir "$0"`, forbidden}
			return command.Start()
		},
	}
	start := preparedStart{readOnly: tenter.ReadOnlyPlan{
		Forbidden: []tenter.ForbiddenPath{{Element: forbidden, Names: []string{"planted"}}},
	}}
	var events, stderr bytes.Buffer
	command := Command()
	command.SetErr(&stderr)
	at := newMountPoint(command, command)
	spec := childSpec{Program: "/bin/true", Args: []string{"true"}}

	status, err := superviseChild(spec, start, mountPlan{WithoutNamespaces: true}, logOnlyProxyPlan(&events, at), steps, at)

	if status != exitRefused || err == nil {
		t.Errorf("superviseChild() = %d, %v; want %d and the forbidden path's line", status, err, exitRefused)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSuffix(events.String(), "\n"), "\n") {
		var event struct {
			Event  string `json:"event"`
			Status *int   `json:"status"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("the events hold the line %q, which is no event: %v", line, err)
		}
		if event.Status != nil {
			event.Event += " " + strconv.Itoa(*event.Status)
		}
		got = append(got, event.Event)
	}
	if want := []string{"start", "end 125"}; !slices.Equal(got, want) {
		t.Errorf("the events are %q; want %q", got, want)
	}
}

// errorText answers the text of err, or empty for no error.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

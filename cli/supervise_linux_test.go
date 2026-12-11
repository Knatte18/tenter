//go:build linux

// supervise_linux_test.go covers the start's refusals and endings that need no namespace.
// These are the approval check, the starts without missing layers and a namespace start the kernel refuses.
// So is the refusal of a grant on a process's /proc entry, and the paths a start keeps writable.
// They also include a namespace holding more than lo, and the watch events that end a start.

package cli

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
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
	status, err := superviseChild(spec, tenter.ReadOnlyPlan{}, mountPlan{}, nil, refused, newMountPoint(command, command))
	const want = "tenter: start the confined child in new user, mount, network and PID namespaces: operation not permitted; " +
		"the kernel or a security module refuses the program's namespaces; " +
		"way forward: allow unprivileged user namespaces through `kernel.unprivileged_userns_clone`, " +
		"`user.max_user_namespaces` and `kernel.apparmor_restrict_unprivileged_userns`, " +
		"and mount namespaces through `user.max_mnt_namespaces`"
	if status != exitRefused || err == nil || oneLine(err) != want {
		t.Errorf("superviseChild() with a refused start = %d, %v; want %d and %q", status, err, exitRefused, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("superviseChild() with a refused start printed %q; want the refusal left to its caller", stderr.String())
	}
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
	rules := []tenter.Rule{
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
	// event answers the bytes of one inotify event, a name padded with NULs to 16 bytes.
	event := func(watchDescriptor int32, mask uint32, name string) []byte {
		length := 0
		if name != "" {
			length = 16
		}
		encoded := make([]byte, unix.SizeofInotifyEvent+length)
		binary.NativeEndian.PutUint32(encoded[0:4], uint32(watchDescriptor))
		binary.NativeEndian.PutUint32(encoded[4:8], mask)
		binary.NativeEndian.PutUint32(encoded[12:16], uint32(length))
		copy(encoded[unix.SizeofInotifyEvent:], name)
		return encoded
	}
	tests := []struct {
		name    string
		events  []byte
		wantErr string
	}{
		{"AnUnwatchedNameEndsNothing", event(1, unix.IN_CREATE, "other"), ""},
		{"AWatchedNameEndsTheStart", event(1, unix.IN_MOVED_TO, "config"),
			"tenter: a process outside the start replaced, removed or renamed /r/config, " +
				"a read-only path or pin, so its mount no longer holds; the start is ended; " +
				"check the entry at /r/config, which the program may have written"},
		{"ALostEventEndsTheStart", event(-1, unix.IN_Q_OVERFLOW, ""),
			"tenter: the watch on the read-only paths and pins lost events, " +
				"so a process outside the start may have replaced one; the start is ended; " +
				"check each of /r, /r/.git/commondir, /r/config"},
		{"AForbiddenElementAppearingEndsTheStart", event(2, unix.IN_MOVED_TO, "commondir"),
			"tenter: /r/.git/commondir appeared inside the start, where missing: forbid on git-commondir, other " +
				"keeps it from appearing; the start is ended"},
		{"AnUnforbiddenNameAppearingBesideAForbiddenOneEndsNothing", event(2, unix.IN_CREATE, "commondir.tmp"), ""},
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

// errorText answers the text of err, or empty for no error.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

//go:build linux

// approve_linux_test.go checks what `tenter approve` shows and writes, through child copies on a pseudo-terminal.
// It also checks how a start treats a standing approval: the change it logs and the write grants it refuses.

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/tenter"
)

// runTenterInNewSession runs tenter with args in a child copy of the test binary, in a session of its own.
// The session has no controlling terminal.
// The child's environment is env, a list of NAME=value entries, with childEnv set.
func runTenterInNewSession(t *testing.T, env []string, args ...string) tenterResult {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, args...)
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	var exitErr *exec.ExitError
	if err := child.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run tenter %q: %v", args, err)
	}
	return tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}
}

func TestApproveShowsTheDiffAndWritesTheEntryOnYesAlone(t *testing.T) {
	skipInNestedStart(t)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := withConfigDir(append(os.Environ(), reportEnv+"="+approval.LayerTerminal), dir)
	first := systemGrants + policySections(tenter.LocalTCPDeny, "PATH")
	second := systemGrants + policySections(tenter.LocalTCPDeny, "PATH", "HOME")
	// A yes typed before the prompt must not answer it.
	typedAhead := ""
	approve := func(answer string, wantStatus int) string {
		t.Helper()
		shown, status := runTenterOnTerminalTypedAhead(t, env, typedAhead, approvePrompt, answer+"\n", approveVerb)
		if status != wantStatus {
			t.Fatalf("tenter approve answered %q exited %d after showing %q; want %d", answer, status, shown, wantStatus)
		}
		return shown
	}
	storedEntry := func(wantContent string) approval.Entry {
		t.Helper()
		entry, err := approval.Read(approvalStoreForTests, dir)
		if err != nil {
			t.Fatal(err)
		}
		want := approval.Hash(map[string][]byte{configdir.GrantsFileName: []byte(wantContent)})
		if entry.Hash != want {
			t.Fatalf("the approval holds the hash %s; want %s", entry.Hash, want)
		}
		return entry
	}

	writeTestFile(t, dir, configdir.GrantsFileName, first, 0o600)
	approve("yes", 0)
	approved := storedEntry(first)
	wantReport := approval.Report{Layers: []approval.Layer{
		{Name: approval.LayerLandlock, Enforced: true},
		{Name: approval.LayerNamespaces, Enforced: true},
		{Name: approval.LayerProc, Enforced: true},
		{Name: approval.LayerTerminal, Reason: "injected"},
	}}
	if diff := cmp.Diff(wantReport, approved.Report); diff != "" {
		t.Errorf("the approval's report mismatch (-want +got):\n%s", diff)
	}

	writeTestFile(t, dir, configdir.GrantsFileName, second, 0o600)
	typedAhead = "yes\n"
	shown := approve("no", exitRefused)
	typedAhead = ""
	if want := "\n-  keep: [PATH]\n+  keep: [PATH, HOME]\n"; !strings.Contains(shown, want) {
		t.Errorf("tenter approve of a changed file showed %q; want it to hold %q", shown, want)
	}
	if diff := cmp.Diff(approved, storedEntry(first)); diff != "" {
		t.Errorf("the answer no changed the approval (-before +after):\n%s", diff)
	}

	approve("yes", 0)
	replaced := storedEntry(second)

	got := runTenterInNewSession(t, env, approveVerb)
	want := tenterResult{
		stderr: "tenter: approve needs a controlling terminal: open /dev/tty: no such device or address; " +
			"run tenter approve from a terminal outside tenter\n",
		status: exitRefused,
	}
	if got != want {
		t.Errorf("tenter approve without a terminal left %+v; want %+v", got, want)
	}
	if diff := cmp.Diff(replaced, storedEntry(second)); diff != "" {
		t.Errorf("approve without a terminal changed the approval (-before +after):\n%s", diff)
	}
}

func TestStandingApprovalPassesEachChangeOnceUntilRevokedOrApprovedPlainly(t *testing.T) {
	skipInNestedStart(t)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The test's own store keeps the change log out of the directory that holds the shared store.
	store := filepath.Join(t.TempDir(), "approved")
	log := filepath.Join(filepath.Dir(store), "standing-changes.jsonl")
	env := withConfigDir(append(os.Environ(), approvalStoreEnv+"="+store, reportEnv+"=landlock,namespaces"), dir)
	approve := func(answer string, args ...string) string {
		t.Helper()
		shown, status := runTenterOnTerminal(t, env, approvePrompt, answer+"\n", append([]string{approveVerb}, args...)...)
		if status != 0 {
			t.Fatalf("tenter approve %q answered %q exited %d after showing %q; want 0", args, answer, status, shown)
		}
		return shown
	}
	start := func() tenterResult {
		t.Helper()
		return runTenterChild(t, env, "run", "--", "/bin/true")
	}
	storedStanding := func() bool {
		t.Helper()
		entry, err := approval.Read(store, dir)
		if err != nil {
			t.Fatal(err)
		}
		return entry.Standing
	}
	notEnforced := "tenter: not enforced: landlock (injected; once every process of this start has ended, remove " +
		store + " and approve each config directory again), namespaces (injected)\n"
	notApproved := tenterResult{
		stderr: "tenter: config " + dir + " is not approved; run tenter approve from a terminal outside tenter\n",
		status: exitRefused,
	}
	approvedGrants := systemGrants + policySections(tenter.LocalTCPDeny, "PATH")
	writeTestFile(t, dir, configdir.GrantsFileName, approvedGrants, 0o600)

	shown := approve("yes", "--standing")
	wantNote := "this approval is standing: a later start passes any change of these files, the grants file included, " +
		"without asking, logs it to " + log + " and approves the changed files in their place; " +
		"a start refuses while a write or socket grant reaches the directory " +
		"and no read_only entry at or above it keeps it read-only; tenter approve --revoke-standing ends it; " +
		"end every running start with a write or socket grant over the directory first\n"
	if !strings.Contains(shown, wantNote) {
		t.Errorf("tenter approve --standing showed %q; want it to hold %q", shown, wantNote)
	}

	changedGrants := approvedGrants + "# changed\n"
	writeTestFile(t, dir, configdir.GrantsFileName, changedGrants, 0o600)
	writeTestFile(t, dir, "notes", "added\n", 0o600)
	changedLine := "tenter: config " + dir + " changed since its standing approval; the change is logged to " + log + "\n"
	if got, want := start(), (tenterResult{stderr: notEnforced + changedLine}); got != want {
		t.Errorf("the first start after the change left %+v; want %+v", got, want)
	}
	if got, want := start(), (tenterResult{stderr: notEnforced}); got != want {
		t.Errorf("the second start after the change left %+v; want %+v", got, want)
	}
	content, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("the change log holds %q; want one line", content)
	}
	type loggedChange struct {
		Time     time.Time `json:"time"`
		Dir      string    `json:"dir"`
		OldHash  string    `json:"old_hash"`
		NewHash  string    `json:"new_hash"`
		Added    []string  `json:"added"`
		Removed  []string  `json:"removed"`
		Modified []string  `json:"modified"`
	}
	var logged loggedChange
	if err := json.Unmarshal([]byte(lines[0]), &logged); err != nil {
		t.Fatalf("the change log's line %q is no change: %v", lines[0], err)
	}
	if logged.Time.IsZero() {
		t.Errorf("the change log's line %q holds no time", lines[0])
	}
	logged.Time = time.Time{}
	wantLogged := loggedChange{
		Dir:     dir,
		OldHash: approval.Hash(map[string][]byte{configdir.GrantsFileName: []byte(approvedGrants)}),
		NewHash: approval.Hash(map[string][]byte{
			configdir.GrantsFileName: []byte(changedGrants), "notes": []byte("added\n"),
		}),
		Added: []string{"notes"}, Removed: []string{}, Modified: []string{configdir.GrantsFileName},
	}
	if diff := cmp.Diff(wantLogged, logged); diff != "" {
		t.Errorf("the change log's line mismatch (-want +got):\n%s", diff)
	}

	// A change the start refuses is neither logged nor approved.
	writeTestFile(t, dir, configdir.GrantsFileName, "no grants file\n", 0o600)
	if got := start(); got.status != exitRefused {
		t.Errorf("a start on a changed grants file that does not load left %+v; want the status %d", got, exitRefused)
	}
	afterRefusal, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRefusal) != string(content) {
		t.Errorf("after the refused start the change log holds %q; want %q", afterRefusal, content)
	}
	kept, err := approval.Read(store, dir)
	if err != nil {
		t.Fatal(err)
	}
	wantKept := map[string][]byte{configdir.GrantsFileName: []byte(changedGrants), "notes": []byte("added\n")}
	if diff := cmp.Diff(wantKept, kept.Files); diff != "" {
		t.Errorf("the refused start changed the approved files (-want +got):\n%s", diff)
	}
	writeTestFile(t, dir, configdir.GrantsFileName, changedGrants, 0o600)

	shown = approve("yes")
	if want := "the stored approval is standing; this approval replaces it with an ordinary one\n"; !strings.Contains(shown, want) {
		t.Errorf("tenter approve over a standing approval showed %q; want it to hold %q", shown, want)
	}
	if storedStanding() {
		t.Error("a plain tenter approve left the approval standing")
	}
	writeTestFile(t, dir, "notes", "changed after the plain approve\n", 0o600)
	if got := start(); got != notApproved {
		t.Errorf("a start after a plain approve and a change left %+v; want %+v", got, notApproved)
	}

	approve("yes", "--standing")
	if revoked, status := runTenterOnTerminal(t, env, "", "", approveVerb, "--revoke-standing"); revoked != "" || status != 0 {
		t.Errorf("tenter approve --revoke-standing showed %q and exited %d; want nothing and 0", revoked, status)
	}
	if storedStanding() {
		t.Error("tenter approve --revoke-standing left the approval standing")
	}
	writeTestFile(t, dir, "notes", "changed after the revoke\n", 0o600)
	if got := start(); got != notApproved {
		t.Errorf("a start after the revoke and a change left %+v; want %+v", got, notApproved)
	}

	approve("yes", "--standing")
	for _, flag := range []string{"--standing", "--revoke-standing"} {
		got := runTenterInNewSession(t, env, approveVerb, flag)
		want := tenterResult{
			stderr: "tenter: approve needs a controlling terminal: open /dev/tty: no such device or address; " +
				"run tenter approve from a terminal outside tenter\n",
			status: exitRefused,
		}
		if got != want {
			t.Errorf("tenter approve %s without a terminal left %+v; want %+v", flag, got, want)
		}
	}
	if !storedStanding() {
		t.Error("tenter approve without a terminal ended the standing approval")
	}
}

func TestStartRefusesAWriteGrantOverAStandingDirectoryThatNoReadOnlyEntryKeeps(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	hub, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	standing := filepath.Join(hub, configdir.DirName)
	if err := os.Mkdir(standing, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, standing, configdir.GrantsFileName, systemGrants+policySections(tenter.LocalTCPDeny, "PATH"), 0o600)
	// The test's own store keeps the standing approval from refusing the starts of tests that share the default store.
	store := filepath.Join(t.TempDir(), "approved")
	approveConfigDir(t, store, standing, "", everyLayerMissing())
	makeApprovalStanding(t, store, standing)
	tests := []struct {
		name string
		// readOnly is the grants file's read_only section, or empty for none.
		readOnly string
		want     tenterResult
	}{
		{
			name: "WithoutAReadOnlyEntryExits125",
			want: tenterResult{
				stderr: "tenter: the grant hub covers the standing config directory " + standing +
					" with write or socket, so the program could change what a later start accepts unasked; " +
					"way forward: keep it read-only with a read_only entry at or above it, which a start with namespaces mounts, " +
					"or end its standing approval with tenter approve --revoke-standing\n",
				status: exitRefused,
			},
		},
		{name: "UnderAReadOnlyEntryStarts", readOnly: "read_only:\n" + readOnlyEntry("standing", standing, "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, config, configdir.GrantsFileName, systemGrants+pathGrant("hub", hub, "read, write")+
				policySections(tenter.LocalTCPDeny, "PATH")+tt.readOnly, 0o600)
			approveConfigDir(t, store, config, "", everyLayerMissing())
			env := withConfigDir(append(os.Environ(), approvalStoreEnv+"="+store), config)

			got := runTenterChild(t, env, "run", "--", "/bin/true")

			if got != tt.want {
				t.Errorf("tenter run left %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestApproveRunsNoCommandOfAPlantedPartialCloneConfig(t *testing.T) {
	skipInNestedStart(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	workDir, configDir := newWorkDir(t)
	gitDir := filepath.Join(workDir, ".git")
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com",
		"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", workDir}, args...)...)
		command.Env = env
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v: %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	commit := func(content, subject string) {
		t.Helper()
		writeTestFile(t, configDir, configdir.GrantsFileName, content, 0o600)
		git("add", "--all")
		git("commit", "--quiet", "--message", subject)
	}
	approve := func(answer string, wantStatus int) string {
		t.Helper()
		shown, status := runTenterOnTerminal(t, withConfigDir(env, configDir), approvePrompt, answer+"\n", approveVerb)
		if status != wantStatus {
			t.Fatalf("tenter approve answered %q exited %d after showing %q; want %d", answer, status, shown, wantStatus)
		}
		return shown
	}

	git("init", "--quiet")
	commit(systemGrants+policySections(tenter.LocalTCPDeny, "PATH"), "A")
	approvedCommit := git("rev-parse", "HEAD")
	approveConfigDir(t, approvalStoreForTests, configDir, approvedCommit, everyLayerMissing())
	// The subject holds an ESC byte, which a terminal would act on.
	commit(systemGrants+policySections(tenter.LocalTCPDeny, "PATH", "HOME"), "B\x1b[2J")

	listed := git("log", "--format=%h", "-1") + ` B\x1b[2J`
	if shown := approve("no", exitRefused); !strings.Contains(shown, "\n"+listed+"\n") {
		t.Errorf("tenter approve showed %q; want it to list the commit %q", shown, listed)
	}

	tree := git("rev-parse", approvedCommit+"^{tree}")
	planted := filepath.Join(t.TempDir(), "planted")
	if err := os.CopyFS(planted, os.DirFS(gitDir)); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "marker")
	for _, setting := range [][2]string{
		{"core.repositoryformatversion", "1"},
		{"extensions.partialClone", "origin"},
		{"remote.origin.url", planted},
		{"remote.origin.promisor", "true"},
		{"remote.origin.uploadpack", "touch " + marker + "; false"},
	} {
		git("config", "--file", filepath.Join(planted, "config"), setting[0], setting[1])
	}
	if err := os.Remove(filepath.Join(planted, "objects", tree[:2], tree[2:])); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, gitDir, "commondir", planted+"\n", 0o600)

	shown := approve("yes", 0)
	for _, want := range []string{"the commit list is left out: ", "\n+  keep: [PATH, HOME]\n"} {
		if !strings.Contains(shown, want) {
			t.Errorf("tenter approve showed %q; want it to hold %q", shown, want)
		}
	}
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("approve ran the planted command: stat of its marker = %v", err)
	}
	// A git log that may fetch runs the planted command, so the marker's absence above says something.
	command := exec.Command("git", "-C", configDir, "log", "--oneline", approvedCommit+"..HEAD", "--", ".")
	command.Env = env
	output, _ := command.CombinedOutput()
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("a git log that may fetch ran no planted command: %v; it printed %q", err, output)
	}
}

func TestUnifiedDiffWritesHunksWithThreeLinesOfContext(t *testing.T) {
	t.Parallel()
	files := func(name, content string) map[string][]byte { return map[string][]byte{name: []byte(content)} }
	const long = "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n"
	tests := []struct {
		name     string
		old, new map[string][]byte
		want     string
	}{
		{
			"OneChangedLineInALongFile",
			files("f", long), files("f", strings.Replace(long, "7\n", "seven\n", 1)),
			"--- a/f\n+++ b/f\n@@ -4,7 +4,7 @@\n 4\n 5\n 6\n-7\n+seven\n 8\n 9\n 10\n",
		},
		{
			"TwoChangesFarApart",
			files("f", long), files("f", strings.NewReplacer("2\n3\n", "2\nthree\n", "12\n", "twelve\n").Replace(long)),
			"--- a/f\n+++ b/f\n@@ -1,6 +1,6 @@\n 1\n 2\n-3\n+three\n 4\n 5\n 6\n" +
				"@@ -9,6 +9,6 @@\n 9\n 10\n 11\n-12\n+twelve\n 13\n 14\n",
		},
		{
			"AddedAndRemovedFile",
			files("gone", "x\n"), files("new", "y\n"),
			"--- a/gone\n+++ /dev/null\n@@ -1,1 +0,0 @@\n-x\n--- /dev/null\n+++ b/new\n@@ -0,0 +1,1 @@\n+y\n",
		},
		{
			"EscapeSequenceBidiControlAndNameWithANewline",
			nil, files("a\nb", "\x1b[2J\n‮\\\t\n"),
			"--- /dev/null\n+++ b/a\\x0ab\n@@ -0,0 +1,2 @@\n+\\x1b[2J\n+\\xe2\\x80\\xae\\\\\t\n",
		},
		{
			"FinalNewlineAlone",
			files("f", "x\n"), files("f", "x"),
			"--- a/f\n+++ b/f\n@@ -1,1 +1,1 @@\n-x\n+x\n\\ No newline at end of file\n",
		},
		{
			"FileHoldingANULByte",
			files("f", "abc"), files("f", "a\x00"),
			"--- a/f\n+++ b/f\nbinary file f: ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad -> " +
				"ffe9aaeaa2a2d5048174df0b80599ef0197ec024c4b051bc9860cff58ef7f9f3\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := unifiedDiff(tt.old, tt.new); got != tt.want {
				t.Errorf("unifiedDiff(%q, %q) = %q; want %q", tt.old, tt.new, got, tt.want)
			}
		})
	}
}

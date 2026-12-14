//go:build linux

// landlock_missing_linux_test.go drives tenter run on a kernel without the Landlock ABI tenter needs.
// Every other layer is as this machine enforces it.
// The kernel is this machine's own, or one the report is told of through landlockABIEnv.
// It covers the refusal or the line of such a start and what the start still confines.

package cli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/tenter"
)

// The kernel's refusal of each answer landlockABIEnv gives, as a start's lines word it.
const (
	olderKernelRefusal = "this kernel reports Landlock ABI 8, and tenter needs ABI 9; " +
		"way forward: boot a kernel of Linux 7.1 or later"
	absentLandlockRefusal = "Landlock is disabled or absent on this kernel: function not implemented; " +
		"way forward: boot a kernel of Linux 7.1 or later"
)

// landlockConsequenceUnderNamespaces is what a missing `landlock` lets through while the namespaces are enforced.
const landlockConsequenceUnderNamespaces = "; the program reaches every file you can, the approval store included, " +
	"and can approve its own change"

// requireLayersBesideLandlock skips t unless this machine enforces the layers these tests leave to it.
func requireLayersBesideLandlock(t *testing.T) {
	t.Helper()
	skipInNestedStart(t)
	namespacesError, procError := approval.ProbeNamespaces(nil)
	terminalError := tenter.CheckLegacyTIOCSTI(approval.ReadLegacyTIOCSTI(legacyTIOCSTIPath))
	if err := errors.Join(namespacesError, procError, terminalError); err != nil {
		t.Skipf("a layer beside landlock is missing here: %v", err)
	}
}

// withKernel answers env with the kernel's Landlock answer abiAnswer, or unchanged for this machine's own kernel.
func withKernel(env []string, abiAnswer string) []string {
	if abiAnswer == "" {
		return env
	}
	return append(env[:len(env):len(env)], landlockABIEnv+"="+abiAnswer)
}

// landlockNotEnforcedLine is the line of a start that goes on with landlock alone missing for refusal.
func landlockNotEnforcedLine(refusal string) string {
	return "tenter: not enforced: landlock (" + refusal + landlockConsequenceUnderNamespaces +
		"; once every process of this start has ended, remove " + approvalStoreForTests +
		" and approve each config directory again)\n"
}

func TestStartOnAKernelWithoutLandlockRefusesOrStartsSayingWhatIsMissing(t *testing.T) {
	requireLayersBesideLandlock(t)
	t.Parallel()
	sections := policySections(tenter.LocalTCPDeny, "PATH")
	type kernel struct {
		name string
		// abiAnswer is the value of landlockABIEnv, or empty for this machine's own kernel.
		abiAnswer string
		// refusal is why the kernel cannot run Landlock, or empty for a kernel that can.
		refusal string
	}
	machine := kernel{name: "ThisMachine"}
	if err := tenter.CheckKernel(tenter.LandlockABI()); err != nil {
		machine.refusal = strings.TrimPrefix(err.Error(), "tenter: ")
	}
	kernels := []kernel{
		machine,
		{"OlderABI", "8", olderKernelRefusal},
		{"LandlockAbsent", "ENOSYS", absentLandlockRefusal},
	}
	for _, k := range kernels {
		// A kernel with Landlock starts both approvals without a line.
		var startsWithLess, refusesTheDroppedLayer, refusesRequired, refusesGitCheck tenterResult
		config := writeConfigDir(t, systemGrants+sections)
		approveConfigDir(t, approvalStoreForTests, config, "", injectedReport(approval.LayerLandlock))
		enforcedConfig := writeConfigDir(t, systemGrants+sections)
		approveConfigDir(t, approvalStoreForTests, enforcedConfig, "", injectedReport(""))
		rows := []struct {
			name   string
			config string
			want   *tenterResult
		}{
			{"ApprovedWithoutLandlock", config, &startsWithLess},
			{"ApprovedWithLandlock", enforcedConfig, &refusesTheDroppedLayer},
		}
		if k.refusal != "" {
			startsWithLess = tenterResult{stderr: landlockNotEnforcedLine(k.refusal)}
			refusesTheDroppedLayer = tenterResult{
				stderr: "tenter: landlock was enforced when config " + enforcedConfig +
					" was approved and is missing now; run tenter approve\n",
				status: exitRefused,
			}
			required := writeConfigDir(t, "required: true\n"+systemGrants+sections)
			refusesRequired = tenterResult{
				stderr: "tenter: the grants file sets required: true, and a layer is missing: landlock (" + k.refusal +
					landlockConsequenceUnderNamespaces + "); way forward: restore the layer, " +
					"or drop required: true and approve again\n",
				status: exitRefused,
			}
			gitCheck := writeConfigDir(t, systemGrants+sections+"git_check:\n  work:\n    path: "+t.TempDir()+"\n")
			refusesGitCheck = tenterResult{
				stderr: "tenter: the grants file has a git_check section, and the landlock layer is missing (" + k.refusal +
					landlockConsequenceUnderNamespaces + "); without it the program could leave the start's cgroup " +
					"and stop or kill the git check's watcher; " +
					"way forward: restore the landlock layer, or drop git_check and approve again\n",
				status: exitRefused,
			}
			rows = append(rows, []struct {
				name   string
				config string
				want   *tenterResult
			}{
				{"RequiredRefuses", required, &refusesRequired},
				{"GitCheckRefuses", gitCheck, &refusesGitCheck},
			}...)
		}
		for _, row := range rows {
			want := *row.want
			t.Run(k.name+"/"+row.name, func(t *testing.T) {
				t.Parallel()
				env := withKernel(withConfigDir(os.Environ(), row.config), k.abiAnswer)
				if got := runTenterChild(t, env, "run", "--", "/bin/true"); got != want {
					t.Errorf("tenter run left %+v; want %+v", got, want)
				}
			})
		}
	}
}

func TestStartWithoutLandlockKeepsTheMountsTheNetworkNamespaceAndTheFilter(t *testing.T) {
	requireLayersBesideLandlock(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// anc holds a read-only file and directory, and keep the forbidden name, so the start pins both.
	anc, keep := filepath.Join(tree, "anc"), filepath.Join(tree, "keep")
	roDir := filepath.Join(anc, "ro-dir")
	for _, dir := range []string{roDir, keep} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	roFile := writeTestFile(t, anc, "ro-file", "read-only\n", 0o600)
	planted := filepath.Join(keep, "planted")
	ungranted := writeTestFile(t, t.TempDir(), "ungranted", "ungranted\n", 0o600)
	// The config directory lies under the write grant, so its read-only mount alone keeps it.
	config := filepath.Join(tree, "config")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	grantsFile := writeTestFile(t, config, "grants.yaml", systemGrants+pathGrant("probe", self, "exec")+
		pathGrant("proc", "/proc", "read")+pathGrant("tree", tree, "read, write")+
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")+
		"read_only:\n"+readOnlyEntry("file", roFile, "")+readOnlyEntry("dir", roDir, "")+
		readOnlyEntry("planted", planted, "forbid"), 0o600)
	approveConfigDir(t, approvalStoreForTests, config, "", injectedReport(approval.LayerLandlock))
	env := withKernel(withConfigDir(os.Environ(), config), "8")
	notEnforced := landlockNotEnforcedLine(olderKernelRefusal)

	// The subtests run one after the other: a forbidden path that appears ends every start of this config.
	t.Run("ReadOnlyPathsPinsNetworkAndFilterHold", func(t *testing.T) {
		// host is a listener of the host, which the program's network namespace alone keeps it from.
		host, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { host.Close() })
		operations := []struct{ operation, path, want string }{
			{"write", roFile, "EROFS"},
			{"create", filepath.Join(roDir, "new"), "EROFS"},
			{"write", grantsFile, "EROFS"},
			{"write", ungranted, "EROFS"},
			{"rename", anc, "EBUSY"},
			{"rename", keep, "EBUSY"},
			{"create", filepath.Join(tree, "sibling"), "done"},
			// Only Landlock keeps a file outside every grant from being read.
			{"read", ungranted, "done"},
		}
		// $0 is the test binary; the arguments after it are the file operations.
		script := `"$0" ` + readOnlyProbe + ` "$@"; "$0" ` + interfacesProbe +
			`; "$0" ` + connectTCPProbe + " " + host.Addr().String() +
			`; "$0" ` + connectTCPProbe + " 192.0.2.1:80" +
			`; "$0" ` + loopbackProbe + `; "$0" ` + confinedProbe + " plain"
		args := []string{"run", "--", "sh", "-c", script, self}
		var want strings.Builder
		for _, operation := range operations {
			args = append(args, operation.operation, operation.path)
			fmt.Fprintf(&want, "%s %s: %s\n", operation.operation, operation.path, operation.want)
		}
		// The TCP fence of local_tcp: deny is Landlock's, so the program's own loopback is open.
		want.WriteString("lo up\nECONNREFUSED\nENETUNREACH\nbound and connected\ntrue\n")

		got := runTenterChild(t, env, args...)

		if want := (tenterResult{stdout: want.String(), stderr: notEnforced}); got != want {
			t.Errorf("tenter %q left %+v; want %+v", args, got, want)
		}
		checkFileContent(t, roFile, "read-only\n")
		checkFileContent(t, ungranted, "ungranted\n")
	})

	t.Run("ForbiddenPathThatAppearsEndsTheStartAndIsRenamedAside", func(t *testing.T) {
		// The sleep outlasts the end of the start, which kills it.
		args := []string{"run", "--", "sh", "-c", `echo planted > "$0"; sleep 100`, planted}

		got := runTenterChild(t, env, args...)

		aside := renamedAside(t, planted)
		want := tenterResult{
			stderr: notEnforced +
				"tenter: " + planted + " appeared inside the start, where missing: forbid on planted keeps it from appearing; " +
				"the start is ended\n" +
				"tenter: " + planted + " appeared during the start, where missing: forbid on planted keeps it from appearing; " +
				"it is renamed to " + aside + "; check what it holds before you run git where it leads\n",
			status: exitRefused,
		}
		if got != want {
			t.Errorf("tenter %q left %+v; want %+v", args, got, want)
		}
		checkFileContent(t, aside, "planted\n")
	})
}

// landlockMissingEnv answers the environment of a start on a kernel of Landlock ABI 8.
// Its config directory holds grants and is approved with landlock missing.
func landlockMissingEnv(t *testing.T, grants string) []string {
	t.Helper()
	config := writeConfigDir(t, grants)
	approveConfigDir(t, approvalStoreForTests, config, "", injectedReport(approval.LayerLandlock))
	return withKernel(withConfigDir(os.Environ(), config), "8")
}

func TestNestedStartWithoutLandlockClaimsNoLandlock(t *testing.T) {
	t.Skip("gap: a nested start without landlock still prints that it adds its grants under Landlock and seccomp")
	requireLayersBesideLandlock(t)
	t.Parallel()
	env := landlockMissingEnv(t, systemGrants+policySections(tenter.LocalTCPDeny, "PATH"))

	got := runTenterChild(t, append(env, nestedEnv+"=1"), "run", "--", "/bin/true")

	if got.status != 0 || strings.Contains(got.stderr, "under Landlock") {
		t.Errorf("a nested start without landlock left %+v; want status 0 and no line adding grants under Landlock", got)
	}
}

func TestNotEnforcedLineNamesTheLocalTCPFenceItLoses(t *testing.T) {
	t.Skip("gap: the not-enforced line does not say that local_tcp: deny is not enforced without landlock")
	requireLayersBesideLandlock(t)
	t.Parallel()
	env := landlockMissingEnv(t, systemGrants+policySections(tenter.LocalTCPDeny, "PATH"))

	got := runTenterChild(t, env, "run", "--", "/bin/true")

	if got.status != 0 || !strings.Contains(got.stderr, "local_tcp") {
		t.Errorf("a start under local_tcp: deny without landlock left %+v; want status 0 and a line naming local_tcp", got)
	}
}

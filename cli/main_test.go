// main_test.go runs the command in process, standalone and mounted under `host`, and in a child copy of the test binary.
// It checks the command's exit status, its output and its confinement.

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/internal/landlocktest"
	"github.com/Knatte18/tenter/tenter"
)

// childEnv names the variable that, set to 1, turns the test binary into tenter run with the binary's arguments.
const childEnv = "TENTER_COMMAND_CHILD"

// parentEnv names the variable that, set to host beside childEnv, mounts the child's command under a command `host`.
const parentEnv = "TENTER_COMMAND_PARENT"

// settingPathEnv names the variable that, when set, names the file the child reads `dev.tty.legacy_tiocsti` from.
const settingPathEnv = "TENTER_COMMAND_SETTING"

// restrictionFailureEnv names the variable that, when set, holds the error the confined child's restriction fails with.
const restrictionFailureEnv = "TENTER_COMMAND_RESTRICTION_FAILURE"

// upstreamEnv names the variable that, when set, holds the TCP address the proxy dials for every tunnel.
// The proxy's resolver then answers one global address for every name, and its interface list is empty.
const upstreamEnv = "TENTER_COMMAND_UPSTREAM"

// outsideHostEnv names the variable that, when set, holds the TCP address of a stand-in for every outside host.
// The proxy then reaches each name realHostsEnv lists on the machine's network, and the stand-in for every other name.
const outsideHostEnv = "TENTER_COMMAND_OUTSIDE_HOST"

// realHostsEnv names the variable that lists, comma-separated, the names the proxy reaches on the machine's network.
// It counts only while outsideHostEnv is set.
const realHostsEnv = "TENTER_COMMAND_REAL_HOSTS"

// approvalStoreEnv names the variable that names the approval store a start checks its grants against.
// It stands in for the store under the user's home in the test process and every copy it starts.
const approvalStoreEnv = "TENTER_COMMAND_APPROVAL_STORE"

// registrationDirectoryEnv names the variable that names the directory a git_check start registers in.
// It stands in for the directory under the user's runtime directory in the test process and every copy it starts.
const registrationDirectoryEnv = "TENTER_COMMAND_REGISTRATION_DIRECTORY"

// holdTimeoutEnv, holdCheckDelayEnv and firstStopDelayEnv name the variables that set the hold timing seams.
// When set, they hold Go durations for holdTimeout, holdCheckDelayForTests and firstStopDelayForTests respectively.
// Every copy of the test binary that reads them takes the same timing.
const (
	holdTimeoutEnv    = "TENTER_COMMAND_HOLD_TIMEOUT"
	holdCheckDelayEnv = "TENTER_COMMAND_HOLD_CHECK_DELAY"
	firstStopDelayEnv = "TENTER_COMMAND_FIRST_STOP_DELAY"
)

// defaultProgramEnv names the variable that, when set, names the default program of the child copy's command.
const defaultProgramEnv = "TENTER_COMMAND_DEFAULT_PROGRAM"

// reportEnv names the variable that, when set, lists comma-separated the layers the child copy's report shows missing.
const reportEnv = "TENTER_COMMAND_REPORT"

// nestedEnv names the variable that, set to 1, makes the child copy's start nested in another tenter start.
// While reportEnv is set and this one is not, the start is not nested, whatever the machine shows.
const nestedEnv = "TENTER_COMMAND_NESTED"

// terminationGraceEnv names the variable that, when set, holds the child copy's termination grace as a Go duration.
const terminationGraceEnv = "TENTER_COMMAND_TERMINATION_GRACE"

// reportHoldEnv, childStartHoldEnv and restrictHoldEnv each name a variable that, when set, names a fifo.
// The child copy's start reads it before the layer report, the confined child's start or the child's restriction.
// That step goes on once a writer of the fifo has closed it.
const (
	reportHoldEnv     = "TENTER_COMMAND_REPORT_HOLD"
	childStartHoldEnv = "TENTER_COMMAND_CHILD_START_HOLD"
	restrictHoldEnv   = "TENTER_COMMAND_RESTRICT_HOLD"
)

// landlockABIEnv names the variable that, when set, answers the child copy's report for the kernel's Landlock ABI.
// It holds a number or ENOSYS.
const landlockABIEnv = "TENTER_COMMAND_LANDLOCK_ABI"

// fakeUpstreamAddress is the address the fake resolver answers for every name.
var fakeUpstreamAddress = netip.MustParseAddr("93.184.216.34")

// proxyPort is the port the proxy of a test's grants file listens on, inside the program's network namespace.
const proxyPort = 3128

// probes maps a probe's name, as the test binary's first argument, to the body the binary runs in place of its tests.
// The body takes the arguments after the name; a file only one platform compiles adds its own probes.
var probes = map[string]func(args []string) int{connectClientArg: connectUnixSocket}

// runWrapper, when set, runs the command root in place of runUnderTest when the child copy's verb is run.
// It answers the exit status the copy takes; a file only one platform compiles sets it.
var runWrapper func(root *cobra.Command) int

// usageLine is the line tenter prints after a usage error's text.
const usageLine = "; usage: tenter run [--set <name>=<value>]... [--label <text>] [--] [<program> [<args>]]\n"

// mountedUsageLine is the line tenter prints after a usage error's text under a command named `host`.
const mountedUsageLine = "; usage: host tenter run [--set <name>=<value>]... [--label <text>] [--] [<program> [<args>]]\n"

// systemGrants is the body of a grants file that lets /bin/sh and the programs it starts load and run.
// It also lets them write to /dev/null.
const systemGrants = "grants:\n" +
	"  usr:\n    kind: path\n    path: /usr\n    access: [exec]\n" +
	"  bin:\n    kind: path\n    path: /bin\n    access: [exec]\n" +
	"  lib:\n    kind: path\n    path: /lib\n    access: [exec]\n" +
	"  lib64:\n    kind: path\n    path: /lib64\n    access: [exec]\n" +
	"  etc:\n    kind: path\n    path: /etc\n    access: [read]\n" +
	"  dev-null:\n    kind: path\n    path: /dev/null\n    access: [read, write]\n"

// policySections answers the env and network sections of a grants file that keep the names keep.
// The sections give the program no network and set network.local_tcp to localTCP.
func policySections(localTCP string, keep ...string) string {
	return "env:\n  keep: [" + strings.Join(keep, ", ") + "]\n" +
		"network:\n  access: none\n  local_tcp: " + localTCP + "\n"
}

// proxyPolicySections answers the env and network sections of a grants file that keep the names keep.
// The sections serve the network through a proxy on proxyPort that tunnels to port 443 and logs no budget.
// The proxy writes its events to the file events, and the sections set network.local_tcp to localTCP.
func proxyPolicySections(localTCP, events string, keep ...string) string {
	return "env:\n  keep: [" + strings.Join(keep, ", ") + "]\n" +
		"network:\n  access: proxy\n  local_tcp: " + localTCP + "\n" +
		"  proxy:\n    port: " + strconv.Itoa(proxyPort) + "\n    events: " + events + "\n" +
		"    untrusted:\n      ports: [443]\n      mode: log\n"
}

// quietCommand is a command of `host` that takes any arguments, prints nothing and succeeds.
const quietCommand = "quiet"

// probeRoleCommand reports whether args, the test binary's arguments, run a probe role of the command.
func probeRoleCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	last := args[len(args)-1]
	return last == approval.NamespacesProbeRole || last == approval.ConfinementProbeRole
}

func TestMain(m *testing.M) {
	// A copy of the binary takes the store its caller names and creates none: a confined copy may write nowhere.
	approvalStoreForTests = os.Getenv(approvalStoreEnv)
	storeNamed := approvalStoreForTests != ""
	if !storeNamed {
		approvalStoreForTests = filepath.Join(os.TempDir(), "tenter-test-approval-store")
	}
	approval.StoreForTests = approvalStoreForTests
	if answer := os.Getenv(landlockABIEnv); answer != "" {
		approval.LandlockABIForTests = func() (int, error) { return landlockABIAnswer(answer) }
	}
	registrationDirectoryForTests = os.Getenv(registrationDirectoryEnv)
	if err := setHoldTimingFromEnvironment(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	// A probe starts the test binary again, which would otherwise run the tests.
	if probeRoleCommand(os.Args[1:]) {
		root := newCommand(legacyTIOCSTIPath, realConfinement)
		if len(os.Args[1:]) > 1 {
			root = newHostRoot(root)
		}
		os.Exit(runUnderTest(root))
	}
	if len(os.Args) > 1 {
		if probe := probes[os.Args[1]]; probe != nil {
			os.Exit(probe(os.Args[2:]))
		}
	}
	if os.Getenv(childEnv) == "1" {
		settingPath := legacyTIOCSTIPath
		if path := os.Getenv(settingPathEnv); path != "" {
			settingPath = path
		}
		var with []Option
		if program := os.Getenv(defaultProgramEnv); program != "" {
			with = append(with, WithDefaultProgram(program))
		}
		root := newCommand(settingPath, confinementUnderTest(), with...)
		if os.Getenv(parentEnv) == "host" {
			root = newHostRoot(root)
		}
		if runWrapper != nil && len(os.Args) > 1 && os.Args[1] == runVerb {
			os.Exit(runWrapper(root))
		}
		os.Exit(runUnderTest(root))
	}
	if storeNamed {
		os.Exit(runWithRegistrationDirectory(m))
	}
	os.Exit(runWithFreshStore(m))
}

// landlockABIAnswer answers what a kernel's Landlock ABI request gives for answer, a value of landlockABIEnv.
func landlockABIAnswer(answer string) (int, error) {
	if answer == "ENOSYS" {
		return 0, syscall.ENOSYS
	}
	abi, err := strconv.Atoi(answer)
	if err != nil {
		panic(fmt.Sprintf("%s holds %q, which is no answer of the kernel: %v", landlockABIEnv, answer, err))
	}
	return abi, nil
}

// setHoldTimingFromEnvironment sets the hold timing seams from the variables that name them.
// It leaves the others as they are.
func setHoldTimingFromEnvironment() error {
	for _, seam := range []struct {
		name   string
		target *time.Duration
	}{
		{holdTimeoutEnv, &holdTimeout}, {holdCheckDelayEnv, &holdCheckDelayForTests}, {firstStopDelayEnv, &firstStopDelayForTests},
	} {
		value := os.Getenv(seam.name)
		if value == "" {
			continue
		}
		duration, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("%s: %w", seam.name, err)
		}
		*seam.target = duration
	}
	return nil
}

func TestRegistrationDirectoryAtAnswersTheDirectoryToStartsThatMakeItTogether(t *testing.T) {
	const starts = 200
	for range starts {
		dir := filepath.Join(t.TempDir(), "tenter")
		var group sync.WaitGroup
		errs := make([]error, 2)
		gate := make(chan struct{})
		for index := range errs {
			group.Add(1)
			go func() {
				defer group.Done()
				<-gate
				_, errs[index] = registrationDirectoryAt(dir)
			}()
		}
		close(gate)
		group.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("registrationDirectoryAt(%q) failed for a start beside another: %v", dir, err)
			}
		}
	}
}

// runWithRegistrationDirectory runs the tests against the registration directory registrationDirectoryEnv names.
// Without one it makes a directory under os.TempDir() and removes it once the tests have run.
// The copies a test starts with the test's environment take the same directory.
func runWithRegistrationDirectory(m *testing.M) int {
	if registrationDirectoryForTests != "" {
		return m.Run()
	}
	dir, err := os.MkdirTemp("", "tenter-test-registrations-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "make the registration directory: %v\n", err)
		return 2
	}
	defer os.RemoveAll(dir)
	registrationDirectoryForTests = dir
	if err := os.Setenv(registrationDirectoryEnv, dir); err != nil {
		fmt.Fprintf(os.Stderr, "set %s: %v\n", registrationDirectoryEnv, err)
		return 2
	}
	return m.Run()
}

// runWithFreshStore runs the tests against a new approval store, which it removes once they have run.
func runWithFreshStore(m *testing.M) int {
	// No test grants a path over this directory, so it refuses no test's grants.
	store, err := os.MkdirTemp("", "tenter-test-approval-store-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "make the approval store: %v\n", err)
		return 2
	}
	defer os.RemoveAll(store)
	// The writers' lock lies beside the store.
	defer os.Remove(store + ".lock")
	approvalStoreForTests, approval.StoreForTests = store, store
	// The copies a test starts with the test's environment take the same store.
	if err := os.Setenv(approvalStoreEnv, store); err != nil {
		fmt.Fprintf(os.Stderr, "set %s: %v\n", approvalStoreEnv, err)
		return 2
	}
	return runWithRegistrationDirectory(m)
}

// runUnderTest executes root with the test binary's arguments and answers the exit status the run takes.
// It prints the line of an error that is no *ExitError on standard error.
func runUnderTest(root *cobra.Command) int {
	root.SetArgs(os.Args[1:])
	err := root.Execute()
	var exit *ExitError
	if err != nil && !errors.As(err, &exit) {
		fmt.Fprintf(os.Stderr, "tenter: %s\n", err)
	}
	return ExitStatus(err)
}

// newHostRoot answers a command named `host` that holds tenter as its child.
// Its persistent hooks fail, so a run of the child that runs one of them fails.
func newHostRoot(tenter *cobra.Command) *cobra.Command {
	refuse := func(*cobra.Command, []string) error { return errors.New("a persistent hook of the host ran") }
	host := &cobra.Command{
		Use: "host", SilenceErrors: true, SilenceUsage: true, PersistentPreRunE: refuse, PersistentPostRunE: refuse,
	}
	accept := func(*cobra.Command, []string) error { return nil }
	quiet := &cobra.Command{
		Use: quietCommand, Hidden: true, DisableFlagParsing: true, Args: cobra.ArbitraryArgs,
		PersistentPreRunE: accept, PersistentPostRunE: accept, RunE: accept,
	}
	host.AddCommand(tenter, quiet)
	return host
}

// confinementUnderTest answers the confinement of the command.
// When restrictionFailureEnv is set, its restriction fails with that variable's text instead.
// When upstreamEnv is set, its proxy reaches the fake network fakeUpstreamNetwork answers for that variable's address.
// When outsideHostEnv is set, its proxy reaches the network outsideHostNetwork answers for it and realHostsEnv.
// When reportEnv is set, its report is the one injectedReport answers for that variable's layers,
// and its start is not nested.
// When nestedEnv is 1, its start is nested.
// When terminationGraceEnv is set, its termination grace is that variable's duration.
// When reportHoldEnv, childStartHoldEnv or restrictHoldEnv is set, that step waits for its fifo first.
func confinementUnderTest() confinement {
	steps := realConfinement
	if missing := os.Getenv(reportEnv); missing != "" {
		steps.report = func([]string, string) approval.Report { return injectedReport(missing) }
		steps.nested = func([]string) bool { return false }
	}
	if os.Getenv(nestedEnv) == "1" {
		steps.nested = func([]string) bool { return true }
	}
	if grace := os.Getenv(terminationGraceEnv); grace != "" {
		parsed, err := time.ParseDuration(grace)
		if err != nil {
			panic(fmt.Sprintf("%s holds %q, which is no duration: %v", terminationGraceEnv, grace, err))
		}
		steps.terminationGrace = parsed
	}
	if text := os.Getenv(restrictionFailureEnv); text != "" {
		steps.restrict = func([]tenter.Rule, tenter.TCPFence, landlock.Filter, ...uint16) error { return errors.New(text) }
	}
	if upstream := os.Getenv(upstreamEnv); upstream != "" {
		steps.proxyNetwork = fakeUpstreamNetwork(upstream)
	}
	if outsideHost := os.Getenv(outsideHostEnv); outsideHost != "" {
		steps.proxyNetwork = outsideHostNetwork(outsideHost, strings.Split(os.Getenv(realHostsEnv), ","))
	}
	// A hold is a read of its fifo, which returns once the fifo's writer has closed it.
	held := func(fifo string) { _, _ = os.ReadFile(fifo) }
	if fifo := os.Getenv(reportHoldEnv); fifo != "" {
		report := steps.report
		steps.report = func(commandPath []string, settingPath string) approval.Report {
			held(fifo)
			return report(commandPath, settingPath)
		}
	}
	if fifo := os.Getenv(childStartHoldEnv); fifo != "" {
		start := steps.startChild
		steps.startChild = func(child *exec.Cmd) error {
			held(fifo)
			return start(child)
		}
	}
	if fifo := os.Getenv(restrictHoldEnv); fifo != "" {
		restrict, withoutLandlock := steps.restrict, steps.restrictWithoutLandlock
		steps.restrict = func(rules []tenter.Rule, tcp tenter.TCPFence, filter landlock.Filter, ports ...uint16) error {
			held(fifo)
			return restrict(rules, tcp, filter, ports...)
		}
		steps.restrictWithoutLandlock = func(filter landlock.Filter) error {
			held(fifo)
			return withoutLandlock(filter)
		}
	}
	return steps
}

// injectedReport answers a report that misses the layers named in missing, a comma-separated list.
// Each of them has the reason `injected`, and the other layers are enforced.
func injectedReport(missing string) approval.Report {
	report := everyLayerMissing()
	names := strings.Split(missing, ",")
	for i, layer := range report.Layers {
		if slices.Contains(names, layer.Name) {
			report.Layers[i].Reason = "injected"
		} else {
			report.Layers[i].Enforced = true
		}
	}
	return report
}

// everyLayerMissing answers a report that shows no layer enforced.
func everyLayerMissing() approval.Report {
	return approval.Report{Layers: []approval.Layer{
		{Name: approval.LayerLandlock}, {Name: approval.LayerNamespaces}, {Name: approval.LayerProc},
		{Name: approval.LayerTerminal},
	}}
}

// outsideHostNetwork answers the machine's own proxy network, but for every name realHosts does not list:
// the proxy resolves such a name to fakeUpstreamAddress and reaches the TCP address outsideHost in its place.
func outsideHostNetwork(outsideHost string, realHosts []string) tenter.ProxyNetwork {
	network := tenter.SystemProxyNetwork()
	resolve, dial := network.Resolve, network.Dial
	var dialer net.Dialer
	network.Resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if slices.Contains(realHosts, strings.ToLower(host)) {
			return resolve(ctx, host)
		}
		return []netip.Addr{fakeUpstreamAddress}, nil
	}
	network.Dial = func(ctx context.Context, address netip.AddrPort) (net.Conn, error) {
		if address.Addr() == fakeUpstreamAddress {
			return dialer.DialContext(ctx, "tcp", outsideHost)
		}
		return dial(ctx, address)
	}
	return network
}

// fakeUpstreamNetwork answers a proxy network that resolves every name to fakeUpstreamAddress and lists no interface.
// It dials the TCP address upstream in place of every address.
func fakeUpstreamNetwork(upstream string) tenter.ProxyNetwork {
	var dialer net.Dialer
	return tenter.ProxyNetwork{
		Resolve: func(context.Context, string) ([]netip.Addr, error) { return []netip.Addr{fakeUpstreamAddress}, nil },
		Dial: func(ctx context.Context, _ netip.AddrPort) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", upstream)
		},
		InterfacePrefixes: func() ([]netip.Prefix, error) { return nil, nil },
	}
}

// tenterResult is what a run of tenter left: its standard output and error, and its exit status.
type tenterResult struct {
	stdout string
	stderr string
	status int
}

// runTenterChild runs tenter with args in a child copy of the test binary and answers what the run left.
// The child's environment is env, a list of NAME=value entries, with childEnv set.
func runTenterChild(t testing.TB, env []string, args ...string) tenterResult {
	t.Helper()
	return runTenterChildHolding(t, env, nil, args...)
}

// runTenterChildHolding is runTenterChild with files passed to the child as its descriptors from 3 on.
func runTenterChildHolding(t testing.TB, env []string, files []*os.File, args ...string) tenterResult {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, args...)
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
	child.ExtraFiles = files
	var stdout, stderr bytes.Buffer
	child.Stdout = &stdout
	child.Stderr = &stderr
	var exitErr *exec.ExitError
	if err := child.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("run tenter %q: %v", args, err)
	}
	return tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}
}

// requireRestriction skips or fails t unless the kernel and its terminal input setting let tenter restrict a program.
// It skips t in a test process that runs nested in a tenter start.
func requireRestriction(t testing.TB) {
	t.Helper()
	skipInNestedStart(t)
	landlocktest.Require(t, tenter.CheckLegacyTIOCSTI(approval.ReadLegacyTIOCSTI(legacyTIOCSTIPath)))
}

// skipInNestedStart skips t when the test process runs nested in a tenter start.
// A start run there takes the outer start's namespaces and /proc and prints a line saying so, and approve refuses.
// The outer start may also refuse a loopback bind.
func skipInNestedStart(t testing.TB) {
	t.Helper()
	if approval.Nested(nil) {
		t.Skip("the test runs nested in a tenter start; run it outside every start")
	}
}

// readOnlyEntry answers the lines of the entry name of a grants file's read_only section, naming path.
// A missing other than empty adds the entry's missing key with that value.
func readOnlyEntry(name, path, missing string) string {
	entry := "  " + name + ":\n    path: " + path + "\n"
	if missing != "" {
		entry += "    missing: " + missing + "\n"
	}
	return entry
}

// writeConfigDir writes body as the grants file of a new config directory and answers the directory.
// The directory's path has every symbolic link resolved, as the start names it in its lines.
// It approves the directory with every layer missing, so a start passes the check on any machine.
func writeConfigDir(t testing.TB, body string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, configdir.GrantsFileName, body, 0o600)
	approveConfigDir(t, approvalStoreForTests, dir, "", everyLayerMissing())
	return dir
}

// approveConfigDir writes to store the approval of the regular files dir holds now, with commit and report.
func approveConfigDir(t testing.TB, store, dir, commit string, report approval.Report) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		if files[entry.Name()], err = os.ReadFile(filepath.Join(dir, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	err = approval.Write(store, approval.Entry{
		Dir: dir, Files: files, Hash: approval.Hash(files), Report: report, Commit: commit,
	})
	if err != nil {
		t.Fatal(err)
	}
}

// makeApprovalStanding rewrites the approval store holds of the config directory dir as a standing one.
func makeApprovalStanding(t testing.TB, store, dir string) {
	t.Helper()
	entry, err := approval.Read(store, dir)
	if err != nil {
		t.Fatal(err)
	}
	entry.Standing = true
	if err := approval.Write(store, entry); err != nil {
		t.Fatal(err)
	}
}

// withConfigDir answers env, a list of NAME=value entries, with TENTER_CONFIG_DIR naming the config directory dir.
func withConfigDir(env []string, dir string) []string {
	return append(env[:len(env):len(env)], configdir.Variable+"="+dir)
}

// writeTestFile writes content to the file name in dir with mode and answers its path.
func writeTestFile(t testing.TB, dir, name, content string, mode fs.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// runGit runs git with args in dir, with no configuration of the machine.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", slices.Concat([]string{
		"-c", "user.name=tenter", "-c", "user.email=tenter@example.invalid", "-c", "commit.gpgsign=false",
		"-c", "init.defaultBranch=main",
	}, args)...)
	command.Dir = dir
	command.Env = append(os.Environ(), "HOME="+dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

// makeCommittedRepository makes a repository with git at dir, holding one committed file.
func makeCommittedRepository(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "f", "f\n", 0o600)
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "add", "f")
	runGit(t, dir, "commit", "-q", "-m", "first")
}

// newWorkDir makes a start root holding a config directory and answers both paths.
// Each path has every symbolic link resolved.
func newWorkDir(t *testing.T) (workDir, configDir string) {
	t.Helper()
	workDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configDir = filepath.Join(workDir, configdir.DirName)
	// The .git entry keeps the start root here wherever the temporary directory lies.
	for _, dir := range []string{filepath.Join(workDir, ".git"), configDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, configDir, configdir.GrantsFileName, systemGrants, 0o600)
	return workDir, configDir
}

// approveWorkDir writes the approval of configDir, a config directory newWorkDir made, to the test store.
// The approved report shows `namespaces` as namespacesEnforced says and every other layer missing.
func approveWorkDir(t *testing.T, configDir string, namespacesEnforced bool) {
	t.Helper()
	files := map[string][]byte{configdir.GrantsFileName: []byte(systemGrants)}
	err := approval.Write(approvalStoreForTests, approval.Entry{
		Dir:   configDir,
		Files: files,
		Hash:  approval.Hash(files),
		Report: approval.Report{Layers: []approval.Layer{
			{Name: approval.LayerLandlock},
			{Name: approval.LayerNamespaces, Enforced: namespacesEnforced},
			{Name: approval.LayerProc},
			{Name: approval.LayerTerminal},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCheckApprovalAnswersTheStartsSentinels(t *testing.T) {
	if os.Getenv(configdir.Variable) != "" {
		t.Skip(configdir.Variable + " is set, which names the config directory in place of the test's")
	}
	t.Parallel()
	tests := []struct {
		name string
		// approve, when set, approves the config directory before the check.
		approve     func(t *testing.T, configDir string)
		commandPath []string
		wantIs      error
		// wantLine is the refusal's line with %s for the config directory, or empty for no refusal.
		wantLine string
	}{
		{
			name:     "NotApproved",
			wantIs:   tenter.ErrNotApproved,
			wantLine: "tenter: config %s is not approved; run tenter approve from a terminal outside tenter",
		},
		{
			name:    "ApprovedWithEveryLayerMissingPasses",
			approve: func(t *testing.T, configDir string) { approveWorkDir(t, configDir, false) },
		},
		{
			name:        "NamespacesEnforcedAtApprovalAndProbeReachingNoRole",
			approve:     func(t *testing.T, configDir string) { approveWorkDir(t, configDir, true) },
			commandPath: []string{"elsewhere"},
			wantIs:      tenter.ErrLayerDropped,
			wantLine:    "tenter: namespaces was enforced when config %s was approved and is missing now; run tenter approve",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			workDir, configDir := newWorkDir(t)
			if tt.approve != nil {
				tt.approve(t, configDir)
			}

			err := tenter.CheckApproval(tt.commandPath, workDir)

			if tt.wantLine == "" {
				if err != nil {
					t.Errorf("CheckApproval(%q) = %v; want nil", tt.commandPath, err)
				}
				return
			}
			want := fmt.Sprintf(tt.wantLine, configDir)
			if !errors.Is(err, tt.wantIs) || err.Error() != want {
				t.Errorf("CheckApproval(%q) = %v; want %q matching %v", tt.commandPath, err, want, tt.wantIs)
			}
		})
	}
}

func TestExitStatusAnswersTheCarriedStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"Nil", nil, 0},
		{"WrappedExitError", fmt.Errorf("run: %w", &ExitError{Status: 3}), 3},
		{"OtherError", errors.New("boom"), 125},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ExitStatus(tt.err); got != tt.want {
				t.Errorf("ExitStatus(%v) = %d; want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestUsageErrorExits125WithOneLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		mounted    bool
		args       []string
		wantStderr string
	}{
		{"NoVerb", false, []string{}, "tenter: no verb given" + usageLine},
		{"UnknownVerb", false, []string{"start", "--", "/bin/true"}, `tenter: unknown verb "start"` + usageLine},
		{"HelpVerb", false, []string{"help"}, `tenter: unknown verb "help"` + usageLine},
		{"SeparatorBeforeTheVerb", false, []string{"--", "run"}, `tenter: unknown verb "--"` + usageLine},
		{"NoProgram", false, []string{"run"}, "tenter: no program given" + usageLine},
		{"NoProgramAfterSeparator", false, []string{"run", "--"}, "tenter: no program given" + usageLine},
		{
			"GrantsFlag", false, []string{"run", "--grants", "g", "--", "/bin/true"},
			"tenter: unknown flag: --grants" + usageLine,
		},
		{"SetWithoutValue", false, []string{"run", "--set"}, "tenter: flag needs an argument: --set" + usageLine},
		{
			"SetWithoutAName", false, []string{"run", "--set", "/srv/repo", "--", "/bin/true"},
			`tenter: --set "/srv/repo" names no placeholder; give it as <name>=<value>` + usageLine,
		},
		{
			"SetTwiceForOneName", false, []string{"run", "--set", "repo=/a", "--set=repo=/b", "--", "/bin/true"},
			"tenter: --set names the placeholder repo twice; give each once" + usageLine,
		},
		{
			"EmptyLabel", false, []string{"run", "--label=", "--", "/bin/true"},
			"tenter: --label is empty; give a label or leave the flag out" + usageLine,
		},
		{
			"LabelWithALineBreak", false, []string{"run", "--label", "hub/run\n{\"event\":\"end\"}", "--", "/bin/true"},
			`tenter: --label "hub/run\n{\"event\":\"end\"}" holds a control character or a byte that is no UTF-8; ` +
				"give printable text" + usageLine,
		},
		{
			"LabelPastTheCap", false, []string{"run", "--label", strings.Repeat("a", 257), "--", "/bin/true"},
			"tenter: --label holds 257 bytes; give at most 256" + usageLine,
		},
		{"UnknownFlag", false, []string{"run", "--all", "--", "/bin/true"}, "tenter: unknown flag: --all" + usageLine},
		{"UnknownFlagBeforeTheVerb", false, []string{"--all", "run"}, "tenter: unknown flag: --all" + usageLine},
		{"MountedNoVerb", true, []string{"tenter"}, "host tenter: no verb given" + mountedUsageLine},
		{"MountedUnknownVerb", true, []string{"tenter", "frob"}, `host tenter: unknown verb "frob"` + mountedUsageLine},
		{"MountedHelpVerb", true, []string{"tenter", "help"}, `host tenter: unknown verb "help"` + mountedUsageLine},
		{"MountedNoProgram", true, []string{"tenter", "run"}, "host tenter: no program given" + mountedUsageLine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := Command()
			if tt.mounted {
				root = newHostRoot(root)
			}
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs(tt.args)

			err := root.Execute()

			var exit *ExitError
			if !errors.As(err, &exit) || exit.Status != 125 {
				t.Errorf("tenter %q returned %v; want an *ExitError with status 125", tt.args, err)
			}
			if got := stderr.String(); got != tt.wantStderr {
				t.Errorf("tenter %q wrote %q as its error; want %q", tt.args, got, tt.wantStderr)
			}
			if got := stdout.String(); got != "" {
				t.Errorf("tenter %q wrote %q as its output; want nothing", tt.args, got)
			}
		})
	}
}

// availableCommands answers the names the `Available Commands` list of the help text help holds.
func availableCommands(help string) []string {
	_, list, found := strings.Cut(help, "Available Commands:\n")
	if !found {
		return nil
	}
	list, _, _ = strings.Cut(list, "\n\n")
	var names []string
	for _, line := range strings.Split(list, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			names = append(names, fields[0])
		}
	}
	return names
}

func TestCommandWritesHelpAndFailuresToItsOwnWriters(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		mounted bool
		args    []string
		// wantLine, when set, is a whole line of the output.
		wantLine string
		// wantListed, when set, is a command the output's list of commands names.
		wantListed string
		// unwantedListed, when set, is a command that list does not name.
		unwantedListed string
		// unwantedText, when set, is a text the output does not hold.
		unwantedText string
	}{
		{
			name: "MountedRunHelp", mounted: true, args: []string{"tenter", "run", "--help"},
			wantLine: "  host tenter run [--set <name>=<value>]... [--label <text>] [--] [<program> [<args>]]",
		},
		{
			name: "MountedHelp", mounted: true, args: []string{"tenter", "--help"},
			wantListed: "run", unwantedText: "__tenter-",
		},
		{name: "HostHelp", mounted: true, args: []string{"--help"}, wantListed: "tenter"},
		{name: "Help", args: []string{"--help"}, wantListed: "run", unwantedListed: "help"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := Command()
			if tt.mounted {
				root = newHostRoot(root)
			}
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs(tt.args)

			err := root.Execute()

			if err != nil {
				t.Errorf("tenter %q returned %v; want nil", tt.args, err)
			}
			if got := stderr.String(); got != "" {
				t.Errorf("tenter %q wrote %q as its error; want nothing", tt.args, got)
			}
			output := stdout.String()
			if tt.wantLine != "" && !slices.Contains(strings.Split(output, "\n"), tt.wantLine) {
				t.Errorf("tenter %q wrote %q; want the line %q", tt.args, output, tt.wantLine)
			}
			listed := availableCommands(output)
			if tt.wantListed != "" && !slices.Contains(listed, tt.wantListed) {
				t.Errorf("tenter %q lists the commands %q; want %q among them", tt.args, listed, tt.wantListed)
			}
			if tt.unwantedListed != "" && slices.Contains(listed, tt.unwantedListed) {
				t.Errorf("tenter %q lists the commands %q; want %q left out", tt.args, listed, tt.unwantedListed)
			}
			if tt.unwantedText != "" && strings.Contains(output, tt.unwantedText) {
				t.Errorf("tenter %q wrote %q; want no %q", tt.args, output, tt.unwantedText)
			}
		})
	}
}

func TestRunExitsWithTheProgramsStatusOrItsOwnWithOneLine(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sections := policySections(tenter.LocalTCPDeny, "PATH")
	config := writeConfigDir(t, systemGrants+sections)
	badAccess := writeConfigDir(t, "grants:\n  scratch:\n    kind: path\n    path: /srv/scratch\n    access: [fly]\n"+sections)
	unknownKey := writeConfigDir(t, "grants:\n  scratch:\n    kind: path\n    path: /srv/scratch\n    acces: [read]\n"+sections)
	ungranted := writeTestFile(t, dir, "ungranted", "#!/bin/sh\nexit 0\n", 0o700)
	relativeEntry := filepath.Join(dir, "relative")
	if err := os.Mkdir(relativeEntry, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, relativeEntry, "tenter-test-relative-program", "#!/bin/sh\nexit 0\n", 0o700)
	workDir, err := os.Getwd()
	if err == nil {
		workDir, err = filepath.EvalSymlinks(workDir)
	}
	if err != nil {
		t.Fatal(err)
	}
	// The child runs in the test's working directory, from which this entry leads to relativeEntry.
	relativePath, err := filepath.Rel(workDir, relativeEntry)
	if err != nil {
		t.Fatal(err)
	}
	settingAt1 := writeTestFile(t, dir, "legacy_tiocsti", "1\n", 0o600)
	eventsDir := filepath.Join(dir, "events")
	if err := os.Mkdir(eventsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(eventsDir, "events.jsonl")
	eventsUnderWrite := writeConfigDir(t, systemGrants+
		pathGrant("events", eventsDir, "write")+proxyPolicySections(tenter.LocalTCPDeny, events, "PATH"))
	loginDir := filepath.Join(dir, "login")
	if err := os.Mkdir(loginDir, 0o700); err != nil {
		t.Fatal(err)
	}
	login := writeTestFile(t, loginDir, ".credentials.json", `{"oauth":{"accessToken":"token"}}`, 0o600)
	marker := writeTestFile(t, dir, "route-marker", "marker\n", 0o600)
	exceptOnAFile := writeConfigDir(t, systemGrants+
		"  marker:\n    kind: path\n    path: "+marker+"\n    access: [read]\n    except: [child]\n"+sections)
	tokenUnderWrite := writeConfigDir(t, systemGrants+
		pathGrant("login", loginDir, "read, write")+
		proxyPolicySections(tenter.LocalTCPDeny, filepath.Join(dir, "token-events.jsonl"), "PATH")+
		"    trusted:\n      claude:\n        upstream: api.anthropic.com\n"+
		"        credential: {header: X-Route, file: "+marker+"}\n        headers: [Authorization]\n"+
		"        allow: ['POST /v1/messages']\n"+
		"        authorization_tokens: [{file: "+login+", field: oauth.accessToken}]\n")
	storeParent := filepath.Join(dir, "home")
	store := filepath.Join(storeParent, "approved")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	repoOverStore := writeConfigDir(t, "placeholders:\n  repo: {kind: dir}\n"+systemGrants+
		"  repo:\n    kind: path\n    path: '${repo}'\n    access: [read, write]\n"+sections)
	// The row that names store checks the approval there.
	approveConfigDir(t, store, repoOverStore, "", everyLayerMissing())
	entryNamedLikeTheConfigDirectory := writeConfigDir(t, systemGrants+sections+
		"read_only:\n"+readOnlyEntry(configDirectoryEntry, dir, ""))
	// linkedConfig is a link, in a write-granted directory, to an approved config directory.
	linkedParent := filepath.Join(dir, "linked")
	linkedTarget, linkedConfig := filepath.Join(linkedParent, "cfg"), filepath.Join(linkedParent, "_tenter")
	if err := os.MkdirAll(linkedTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, linkedTarget, configdir.GrantsFileName,
		systemGrants+pathGrant("linked", linkedParent, "read, write")+sections, 0o600)
	approveConfigDir(t, approvalStoreForTests, linkedTarget, "", everyLayerMissing())
	if err := os.Symlink(linkedTarget, linkedConfig); err != nil {
		t.Fatal(err)
	}
	linkedRefusal := "tenter: the read-only path tenter-config reaches " + linkedConfig + " through the link " +
		linkedConfig + ", which lies in a directory the grant linked covers with write or socket; " +
		"the program could replace the link and point the path elsewhere\n"
	// plainLink is a link, outside every write grant, to an approved config directory.
	plainTarget, plainLink := filepath.Join(dir, "plain-cfg"), filepath.Join(dir, "plain-link")
	if err := os.Mkdir(plainTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, plainTarget, configdir.GrantsFileName, systemGrants+sections, 0o600)
	approveConfigDir(t, approvalStoreForTests, plainTarget, "", everyLayerMissing())
	if err := os.Symlink(plainTarget, plainLink); err != nil {
		t.Fatal(err)
	}
	envSet := writeConfigDir(t, systemGrants+"env:\n  keep: [PATH]\n  set: {GIVEN: ~/given, LITERAL: a~/b}\n"+
		"network:\n  access: none\n  local_tcp: deny\n")
	absent := filepath.Join(dir, "absent")
	gitCheckOnAMissingPath := writeConfigDir(t, systemGrants+sections+"git_check:\n  work:\n    path: "+absent+"\n")
	plantDir := filepath.Join(dir, "plant")
	if err := os.Mkdir(plantDir, 0o700); err != nil {
		t.Fatal(err)
	}
	withoutGitCheck := writeConfigDir(t, systemGrants+pathGrant("plant", plantDir, "read, write")+sections)
	own, err := cgroup.OwnDirectory()
	if err != nil {
		t.Fatal(err)
	}
	gitCheckOnPlantDir := "git_check:\n  work:\n    path: " + plantDir + "\n"
	nestedGitCheck := writeConfigDir(t, systemGrants+sections+gitCheckOnPlantDir)
	grantOnOwnCgroup := writeConfigDir(t, systemGrants+pathGrant("cgroup", own, "read")+sections+gitCheckOnPlantDir)
	// Each snapshot refusal has a git_check tree of its own, named work, below dir, with a directory beside it.
	// A write grant covers both, and the tree is laid out by build.
	refusal := func(name string, build func(tree, outside string)) (config, tree, outside string) {
		parent := filepath.Join(dir, name)
		tree, outside = filepath.Join(parent, "tree"), filepath.Join(parent, "outside")
		for _, made := range []string{tree, outside} {
			if err := os.MkdirAll(made, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		build(tree, outside)
		config = writeConfigDir(t, systemGrants+pathGrant("parent", parent, "read, write")+sections+
			"git_check:\n  work:\n    path: "+tree+"\n")
		return config, tree, outside
	}
	// skipped maps the name of a row that cannot run on this machine to why.
	skipped := map[string]string{}
	unreadableConfig, unreadableTree, _ := refusal("unreadable", func(tree, _ string) {
		locked := filepath.Join(tree, "locked")
		if err := os.MkdirAll(locked, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o300); err != nil {
			t.Fatal(err)
		}
		// Registered after the temporary directory's, so it runs before the directory is removed.
		t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	})
	if os.Geteuid() == 0 {
		const name = "GitCheckStartWithAWritableDirectoryWithoutReadPermissionExits125NamingIt"
		skipped[name] = "root reads a directory without permission"
	}
	linkConfig, linkTree, linkOutside := refusal("link", func(tree, outside string) {
		if err := os.Mkdir(filepath.Join(outside, "d"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "d"), filepath.Join(tree, "l")); err != nil {
			t.Fatal(err)
		}
	})
	danglingConfig, danglingTree, danglingOutside := refusal("dangling", func(tree, outside string) {
		if err := os.Symlink(filepath.Join(outside, "missing", "x"), filepath.Join(tree, "l")); err != nil {
			t.Fatal(err)
		}
	})
	_, gitMissing := exec.LookPath("git")
	var splitConfig, splitTree, sparseConfig, sparseTree string
	if gitMissing == nil {
		splitConfig, splitTree, _ = refusal("split", func(tree, _ string) {
			repo := filepath.Join(tree, "repo")
			makeCommittedRepository(t, repo)
			runGit(t, repo, "update-index", "--split-index")
		})
		sparseConfig, sparseTree, _ = refusal("sparse", func(tree, _ string) {
			repo := filepath.Join(tree, "repo")
			makeCommittedRepository(t, repo)
			for _, name := range []string{"in", "out"} {
				if err := os.Mkdir(filepath.Join(repo, name), 0o700); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, filepath.Join(repo, name), "f", "f\n", 0o600)
			}
			runGit(t, repo, "add", ".")
			runGit(t, repo, "commit", "-q", "-m", "directories")
			runGit(t, repo, "sparse-checkout", "set", "--cone", "--sparse-index", "in")
		})
	} else {
		skipped["GitCheckStartWithASplitIndexExits125NamingIt"] = "git is not on PATH"
		skipped["GitCheckStartWithASparseIndexExits125NamingIt"] = "git is not on PATH"
	}
	const refusalWayForward = "; way forward: remove the link, or name a narrower git_check path\n"
	tests := []struct {
		name string
		env  []string
		// config is the config directory the run reads its grants file from.
		config string
		args   []string
		want   tenterResult
	}{
		{
			"TerminalSettingOtherThan0StartsWithANotEnforcedLine",
			[]string{settingPathEnv + "=" + settingAt1},
			config,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: not enforced: terminal (dev.tty.legacy_tiocsti reads \"1\", " +
					"so a restricted process could type into the caller's terminal; " +
					"way forward: set `dev.tty.legacy_tiocsti` to `0` as root; " +
					"the program can push input into your shell through TIOCSTI; " +
					"once every process of this start has ended, remove " + approvalStoreForTests +
					" and approve each config directory again)\n",
			},
		},
		{
			"MissingConfigDirectoryExits125NamingIt",
			nil,
			absent,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: no config directory at " + absent +
					"; name one with TENTER_CONFIG_DIR, or make one with `tenter init`\n",
				status: exitRefused,
			},
		},
		{
			"GrantWithUnknownAccessExits125NamingTheGrant",
			nil,
			badAccess,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant scratch in " + filepath.Join(badAccess, "grants.yaml") +
					` names the access "fly"; must be one of [connect exec ioctl read socket write]` + "\n",
				status: exitRefused,
			},
		},
		{
			"GrantsFileWithUnknownKeyExits125OnOneLine",
			nil,
			unknownKey,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grants file " + filepath.Join(unknownKey, "grants.yaml") +
					" is not valid: yaml: unmarshal errors: line 5: field acces not found in type grants.Grant\n",
				status: exitRefused,
			},
		},
		{
			"EventsFileUnderAWriteGrantExits125NamingTheGrant",
			nil,
			eventsUnderWrite,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant events covers the events file " + events +
					" with write, so the program could rewrite it\n",
				status: exitRefused,
			},
		},
		{
			"TokenFileUnderAWriteGrantExits125NamingTheFile",
			nil,
			tokenUnderWrite,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant login covers a token file of the trusted route claude " + login +
					" with write, so the program could rewrite it\n",
				status: exitRefused,
			},
		},
		{
			"ExceptOnAGrantOfAFileExits125NamingTheGrant",
			nil,
			exceptOnAFile,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant marker sets except on " + marker +
					", which is no directory; except leaves out children of a directory\n",
				status: exitRefused,
			},
		},
		{
			"ValueForAnUndeclaredPlaceholderExits125AsAUsageError",
			nil,
			config,
			[]string{"run", "--set", "repo=" + dir, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: a value is given for the placeholder repo, " +
					"which the grants file does not declare under placeholders" + usageLine,
				status: exitRefused,
			},
		},
		{
			"ReadOnlyPathNamedLikeTheConfigDirectorysEntryExits125",
			nil,
			entryNamedLikeTheConfigDirectory,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grants file names a read-only path tenter-config, " +
					"the name of the entry tenter adds for the config directory; give the entry another name\n",
				status: exitRefused,
			},
		},
		{
			"ConfigDirectoryThroughALinkInAWriteGrantedDirectoryExits125",
			nil,
			linkedConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{stderr: linkedRefusal, status: exitRefused},
		},
		{
			"ConfigDirectoryThroughALinkInAWriteGrantedDirectoryExits125WithoutNamespaces",
			[]string{reportEnv + "=" + approval.LayerNamespaces},
			linkedConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: not enforced: namespaces (injected)\n" + linkedRefusal,
				status: exitRefused,
			},
		},
		{
			"ConfigDirectoryThroughALinkOutsideEveryWriteGrantStarts",
			nil,
			plainLink,
			[]string{"run", "--", "/bin/true"},
			tenterResult{},
		},
		{
			"PlaceholderValuePuttingAWriteGrantOverTheApprovalStoreExits125",
			[]string{approvalStoreEnv + "=" + store},
			repoOverStore,
			[]string{"run", "--set", "repo=" + storeParent, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant repo covers the approval store " + store +
					" with write or socket, so the program could rewrite an approval\n",
				status: exitRefused,
			},
		},
		{
			"EnvSetReachesTheProgramWithAnOpeningTildeSlashExpanded",
			[]string{"HOME=/home/someone"},
			envSet,
			[]string{"run", "--", "/bin/sh", "-c", `echo "$GIVEN $LITERAL"`},
			tenterResult{stdout: "/home/someone/given a~/b\n"},
		},
		{
			"DefaultProgramRunsWhenTheCommandLineNamesNone",
			[]string{defaultProgramEnv + "=/bin/false"},
			config,
			[]string{"run"},
			tenterResult{status: 1},
		},
		{
			"GitCheckEntryOnAMissingPathExits125NamingTheEntry",
			nil,
			gitCheckOnAMissingPath,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the git_check entry work names " + absent +
					", which does not exist; a git_check entry names an existing directory\n",
				status: exitRefused,
			},
		},
		{
			"NestedStartWithGitCheckExits125NamingTenterOwnCgroup",
			[]string{reportEnv + "=" + approval.LayerNamespaces + "," + approval.LayerProc, nestedEnv + "=1"},
			nestedGitCheck,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: nestedLine + "\n" +
					"tenter: this start is nested and has a git_check section, whose program runs in a cgroup of its own " +
					"below tenter's own cgroup " + own + ": the outer start's seccomp filter refuses the clone3 " +
					"that starts a child in a cgroup; " +
					"way forward: run the start where tenter's own cgroup is writable, or drop git_check\n",
				status: exitRefused,
			},
		},
		{
			// The grant on tenter's own cgroup would refuse the start too, at the cgroup step this refusal comes before.
			"GitCheckStartWithoutLandlockExits125BeforeTheCgroupStep",
			[]string{reportEnv + "=" + approval.LayerLandlock},
			grantOnOwnCgroup,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grants file has a git_check section, and the landlock layer is missing (injected); " +
					"without it the program could leave the start's cgroup and stop or kill the git check's watcher; " +
					"way forward: restore the landlock layer, or drop git_check and approve again\n",
				status: exitRefused,
			},
		},
		{
			"GitCheckStartWithAWritableDirectoryWithoutReadPermissionExits125NamingIt",
			nil,
			unreadableConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the git check work cannot read the directory " + filepath.Join(unreadableTree, "locked") +
					", where the program can write, so the watch cannot see below it: permission denied; " +
					"way forward: make it readable, or name a narrower git_check path\n",
				status: exitRefused,
			},
		},
		{
			"GitCheckStartWithALinkToAWritableDirectoryOutsideTheTreeExits125NamingTheLink",
			nil,
			linkConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the git check work cannot watch where the link " + filepath.Join(linkTree, "l") +
					" leads: it leads to " + filepath.Join(linkOutside, "d") +
					", outside every git_check tree, where the program can write" + refusalWayForward,
				status: exitRefused,
			},
		},
		{
			"GitCheckStartWithADanglingLinkIntoAWritablePlaceOutsideTheTreeExits125NamingTheLink",
			nil,
			danglingConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the git check work cannot watch where the link " + filepath.Join(danglingTree, "l") +
					" leads: it leads to " + filepath.Join(danglingOutside, "missing", "x") +
					", outside every git_check tree, where the program can write" + refusalWayForward,
				status: exitRefused,
			},
		},
		{
			"GitCheckStartWithASplitIndexExits125NamingIt",
			nil,
			splitConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the git check work cannot read the index " + filepath.Join(splitTree, "repo", ".git", "index") +
					", which holds the split-index extension link; " +
					"way forward: run `git update-index --no-split-index` in its repository, or name a narrower git_check path\n",
				status: exitRefused,
			},
		},
		{
			"GitCheckStartWithASparseIndexExits125NamingIt",
			nil,
			sparseConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the git check work cannot read the index " + filepath.Join(sparseTree, "repo", ".git", "index") +
					", which holds the sparse-index extension sdir; " +
					"way forward: run `git sparse-checkout reapply --no-sparse-index` in its repository, " +
					"which keeps the sparse patterns, or name a narrower git_check path\n",
				status: exitRefused,
			},
		},
		{
			"GitCheckStartWithAGrantOnTenterOwnCgroupExits125NamingTheGrant",
			nil,
			grantOnOwnCgroup,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant cgroup lies at or below tenter's own cgroup " + own + ", which holds the cgroup " +
					"a git_check start runs the program in, so the program could leave that cgroup; " +
					"way forward: drop the grant, or drop git_check\n",
				status: exitRefused,
			},
		},
		{
			"GrantsFileWithoutGitCheckKeepsTheProgramsStatusAfterAGitDirectoryAppears",
			nil,
			withoutGitCheck,
			[]string{"run", "--", "/bin/sh", "-c", `mkdir -p "$0/repo/.git" && exit 3`, plantDir},
			tenterResult{status: 3},
		},
		{
			"BareNameNotOnPathExits127",
			nil,
			config,
			[]string{"run", "--", "tenter-test-missing-program"},
			tenterResult{
				stderr: `tenter: exec: "tenter-test-missing-program": executable file not found in $PATH` + "\n",
				status: exitNotFound,
			},
		},
		{
			"BareNameFoundOnlyThroughARelativePathEntryExits127NamingTheEntry",
			[]string{"PATH=" + relativePath + string(filepath.ListSeparator) + os.Getenv("PATH")},
			config,
			[]string{"run", "--", "tenter-test-relative-program"},
			tenterResult{
				stderr: `tenter: exec: "tenter-test-relative-program": executable file not found in $PATH; ` +
					"tenter searches no relative PATH entry, such as " + relativePath + ", which holds it; " +
					"name the program by its path\n",
				status: exitNotFound,
			},
		},
		{
			"MissingPathExits127",
			nil,
			config,
			[]string{"run", "--", filepath.Join(dir, "missing")},
			tenterResult{
				stderr: `tenter: exec: "` + filepath.Join(dir, "missing") + `": stat ` + filepath.Join(dir, "missing") +
					": no such file or directory\n",
				status: exitNotFound,
			},
		},
		{
			"DirectoryExits126",
			nil,
			config,
			[]string{"run", "--", dir},
			tenterResult{stderr: `tenter: exec: "` + dir + `": is a directory` + "\n", status: exitCannotRun},
		},
		{
			"ProgramOutsideEveryExecGrantExits126",
			nil,
			config,
			[]string{"run", "--", ungranted},
			tenterResult{stderr: "tenter: exec " + ungranted + ": permission denied\n", status: exitCannotRun},
		},
		{
			"RefusedRestrictionOfTheConfinedChildExits125WithItsLine",
			[]string{restrictionFailureEnv + "=tenter: restrict the process with Landlock: invalid argument"},
			config,
			[]string{"run", "--", "/bin/true"},
			tenterResult{stderr: "tenter: restrict the process with Landlock: invalid argument\n", status: exitRefused},
		},
		{
			"RefusedRestrictionUnderAHostNamesTheMountedPath",
			[]string{
				restrictionFailureEnv + "=tenter: restrict the process with Landlock: invalid argument",
				parentEnv + "=host",
			},
			config,
			[]string{"tenter", "run", "--", "/bin/true"},
			tenterResult{stderr: "host tenter: restrict the process with Landlock: invalid argument\n", status: exitRefused},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if reason := skipped[tt.name]; reason != "" {
				t.Skip(reason)
			}
			env := withConfigDir(append(os.Environ(), tt.env...), tt.config)
			if got := runTenterChild(t, env, tt.args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestReadOnlyPathThatCannotBeMountedRefusesOrSkipsTheStart(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(dir, "tree")
	target := filepath.Join(tree, "target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	// link lies in tree, which the grant tree covers with write.
	link := filepath.Join(tree, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(dir, "absent")
	configWith := func(readOnly string) string {
		return writeConfigDir(t, systemGrants+pathGrant("tree", tree, "read, write")+
			policySections(tenter.LocalTCPDeny, "PATH")+"read_only:\n"+readOnly)
	}
	tests := []struct {
		name string
		// config is the config directory the run reads its grants file from.
		config string
		want   tenterResult
	}{
		{
			"MissingPathUnderRefuseExits125NamingTheEntry",
			configWith(readOnlyEntry("absent", absent, "")),
			tenterResult{
				stderr: "tenter: the read-only path absent names " + absent +
					", which matches no existing path; set missing: skip on the entry to start without it\n",
				status: exitRefused,
			},
		},
		{
			"PathThroughALinkInAWriteCoveredDirectoryExits125NamingTheLink",
			configWith(readOnlyEntry("linked", link, "")),
			tenterResult{
				stderr: "tenter: the read-only path linked reaches " + link + " through the link " + link +
					", which lies in a directory the grant tree covers with write or socket; " +
					"the program could replace the link and point the path elsewhere\n",
				status: exitRefused,
			},
		},
		{
			"MissingPathUnderSkipStartsWithOneLine",
			configWith(readOnlyEntry("absent", absent, "skip")),
			tenterResult{
				stderr: "tenter: the read-only path absent names " + absent +
					", which matches no existing path; it is skipped, and nothing keeps it read-only\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := []string{"run", "--", "/bin/true"}
			if got := runTenterChild(t, withConfigDir(os.Environ(), tt.config), args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
		})
	}
}

func TestTrustedRoutesHandOverTheirCredentialAndTheTokenFilesByTheirResolvedPaths(t *testing.T) {
	t.Parallel()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realDir, linkDir := filepath.Join(home, "real"), filepath.Join(home, "login")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(realDir, ".credentials.json"): "{}",
		filepath.Join(home, "token"):                "plain\n",
		filepath.Join(home, "credential"):           "secret\n",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	proxy := tenter.ProxyPolicy{Trusted: map[string]tenter.TrustedRoute{
		"api": {
			Upstream:   "example.com",
			Credential: tenter.CredentialPolicy{Header: "X-Route", File: "~/credential"},
			AuthorizationTokens: []tenter.TokenFile{
				{File: "~/login/.credentials.json", Field: "claudeAiOauth.accessToken"},
				{File: filepath.Join(home, "token")},
			},
		},
		"login": {Upstream: "example.net", Credential: tenter.CredentialPolicy{
			Header: "Authorization", File: "~/login/.credentials.json", Field: "claudeAiOauth.accessToken", Scheme: "Bearer",
		}},
		"own": {Upstream: "example.org", AuthorizationTokens: []tenter.TokenFile{{File: "~/token"}}},
	}}

	routes, err := trustedRoutes(proxy, tenter.GrantPlaces{Home: home})
	if err != nil {
		t.Fatal(err)
	}

	want := []tenter.ProxyRoute{
		{
			Name: "api", Upstream: "example.com", CredentialHeader: "X-Route", Credential: "secret",
			AcceptedTokens: []tenter.ProxyTokenSource{
				{File: filepath.Join(realDir, ".credentials.json"), Field: "claudeAiOauth.accessToken"},
				{File: filepath.Join(home, "token")},
			},
		},
		// The login file holds no access token, which a route reading it at each request leaves for its first request.
		{
			Name: "login", Upstream: "example.net", CredentialHeader: "Authorization",
			CredentialSource: &tenter.ProxyCredentialSource{
				File: filepath.Join(realDir, ".credentials.json"), Field: "claudeAiOauth.accessToken", Scheme: "Bearer",
			},
		},
		{Name: "own", Upstream: "example.org", AcceptedTokens: []tenter.ProxyTokenSource{{File: filepath.Join(home, "token")}}},
	}
	if diff := cmp.Diff(want, routes); diff != "" {
		t.Errorf("the routes mismatch (-want +got):\n%s", diff)
	}
}

func TestTrustedRoutesRefuseARouteFileThatDoesNotResolve(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "credential"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		route   tenter.TrustedRoute
		wantKey string
	}{
		{"TokenFile", tenter.TrustedRoute{
			Upstream:            "example.com",
			Credential:          tenter.CredentialPolicy{Header: "X-Route", File: "~/credential"},
			AuthorizationTokens: []tenter.TokenFile{{File: "~/missing"}},
		}, "network.proxy.trusted.api.authorization_tokens[0].file: resolve "},
		{"CredentialFileWithAField", tenter.TrustedRoute{
			Upstream:   "example.com",
			Credential: tenter.CredentialPolicy{Header: "Authorization", File: "~/missing", Field: "token"},
		}, "network.proxy.trusted.api.credential.file: resolve "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			proxy := tenter.ProxyPolicy{Trusted: map[string]tenter.TrustedRoute{"api": tt.route}}

			_, err := trustedRoutes(proxy, tenter.GrantPlaces{Home: home})

			if err == nil || !strings.Contains(err.Error(), tt.wantKey) {
				t.Errorf("trustedRoutes with a missing file = %v; want an error naming %q", err, tt.wantKey)
			}
		})
	}
}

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
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"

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
const usageLine = "; usage: tenter run --grants <file> -- <program> [<args>]\n"

// mountedUsageLine is the line tenter prints after a usage error's text under a command named `host`.
const mountedUsageLine = "; usage: host tenter run --grants <file> -- <program> [<args>]\n"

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

func TestMain(m *testing.M) {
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
		root := newCommand(settingPath, confinementUnderTest())
		if os.Getenv(parentEnv) == "host" {
			root = newHostRoot(root)
		}
		if runWrapper != nil && len(os.Args) > 1 && os.Args[1] == runVerb {
			os.Exit(runWrapper(root))
		}
		os.Exit(runUnderTest(root))
	}
	os.Exit(m.Run())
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
	host.AddCommand(tenter)
	return host
}

// confinementUnderTest answers the confinement of the command.
// When restrictionFailureEnv is set, its restriction fails with that variable's text instead.
// When upstreamEnv is set, its proxy reaches the fake network fakeUpstreamNetwork answers for that variable's address.
// When outsideHostEnv is set, its proxy reaches the network outsideHostNetwork answers for it and realHostsEnv.
func confinementUnderTest() confinement {
	steps := realConfinement
	if text := os.Getenv(restrictionFailureEnv); text != "" {
		steps.restrict = func([]tenter.Rule, tenter.TCPFence, ...uint16) error { return errors.New(text) }
	}
	if upstream := os.Getenv(upstreamEnv); upstream != "" {
		steps.proxyNetwork = fakeUpstreamNetwork(upstream)
	}
	if outsideHost := os.Getenv(outsideHostEnv); outsideHost != "" {
		steps.proxyNetwork = outsideHostNetwork(outsideHost, strings.Split(os.Getenv(realHostsEnv), ","))
	}
	return steps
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
func runTenterChild(t *testing.T, env []string, args ...string) tenterResult {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, args...)
	child.Env = append(env[:len(env):len(env)], childEnv+"=1")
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
func requireRestriction(t *testing.T) {
	t.Helper()
	landlocktest.Require(t, tenter.CheckLegacyTIOCSTI(readLegacyTIOCSTI(legacyTIOCSTIPath)))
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

// writeTestFile writes content to the file name in dir with mode and answers its path.
func writeTestFile(t *testing.T, dir, name, content string, mode fs.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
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
		{"NoGrants", false, []string{"run", "--", "/bin/true"}, "tenter: no grants file given" + usageLine},
		{"GrantsWithoutFile", false, []string{"run", "--grants"}, "tenter: flag needs an argument: --grants" + usageLine},
		{
			"GrantsWithEmptyFile", false, []string{"run", "--grants=", "--", "/bin/true"},
			"tenter: --grants names no file" + usageLine,
		},
		{"UnknownFlag", false, []string{"run", "--all", "--", "/bin/true"}, "tenter: unknown flag: --all" + usageLine},
		{"UnknownFlagBeforeTheVerb", false, []string{"--all", "run"}, "tenter: unknown flag: --all" + usageLine},
		{
			"SingleDashGrants", false, []string{"run", "-grants", "g", "--", "/bin/true"},
			"tenter: unknown shorthand flag: 'g' in -grants" + usageLine,
		},
		{"GrantsBeforeTheVerb", false, []string{"--grants", "g", "run"}, "tenter: no program given" + usageLine},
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
	dir := t.TempDir()
	settingAt1 := writeTestFile(t, dir, "legacy_tiocsti", "1\n", 0o600)
	grantsFile := filepath.Join(dir, "grants.yaml")
	settingRefusal := "dev.tty.legacy_tiocsti reads \"1\", so a restricted process could type into the caller's terminal; " +
		"way forward: set `dev.tty.legacy_tiocsti` to `0` as root\n"
	tests := []struct {
		name    string
		mounted bool
		args    []string
		// refusedSetting marks a row whose command reads a terminal setting that refuses every run.
		refusedSetting bool
		wantStatus     int
		wantStderr     string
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
			wantLine: "  host tenter run --grants <file> -- <program> [<args>]",
		},
		{
			name: "MountedHelp", mounted: true, args: []string{"tenter", "--help"},
			wantListed: "run", unwantedText: "__tenter-confined",
		},
		{name: "HostHelp", mounted: true, args: []string{"--help"}, wantListed: "tenter"},
		{name: "Help", args: []string{"--help"}, wantListed: "run", unwantedListed: "help"},
		{
			name: "RefusedSetting", args: []string{"run", "--grants", grantsFile, "--", "/bin/true"},
			refusedSetting: true, wantStatus: 125, wantStderr: "tenter: " + settingRefusal,
		},
		{
			name: "MountedRefusedSetting", mounted: true,
			args:           []string{"tenter", "run", "--grants", grantsFile, "--", "/bin/true"},
			refusedSetting: true, wantStatus: 125, wantStderr: "host tenter: " + settingRefusal,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := Command()
			if tt.refusedSetting {
				// The kernel check runs before the setting's, and its line differs by machine.
				landlocktest.Require(t)
				root = newCommand(settingAt1, realConfinement)
			}
			if tt.mounted {
				root = newHostRoot(root)
			}
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs(tt.args)

			err := root.Execute()

			if got := ExitStatus(err); got != tt.wantStatus {
				t.Errorf("tenter %q returned %v; want the exit status %d", tt.args, err, tt.wantStatus)
			}
			var exit *ExitError
			if tt.wantStatus != 0 && !errors.As(err, &exit) {
				t.Errorf("tenter %q returned %v; want an *ExitError", tt.args, err)
			}
			if got := stderr.String(); got != tt.wantStderr {
				t.Errorf("tenter %q wrote %q as its error; want %q", tt.args, got, tt.wantStderr)
			}
			output := stdout.String()
			if tt.wantStatus != 0 && output != "" {
				t.Errorf("tenter %q wrote %q as its output; want nothing", tt.args, output)
			}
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

func TestRunFailureExitsWithItsStatusAndOneLine(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	dir := t.TempDir()
	sections := policySections(tenter.LocalTCPDeny, "PATH")
	grantsFile := writeTestFile(t, dir, "grants.yaml", systemGrants+sections, 0o600)
	badAccess := writeTestFile(t, dir, "bad-access.yaml",
		"grants:\n  scratch:\n    kind: path\n    path: /srv/scratch\n    access: [fly]\n"+sections, 0o600)
	unknownKey := writeTestFile(t, dir, "unknown-key.yaml",
		"grants:\n  scratch:\n    kind: path\n    path: /srv/scratch\n    acces: [read]\n"+sections, 0o600)
	ungranted := writeTestFile(t, dir, "ungranted", "#!/bin/sh\nexit 0\n", 0o700)
	settingAt1 := writeTestFile(t, dir, "legacy_tiocsti", "1\n", 0o600)
	eventsDir := filepath.Join(dir, "events")
	if err := os.Mkdir(eventsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(eventsDir, "events.jsonl")
	eventsUnderWrite := writeTestFile(t, dir, "events-under-write.yaml", systemGrants+
		pathGrant("events", eventsDir, "write")+proxyPolicySections(tenter.LocalTCPDeny, events, "PATH"), 0o600)
	loginDir := filepath.Join(dir, "login")
	if err := os.Mkdir(loginDir, 0o700); err != nil {
		t.Fatal(err)
	}
	login := writeTestFile(t, loginDir, ".credentials.json", `{"oauth":{"accessToken":"token"}}`, 0o600)
	marker := writeTestFile(t, dir, "route-marker", "marker\n", 0o600)
	tokenUnderWrite := writeTestFile(t, dir, "token-under-write.yaml", systemGrants+
		pathGrant("login", loginDir, "read, write")+
		proxyPolicySections(tenter.LocalTCPDeny, filepath.Join(dir, "token-events.jsonl"), "PATH")+
		"    trusted:\n      claude:\n        upstream: api.anthropic.com\n"+
		"        credential: {header: X-Route, file: "+marker+"}\n        headers: [Authorization]\n"+
		"        allow: ['POST /v1/messages']\n"+
		"        authorization_tokens: [{file: "+login+", field: oauth.accessToken}]\n", 0o600)
	tests := []struct {
		name string
		env  []string
		args []string
		want tenterResult
	}{
		{
			"TerminalSettingOtherThan0Exits125",
			[]string{settingPathEnv + "=" + settingAt1},
			[]string{"run", "--grants", grantsFile, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: dev.tty.legacy_tiocsti reads \"1\", so a restricted process could type into the caller's terminal; " +
					"way forward: set `dev.tty.legacy_tiocsti` to `0` as root\n",
				status: exitRefused,
			},
		},
		{
			"GrantWithUnknownAccessExits125NamingTheGrant",
			nil,
			[]string{"run", "--grants", badAccess, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant scratch in " + badAccess +
					` names the access "fly"; must be one of [connect exec ioctl read socket write]` + "\n",
				status: exitRefused,
			},
		},
		{
			"GrantsFileWithUnknownKeyExits125OnOneLine",
			nil,
			[]string{"run", "--grants", unknownKey, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grants file " + unknownKey +
					" is not valid: yaml: unmarshal errors: line 5: field acces not found in type grants.Grant\n",
				status: exitRefused,
			},
		},
		{
			"EventsFileUnderAWriteGrantExits125NamingTheGrant",
			nil,
			[]string{"run", "--grants", eventsUnderWrite, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant events covers the events file " + events +
					" with write, so the program could rewrite it\n",
				status: exitRefused,
			},
		},
		{
			"TokenFileUnderAWriteGrantExits125NamingTheFile",
			nil,
			[]string{"run", "--grants", tokenUnderWrite, "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant login covers a token file of the trusted route claude " + login +
					" with write, so the program could rewrite it\n",
				status: exitRefused,
			},
		},
		{
			"BareNameNotOnPathExits127",
			nil,
			[]string{"run", "--grants", grantsFile, "--", "tenter-test-missing-program"},
			tenterResult{
				stderr: `tenter: exec: "tenter-test-missing-program": executable file not found in $PATH` + "\n",
				status: exitNotFound,
			},
		},
		{
			"MissingPathExits127",
			nil,
			[]string{"run", "--grants", grantsFile, "--", filepath.Join(dir, "missing")},
			tenterResult{
				stderr: `tenter: exec: "` + filepath.Join(dir, "missing") + `": stat ` + filepath.Join(dir, "missing") +
					": no such file or directory\n",
				status: exitNotFound,
			},
		},
		{
			"DirectoryExits126",
			nil,
			[]string{"run", "--grants", grantsFile, "--", dir},
			tenterResult{stderr: `tenter: exec: "` + dir + `": is a directory` + "\n", status: exitCannotRun},
		},
		{
			"ProgramOutsideEveryExecGrantExits126",
			nil,
			[]string{"run", "--grants", grantsFile, "--", ungranted},
			tenterResult{stderr: "tenter: exec " + ungranted + ": permission denied\n", status: exitCannotRun},
		},
		{
			"RefusedRestrictionOfTheConfinedChildExits125WithItsLine",
			[]string{restrictionFailureEnv + "=tenter: restrict the process with Landlock: invalid argument"},
			[]string{"run", "--grants", grantsFile, "--", "/bin/true"},
			tenterResult{stderr: "tenter: restrict the process with Landlock: invalid argument\n", status: exitRefused},
		},
		{
			"RefusedRestrictionUnderAHostNamesTheMountedPath",
			[]string{
				restrictionFailureEnv + "=tenter: restrict the process with Landlock: invalid argument",
				parentEnv + "=host",
			},
			[]string{"tenter", "run", "--grants", grantsFile, "--", "/bin/true"},
			tenterResult{stderr: "host tenter: restrict the process with Landlock: invalid argument\n", status: exitRefused},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runTenterChild(t, append(os.Environ(), tt.env...), tt.args...); got != tt.want {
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
	grantsWith := func(name, readOnly string) string {
		return writeTestFile(t, dir, name, systemGrants+pathGrant("tree", tree, "read, write")+
			policySections(tenter.LocalTCPDeny, "PATH")+"read_only:\n"+readOnly, 0o600)
	}
	tests := []struct {
		name       string
		grantsFile string
		want       tenterResult
	}{
		{
			"MissingPathUnderRefuseExits125NamingTheEntry",
			grantsWith("refuse.yaml", readOnlyEntry("absent", absent, "")),
			tenterResult{
				stderr: "tenter: the read-only path absent names " + absent +
					", which matches no existing path; set missing: skip on the entry to start without it\n",
				status: exitRefused,
			},
		},
		{
			"PathThroughALinkInAWriteCoveredDirectoryExits125NamingTheLink",
			grantsWith("link.yaml", readOnlyEntry("linked", link, "")),
			tenterResult{
				stderr: "tenter: the read-only path linked reaches " + link + " through the link " + link +
					", which lies in a directory the grant tree covers with write; " +
					"the program could replace the link and leave the mount on its old target\n",
				status: exitRefused,
			},
		},
		{
			"MissingPathUnderSkipStartsWithOneLine",
			grantsWith("skip.yaml", readOnlyEntry("absent", absent, "skip")),
			tenterResult{
				stderr: "tenter: the read-only path absent names " + absent +
					", which matches no existing path; it is skipped, and nothing keeps it read-only\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := []string{"run", "--grants", tt.grantsFile, "--", "/bin/true"}
			if got := runTenterChild(t, os.Environ(), args...); got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
		})
	}
}

func TestTrustedRoutesHandOverTheTokenFilesByTheirResolvedPaths(t *testing.T) {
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
	proxy := tenter.ProxyPolicy{Trusted: map[string]tenter.TrustedRoute{"api": {
		Upstream:   "example.com",
		Credential: tenter.CredentialPolicy{Header: "X-Route", File: "~/credential"},
		AuthorizationTokens: []tenter.TokenFile{
			{File: "~/login/.credentials.json", Field: "claudeAiOauth.accessToken"},
			{File: filepath.Join(home, "token")},
		},
	}}}

	routes, err := trustedRoutes(proxy, tenter.GrantPlaces{Home: home})
	if err != nil {
		t.Fatal(err)
	}

	want := []tenter.ProxyTokenSource{
		{File: filepath.Join(realDir, ".credentials.json"), Field: "claudeAiOauth.accessToken"},
		{File: filepath.Join(home, "token")},
	}
	if len(routes) != 1 {
		t.Fatalf("trustedRoutes answered %d routes; want 1", len(routes))
	}
	if diff := cmp.Diff(want, routes[0].AcceptedTokens); diff != "" {
		t.Errorf("the route's accepted tokens mismatch (-want +got):\n%s", diff)
	}
}

func TestTrustedRoutesRefuseATokenFileThatDoesNotResolve(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "credential"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	proxy := tenter.ProxyPolicy{Trusted: map[string]tenter.TrustedRoute{"api": {
		Upstream:            "example.com",
		Credential:          tenter.CredentialPolicy{Header: "X-Route", File: "~/credential"},
		AuthorizationTokens: []tenter.TokenFile{{File: "~/missing"}},
	}}}

	_, err := trustedRoutes(proxy, tenter.GrantPlaces{Home: home})

	if err == nil || !strings.Contains(err.Error(), "network.proxy.trusted.api.authorization_tokens[0].file") {
		t.Errorf("trustedRoutes with a missing token file = %v; want an error naming authorization_tokens[0].file", err)
	}
}

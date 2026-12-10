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

	"github.com/Knatte18/tenter/internal/configdir"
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

// defaultProgramEnv names the variable that, when set, names the default program of the child copy's command.
const defaultProgramEnv = "TENTER_COMMAND_DEFAULT_PROGRAM"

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
const usageLine = "; usage: tenter run [--set <name>=<value>]... [--] [<program> [<args>]]\n"

// mountedUsageLine is the line tenter prints after a usage error's text under a command named `host`.
const mountedUsageLine = "; usage: host tenter run [--set <name>=<value>]... [--] [<program> [<args>]]\n"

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
	approvalStoreForTests = os.Getenv(approvalStoreEnv)
	if approvalStoreForTests == "" {
		// No test makes this directory or grants a path over it, so it refuses no test's grants.
		approvalStoreForTests = filepath.Join(os.TempDir(), "tenter-test-approval-store")
		// The copies a test starts with the test's environment take the same store.
		if err := os.Setenv(approvalStoreEnv, approvalStoreForTests); err != nil {
			fmt.Fprintf(os.Stderr, "set %s: %v\n", approvalStoreEnv, err)
			os.Exit(2)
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

// writeConfigDir writes body as the grants file of a new config directory and answers the directory.
// The directory's path has every symbolic link resolved, as the start names it in its lines.
func writeConfigDir(t *testing.T, body string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, configdir.GrantsFileName, body, 0o600)
	return dir
}

// withConfigDir answers env, a list of NAME=value entries, with TENTER_CONFIG_DIR naming the config directory dir.
func withConfigDir(env []string, dir string) []string {
	return append(env[:len(env):len(env)], configdir.Variable+"="+dir)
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
	dir := t.TempDir()
	settingAt1 := writeTestFile(t, dir, "legacy_tiocsti", "1\n", 0o600)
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
			wantLine: "  host tenter run [--set <name>=<value>]... [--] [<program> [<args>]]",
		},
		{
			name: "MountedHelp", mounted: true, args: []string{"tenter", "--help"},
			wantListed: "run", unwantedText: "__tenter-confined",
		},
		{name: "HostHelp", mounted: true, args: []string{"--help"}, wantListed: "tenter"},
		{name: "Help", args: []string{"--help"}, wantListed: "run", unwantedListed: "help"},
		{
			name: "RefusedSetting", args: []string{"run", "--", "/bin/true"},
			refusedSetting: true, wantStatus: 125, wantStderr: "tenter: " + settingRefusal,
		},
		{
			name: "MountedRefusedSetting", mounted: true,
			args:           []string{"tenter", "run", "--", "/bin/true"},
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
	// linkedConfig is a link, in a write-granted directory, to a config directory a read-only path covers.
	linkedParent := filepath.Join(dir, "linked")
	linkedTarget, linkedConfig := filepath.Join(linkedParent, "cfg"), filepath.Join(linkedParent, "_tenter")
	if err := os.MkdirAll(linkedTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, linkedTarget, configdir.GrantsFileName, systemGrants+pathGrant("linked", linkedParent, "read, write")+
		sections+"read_only:\n"+readOnlyEntry("cfg", linkedTarget, ""), 0o600)
	if err := os.Symlink(linkedTarget, linkedConfig); err != nil {
		t.Fatal(err)
	}
	envSet := writeConfigDir(t, systemGrants+"env:\n  keep: [PATH]\n  set: {GIVEN: ~/given, LITERAL: a~/b}\n"+
		"network:\n  access: none\n  local_tcp: deny\n")
	absent := filepath.Join(dir, "absent")
	tests := []struct {
		name string
		env  []string
		// config is the config directory the run reads its grants file from.
		config string
		args   []string
		want   tenterResult
	}{
		{
			"TerminalSettingOtherThan0Exits125",
			[]string{settingPathEnv + "=" + settingAt1},
			config,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: dev.tty.legacy_tiocsti reads \"1\", so a restricted process could type into the caller's terminal; " +
					"way forward: set `dev.tty.legacy_tiocsti` to `0` as root\n",
				status: exitRefused,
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
			"ConfigDirectoryThroughALinkInAWriteGrantedDirectoryExits125",
			nil,
			linkedConfig,
			[]string{"run", "--", "/bin/true"},
			tenterResult{
				stderr: "tenter: the grant linked covers the grants file " + filepath.Join(linkedConfig, "grants.yaml") +
					" with write, so the program could rewrite it\n",
				status: exitRefused,
			},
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
					", which lies in a directory the grant tree covers with write; " +
					"the program could replace the link and leave the mount on its old target\n",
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
		{Name: "own", Upstream: "example.org", AcceptedTokens: []tenter.ProxyTokenSource{{File: filepath.Join(home, "token")}}},
	}
	if diff := cmp.Diff(want, routes); diff != "" {
		t.Errorf("the routes mismatch (-want +got):\n%s", diff)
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

// Command tenter runs a program confined with Landlock, in user, network and PID namespaces of its own.
//
// Usage:
//
//	tenter run --grants <file> -- <program> [<args>]
//
// tenter checks the kernel and its terminal input setting.
// It loads the grants file, which lists everything the program may reach, the environment it keeps and its network.
// Under network.access proxy it opens the proxy's events file, and under a daily budget creates its state and lock files.
// It resolves the grants and refuses one that lets the program write the grants file, the events file or the state file.
// It refuses one that lets the program open the lock file at all.
// It looks the program up on PATH.
// It then starts itself again as a child in new user, network and PID namespaces, whose network holds lo alone.
// Under network.access proxy the child listens on the proxy's port on lo and hands the listener to tenter.
// tenter serves the proxy from outside the namespace until the child exits.
// The child restricts itself to the rules the grants give and starts the program with the environment the file gives.
// The program and every process it starts stay inside the grants, and none outlives the child.
// tenter stays as the child's parent: it forwards signals to the child and exits with the program's exit status.
// A failure of tenter's own prints one line opening `tenter:` on standard error.
// Its exit status is 125 for a usage error or a refused start.
// It is 127 for a program that does not exist or is not found on PATH, and 126 for a program that cannot be run.
// A program that a signal ends makes tenter's exit status 128 plus the signal's number.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"

	"github.com/Knatte18/tenter/tenter"
)

// The exit statuses of a failure of tenter's own, as coreutils env uses them.
const (
	// exitRefused is the status of a usage error and of a refused kernel or terminal setting.
	// It is also the status of grants that fail to load or resolve, of a refused namespace and of a refused restriction.
	// A failed capability drop of the confined child takes it as well.
	exitRefused = 125
	// exitCannotRun is the status of a program that exists but cannot be run.
	exitCannotRun = 126
	// exitNotFound is the status of a program that does not exist or is not found on PATH.
	exitNotFound = 127
)

// exitSignalBase plus the number of the signal that ended a process is the exit status that stands for it, as in a shell.
const exitSignalBase = 128

// runVerb is the one verb tenter takes.
const runVerb = "run"

// childRole, as the first argument, makes tenter the confined child that its parent starts.
// The child runs unprivileged and takes its policy from its parent alone, so a caller that passes it gains nothing.
const childRole = "__tenter-confined-child"

// childRestrictRole, as the first argument, makes tenter the confined child once it has run its own binary again.
// In that role it restricts itself and starts the program, and a caller that passes it gains nothing either.
const childRestrictRole = "__tenter-confined-restrict"

// usage is the command line tenter takes.
const usage = "usage: tenter run --grants <file> -- <program> [<args>]"

// legacyTIOCSTIPath is the file the kernel shows its `dev.tty.legacy_tiocsti` setting in.
const legacyTIOCSTIPath = "/proc/sys/dev/tty/legacy_tiocsti"

// confinement holds the steps of a start that a test replaces to inject a failure or a fake network.
type confinement struct {
	// startChild starts the confined child.
	startChild func(*exec.Cmd) error
	// restrict restricts the confined child before it starts the program.
	// It takes the rules, the TCP layer and the ports that layer lets the child connect to.
	restrict func([]tenter.Rule, tenter.TCPFence, ...uint16) error
	// proxyNetwork is how the proxy reaches the machine's network.
	proxyNetwork tenter.ProxyNetwork
}

// realConfinement is the confinement every start of the command takes.
var realConfinement = confinement{
	startChild:   (*exec.Cmd).Start,
	restrict:     tenter.RestrictWithTCPFence,
	proxyNetwork: tenter.SystemProxyNetwork(),
}

func main() {
	os.Exit(runTenter(os.Args[1:], legacyTIOCSTIPath, realConfinement))
}

// runTenter runs the command line args, which leave out the command's own name, through the confinement steps.
// It reads the kernel's `dev.tty.legacy_tiocsti` setting from the file settingPath.
// It answers the exit status tenter takes: the program's, or that of a failure of tenter's own.
// With a child role as its first argument, it runs as the confined child in that role instead.
func runTenter(args []string, settingPath string, steps confinement) int {
	if len(args) > 0 && args[0] == childRole {
		return runChild(args[1:])
	}
	if len(args) > 0 && args[0] == childRestrictRole {
		return runRestrictedChild(steps)
	}
	grantsPath, command, err := parseRunArguments(args)
	if err != nil {
		return fail(exitRefused, fmt.Errorf("tenter: %w; %s", err, usage))
	}
	if err := checkHost(settingPath); err != nil {
		return fail(exitRefused, err)
	}
	start, err := prepareStart(grantsPath)
	if err != nil {
		return fail(exitRefused, err)
	}
	program, err := exec.LookPath(command[0])
	if err != nil {
		return fail(programFailureStatus(err), fmt.Errorf("tenter: %w", err))
	}
	status, err := startConfined(start, program, command, steps)
	if err != nil {
		return fail(status, err)
	}
	return status
}

// parseRunArguments answers the grants file and the program's command line that args name.
// It fails for no verb, a verb other than run, a flag run does not take, and a --grants that names no file.
// It fails for no program, and for no --grants.
func parseRunArguments(args []string) (string, []string, error) {
	if len(args) == 0 {
		return "", nil, errors.New("no verb given")
	}
	if args[0] != runVerb {
		return "", nil, fmt.Errorf("unknown verb %q", args[0])
	}
	flags := flag.NewFlagSet(runVerb, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	grantsPath := flags.String("grants", "", "the grants file listing everything the program may reach")
	if err := flags.Parse(args[1:]); err != nil {
		return "", nil, err
	}
	grantsGiven := false
	flags.Visit(func(given *flag.Flag) {
		if given.Name == "grants" {
			grantsGiven = true
		}
	})
	if grantsGiven && *grantsPath == "" {
		return "", nil, errors.New("--grants names no file")
	}
	if flags.NArg() == 0 {
		return "", nil, errors.New("no program given")
	}
	if !grantsGiven {
		return "", nil, errors.New("no grants file given")
	}
	return *grantsPath, flags.Args(), nil
}

// checkHost refuses a kernel that cannot run the restriction,
// and a terminal input setting that lets a restricted program type into the caller's terminal.
// It reads that setting from the file settingPath.
func checkHost(settingPath string) error {
	if err := tenter.CheckKernel(tenter.LandlockABI()); err != nil {
		return err
	}
	return tenter.CheckLegacyTIOCSTI(readLegacyTIOCSTI(settingPath))
}

// readLegacyTIOCSTI answers the trimmed content of the file path, which holds the `dev.tty.legacy_tiocsti` setting.
// A setting it cannot read answers empty, which the terminal check refuses.
func readLegacyTIOCSTI(path string) string {
	content, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(content))
}

// preparedStart is a start the parent has checked and prepared:
// the policy, the Landlock rules of its grants, and under network.access proxy the events file, open for append.
type preparedStart struct {
	policy tenter.Policy
	rules  []tenter.Rule
	// events is the proxy's events file, or nil under network.access none.
	events *os.File
	// dailyState is the path of the daily budget's state file, or empty without a daily budget.
	dailyState string
}

// prepareStart prepares the start the grants file at grantsPath allows.
// Under network.access proxy it opens the events file for append, creating it with mode 0600,
// so a grant on the file resolves.
// Under a daily budget it creates the state file and its lock file with mode 0600 where they are missing.
// It then resolves the grants, with `~` standing for the user's home directory.
// It refuses a grant that covers the grants file, the events file or the state file with write.
// It refuses one that covers the lock file with any access.
// The events file stays open until tenter exits, and the files stay on disk when a later step refuses the start.
func prepareStart(grantsPath string) (preparedStart, error) {
	policy, err := tenter.LoadPolicy(grantsPath)
	if err != nil {
		return preparedStart{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return preparedStart{}, fmt.Errorf("tenter: find the home directory: %w", err)
	}
	places := tenter.GrantPlaces{Home: home}
	protected := []tenter.ProtectedFile{{Name: "the grants file", Path: grantsPath}}
	var events *os.File
	var dailyState string
	if proxy := policy.Network.Proxy; proxy != nil {
		eventsPath, err := tenter.ExpandGrantPath(proxy.Events, places)
		if err != nil {
			return preparedStart{}, fmt.Errorf("tenter: network.proxy.events %w", err)
		}
		if events, err = os.OpenFile(eventsPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600); err != nil {
			return preparedStart{}, fmt.Errorf("tenter: open the events file: %w", err)
		}
		protected = append(protected, tenter.ProtectedFile{Name: "the events file", Path: eventsPath})
		if daily := proxy.Untrusted.Daily; daily != nil {
			if dailyState, err = tenter.ExpandGrantPath(daily.State, places); err != nil {
				return preparedStart{}, fmt.Errorf("tenter: network.proxy.untrusted.daily.state %w", err)
			}
			dailyFiles := []tenter.ProtectedFile{
				{Name: "the daily state file", Path: dailyState},
				{Name: "the daily lock file", Path: tenter.DailyLockPath(dailyState), AnyAccess: true},
			}
			for _, file := range dailyFiles {
				if err := createFileIfMissing(file.Path); err != nil {
					return preparedStart{}, fmt.Errorf("tenter: create %s: %w", file.Name, err)
				}
			}
			protected = append(protected, dailyFiles...)
		}
	}
	resolved, err := tenter.ResolvePathGrants(policy.Grants, places)
	if err != nil {
		return preparedStart{}, err
	}
	if err := tenter.CheckProtectedFiles(resolved, protected); err != nil {
		return preparedStart{}, err
	}
	return preparedStart{
		policy: policy, rules: tenter.RulesFromPathGrants(resolved), events: events, dailyState: dailyState,
	}, nil
}

// createFileIfMissing creates the file at path with mode 0600 when it is missing, and leaves an existing one as it is.
func createFileIfMissing(path string) error {
	file, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

// programFailureStatus answers the exit status of err, a failure to look up or exec the program:
// exitNotFound when the program does not exist or is not found on PATH, and exitCannotRun for every other failure.
func programFailureStatus(err error) int {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return exitNotFound
	}
	return exitCannotRun
}

// fail prints err on standard error as one line and answers status.
func fail(status int, err error) int {
	fmt.Fprintln(os.Stderr, oneLine(err))
	return status
}

// oneLine answers the text of err on one line.
// A multi-line error, such as a YAML decoder's list of errors, has its lines trimmed and joined with spaces.
func oneLine(err error) string {
	lines := strings.Split(err.Error(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	return strings.Join(lines, " ")
}

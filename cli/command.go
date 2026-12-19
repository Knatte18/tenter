// command.go builds the command tree and prepares a run.
// Preparing a run covers the usage checks, the report, the approval check and the config directory.
// It also covers the grants and the proxy's files.

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/tenter"
)

// The exit statuses of a failure of tenter's own, as coreutils env uses them.
const (
	// exitRefused is the status of a usage error and of a config directory that cannot be found or read.
	// It is the status of a config directory not approved and of a layer dropped since its approval.
	// So is that of a standing approval's change that cannot be logged or recorded,
	// and that of a write or socket grant over a config directory approved as standing that no read-only mount keeps.
	// So is that of a missing layer under required: true and of network.local_tcp: allow without the namespaces layer.
	// So is that of a refused placeholder value and of grants that fail to load or resolve,
	// and that of a refused namespace and a refused restriction.
	// So is that of a grant on a process's /proc entry that the program's private /proc does not hold.
	// So is that of a grant on one entry under /dev/pts, and of a grant reaching /dev/pts without namespaces.
	// So is that of a private place that resolves to / or to no directory, and of a grant on a private place's own path.
	// So is that of a grant with except at or beneath a private place, or that lists one among its children.
	// So is that of a working directory in a private place beneath no bind.
	// A failed mount or capability drop of the confined child takes it as well, a private place's mounts included.
	// So does a start that a host replace of a read-only path ends, or a forbidden path that appears.
	// So does a start whose end check renames a forbidden path aside, or cannot check or rename one.
	// So does a refused git_check entry, and a git check that cannot record its trees before the program starts.
	// So does a git check that renames a path aside once the start has ended, or cannot settle one.
	// So does a git check whose watch finds a change during the start, or is refused at an inotify limit.
	// So does one whose watch loses an event, or whose watcher stops during the start or fails to start.
	// So does a git_check start that is nested, or whose cgroup tenter cannot find, create or start the child in.
	// So does one with a grant on tenter's own cgroup or a write grant near a cgroup v2 mount.
	// So does one whose cgroup still holds a process after its kill, or cannot be removed.
	// So does one whose registration directory or file cannot be made, and one with a grant over the registration directory.
	// The freeze verb takes it for each refusal.
	// Such a refusal is a matching start orphaned or unsettled, or one whose registration lock stays held.
	// It is also a hold refused for its timeout, a git lock file or a path the freeze check cannot settle.
	// It is also a command cgroup it cannot make or start the command in, or a directory or repository it cannot read.
	// It is also the status of every refusal of approve.
	// approve refuses when it runs confined or cannot tell, and without a controlling terminal.
	// It refuses a config directory that does not load and an answer other than yes, and a failed write is a refusal too.
	// It is the status of every refusal of init as well.
	// init refuses an unknown template, one that does not load, an existing grants file and a failed write.
	// It is the status of every failure of events too: a usage error and an events file it cannot read.
	exitRefused = 125
	// exitCannotRun is the status of a program that exists but cannot be run.
	exitCannotRun = 126
	// exitNotFound is the status of a program that does not exist or is not found in PATH's absolute entries.
	exitNotFound = 127
)

// exitSignalBase plus the number of the signal that ended a process is the exit status that stands for it, as in a shell.
const exitSignalBase = 128

// runVerb is the verb that runs a program confined.
const runVerb = "run"

// freezeVerb is the verb that runs a command with every start that can write what it reads frozen and checked.
const freezeVerb = "freeze"

// childRole names the hidden subcommand that makes tenter the confined child that its parent starts.
// The child runs unprivileged and takes its policy from its parent alone, so a caller that runs it gains nothing.
const childRole = "__tenter-confined-child"

// childRestrictRole names the hidden subcommand of the confined child once it has run its own binary again.
// In that role it restricts itself and starts the program, and a caller that runs it gains nothing either.
const childRestrictRole = "__tenter-confined-restrict"

// gitWatcherRole names the hidden subcommand that makes tenter the git check's watcher process.
// The watcher acts only on what its parent hands it, so a caller that runs it gains nothing.
const gitWatcherRole = "__tenter-git-watcher"

// freezeCommandRole names the hidden subcommand that runs the freeze verb's command in place of itself.
// It execs the program its arguments name, so a caller that runs it gains nothing.
const freezeCommandRole = "__tenter-freeze-command"

// legacyTIOCSTIPath is the file the kernel shows its `dev.tty.legacy_tiocsti` setting in.
const legacyTIOCSTIPath = "/proc/sys/dev/tty/legacy_tiocsti"

// confinement holds the steps of a start that a test replaces to inject a failure or a fake network.
type confinement struct {
	// startChild starts the confined child.
	startChild func(*exec.Cmd) error
	// restrict restricts the confined child before it starts the program.
	// It takes the rules, the TCP layer, what the seccomp filter adds and the ports the TCP layer lets the child connect to.
	restrict func([]tenter.Rule, tenter.TCPFence, landlock.Filter, ...uint16) error
	// restrictWithoutLandlock restricts the confined child in place of restrict when the landlock layer is missing.
	// It takes what the seccomp filter adds.
	restrictWithoutLandlock func(landlock.Filter) error
	// report answers what the machine enforces.
	// It takes the command path a probe reaches its role through and the file of the terminal setting.
	report func(commandPath []string, settingPath string) approval.Report
	// nested reports whether the start runs nested in another tenter start.
	// It takes the command path a probe reaches its role through.
	nested func(commandPath []string) bool
	// proxyNetwork is how the proxy reaches the machine's network.
	proxyNetwork tenter.ProxyNetwork
	// terminationGrace is how long the program may run on after SIGHUP, SIGINT or SIGTERM before its group is killed.
	terminationGrace time.Duration
	// inotifyAddWatch is the raw call each of the git check's watches is added through.
	// It is the kernel's add of an inotify watch where the platform has one.
	inotifyAddWatch func(fd int, path string, mask uint32) (int, error)
	// startGitWatcher starts the git check's watcher process for a snapshot, with the forbidden elements it watches for.
	// It takes the directory of the start's cgroup, which the watcher kills, and the inotify file the snapshot armed.
	startGitWatcher func(mountPoint, *tenter.GitRecord, []tenter.ForbiddenPath, string, *os.File) (*gitWatcher, error)
}

// realConfinement is the confinement every start of the command takes.
// Where the platform has them, its inotifyAddWatch and startGitWatcher are set when the package initialises.
var realConfinement = confinement{
	startChild:              (*exec.Cmd).Start,
	restrict:                landlock.Restrict,
	restrictWithoutLandlock: landlock.RestrictWithoutLandlock,
	report:                  approval.CurrentReport,
	nested:                  approval.Nested,
	proxyNetwork:            tenter.SystemProxyNetwork(),
	terminationGrace:        5 * time.Second,
}

// The line a start nested in another tenter start prints, with and without the landlock layer.
const (
	nestedLine = "tenter: this start is nested in another tenter start: the outer start's namespaces, mounts and network hold, " +
		"and this start adds its grants under Landlock and seccomp"
	nestedWithoutLandlockLine = "tenter: this start is nested in another tenter start: " +
		"the outer start's namespaces, mounts and network hold, " +
		"and this start adds its seccomp filter alone, since without landlock its grants are not enforced"
)

// outerProxyVariable is the variable a nested start reads the outer start's proxy port from.
const outerProxyVariable = "HTTPS_PROXY"

// outerProxyOpening opens the value outerProxyVariable holds under an outer start's proxy, the port following it.
const outerProxyOpening = "http://127.0.0.1:"

// startLayout is how a start sets the program up around its restriction.
type startLayout int

const (
	// layoutNamespaces starts the program in namespaces of its own, under read-only mounts and its own proxy.
	layoutNamespaces startLayout = iota
	// layoutWithoutNamespaces starts the program in the caller's namespaces, its proxy on the host's loopback.
	layoutWithoutNamespaces
	// layoutNested starts the program in the caller's namespaces under an outer tenter start, which serves its network.
	layoutNested
)

// approvalStoreForTests, when not empty, is the approval store's directory in place of the one under the user's home.
// Only test code sets it.
var approvalStoreForTests string

// holdTimeout is the most a hold takes, from the write to cgroup.freeze until the start is frozen and checked.
var holdTimeout = 10 * time.Second

// holdCheckDelayForTests is how long a hold waits, once the start is frozen, before the freeze check runs.
// Only test code sets it.
var holdCheckDelayForTests time.Duration

// firstStopDelayForTests is how long the watcher waits before it handles the first stop of the program's end.
// Only test code sets it.
var firstStopDelayForTests time.Duration

// Option sets how the command [Command] answers behaves.
type Option func(*options)

// options is what the options given to [Command] set.
type options struct {
	// defaultProgram is the program `tenter run` runs when it names none, or empty for none.
	defaultProgram string
}

// WithDefaultProgram makes `tenter run` run program when its command line names none.
// program is a path, or a name looked up in PATH's absolute entries.
// The program passes the same config directory, policy and checks as one the command line names.
func WithDefaultProgram(program string) Option {
	return func(set *options) { set.defaultProgram = program }
}

// Command answers a fresh `tenter` command, to execute on its own or to add under another command.
// Its verbs and roles return an *ExitError for every exit status other than 0.
// Each prints its own line for a failure of its own before it returns one.
// Its lines go to the executed command's error writer and open with its command path.
// An error Cobra returns itself, such as that of a completion request with no argument, is no *ExitError.
// ExitStatus answers 125 for such an error.
// Under Cobra's default, a persistent hook of a parent command does not run for it or its subcommands;
// under cobra.EnableTraverseRunHooks it does, so such a host must keep its hooks out of the subtree.
func Command(with ...Option) *cobra.Command {
	return newCommand(legacyTIOCSTIPath, realConfinement, with...)
}

// newCommand answers a fresh `tenter` command, set by with, whose runs start the program through steps.
// The runs and approvals read the kernel's `dev.tty.legacy_tiocsti` setting from the file settingPath.
func newCommand(settingPath string, steps confinement, with ...Option) *cobra.Command {
	var set options
	for _, option := range with {
		option(&set)
	}
	root := &cobra.Command{
		Use:               "tenter",
		Short:             "Run a program confined to what its config directory's grants file lists",
		Args:              cobra.ArbitraryArgs,
		SilenceErrors:     true,
		SilenceUsage:      true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		// Under Cobra's default, the root's own hooks keep a parent command's persistent hooks from running for the subtree.
		PersistentPreRunE:  func(*cobra.Command, []string) error { return nil },
		PersistentPostRunE: func(*cobra.Command, []string) error { return nil },
	}
	run := &cobra.Command{
		Use:                   runVerb + " [--set <name>=<value>]... [--label <text>] [--] [<program> [<args>]]",
		Short:                 "Run a program confined to what its config directory's grants file lists",
		DisableFlagsInUseLine: true,
		SilenceErrors:         true,
		SilenceUsage:          true,
	}
	setValues := run.Flags().StringArray("set", nil, "a placeholder's value for this start, as <name>=<value>, once per name")
	label := run.Flags().String("label", "", "a label for this start, written into each of its proxy events")
	// Every argument from the program's name on is the program's own, a flag included.
	run.Flags().SetInterspersed(false)
	run.RunE = func(executed *cobra.Command, args []string) error {
		at := newMountPoint(root, executed)
		placeholderValues, err := parseSetValues(*setValues)
		if err != nil {
			return usageError(at, run, err)
		}
		if executed.Flags().Changed("label") {
			if err := checkStartLabel(*label); err != nil {
				return usageError(at, run, err)
			}
		}
		command := args
		if len(command) == 0 && set.defaultProgram != "" {
			command = []string{set.defaultProgram}
		}
		if len(command) == 0 {
			return usageError(at, run, errors.New("no program given"))
		}
		return statusError(runTenter(placeholderValues, *label, command, settingPath, steps, at, run.UseLine()))
	}
	approve := &cobra.Command{
		Use:                   approveVerb + " [--standing | --revoke-standing]",
		Short:                 "Show a config directory and approve it from a terminal",
		DisableFlagsInUseLine: true,
		SilenceErrors:         true,
		SilenceUsage:          true,
	}
	standing := approve.Flags().Bool("standing", false,
		"approve the directory as standing: a start passes a later change of its files and logs it")
	revokeStanding := approve.Flags().Bool("revoke-standing", false,
		"turn the directory's standing approval into an ordinary one over the files approved last")
	approve.Args = noArguments(root, approve)
	approve.RunE = func(executed *cobra.Command, _ []string) error {
		at := newMountPoint(root, executed)
		mode := approveOrdinary
		switch {
		case *standing && *revokeStanding:
			return usageError(at, approve, errors.New("--standing and --revoke-standing exclude each other"))
		case *standing:
			mode = approveStanding
		case *revokeStanding:
			mode = approveRevokeStanding
		}
		return statusError(runApprove(settingPath, mode, steps, at))
	}
	initCommand := &cobra.Command{
		Use:                   initVerb + " [--template <name or file>]",
		Short:                 "Write a grants file from a template into the config directory",
		DisableFlagsInUseLine: true,
		SilenceErrors:         true,
		SilenceUsage:          true,
	}
	template := initCommand.Flags().String("template", defaultTemplate,
		"the name of a template tenter carries, or a path holding / to a file")
	initCommand.Args = noArguments(root, initCommand)
	initCommand.RunE = func(executed *cobra.Command, _ []string) error {
		return statusError(runInit(*template, newMountPoint(root, executed), executed.OutOrStdout()))
	}

	freeze := &cobra.Command{
		Use:                   freezeVerb + " [-C <dir>] [--] <command> [<args>]",
		Short:                 "Run a command with every start that can write what it reads frozen and checked",
		DisableFlagsInUseLine: true,
		SilenceErrors:         true,
		SilenceUsage:          true,
	}
	freezeDirectory := freeze.Flags().StringP("directory", "C", "", "the directory the command runs in, the working directory by default")
	// Every argument from the command's name on is the command's own, a flag included.
	freeze.Flags().SetInterspersed(false)
	freeze.RunE = func(executed *cobra.Command, args []string) error {
		at := newMountPoint(root, executed)
		if len(args) == 0 {
			return usageError(at, freeze, errors.New("no command given"))
		}
		dir := *freezeDirectory
		if dir == "" {
			workDir, err := os.Getwd()
			if err != nil {
				return statusError(fail(at, exitRefused, fmt.Errorf("tenter: find the working directory: %w", err)))
			}
			dir = workDir
		}
		return statusError(runFreeze(dir, args, at))
	}

	events := &cobra.Command{
		Use:                   eventsVerb + " [--kind <kind>]... [--host <host>]... [--from <time>] [--to <time>] [--summary] <file>",
		Short:                 "Print a proxy events file readably, filtered, or summed per host",
		DisableFlagsInUseLine: true,
		SilenceErrors:         true,
		SilenceUsage:          true,
	}
	eventKindFlags := events.Flags().StringArray("kind", nil, "an event kind to print, such as refused, once per kind")
	eventHostFlags := events.Flags().StringArray("host", nil,
		"a host whose events to print, exact or *.<suffix>, with every event of its connections, once per host")
	eventsFrom := events.Flags().String("from", "", "the earliest event time to print, RFC 3339 or a duration back from now")
	eventsTo := events.Flags().String("to", "", "the latest event time to print, RFC 3339 or a duration back from now")
	eventsSummary := events.Flags().Bool("summary", false, "print one row per host in place of the events")
	events.RunE = func(executed *cobra.Command, args []string) error {
		at := newMountPoint(root, executed)
		switch {
		case len(args) == 0:
			return usageError(at, events, errors.New("no events file given"))
		case len(args) > 1:
			return usageError(at, events, fmt.Errorf("%d events files given; give one", len(args)))
		}
		filter, err := newEventFilter(*eventKindFlags, *eventHostFlags, *eventsFrom, *eventsTo, time.Now())
		if err != nil {
			return usageError(at, events, err)
		}
		return statusError(runEvents(args[0], filter, *eventsSummary, at, executed.OutOrStdout()))
	}

	refuseVerb := func(executed *cobra.Command, verb string) error {
		return usageError(newMountPoint(root, executed), run, fmt.Errorf("unknown verb %q", verb))
	}
	root.RunE = func(executed *cobra.Command, args []string) error {
		// Cobra leaves a `--` out of args, and one that stands before the verb is itself refused as the verb.
		if executed.ArgsLenAtDash() == 0 {
			return refuseVerb(executed, "--")
		}
		if len(args) == 0 {
			return usageError(newMountPoint(root, executed), run, errors.New("no verb given"))
		}
		return refuseVerb(executed, args[0])
	}
	// Cobra adds a visible `help` verb unless a help command is set, and lists one named `help` even when hidden.
	help := &cobra.Command{
		Use:                "__tenter-help",
		Hidden:             true,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(executed *cobra.Command, _ []string) error {
			return refuseVerb(executed, executed.CalledAs())
		},
	}
	root.SetHelpCommand(help)
	child := &cobra.Command{
		Use:                childRole,
		Hidden:             true,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(executed *cobra.Command, args []string) error {
			return statusError(runChild(args, newMountPoint(root, executed)))
		},
	}
	restrictedChild := &cobra.Command{
		Use:                childRestrictRole,
		Hidden:             true,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(executed *cobra.Command, _ []string) error {
			return statusError(runRestrictedChild(steps, newMountPoint(root, executed)))
		},
	}
	gitWatcherVerb := &cobra.Command{
		Use:                gitWatcherRole,
		Hidden:             true,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(executed *cobra.Command, _ []string) error {
			return statusError(runGitWatcher(newMountPoint(root, executed)))
		},
	}
	freezeCommand := &cobra.Command{
		Use:                freezeCommandRole,
		Hidden:             true,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(executed *cobra.Command, args []string) error {
			return statusError(runFreezeCommand(args, newMountPoint(root, executed)))
		},
	}
	probeRole := func(role string, probe func(mountPoint) int) *cobra.Command {
		return &cobra.Command{
			Use:                role,
			Hidden:             true,
			DisableFlagParsing: true,
			Args:               cobra.ArbitraryArgs,
			SilenceErrors:      true,
			SilenceUsage:       true,
			RunE: func(executed *cobra.Command, _ []string) error {
				return statusError(probe(newMountPoint(root, executed)))
			},
		}
	}
	root.AddCommand(run, approve, initCommand, freeze, events, help, child, restrictedChild, gitWatcherVerb, freezeCommand,
		probeRole(approval.NamespacesProbeRole, runNamespacesProbe),
		probeRole(approval.ConfinementProbeRole, runConfinementProbe))

	root.SetFlagErrorFunc(func(executed *cobra.Command, err error) error {
		verb := run
		if executed == approve || executed == initCommand || executed == freeze || executed == events {
			verb = executed
		}
		return usageError(newMountPoint(root, executed), verb, err)
	})
	// A command without a parent answers Cobra's defaults, which keep a parent command's help out of the subtree.
	defaults := &cobra.Command{}
	root.SetHelpFunc(defaults.HelpFunc())
	root.SetUsageFunc(defaults.UsageFunc())
	root.SetHelpTemplate(defaults.HelpTemplate())
	root.SetUsageTemplate(defaults.UsageTemplate())
	return root
}

// noArguments answers the argument check of verb, a verb of the tree under root that takes no argument.
// An argument is a usage error.
func noArguments(root, verb *cobra.Command) cobra.PositionalArgs {
	return func(executed *cobra.Command, args []string) error {
		if err := cobra.NoArgs(executed, args); err != nil {
			return usageError(newMountPoint(root, executed), verb, err)
		}
		return nil
	}
}

// mountPoint is where an executed command sits and writes.
type mountPoint struct {
	// name is the command path of the `tenter` command, which every line opens with.
	name string
	// path names the commands from the topmost parent's child down to the `tenter` command, and is empty without a parent.
	path []string
	// stderr is the writer every line goes to.
	stderr io.Writer
}

// newMountPoint answers the mount point of executed, a command of the tree under root.
func newMountPoint(root, executed *cobra.Command) mountPoint {
	var path []string
	for command := root; command.Parent() != nil; command = command.Parent() {
		path = append([]string{command.Name()}, path...)
	}
	return mountPoint{name: root.CommandPath(), path: path, stderr: executed.ErrOrStderr()}
}

// roleCommand answers the argument list that runs this binary again in the hidden subcommand role, with args after it.
// It keeps this process's name as argument 0 and reaches role through the mount point's path.
func (at mountPoint) roleCommand(role string, args ...string) []string {
	command := append([]string{os.Args[0]}, at.path...)
	return append(append(command, role), args...)
}

// printLine writes err as one line opening with the mount point's name.
// The name takes the place of the `tenter: ` that err's text may open with.
func (at mountPoint) printLine(err error) {
	fmt.Fprintf(at.stderr, "%s: %s\n", at.name, strings.TrimPrefix(oneLine(err), "tenter: "))
}

// usageError prints err with the usage line of the command verb, and answers the error of a usage error's exit status.
func usageError(at mountPoint, verb *cobra.Command, err error) error {
	at.printLine(fmt.Errorf("%w; usage: %s", err, verb.UseLine()))
	return &ExitError{Status: exitRefused}
}

// statusError answers nil for the exit status 0, and an *ExitError carrying status otherwise.
func statusError(status int) error {
	if status == 0 {
		return nil
	}
	return &ExitError{Status: status}
}

// parseSetValues answers the placeholder values the --set values give, by name.
// It refuses a value with no `=` or no name before it, and a name given twice.
func parseSetValues(given []string) (map[string]string, error) {
	values := make(map[string]string, len(given))
	for _, value := range given {
		name, placeholderValue, found := strings.Cut(value, "=")
		if !found || name == "" {
			return nil, fmt.Errorf("--set %q names no placeholder; give it as <name>=<value>", value)
		}
		if _, twice := values[name]; twice {
			return nil, fmt.Errorf("--set names the placeholder %s twice; give each once", name)
		}
		values[name] = placeholderValue
	}
	return values, nil
}

// maxStartLabelBytes is the most bytes a start's label may hold.
const maxStartLabelBytes = 256

// checkStartLabel refuses label, the --label value, when it is empty or longer than maxStartLabelBytes.
// It refuses one that is no UTF-8 or holds a control character, a line break or a tab included.
// So a reader that prints an event's decoded label as it stands gets no newline or terminal control from it,
// and no replacement character stands in the events file for a byte of the caller's label.
func checkStartLabel(label string) error {
	switch {
	case label == "":
		return errors.New("--label is empty; give a label or leave the flag out")
	case len(label) > maxStartLabelBytes:
		return fmt.Errorf("--label holds %d bytes; give at most %d", len(label), maxStartLabelBytes)
	case !utf8.ValidString(label) || strings.ContainsFunc(label, unicode.IsControl):
		return fmt.Errorf("--label %q holds a control character or a byte that is no UTF-8; give printable text", label)
	}
	return nil
}

// runTenter runs the program's command line command through the confinement steps.
// The start's policy is the grants file of its config directory, with placeholderValues given to its placeholders.
// Each proxy event of the start carries label, and an empty label writes none.
// The directory's files, and what the machine enforces now, must pass the directory's approval before they are parsed.
// Files that differ from a standing approval pass.
// Once the grants file has loaded and the start is prepared, the change is logged beside the approval store.
// The approval then moves to the files, and the change is printed in one line.
// A start refused before then does none of these.
// Before that check it decides through steps whether the start is nested in another tenter start.
// A nested start counts the namespaces and proc layers as provided by the outer start, and prints one line saying so.
// It takes the layout layoutNested.
// A start that mounts nothing prints one line naming the private places it does not make;
// a nested start leaves private.tmp out of it, since it makes a directory for that place.
// A layer the machine lacks refuses the start under required: true, and is otherwise printed in one line.
// A missing `landlock` refuses a start with a git_check section, before anything of the start is prepared.
// It reads the kernel's `dev.tty.legacy_tiocsti` setting from the file settingPath.
// A value for a placeholder the grants file does not declare is a usage error, printed with useLine.
// It answers the exit status tenter takes: the program's, or that of a failure of tenter's own, which it prints at at.
func runTenter(
	placeholderValues map[string]string, label string, command []string, settingPath string, steps confinement,
	at mountPoint, useLine string,
) int {
	workDir, err := os.Getwd()
	if err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: find the working directory: %w", err))
	}
	config, err := configdir.Find(workDir, os.Getenv(configdir.Variable))
	if err != nil {
		return fail(at, exitRefused, err)
	}
	report := steps.report(at.path, settingPath)
	nested := steps.nested(at.path)
	if nested {
		report = report.WithOuterStartLayers()
	}
	store, err := approvalStore()
	if err != nil {
		return fail(at, exitRefused, err)
	}
	change, err := approval.Check(store, config.Path, config.Files, report)
	if err != nil {
		return fail(at, exitRefused, err)
	}
	policy, err := tenter.ParsePolicy(config.GrantsPath(), config.Grants())
	if err != nil {
		return fail(at, exitRefused, err)
	}
	missing := report.Missing()
	if policy.Required && len(missing) > 0 {
		return fail(at, exitRefused, fmt.Errorf("tenter: the grants file sets required: true, and a layer is missing: %s; "+
			"way forward: restore the layer, or drop required: true and approve again", listLayers(missing)))
	}
	if len(policy.GitCheck) > 0 && containsLayer(missing, approval.LayerLandlock) {
		return fail(at, exitRefused, gitCheckWithoutLandlockRefusal(missing))
	}
	namespaces := !containsLayer(missing, approval.LayerNamespaces)
	if !namespaces && policy.Network.LocalTCP == tenter.LocalTCPAllow {
		return fail(at, exitRefused, errors.New("tenter: network.local_tcp: allow needs the program's own loopback, "+
			"and the namespaces layer is missing; "+
			"way forward: set network.local_tcp: deny and approve again, or allow unprivileged user namespaces"))
	}
	if len(missing) > 0 {
		at.printLine(notEnforcedLine(missing, store))
	}
	layout := layoutNamespaces
	switch {
	case nested && containsLayer(missing, approval.LayerLandlock):
		layout = layoutNested
		at.printLine(errors.New(nestedWithoutLandlockLine))
	case nested:
		layout = layoutNested
		at.printLine(errors.New(nestedLine))
	case !namespaces:
		layout = layoutWithoutNamespaces
	}
	places := policy.Private.Places()
	// A nested start makes a directory for private.tmp, and its own line names it once made.
	if layout == layoutNested {
		places = slices.DeleteFunc(places, func(name string) bool { return name == grants.PrivateTmp })
	}
	if len(places) > 0 && layout != layoutNamespaces {
		at.printLine(privatePlacesLine(places))
	}
	start, err := prepareStart(config, policy, placeholderValues, layout)
	// refuse ends a start refused before startConfined takes it over.
	// A forbidden path made since the read-only paths resolved is renamed aside first.
	refuse := func(status int, err error) int {
		printForbiddenRenames(start.readOnly.Forbidden, at)
		return fail(at, status, err)
	}
	if errors.Is(err, tenter.ErrUndeclaredPlaceholder) {
		err = fmt.Errorf("%w; usage: %s", err, useLine)
	}
	if err != nil {
		return refuse(exitRefused, err)
	}
	start.label = label
	start.withoutLandlock = containsLayer(missing, approval.LayerLandlock)
	start.withoutPrivateProc = nested || containsLayer(missing, approval.LayerProc)
	// Without Landlock the child opens no rule's path.
	// A start without namespaces keeps the /proc it finds.
	// A nested start's is the outer start's, which holds an entry for every pid of the outer PID namespace.
	if !start.withoutNamespaces && !start.withoutPrivateProc && !start.withoutLandlock {
		if err := checkRulesInPrivateProc(start.rules); err != nil {
			return refuse(exitRefused, err)
		}
	}
	for _, skipped := range start.readOnly.Skipped {
		at.printLine(fmt.Errorf("tenter: the read-only path %s names %s, which matches no existing path; "+
			"it is skipped, and nothing keeps it read-only", skipped.Name, skipped.Path))
	}
	// The record comes after the refusals above, so none of them leaves refused files approved.
	if change != nil {
		if err := change.Record(store, time.Now()); err != nil {
			return refuse(exitRefused, err)
		}
		at.printLine(fmt.Errorf("tenter: config %s changed since its standing approval; the change is logged to %s",
			config.Path, approval.ChangeLogPath(store)))
	}
	program, err := lookUpProgram(command[0])
	if err != nil {
		return refuse(programFailureStatus(err), fmt.Errorf("tenter: %w", err))
	}
	status, err := startConfined(start, program, command, steps, at)
	if err != nil {
		return fail(at, status, err)
	}
	return status
}

// checkRulesInPrivateProc refuses a rule on the /proc entry of a process other than pid 1.
// A new proc instance of a PID namespace that holds its init alone has no such entry for the rule to open.
// A path through /proc/self, such as /proc/mounts, resolves to such an entry.
func checkRulesInPrivateProc(rules []tenter.Rule) error {
	for _, rule := range rules {
		below, underProc := strings.CutPrefix(rule.Path, "/proc/")
		entry, _, _ := strings.Cut(below, "/")
		pid, err := strconv.Atoi(entry)
		if underProc && err == nil && pid != 1 {
			return fmt.Errorf("tenter: the grant %s resolves to %s, and the program's private /proc holds no entry "+
				"for the pid %d; way forward: grant /proc itself, or a path under /proc that passes through "+
				"no per-process link", rule.Source, rule.Path, pid)
		}
	}
	return nil
}

// containsLayer reports whether layers holds the layer named name.
func containsLayer(layers []approval.Layer, name string) bool {
	return slices.ContainsFunc(layers, func(layer approval.Layer) bool { return layer.Name == name })
}

// listLayers answers each of layers as `<name> (<reason>)`, comma-separated.
func listLayers(layers []approval.Layer) string {
	listed := make([]string, 0, len(layers))
	for _, layer := range layers {
		listed = append(listed, fmt.Sprintf("%s (%s)", layer.Name, layer.Reason))
	}
	return strings.Join(listed, ", ")
}

// gitCheckWithoutLandlockRefusal answers the refusal of a git_check start whose missing layers hold landlock.
// Landlock's signal scope keeps the program from signalling the git check's watcher.
// Landlock also bounds the program's access to another cgroup's cgroup.procs, through which it could leave its own.
func gitCheckWithoutLandlockRefusal(missing []approval.Layer) error {
	reason := ""
	for _, layer := range missing {
		if layer.Name == approval.LayerLandlock {
			reason = layer.Reason
		}
	}
	return fmt.Errorf("tenter: the grants file has a git_check section, and the landlock layer is missing (%s); "+
		"without it the program could leave the start's cgroup and stop or kill the git check's watcher; "+
		"way forward: restore the landlock layer, or drop git_check and approve again", reason)
}

// privatePlacesLine answers the line of a start that mounts nothing of its own.
// Such a start makes none of the private places names.
func privatePlacesLine(names []string) error {
	keys := make([]string, len(names))
	for i, name := range names {
		keys[i] = "private." + name
	}
	return fmt.Errorf("tenter: the private places %s are not made, since this start mounts nothing of its own: "+
		"each place's paths reach only what the grants reach", strings.Join(keys, ", "))
}

// notEnforcedLine answers the line of a start that goes on without the layers missing.
// A start without `landlock` or `terminal` lets the program rewrite the approval store at store,
// so the reason of each ends with the step that clears it.
func notEnforcedLine(missing []approval.Layer, store string) error {
	warned := slices.Clone(missing)
	for i, layer := range warned {
		if layer.Name == approval.LayerLandlock || layer.Name == approval.LayerTerminal {
			warned[i].Reason += "; once every process of this start has ended, remove " + store +
				" and approve each config directory again"
		}
	}
	return fmt.Errorf("tenter: not enforced: %s", listLayers(warned))
}

// preparedStart is a start the parent has checked and prepared: the policy and the Landlock rules of its grants.
// It holds the read-only mounts and pins the child makes, and the layers the start goes on without.
// It also holds the start's resolved grants and the trees its git check walks.
// Under network.access proxy it also holds the events file, open for append, and what the proxy serves.
type preparedStart struct {
	// policy is the grants file's policy, its env.set values expanded under the home directory.
	policy tenter.Policy
	rules  []tenter.Rule
	// readOnly is the start's read-only mounts and pins, with the read-only paths it skipped.
	readOnly tenter.ReadOnlyPlan
	// resolved are the start's resolved grants, by which the git check tells what the program can write.
	resolved []tenter.PathGrant
	// private are the private places the policy sets, resolved, outermost first.
	private []grants.PrivatePlace
	// named are the paths the grants and read-only paths name, whose links beneath a private place the place holds.
	named []string
	// readable are the config directory and the approval store, which the program reads beside its grants.
	readable []string
	// gitCheck are the trees of the grants file's git_check entries in the order of their names, or nil without one.
	gitCheck []tenter.GitCheckTree
	// cgroupParent is the directory of tenter's own cgroup, below which a git_check start makes its cgroup.
	// It is empty without a git_check entry.
	cgroupParent string
	// registrations is the directory a git_check start registers in, which no grant may reach.
	// It is empty without a git_check entry.
	registrations string
	// events is the proxy's events file, or nil under network.access none.
	events *os.File
	// label is the label the caller set for the start, which each proxy event carries, or empty for none.
	label string
	// dailyState is the path of the daily budget's state file, or empty without a daily budget.
	dailyState string
	// unixListener is the proxy's listener at network.proxy.unix_socket, or nil without one.
	unixListener net.Listener
	// routes are the proxy's trusted routes in the order of their names, each with its credential and its token files.
	routes []tenter.ProxyRoute
	// withoutNamespaces is set when the child starts in no namespaces of its own.
	withoutNamespaces bool
	// nested is set for a start nested in another tenter start, which serves no proxy of its own.
	// Its policy's proxy port is then the outer start's.
	nested bool
	// withoutLandlock is set when the child restricts itself without Landlock.
	withoutLandlock bool
	// withoutPrivateProc is set when the child keeps the host's /proc.
	withoutPrivateProc bool
}

// prepareStart prepares the start that policy, the grants file of the config directory config, allows.
// layout says how the start sets the program up.
// It fills the grants file's placeholders from placeholderValues, else the start root.
// It refuses a value for a placeholder the file does not declare, with an error matching tenter.ErrUndeclaredPlaceholder.
// It expands the `~` of an env.set value opening with `~/` or `file://~/` with the home directory.
// Under network.access proxy a start that is not nested first opens and creates the proxy's files and binds its listener.
// A grant on one of them then resolves.
// A nested start instead takes the outer start's proxy port from its own HTTPS_PROXY, http://127.0.0.1:<port>.
// The policy it answers names that port.
// It resolves the private places the policy sets, refusing one that resolves to / or to no directory,
// and a home that resolves to the private /tmp's path.
// It then resolves the grants and the read-only paths.
// In their paths `~` stands for the home directory, and a placeholder for its value.
// It refuses a grant on a private place's own path, and a grant with except at or beneath one or listing one.
// With namespaces a forbidden path in a private place's tmpfs beneath no bind is dropped.
// With namespaces the config directory is a read-only path too, whatever the grants say.
// With or without them it refuses a grants file's own read-only path of the name that entry takes.
// It likewise refuses a config directory whose path holds `${` or has a `*` in its last element.
// It refuses one reached through a link in a directory a write or socket grant covers.
// With namespaces it refuses one whose path no longer leads where its files were read.
// It refuses a read-only path that matches no existing path under missing: refuse.
// One missing under missing: forbid yields the element the start keeps from appearing.
// It refuses one that passes through a link in a directory a write or socket grant covers.
// It resolves the git_check entries, refusing one whose path does not exist or is no directory.
// It refuses one whose path passes through a link in a directory a write grant covers.
// With a git_check entry it finds tenter's own cgroup, below which the start makes its cgroup.
// It then refuses a nested start.
// It then refuses a grant with any access at or below that cgroup, or with write at, above or below a cgroup v2 mount.
// It then makes the registration directory, refusing one that is not the user's with mode 0700.
// It refuses a grant with any access at, above or below that directory.
// It refuses a grant that lets the program write or remove the events file or the state file.
// It refuses one that lets the program write or remove a file holding a token a trusted route accepts.
// A read-only mount over the events file or a token file lifts those two refusals.
// Without namespaces nothing can be mounted: it resolves none of the file's read-only paths, and none lifts a refusal.
// It refuses one that covers a lock file or a credential file with any access.
// A nested start creates none of those files, and checks only those that exist.
// It refuses a write or socket grant that covers the approval store or lies inside it,
// and every other grant that reaches the approval record.
// It refuses one that covers a config directory approved as standing or lies inside one.
// A read-only mount at or above that directory lifts this refusal; a start without namespaces mounts none.
// It refuses a grant on one entry under /dev/pts other than /dev/pts/ptmx.
// A start without namespaces that is not nested refuses a grant that reaches /dev/pts.
// The rules let the program read the config directory and the approval store beside what the grants give.
// It then reads each trusted route's credential, unless the start is nested.
// The events file stays open until tenter exits,
// and the files and the socket file stay on disk when a later step refuses the start.
// A refusal after the read-only paths resolved answers them in the start beside its error.
func prepareStart(
	config configdir.Directory, policy tenter.Policy, placeholderValues map[string]string, layout startLayout,
) (preparedStart, error) {
	filled, err := tenter.FillPlaceholders(policy.Placeholders, placeholderValues, config.StartRoot)
	if err != nil {
		return preparedStart{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return preparedStart{}, fmt.Errorf("tenter: find the home directory: %w", err)
	}
	places := tenter.GrantPlaces{Home: home, Placeholders: filled}
	policy.Env = tenter.ExpandEnvSet(policy.Env, places)
	start := preparedStart{
		policy: policy, withoutNamespaces: layout != layoutNamespaces, nested: layout == layoutNested,
	}
	proxy := policy.Network.Proxy
	switch {
	case proxy != nil && start.nested:
		port, err := outerProxyPort(os.Getenv(outerProxyVariable))
		if err != nil {
			return preparedStart{}, err
		}
		outer := *proxy
		outer.Port = port
		start.policy.Network.Proxy = &outer
	case proxy != nil:
		if err := start.openProxyFiles(*proxy, places); err != nil {
			return preparedStart{}, err
		}
	}
	protected, err := tenter.ProtectedFiles(policy, places)
	if err != nil {
		return preparedStart{}, err
	}
	if start.nested {
		protected = existingProtectedFiles(protected)
	}
	if start.private, err = grants.ResolvePrivatePlaces(policy.Private, home); err != nil {
		return preparedStart{}, err
	}
	resolved, err := tenter.ResolvePathGrants(policy.Grants, places)
	if err != nil {
		return preparedStart{}, err
	}
	if err := grants.CheckPrivatePlaceGrants(policy.Grants, places, resolved, start.private); err != nil {
		return preparedStart{}, err
	}
	if err := checkConfigDirectoryEntry(policy.ReadOnly, config.Named); err != nil {
		return preparedStart{}, err
	}
	store, err := approvalStore()
	if err != nil {
		return preparedStart{}, err
	}
	// A confined program, and a tenter run nested in it, reads the directory and its approval, and writes neither.
	resolvedStore, err := filepath.EvalSymlinks(store)
	if err != nil {
		return preparedStart{}, fmt.Errorf("tenter: resolve the approval store %s: %w", store, err)
	}
	start.readable = []string{config.Path, resolvedStore}
	// The entry takes the path the directory was found at, so that resolving it meets every link on the way.
	if layout == layoutNamespaces {
		readOnly := withConfigDirectory(policy.ReadOnly, config.Named)
		if start.readOnly, err = grants.ResolveReadOnlyPaths(
			readOnly, places, resolved, start.private, start.readable,
		); err != nil {
			return preparedStart{}, err
		}
		if start.named, err = namedPaths(resolved, readOnly, places); err != nil {
			return preparedStart{}, err
		}
		// The directory's files were read at config.Path, and a link on the way to it may have been repointed since.
		atReadPath := func(mount tenter.ReadOnlyMount) bool { return mount.Path == config.Path }
		if !slices.ContainsFunc(start.readOnly.Mounts, atReadPath) {
			return start, fmt.Errorf("tenter: the path of the config directory %s changed while the start "+
				"was prepared; start again", config.Named)
		}
		err = tenter.CheckProtectedFilesUnderReadOnlyPaths(resolved, protected, start.readOnly.Mounts)
	} else {
		// Nothing is mounted, and the resolution serves for its refusal of a link the program could replace.
		// Such a link would lead the next start to another approved directory.
		if _, err := tenter.ResolveReadOnlyPaths(withConfigDirectory(nil, config.Named), places, resolved); err != nil {
			return preparedStart{}, err
		}
		err = tenter.CheckProtectedFiles(resolved, protected)
	}
	if err != nil {
		return start, err
	}
	start.resolved = resolved
	if start.gitCheck, err = tenter.ResolveGitCheckTrees(policy.GitCheck, places, resolved); err != nil {
		return start, err
	}
	if len(start.gitCheck) > 0 {
		if start.cgroupParent, err = checkGitCheckCgroup(resolved, start.nested); err != nil {
			return start, err
		}
		if start.registrations, err = registrationDirectory(); err != nil {
			return start, err
		}
		if err := grants.CheckRegistrationGrants(resolved, start.registrations); err != nil {
			return start, err
		}
	}
	if err := tenter.CheckApprovalStore(resolved, store); err != nil {
		return start, err
	}
	standing, err := approval.StandingDirectories(store)
	if err != nil {
		return start, err
	}
	if err := grants.CheckStandingDirectories(resolved, standing, start.readOnly.Mounts); err != nil {
		return start, err
	}
	if err := grants.CheckDevptsEntries(policy.Grants, places, resolved); err != nil {
		return start, err
	}
	// A nested start's /dev/pts is the outer start's.
	if layout == layoutWithoutNamespaces {
		if err := tenter.CheckDevptsWithoutNamespaces(resolved); err != nil {
			return start, err
		}
	}
	start.rules = append(tenter.RulesFromPathGrants(resolved),
		readRule(config.Path, "the config directory"), readRule(resolvedStore, "the approval store"))
	if proxy != nil && !start.nested {
		if start.routes, err = trustedRoutes(*proxy, places); err != nil {
			return start, err
		}
	}
	return start, nil
}

// cgroupWayForward is the way past a git_check start that cannot run its program in a cgroup of its own.
const cgroupWayForward = "way forward: run the start where tenter's own cgroup is writable, or drop git_check"

// cgroupRefusal answers the refusal of a git_check start whose step, one of making or using its cgroup, failed with err.
func cgroupRefusal(step string, err error) error {
	return fmt.Errorf("tenter: %s: %w; %s", step, err, cgroupWayForward)
}

// checkGitCheckCgroup answers the directory of tenter's own cgroup, below which a git_check start makes its cgroup.
// It refuses a nested start, which the outer start's seccomp filter keeps from starting a child in a cgroup.
// It refuses a grant of resolved with any access at or below that directory.
// It refuses one with write at, above or below a cgroup v2 mount, through which the program could leave its cgroup.
func checkGitCheckCgroup(resolved []tenter.PathGrant, nested bool) (string, error) {
	own, err := cgroup.OwnDirectory()
	if err != nil {
		return "", cgroupRefusal("find tenter's own cgroup, below which a git_check start runs its program", err)
	}
	if nested {
		return "", cgroupRefusal("this start is nested and has a git_check section, whose program runs in a cgroup "+
			"of its own below tenter's own cgroup "+own,
			errors.New("the outer start's seccomp filter refuses the clone3 that starts a child in a cgroup"))
	}
	mounts, err := cgroup.Mounts()
	if err != nil {
		return "", fmt.Errorf("tenter: list the cgroup v2 mounts a git_check start's grants are checked against: %w", err)
	}
	if err := grants.CheckCgroupGrants(resolved, own, mounts); err != nil {
		return "", err
	}
	return own, nil
}

// outerProxyPort answers the port of value, a nested start's HTTPS_PROXY, which must be http://127.0.0.1:<port>.
// The port is decimal, without a leading zero, from 1 to 65535.
// It refuses a value of any other shape, an empty one included, naming the variable.
func outerProxyPort(value string) (int, error) {
	text, opens := strings.CutPrefix(value, outerProxyOpening)
	port, err := strconv.Atoi(text)
	if !opens || err != nil || strconv.Itoa(port) != text || port < 1 || port > 65535 {
		return 0, fmt.Errorf("tenter: this start is nested and sets network.access: proxy, so it reaches the outer start's "+
			"proxy through %s, which is %q, not %s<port>; way forward: run it under an outer start with "+
			"network.access: proxy, or set network.access: none and approve again",
			outerProxyVariable, value, outerProxyOpening)
	}
	return port, nil
}

// existingProtectedFiles answers the files of protected that exist, links included, for a start that creates none.
func existingProtectedFiles(protected []tenter.ProtectedFile) []tenter.ProtectedFile {
	return slices.DeleteFunc(protected, func(file tenter.ProtectedFile) bool {
		_, err := os.Lstat(file.Path)
		return errors.Is(err, fs.ErrNotExist)
	})
}

// configDirectoryEntry names the read-only path a start adds for its config directory.
const configDirectoryEntry = "tenter-config"

// checkConfigDirectoryEntry refuses what keeps dir, the config directory, from being a read-only path of its own.
// It refuses readOnly, the grants file's read-only paths, holding an entry named configDirectoryEntry.
// It refuses a dir a read-only path would not take literally: one holding `${`, or a `*` in its last element.
func checkConfigDirectoryEntry(readOnly map[string]tenter.ReadOnlyPath, dir string) error {
	if _, taken := readOnly[configDirectoryEntry]; taken {
		return fmt.Errorf("tenter: the grants file names a read-only path %s, the name of the entry tenter adds "+
			"for the config directory; give the entry another name", configDirectoryEntry)
	}
	if strings.Contains(dir, "${") || strings.Contains(filepath.Base(dir), "*") {
		return fmt.Errorf("tenter: the config directory %s holds ${, or * in its last element, "+
			"which a read-only path cannot name; move it, or name another with %s", dir, configdir.Variable)
	}
	return nil
}

// withConfigDirectory answers readOnly with the entry configDirectoryEntry, which keeps dir read-only.
// The entry takes missing: refuse.
func withConfigDirectory(readOnly map[string]tenter.ReadOnlyPath, dir string) map[string]tenter.ReadOnlyPath {
	with := maps.Clone(readOnly)
	if with == nil {
		with = map[string]tenter.ReadOnlyPath{}
	}
	with[configDirectoryEntry] = tenter.ReadOnlyPath{Path: dir, Missing: tenter.MissingRefuse}
	return with
}

// namedPaths answers the paths resolved and readOnly name before their links are resolved, with places for the `~`.
// A read-only path whose last element holds a `*` names its directory and each path it matches.
func namedPaths(
	resolved []tenter.PathGrant, readOnly map[string]tenter.ReadOnlyPath, places tenter.GrantPlaces,
) ([]string, error) {
	named := make([]string, 0, len(resolved)+len(readOnly))
	for _, grant := range resolved {
		named = append(named, grant.Named)
	}
	for _, name := range slices.Sorted(maps.Keys(readOnly)) {
		path, err := tenter.ExpandGrantPath(readOnly[name].Path, places)
		if err != nil {
			return nil, fmt.Errorf("tenter: the read-only path %s %w", name, err)
		}
		if strings.Contains(filepath.Base(path), "*") {
			// A match may be a link, which the way to its directory does not pass through.
			matches, err := grants.MatchPattern(path)
			if err != nil {
				return nil, fmt.Errorf("tenter: the read-only path %s holds no valid pattern: %w", name, err)
			}
			named = append(named, matches...)
			path = filepath.Dir(path)
		}
		named = append(named, path)
	}
	return named, nil
}

// readRule answers the Landlock rule that lets a process read the directory dir, labelled source.
// dir holds no symbolic link.
func readRule(dir, source string) tenter.Rule {
	return tenter.Rule{Path: dir, Access: tenter.GrantAccess([]string{"read"}), Source: source, Dir: true, NoLinks: true}
}

// approvalStore answers the approval store's directory: approvalStoreForTests when set.
// Otherwise it is the one under the home directory the password database gives the user.
func approvalStore() (string, error) {
	if approvalStoreForTests != "" {
		return approvalStoreForTests, nil
	}
	return tenter.ApprovalStorePath()
}

// openProxyFiles opens and creates the files proxy uses, with `~` standing for the home directory places names.
// It opens the events file for append, creating it with mode 0600 and a missing parent directory with mode 0700.
// Under a daily budget it creates the state file and its lock file with mode 0600 where they are missing.
// It creates a missing parent directory of the state file with mode 0700.
// With a unix socket it binds the unix listener there.
func (start *preparedStart) openProxyFiles(proxy tenter.ProxyPolicy, places tenter.GrantPlaces) error {
	eventsPath, err := tenter.ExpandGrantPath(proxy.Events, places)
	if err != nil {
		return fmt.Errorf("tenter: network.proxy.events %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(eventsPath), 0o700); err != nil {
		return fmt.Errorf("tenter: create the events file's directory: %w", err)
	}
	if start.events, err = os.OpenFile(eventsPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600); err != nil {
		return fmt.Errorf("tenter: open the events file: %w", err)
	}
	if daily := proxy.Untrusted.Daily; daily != nil {
		if start.dailyState, err = tenter.ExpandGrantPath(daily.State, places); err != nil {
			return fmt.Errorf("tenter: network.proxy.untrusted.daily.state %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(start.dailyState), 0o700); err != nil {
			return fmt.Errorf("tenter: create the daily state file's directory: %w", err)
		}
		dailyFiles := []struct{ name, path string }{
			{"the daily state file", start.dailyState}, {"the daily lock file", tenter.DailyLockPath(start.dailyState)},
		}
		for _, file := range dailyFiles {
			if err := createFileIfMissing(file.path); err != nil {
				return fmt.Errorf("tenter: create %s: %w", file.name, err)
			}
		}
	}
	if proxy.UnixSocket == "" {
		return nil
	}
	socket, err := tenter.ExpandGrantPath(proxy.UnixSocket, places)
	if err != nil {
		return fmt.Errorf("tenter: network.proxy.unix_socket %w", err)
	}
	if start.unixListener, err = tenter.ListenProxyUnix(socket); err != nil {
		return fmt.Errorf("tenter: listen on network.proxy.unix_socket %s: %w", socket, err)
	}
	return nil
}

// trustedRoutes answers proxy's trusted routes in the order of their names, each with its credential.
// A route without a credential file carries no credential and reads no file for one.
// A credential with a field is handed to the proxy as a source it reads at each request;
// any other is the content its file holds now.
// Each route also carries the files of the tokens it accepts, which the proxy reads at each request.
// The `~` and placeholders of a credential or token file's path stand for what places names.
// A credential source and a token file are handed to the proxy by the paths their links resolve to now,
// so the file the proxy reads is the one the start checked against the grants.
func trustedRoutes(proxy tenter.ProxyPolicy, places tenter.GrantPlaces) ([]tenter.ProxyRoute, error) {
	routes := make([]tenter.ProxyRoute, 0, len(proxy.Trusted))
	for _, name := range slices.Sorted(maps.Keys(proxy.Trusted)) {
		route := proxy.Trusted[name]
		var credential string
		var source *tenter.ProxyCredentialSource
		if route.Credential.File != "" {
			file, err := tenter.ExpandGrantPath(route.Credential.File, places)
			if err != nil {
				return nil, fmt.Errorf("tenter: network.proxy.trusted.%s.credential.file %w", name, err)
			}
			if route.Credential.Field == "" {
				if credential, err = tenter.ReadCredential(file); err != nil {
					return nil, err
				}
			} else {
				resolvedFile, err := filepath.EvalSymlinks(file)
				if err != nil {
					return nil, fmt.Errorf("tenter: network.proxy.trusted.%s.credential.file: resolve %s: %w", name, file, err)
				}
				source = &tenter.ProxyCredentialSource{
					File: resolvedFile, Field: route.Credential.Field, Scheme: route.Credential.Scheme,
				}
			}
		}
		var accepted []tenter.ProxyTokenSource
		for i, token := range route.AuthorizationTokens {
			tokenFile, err := tenter.ExpandGrantPath(token.File, places)
			if err != nil {
				return nil, fmt.Errorf("tenter: network.proxy.trusted.%s.authorization_tokens[%d].file %w", name, i, err)
			}
			resolvedFile, err := filepath.EvalSymlinks(tokenFile)
			if err != nil {
				return nil, fmt.Errorf(
					"tenter: network.proxy.trusted.%s.authorization_tokens[%d].file: resolve %s: %w", name, i, tokenFile, err)
			}
			accepted = append(accepted, tenter.ProxyTokenSource{File: resolvedFile, Field: token.Field})
		}
		routes = append(routes, tenter.ProxyRoute{
			Name: name, Upstream: route.Upstream, CredentialHeader: route.Credential.Header, Credential: credential,
			CredentialSource: source, Headers: route.Headers, Allow: route.Allow, DenyBody: route.DenyBody, AcceptedTokens: accepted,
		})
	}
	return routes, nil
}

// createFileIfMissing creates the file at path with mode 0600 when it is missing, and leaves an existing one as it is.
func createFileIfMissing(path string) error {
	file, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

// lookUpProgram answers the path of the program name names, as exec.LookPath finds it, but for relative PATH entries.
// A bare name is looked up in PATH's absolute entries alone.
// One whose matches lie in relative entries alone fails as a program not found, naming the entry of its first match.
func lookUpProgram(name string) (string, error) {
	path, err := exec.LookPath(name)
	// GODEBUG=execerrdot=0 has exec.LookPath answer a match in a relative entry without an error.
	if err == nil && !strings.Contains(name, "/") && !filepath.IsAbs(path) {
		err = exec.ErrDot
	}
	if !errors.Is(err, exec.ErrDot) {
		return path, err
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if found, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return found, nil
		}
	}
	return "", fmt.Errorf("%w; tenter searches no relative PATH entry, such as %s, which holds it; "+
		"name the program by its path", &exec.Error{Name: name, Err: exec.ErrNotFound}, filepath.Dir(path))
}

// programFailureStatus answers the exit status of err, a failure to look up or exec the program:
// exitNotFound when the program does not exist or is not found, and exitCannotRun for every other failure.
func programFailureStatus(err error) int {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return exitNotFound
	}
	return exitCannotRun
}

// fail prints err at the mount point as one line and answers status.
func fail(at mountPoint, status int, err error) int {
	at.printLine(err)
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

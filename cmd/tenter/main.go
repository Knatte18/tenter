// Command tenter runs a program confined with Landlock.
//
// Usage:
//
//	tenter run --grants <file> -- <program> [<args>]
//
// tenter checks the kernel and its terminal input setting.
// It loads the grants file, which lists everything the program may reach, and looks the program up on PATH.
// It then restricts itself to the rules the grants give and becomes the program with the caller's environment,
// so the program and every process it starts stay inside the grants, and the program's exit status is tenter's.
// A failure of tenter's own prints one line opening `tenter:` on standard error.
// Its exit status is 125 for a usage error or a refused start.
// It is 127 for a program that does not exist or is not found on PATH, and 126 for a program that cannot be run.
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
	"syscall"

	"github.com/Knatte18/tenter/tenter"
)

// The exit statuses of a failure of tenter's own, as coreutils env uses them.
const (
	// exitRefused is the status of a usage error and of a refused kernel or terminal setting.
	// It is also the status of grants that fail to load or resolve, and of a refused restriction.
	exitRefused = 125
	// exitCannotRun is the status of a program that exists but cannot be run.
	exitCannotRun = 126
	// exitNotFound is the status of a program that does not exist or is not found on PATH.
	exitNotFound = 127
)

// runVerb is the one verb tenter takes.
const runVerb = "run"

// usage is the command line tenter takes.
const usage = "usage: tenter run --grants <file> -- <program> [<args>]"

// legacyTIOCSTIPath is the file the kernel shows its `dev.tty.legacy_tiocsti` setting in.
const legacyTIOCSTIPath = "/proc/sys/dev/tty/legacy_tiocsti"

func main() {
	os.Exit(runTenter(os.Args[1:], legacyTIOCSTIPath))
}

// runTenter runs the command line args, which leave out the command's own name, and becomes the program it names.
// It reads the kernel's `dev.tty.legacy_tiocsti` setting from the file settingPath.
// It returns only on a failure of its own, answering the exit status that failure takes.
func runTenter(args []string, settingPath string) int {
	grantsPath, command, err := parseRunArguments(args)
	if err != nil {
		return fail(exitRefused, fmt.Errorf("tenter: %w; %s", err, usage))
	}
	if err := checkHost(settingPath); err != nil {
		return fail(exitRefused, err)
	}
	rules, err := rulesFromGrantsFile(grantsPath)
	if err != nil {
		return fail(exitRefused, err)
	}
	program, err := exec.LookPath(command[0])
	if err != nil {
		return fail(programFailureStatus(err), fmt.Errorf("tenter: %w", err))
	}
	if err := tenter.Restrict(rules); err != nil {
		return fail(exitRefused, err)
	}
	err = syscall.Exec(program, command, os.Environ())
	return fail(programFailureStatus(err), fmt.Errorf("tenter: exec %s: %w", program, err))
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

// rulesFromGrantsFile answers the Landlock rules of the grants file at path.
// `~` in a grant's path stands for the user's home directory.
func rulesFromGrantsFile(path string) ([]tenter.Rule, error) {
	grants, err := tenter.LoadGrants(path)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("tenter: find the home directory: %w", err)
	}
	resolved, err := tenter.ResolvePathGrants(grants, tenter.GrantPlaces{Home: home})
	if err != nil {
		return nil, err
	}
	return tenter.RulesFromPathGrants(resolved), nil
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
// A multi-line error, such as a YAML decoder's list of errors, has its lines trimmed and joined with spaces.
func fail(status int, err error) int {
	lines := strings.Split(err.Error(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	fmt.Fprintln(os.Stderr, strings.Join(lines, " "))
	return status
}

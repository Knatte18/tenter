// Package cli holds tenter's commands, all text to the user, and the exit codes.
// Each message is a line of one of three kinds.
// One that begins with "tenter: " says that all is as it should be.
// One that begins with "tenter: warning: " says that it works, and that the user should look at something.
// One that begins with "tenter: error: " says that the command was refused or failed.
// What a command is asked to print, such as the finished list, is written apart from these.
package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/escape"
	"github.com/Knatte18/tenter/internal/inside"
)

// The exit codes of a command.
const (
	exitDone = 0
	// exitRefused means that tenter refused the command or failed.
	exitRefused = 125
)

// Settings holds what depends on the machine and the user, and what no option, variable or file may change.
type Settings struct {
	// UserNumber is the number of the user who runs tenter.
	UserNumber int
	// RuntimeFolder is where the user's camps are marked. The folder around it is made by the system.
	RuntimeFolder string
	// TentMark is a path that exists in every tent, and not outside.
	TentMark string
	// LingerFolder holds a file for each user whose programs may outlive the last login.
	LingerFolder string
	// Opened is called between opening what a tent mounts and mounting it. It must be set.
	Opened func()
	// AskedWait is how long tenter waits for a program that it has asked to end, before it kills it.
	AskedWait time.Duration
	// KilledWait is how long tenter down then waits for each tenter run to end by itself, before it kills that too.
	KilledWait time.Duration
}

// program is one run of tenter.
type program struct {
	settings Settings
	camps    camp.Camps
	input    io.Reader
	output   io.Writer
	errors   io.Writer
}

// Run runs the command that arguments name, and returns the exit code.
// It writes what the command is asked to print to output, and what tenter says to errors.
// A program in a tent reads input, and writes to both.
// arguments does not hold the name of the program itself.
func Run(settings Settings, arguments []string, input io.Reader, output, errors io.Writer) int {
	p := program{
		settings: settings,
		camps:    camp.Camps{Folder: settings.RuntimeFolder},
		input:    input,
		output:   output,
		errors:   errors,
	}
	code, err := p.run(arguments)
	if err != nil {
		p.say("error: ", err.Error())
		return exitRefused
	}
	return code
}

// run checks that tenter may run here, runs the command, and returns the exit code.
func (p program) run(arguments []string) (int, error) {
	if err := p.checkMachine(); err != nil {
		return 0, err
	}
	if err := inside.KeepFilesFromPrograms(); err != nil {
		return 0, err
	}
	if len(arguments) == 0 {
		return 0, errors.New("name a command: tenter init, tenter up, tenter run, tenter show, tenter list, tenter camps, " +
			"tenter log or tenter down")
	}
	command, rest := arguments[0], arguments[1:]
	switch command {
	case "init":
		return exitDone, p.init(rest)
	case "up":
		return exitDone, p.up(rest)
	case "run":
		return p.runProgram(rest)
	case "show":
		return exitDone, p.show(rest)
	case "list":
		return exitDone, p.list(rest)
	case "camps":
		return exitDone, p.listCamps(rest)
	case "log":
		return exitDone, p.showLog(rest)
	case "down":
		return exitDone, p.down(rest)
	}
	return 0, fmt.Errorf("unknown command %s: the commands are init, up, run, show, list, camps, log and down", command)
}

// checkMachine refuses a processor, a user and a place that tenter does not run for.
func (p program) checkMachine() error {
	if runtime.GOARCH != "amd64" {
		return fmt.Errorf("tenter runs only on the processor amd64, and this is %s", runtime.GOARCH)
	}
	if p.settings.UserNumber == 0 {
		return errors.New("tenter does not run as root: run it as your own user")
	}
	if _, err := os.Lstat(p.settings.TentMark); err == nil {
		return errors.New("this is a tent, and tenter's commands work only outside the tents")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("tenter cannot tell whether this is a tent: %w", err)
	}
	return nil
}

// tell writes a message to the user about something that is as it should be.
func (p program) tell(format string, arguments ...any) {
	p.say("", fmt.Sprintf(format, arguments...))
}

// warn writes a message about something that works, and that the user should look at all the same.
func (p program) warn(format string, arguments ...any) {
	p.say("warning: ", fmt.Sprintf(format, arguments...))
}

// say writes one line, in which kind stands before message.
func (p program) say(kind, message string) {
	fmt.Fprintf(p.errors, "tenter: %s%s\n", kind, escape.Text(message))
}

// pathArgument returns the full path that the one argument names, or that of the current folder when there is none.
func pathArgument(command string, arguments []string) (string, error) {
	if len(arguments) > 1 {
		return "", fmt.Errorf("tenter %s takes one path, and got %d arguments", command, len(arguments))
	}
	path := "."
	if len(arguments) == 1 {
		path = arguments[0]
		if path == "" {
			return "", fmt.Errorf("tenter %s got an empty path", command)
		}
		if path[0] == '-' {
			return "", fmt.Errorf("tenter %s has no option %s", command, path)
		}
	}
	return filepath.Abs(path)
}

// fullPath returns path as seen from the current folder, with every .. left in it.
// A .. after a link leads elsewhere than the same .. taken from the text.
func fullPath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	current, err := os.Getwd()
	return current + "/" + path, err
}

// currentCamp returns the looked-up path of the current folder, and the camp that covers it.
// advice ends the refusal when no camp does, and may be empty.
func (p program) currentCamp(advice string) (string, camp.Camp, error) {
	current, err := os.Getwd()
	if err != nil {
		return "", camp.Camp{}, err
	}
	folder, err := filepath.EvalSymlinks(current)
	if err != nil {
		return "", camp.Camp{}, err
	}
	found, err := p.camps.Find(folder)
	if errors.Is(err, camp.ErrNoCamp) {
		return "", camp.Camp{}, fmt.Errorf("no camp covers %s%s", folder, advice)
	}
	return folder, found, err
}

// homeFolder returns the full path of the user's home folder.
func homeFolder() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("HOME must hold a full path, and holds %s", home)
	}
	return home, nil
}

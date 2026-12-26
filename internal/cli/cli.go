// Package cli holds tenter's commands, all text to the user, and the exit codes.
// A refusal is a line that begins with "tenter: error: ", and all else tenter says begins with "tenter: note: ".
// What a command is asked to print, such as the finished list, is written apart from both.
package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/tenter/internal/camp"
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
}

// program is one run of tenter.
type program struct {
	settings Settings
	camps    camp.Camps
	output   io.Writer
	errors   io.Writer
}

// Run runs the command that arguments name, and returns the exit code.
// It writes what the command is asked to print to output, and what tenter says to errors.
// arguments does not hold the name of the program itself.
func Run(settings Settings, arguments []string, output, errors io.Writer) int {
	p := program{settings: settings, camps: camp.Camps{Folder: settings.RuntimeFolder}, output: output, errors: errors}
	if err := p.run(arguments); err != nil {
		p.say("error", err.Error())
		return exitRefused
	}
	return exitDone
}

// run checks that tenter may run here, and runs the command.
func (p program) run(arguments []string) error {
	if p.settings.UserNumber == 0 {
		return errors.New("tenter does not run as root: run it as your own user")
	}
	if _, err := os.Lstat(p.settings.TentMark); err == nil {
		return errors.New("this is a tent, and tenter's commands work only outside the tents")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("tenter cannot tell whether this is a tent: %w", err)
	}

	if len(arguments) == 0 {
		return errors.New("name a command: tenter init, tenter up, tenter show or tenter down")
	}
	command, rest := arguments[0], arguments[1:]
	switch command {
	case "init":
		return p.init(rest)
	case "up":
		return p.up(rest)
	case "show":
		return p.show(rest)
	case "down":
		return p.down(rest)
	}
	return fmt.Errorf("unknown command %s: the commands are init, up, show and down", command)
}

// note tells the user something that is no refusal.
func (p program) note(format string, arguments ...any) {
	p.say("note", fmt.Sprintf(format, arguments...))
}

// say writes one line of the given kind.
func (p program) say(kind, message string) {
	fmt.Fprintf(p.errors, "tenter: %s: %s\n", kind, escape(message))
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

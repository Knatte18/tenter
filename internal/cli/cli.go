// Package cli holds tenter's commands, all text to the user, and the exit codes.
// A refusal is a line that begins with "tenter: error: ", and all else tenter says begins with "tenter: note: ".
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
	errors   io.Writer
}

// Run runs the command that arguments name, writes what tenter says to errors, and returns the exit code.
// arguments does not hold the name of the program itself.
func Run(settings Settings, arguments []string, errors io.Writer) int {
	p := program{settings: settings, camps: camp.Camps{Folder: settings.RuntimeFolder}, errors: errors}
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
		return errors.New("name a command: tenter init, tenter up or tenter down")
	}
	command, rest := arguments[0], arguments[1:]
	switch command {
	case "init":
		return p.init(rest)
	case "up":
		return p.up(rest)
	case "down":
		return p.down(rest)
	}
	return fmt.Errorf("unknown command %s: the commands are init, up and down", command)
}

// note tells the user something that is no refusal.
func (p program) note(format string, arguments ...any) {
	p.say("note", fmt.Sprintf(format, arguments...))
}

// say writes one line of the given kind.
func (p program) say(kind, message string) {
	fmt.Fprintf(p.errors, "tenter: %s: %s\n", kind, escape(message))
}

// folderArgument returns the full path of the one folder in arguments, or of the current folder when there is none.
func folderArgument(command string, arguments []string) (string, error) {
	if len(arguments) > 1 {
		return "", fmt.Errorf("tenter %s takes one folder, and got %d arguments", command, len(arguments))
	}
	folder := "."
	if len(arguments) == 1 {
		folder = arguments[0]
		if folder == "" {
			return "", fmt.Errorf("tenter %s got an empty name for the folder", command)
		}
		if folder[0] == '-' {
			return "", fmt.Errorf("tenter %s has no option %s", command, folder)
		}
	}
	return filepath.Abs(folder)
}

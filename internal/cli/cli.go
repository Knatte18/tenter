// Package cli does the commands up, run, show and down, and hands every other command line on to the program in Rust.
// It holds the text of these commands to the user, and their exit codes.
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
	"math"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/escape"
	"github.com/Knatte18/tenter/internal/place"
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
	// AskedWait is how long tenter waits for a program that it has asked to end, before it kills it.
	AskedWait time.Duration
	// KilledWait is how long tenter down then waits for each tenter run to end by itself, before it kills that too.
	// It is also how long a camp daemon that was killed has to be gone, and its lock to be free.
	KilledWait time.Duration
	// TentMaker is the program that makes the tents.
	TentMaker TentMaker
	// Proxy is the full path of the program that carries the network traffic of the tents.
	Proxy string
	// CommandLine begins the command that does a command line which is not done here.
	// It holds the full path of the program, and the arguments that go before all others.
	// The camp daemons are started from the same program, without those arguments.
	CommandLine []string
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
// It does not return when this process becomes the program that makes a tent, or the one that does the command.
// Such a program has the standard input, output and errors of this process.
// arguments does not hold the name of the program itself.
func Run(settings Settings, arguments []string, input io.Reader, output, errors io.Writer) int {
	p := program{
		settings: settings,
		camps:    camp.Camps{Folder: settings.RuntimeFolder},
		input:    input,
		output:   output,
		errors:   errors,
	}
	if len(arguments) > 0 && arguments[0] == endWord {
		return p.endTent(arguments[1:])
	}
	if err := p.run(arguments); err != nil {
		p.say("error: ", err.Error())
		return exitRefused
	}
	return exitDone
}

// run runs the command that arguments name.
// Where tenter may not run, only a help is printed here, and all else is refused for that reason.
func (p program) run(arguments []string) error {
	unmarked := keepFilesFromPrograms()
	refusal := p.checkMachine()
	if refusal == nil {
		refusal = unmarked
	}
	printed := &outsideWriter{to: p.output}
	root := newRoot(p, refusal, printed)
	own, isDoneHere := argumentsHere(root, arguments)
	if !isDoneHere {
		if unmarked != nil {
			return unmarked
		}
		return p.handOn(arguments)
	}
	root.SetArgs(own)
	err := execute(root, own)
	// The command gives a failed write back as its own error, or as none.
	if printed.err != nil {
		return printed.err
	}
	if err != nil && refusal != nil {
		return refusal
	}
	return err
}

// keepFilesFromPrograms marks every open file above 2, so that no program this process starts gets it by accident.
func keepFilesFromPrograms() error {
	if err := unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC); err != nil {
		return fmt.Errorf("mark the open files: %w", err)
	}
	return nil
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

// refuseAt returns an error that gives reason for refusing what stands at position.
// Its text begins with the file, and the line when position has one.
func refuseAt(position place.Position, reason string) error {
	if position.Line == 0 {
		return fmt.Errorf("%s: %s", position.File, reason)
	}
	return fmt.Errorf("%s:%d: %s", position.File, position.Line, reason)
}

// pathArgument returns the full path that the first argument names, or that of the current folder when there is none.
func pathArgument(arguments []string) (string, error) {
	if len(arguments) == 0 {
		return filepath.Abs(".")
	}
	return filepath.Abs(arguments[0])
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

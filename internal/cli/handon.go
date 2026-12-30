// handon.go hands on to the program in Rust what is not done here: a command line, and the end of a tent.

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"syscall"
)

const (
	// commandLineWord is the argument that has the program do a command of tenter. The whole command line follows it.
	commandLineWord = "command-line"
	// endWord is the argument that has the program do what is left when a tent is gone.
	// The tent's folder, the number of the open lock on its record and the exit code follow it.
	endWord = "end-of-the-tent"
)

// handOn turns this process into the program that does the command line given. It returns only when that fails.
func (p program) handOn(arguments []string) error {
	return p.becomeCommand(commandLineWord, arguments)
}

// handOnEnd turns this process into the program that does what is left when a tent is gone.
// A tent that an older version of tenter made asks for this here. arguments are those that follow the word for it.
// It returns only when that fails, with the exit code of the whole run.
func (p program) handOnEnd(arguments []string) int {
	p.warn("the record of the tent stays as it is: %v", p.becomeCommand(endWord, arguments))
	const count = 3
	if len(arguments) != count {
		return exitRefused
	}
	code, err := strconv.Atoi(arguments[count-1])
	if err != nil {
		return exitRefused
	}
	return code
}

// becomeCommand turns this process into the program that does what word stands for, with the arguments given.
// It returns only when that fails.
func (p program) becomeCommand(word string, arguments []string) error {
	command := slices.Concat(p.settings.CommandLine, []string{word}, arguments)
	err := syscall.Exec(command[0], command, os.Environ())
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("tenter needs %s for this, and there is no such file: install it from the same version as tenter", command[0])
	}
	return fmt.Errorf("%s, which does this command, cannot be started: %w", command[0], err)
}

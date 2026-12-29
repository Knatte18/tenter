// handon.go hands a command line that is not done here on to the program that does it.

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"syscall"
)

// commandLineWord is the argument that has the program do a command of tenter. The whole command line follows it.
const commandLineWord = "command-line"

// handOn turns this process into the program that does the command line given. It returns only when that fails.
func (p program) handOn(arguments []string) error {
	command := slices.Concat(p.settings.CommandLine, []string{commandLineWord}, arguments)
	err := syscall.Exec(command[0], command, os.Environ())
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("tenter needs %s for this, and there is no such file: install it from the same version as tenter", command[0])
	}
	return fmt.Errorf("%s, which does this command, cannot be started: %w", command[0], err)
}

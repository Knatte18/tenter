// exit.go holds the error a run returns in place of exiting the process, and the reader of its exit status.

package cli

import (
	"errors"
	"fmt"
)

// ExitError is the error a verb or role of the command returns when it ends with an exit status other than 0.
// The command has printed its own line before it returns one,
// so a host exits with the status and prints nothing more.
// An error Cobra returns itself, such as that of a completion request with no argument, is no ExitError.
// ExitStatus answers 125 for such an error.
type ExitError struct {
	// Status is the exit status the command ends with.
	Status int
}

// Error names the exit status alone, so a host that prints it by mistake prints no line of the command's own.
func (e *ExitError) Error() string {
	return fmt.Sprintf("exit status %d", e.Status)
}

// ExitStatus answers the exit status a host takes for err, which the command returned.
// It answers 0 for nil, the carried status for an *ExitError anywhere in err's chain, and 125 for any other error.
// The command has printed its own line before it returns an *ExitError, so a host prints nothing more for one.
func ExitStatus(err error) int {
	if err == nil {
		return 0
	}
	var exit *ExitError
	if errors.As(err, &exit) {
		return exit.Status
	}
	return exitRefused
}

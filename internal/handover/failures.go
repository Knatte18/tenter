// failures.go holds the reasons why a tent was not made or its program not started.

package handover

import (
	"fmt"
	"os"
)

// ReplacedError means that the file a process runs from is no longer the one at its name.
type ReplacedError struct {
	// Path is the name of the file.
	Path string
}

// Error implements error.
func (e *ReplacedError) Error() string {
	return e.Path + " was replaced since this command started: run the command again"
}

// MisplacedError means that a mount of the tent is not what it should be, or that this cannot be told.
type MisplacedError struct {
	// Path is the place in the tent that the mount is for, and empty when no mount can be checked.
	// Err is then set.
	Path string
	// Err is why the mount cannot be checked, and nil when it is wrong.
	Err error
}

// Error implements error.
func (e *MisplacedError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("the mounts of the tent cannot be checked: %v", e.Err)
	}
	if e.Err != nil {
		return fmt.Sprintf("the mount of %s cannot be checked: %v", e.Path, e.Err)
	}
	return "the mount of " + e.Path + " did not land where it should"
}

// Unwrap returns the reason why the mount cannot be checked.
func (e *MisplacedError) Unwrap() error {
	return e.Err
}

// SignalError means that a signal ended the run before the program was started.
type SignalError struct {
	Signal os.Signal
}

// Error implements error.
func (e *SignalError) Error() string {
	return "the program was not started, since a signal came first: " + e.Signal.String()
}

// BwrapError means that bwrap could not make the tent.
type BwrapError struct {
	// Said is what bwrap wrote about it.
	Said string
}

// Error implements error.
func (e *BwrapError) Error() string {
	return "bwrap could not make the tent: " + e.Said
}

// EndedEarlyError means that the tent was made, and ended before the program was started.
type EndedEarlyError struct {
	// Said is what bwrap wrote, or how it ended when it wrote nothing.
	Said string
}

// Error implements error.
func (e *EndedEarlyError) Error() string {
	return "the tent ended before the program was started: " + e.Said
}

// NotFoundError means that no folder of PATH in the tent has the program.
type NotFoundError struct {
	Name string
}

// Error implements error.
func (e *NotFoundError) Error() string {
	return "the tent has no program " + e.Name
}

// NotStartedError means that the kernel in the tent refused to start the program.
type NotStartedError struct {
	Name string
	Err  error
}

// Error implements error.
func (e *NotStartedError) Error() string {
	return fmt.Sprintf("%s cannot be started in the tent: %v", e.Name, e.Err)
}

// Unwrap returns the error from the kernel.
func (e *NotStartedError) Unwrap() error {
	return e.Err
}

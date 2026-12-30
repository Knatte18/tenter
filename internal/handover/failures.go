// failures.go holds the reason why the program of a tent was not started when a signal came first.

package handover

import "os"

// SignalError means that a signal ended the run before the program was started.
type SignalError struct {
	Signal os.Signal
}

// Error implements error.
func (e *SignalError) Error() string {
	return "the program was not started, since a signal came first: " + e.Signal.String()
}

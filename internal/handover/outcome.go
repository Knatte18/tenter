// outcome.go reads the file in which the Rust program tells how a tent went.

package handover

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"syscall"
)

// outcomeVersion is the form of an outcome.
const outcomeVersion = 1

// Outcome is how a tent went.
type Outcome struct {
	// Code is the exit code of the program, and 0 when there was none to run or it was never started.
	Code int
	// LostOutput is why a part of the program's output could not be written, and nil when none was lost.
	// It can also be why the program could not be waited for, and KILL then ended it.
	LostOutput error
	// Refusal is why the tent was not made or its program not started, and nil when all went well.
	// A reason that has an error type of its own comes as that type.
	Refusal error
}

// outcomeForm is an outcome as it is written. What its kind does not have is null.
type outcomeForm struct {
	Version  int     `json:"version"`
	Kind     string  `json:"kind"`
	ExitCode *uint8  `json:"exit_code"`
	Name     *[]byte `json:"name"`
	Path     *[]byte `json:"path"`
	Text     *[]byte `json:"text"`
	Number   *int    `json:"number"`
}

// ReadOutcome returns how the tent went that the file tells about.
// The error is about the file itself, and is fs.ErrNotExist when the Rust program told nothing.
func ReadOutcome(file string) (Outcome, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return Outcome{}, err
	}
	written, err := decodeOutcome(content)
	if err != nil {
		return Outcome{}, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	outcome, err := written.outcome()
	if err != nil {
		return Outcome{}, fmt.Errorf("%s cannot be read: %w", file, err)
	}
	return outcome, nil
}

// decodeOutcome returns the outcome in content, which must have each field of the form and no other.
func decodeOutcome(content []byte) (outcomeForm, error) {
	var written outcomeForm
	reader := json.NewDecoder(bytes.NewReader(content))
	reader.DisallowUnknownFields()
	if err := reader.Decode(&written); err != nil {
		return outcomeForm{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(content, &fields); err != nil {
		return outcomeForm{}, err
	}
	if len(fields) != reflect.TypeFor[outcomeForm]().NumField() {
		return outcomeForm{}, errors.New("a field is missing")
	}
	if written.Version != outcomeVersion {
		return outcomeForm{}, fmt.Errorf("it has version %d and not %d", written.Version, outcomeVersion)
	}
	return written, nil
}

// outcome returns the outcome that the form stands for.
func (written outcomeForm) outcome() (Outcome, error) {
	hasName, hasText, hasNumber := written.Name != nil, written.Text != nil, written.Number != nil
	switch {
	case written.Kind == "ended" && written.ExitCode != nil:
		ended := Outcome{Code: int(*written.ExitCode)}
		if hasNumber {
			ended.LostOutput = syscall.Errno(*written.Number)
		}
		return ended, nil
	case written.Kind == "made":
		return Outcome{}, nil
	case written.Kind == "not-found" && hasName:
		return Outcome{Refusal: &NotFoundError{Name: string(*written.Name)}}, nil
	case written.Kind == "not-started" && hasName && hasNumber:
		return Outcome{Refusal: &NotStartedError{Name: string(*written.Name), Err: syscall.Errno(*written.Number)}}, nil
	case written.Kind == "bwrap" && hasText:
		return Outcome{Refusal: &BwrapError{Said: string(*written.Text)}}, nil
	case written.Kind == "ended-early" && hasText:
		return Outcome{Refusal: &EndedEarlyError{Said: string(*written.Text)}}, nil
	case written.Kind == "misplaced" && (written.Path != nil || hasText):
		return Outcome{Refusal: written.misplaced()}, nil
	case written.Kind == "replaced" && written.Path != nil:
		return Outcome{Refusal: &ReplacedError{Path: string(*written.Path)}}, nil
	case written.Kind == "signal" && hasNumber:
		return Outcome{Refusal: &SignalError{Signal: syscall.Signal(*written.Number)}}, nil
	case written.Kind == "other" && hasText:
		return Outcome{Refusal: errors.New(string(*written.Text))}, nil
	}
	return Outcome{}, fmt.Errorf("the kind %q is unknown, or lacks a field", written.Kind)
}

// misplaced returns the error for a mount that is wrong, or that could not be checked.
func (written outcomeForm) misplaced() error {
	misplaced := &MisplacedError{}
	if written.Path != nil {
		misplaced.Path = string(*written.Path)
	}
	if written.Text != nil {
		misplaced.Err = errors.New(string(*written.Text))
	}
	return misplaced
}

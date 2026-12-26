// start.go holds the outer side of the ready and start messages, and of the end of the program.

package tent

import (
	"encoding/json"
	"fmt"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/inside"
)

// waitUntilReady waits until the tent is made, and returns the number that its first process has outside.
// It gives an error when a mount of the tent did not land where it should.
func (made *tent) waitUntilReady() (int, error) {
	message, err := inside.ReadMessage(made.socket)
	if err != nil {
		return 0, made.refusal()
	}
	if message.Kind != inside.Ready {
		return 0, fmt.Errorf("the first program in the tent said %d before it was ready", message.Kind)
	}
	var info struct {
		ChildPid int `json:"child-pid"`
	}
	if err := json.NewDecoder(made.info).Decode(&info); err != nil {
		return 0, &MisplacedError{Err: fmt.Errorf("bwrap did not say which process is the first: %w", err)}
	}
	return info.ChildPid, made.checks.run(info.ChildPid)
}

// startProgram has the first program start the program, and returns when it has.
func (made *tent) startProgram(input Input) error {
	program := input.Program
	environment := []string{"PATH=" + strings.Join(input.List.SearchPath, ":")}
	for _, variable := range input.List.Environment {
		environment = append(environment, variable.Name+"="+variable.Value)
	}
	start := inside.Start{
		Path:        program.Path,
		SearchPath:  input.List.SearchPath,
		Arguments:   append([]string{program.Name}, program.Arguments...),
		Environment: environment,
		Folder:      input.List.StartFolder,
		OpenFiles:   made.openFiles,
	}
	if err := start.Send(made.socket); err != nil {
		return fmt.Errorf("the first program in the tent takes no start message: %w", err)
	}
	message, err := inside.ReadMessage(made.socket)
	if err != nil {
		said, err := made.lastWords()
		if err != nil {
			return err
		}
		return &EndedEarlyError{Said: said}
	}
	switch message.Kind {
	case inside.Started:
		return nil
	case inside.NotFound:
		return &NotFoundError{Name: program.Name}
	case inside.NotStarted:
		return &NotStartedError{Name: program.Name, Err: syscall.Errno(message.Number)}
	}
	return fmt.Errorf("the first program in the tent said %d, and not whether it started %s", message.Kind, program.Name)
}

// waitUntilEnded returns the exit code that the first program says the program ended with.
// It is not known when the first program ends without saying so.
// Every other message is ignored, since an agent can have sent it.
func (made *tent) waitUntilEnded() (code int, isKnown bool) {
	for {
		message, err := inside.ReadMessage(made.socket)
		if err != nil {
			return 0, false
		}
		if message.Kind == inside.Ended {
			return int(message.Number & 0xff), true
		}
	}
}

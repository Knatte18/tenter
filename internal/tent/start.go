// start.go holds the outer side of the ready and start messages.

package tent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/place"
)

// waitUntilReady waits until the tent is made, and returns the number that its first process has outside.
// It gives an error when a mount of the tent did not land where it should.
func (made *tent) waitUntilReady() (int, error) {
	defer made.checks.release()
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

// startProgram has the first program start the program, or become it, and returns when it has.
func (made *tent) startProgram(input Input) error {
	program := input.Program
	environment := []string{"PATH=" + strings.Join(input.List.SearchPath, ":")}
	for _, variable := range input.List.Environment {
		environment = append(environment, variable.Name+"="+variable.Value)
	}
	relays := make([]inside.Relay, len(input.Relays))
	for i, relay := range input.Relays {
		relays[i] = inside.Relay{Port: relay.Port, Socket: filepath.Join(SocketFolder, relay.Socket)}
	}
	return made.start(inside.Start{
		Path:          program.Path,
		SearchPath:    input.List.SearchPath,
		Arguments:     append([]string{program.Name}, program.Arguments...),
		Environment:   environment,
		Folder:        input.List.StartFolder,
		OpenFiles:     made.openFiles,
		Relays:        relays,
		SocketFolders: input.openSocketFolders(),
		Becomes:       program.ReplacesFirst,
	}, program.Name)
}

// openSocketFolders returns the folders in the tent whose sockets lead out of it.
func (input Input) openSocketFolders() []string {
	var folders []string
	if input.SocketFolder != "" {
		folders = append(folders, SocketFolder)
	}
	for _, one := range input.List.Places {
		if one.Kind == place.Sockets {
			folders = append(folders, one.Path)
		}
	}
	return folders
}

// start sends the start message, and returns when the first program has done what it says.
// name is what an error calls the program that is started.
func (made *tent) start(start inside.Start, name string) error {
	if err := start.Send(made.socket); err != nil {
		return fmt.Errorf("the first program in the tent takes no start message: %w", err)
	}
	message, err := inside.ReadMessage(made.socket)
	// The socket is closed when the first program becomes another, which alone can say how it went.
	if start.Becomes && errors.Is(err, io.EOF) {
		return nil
	}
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
		return &NotFoundError{Name: name}
	case inside.NotStarted:
		return &NotStartedError{Name: name, Err: syscall.Errno(message.Number)}
	}
	return fmt.Errorf("the first program in the tent said %d, and not whether it started %s", message.Kind, name)
}

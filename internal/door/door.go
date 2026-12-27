// Package door is the part of the camp's program that adds files and makes commits for the tents.
// A repository's git folder is locked in a tent, so an agent there sends a request.
// The door judges it by the tent's list.
// The door then runs git in a small tent, made for that one command, where git can start no other program.
// It leaves out closed files, files that need a filter and other repositories, and names them in its answer.
// Commands in one git folder wait for each other, and one that takes too long is stopped.
// The package clears up after a git that was cut off, also when the program itself was killed.
// The package also holds the form of a request, and how the words of a command line become one.
package door

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/tenter/internal/escape"
	"github.com/Knatte18/tenter/internal/gitsettings"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
)

// socketName is the name of the door's socket in the socket folder of each tent that holds git.
const socketName = "door"

const (
	// mostWaiting is how many requests a tent may have at once, those that wait for their turn included.
	mostWaiting = 16
	// mostRunning is how many commands run at once for the whole camp.
	mostRunning = 64
	// longestSending is how long a request may take to come, and an answer to be taken.
	longestSending = 10 * time.Second
)

// exitRefused is the exit code of a command that the door refused. Git itself ends with it when it gives up.
const exitRefused = 128

// Limits says how long the door waits for git. Each must be above zero.
type Limits struct {
	// Command is the longest that one command may run before it is asked to end, with all that the door asks git first.
	// The time that it waits for other commands does not count.
	Command time.Duration
	// Settings is the longest that git may take to read the user's settings.
	Settings time.Duration
}

// Door is the git door of one camp. Doors are made by New, and implement program.Part.
type Door struct {
	limits Limits
	given  program.Given
	// running holds an element for each command that runs.
	running chan struct{}
	turns   turns
}

// New returns a door that waits for git as long as limits says.
func New(limits Limits) *Door {
	return &Door{limits: limits, running: make(chan struct{}, mostRunning), turns: turns{byFolder: map[string]*turn{}}}
}

// SocketNames implements program.Part.
func (*Door) SocketNames(list place.List) []string {
	if slices.ContainsFunc(list.Programs, func(one place.Program) bool { return one.Name == gitName }) {
		return []string{socketName}
	}
	return nil
}

// Start implements program.Part. It clears up after the camp's last program when that was killed.
func (door *Door) Start(given program.Given) error {
	door.given = given
	if err := ClearKilled(given.CampFolder); err != nil {
		given.Report("the git door could not clear up after the last program: " + err.Error())
	}
	return nil
}

// Stop implements program.Part. When no tent is served, every command is over, and cleared up after or still noted.
func (*Door) Stop() {}

// Serve implements program.Part.
func (door *Door) Serve(ended context.Context, tent program.Tent, listeners []net.Listener) {
	if len(listeners) == 0 {
		return
	}
	var serving sync.WaitGroup
	defer serving.Wait()
	waiting := make(chan struct{}, mostWaiting)
	for {
		connection, err := listeners[0].Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		} else if err != nil {
			// Such as when this process has too many open files, which can pass.
			select {
			case <-ended.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		select {
		case waiting <- struct{}{}:
			serving.Go(func() {
				defer func() { <-waiting }()
				defer door.dropOnFault(connection)
				door.serveOne(ended, tent, connection)
			})
		default:
			serving.Go(func() {
				defer door.dropOnFault(connection)
				reply(connection, refusalOf(fmt.Errorf("this tent has %d git commands under way already: try again", mostWaiting)))
			})
		}
	}
}

// dropOnFault, when deferred, ends a panic by reporting it and closing connection.
func (door *Door) dropOnFault(connection net.Conn) {
	if caught := recover(); caught != nil {
		door.reportFault(caught)
		connection.Close()
	}
}

// reportFault tells that a command was cut off by the panic with the value caught.
func (door *Door) reportFault(caught any) {
	door.given.Report("the git door cut off a command, since tenter has a fault: " + program.DescribePanic(caught))
}

// serveOne answers the one request that comes on connection, and closes it.
func (door *Door) serveOne(ended context.Context, tent program.Tent, connection net.Conn) {
	stop := context.AfterFunc(ended, func() { connection.Close() })
	defer stop()
	_ = connection.SetReadDeadline(time.Now().Add(longestSending))
	request, err := readRequest(connection)
	if err != nil {
		reply(connection, refusalOf(err))
		return
	}
	asked, stopWatching := whileAsked(ended, connection)
	defer stopWatching()
	reply(connection, door.answer(asked, tent, request))
}

// answer does what request asks for in the name of tent, and returns what the agent is told.
// It waits until no other command works in the same git folder. When asked is done, it stops the command.
func (door *Door) answer(asked context.Context, tent program.Tent, request Request) (answer Answer) {
	defer func() {
		if caught := recover(); caught != nil {
			door.reportFault(caught)
			answer = refusalOf(errors.New("the git door has a fault, which .tenter outside the tent tells about"))
		}
	}()
	if err := request.check(); err != nil {
		return refusalOf(err)
	}
	checkout, _, err := findCheckout(tent.List, string(request.Folder))
	if err != nil {
		return refusalOf(err)
	}
	endTurn, err := door.turns.take(asked, checkout.GitFolder)
	if err != nil {
		return refusalOf(err)
	}
	defer endTurn()
	select {
	case door.running <- struct{}{}:
		defer func() { <-door.running }()
	case <-asked.Done():
		return refusalOf(asked.Err())
	}
	limited, cancel := context.WithTimeout(asked, door.limits.Command)
	defer cancel()
	did, err := door.do(limited, tent, request)
	if limited.Err() != nil && (err != nil || did.code != 0) {
		return refusalOf(fmt.Errorf("git had not ended after %v and was stopped: look with git status and git log at what it did",
			door.limits.Command))
	}
	if err != nil {
		return refusalOf(err)
	}
	answer = Answer{Version: formVersion, Output: did.output, Errors: did.errors, Code: did.code}
	if did.isCut {
		answer.Errors = append(answer.Errors, "\ntenter: git wrote more than the door passes on, and the rest is left out\n"...)
	}
	return answer
}

// do judges the folder of request, and runs git for it. The request must have been checked.
func (door *Door) do(ctx context.Context, tent program.Tent, request Request) (outcome, error) {
	// What was there before the command waited for its turn can have changed since.
	checkout, folder, err := findCheckout(tent.List, string(request.Folder))
	if err != nil {
		return outcome{}, err
	}
	// Git would wait until the time limit for a file such as a pipe, and the answer would not name it.
	if err := checkout.CheckFiles(); err != nil {
		return outcome{}, fmt.Errorf("%w: someone must look at the git folder outside the tent", err)
	}
	reader := gitsettings.Reader{Git: tent.Git, Home: tent.List.Home, Variable: door.variable, Limit: door.limits.Settings}
	small, err := newSmallTent(tent, checkout, folder, notes{folder: filepath.Join(door.given.CampFolder, notesFolder),
		longest: door.limits.Command + graceAfterAsking, report: door.given.Report})
	if err != nil {
		return outcome{}, err
	}
	if err := small.takeSettings(ctx, reader); err != nil {
		return outcome{}, err
	}
	if err := small.takeCovers(ctx); err != nil {
		return outcome{}, err
	}
	if request.Command == commitCommand {
		return small.commit(ctx, reader, request)
	}
	return small.add(ctx, request)
}

// variable returns the value that a variable had where the camp was started, and whether it was set.
func (door *Door) variable(name string) (string, bool) {
	for _, one := range door.given.Environment {
		if value, isIt := strings.CutPrefix(one, name+"="); isIt {
			return value, true
		}
	}
	return "", false
}

// refusalOf returns the answer that tells the agent why nothing came of its command.
func refusalOf(err error) Answer {
	return Answer{Version: formVersion, Errors: []byte("tenter: error: " + escape.Text(err.Error()) + "\n"), Code: exitRefused}
}

// reply sends answer on connection, and closes it.
func reply(connection net.Conn, answer Answer) {
	defer connection.Close()
	_ = connection.SetWriteDeadline(time.Now().Add(longestSending))
	// This fails when the one who asked is gone, and then nobody waits for it.
	_ = answer.write(connection)
}

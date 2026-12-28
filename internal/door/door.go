// Package door holds the git guard, the part of the camp daemon that adds files and makes commits for the tents.
// A repository's git folder is locked in a tent, so an agent there sends a request.
// The guard judges it by the tent's list.
// The guard then runs git in rooms, small tents where it can start no other program.
// Each command has two rooms: one for the command itself, and one for all that the guard asks git.
// Nothing can be written in the second.
// Both are gone when the command is over. The Go code makes them, or the Rust program when the settings name it.
// It leaves out closed files, files that need a filter and other repositories, and names them in its answer.
// Commands in one git folder wait for each other, and one that takes too long is stopped.
// The package clears up after a git that was cut off, also when the daemon itself was killed.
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

// socketName is the name of the guard's socket in the socket folder of each tent that holds git.
const socketName = "door"

const (
	// mostWaiting is how many requests a tent may have at once, those that wait for their turn included.
	mostWaiting = 16
	// mostRunning is how many commands run at once for the whole camp.
	mostRunning = 64
	// longestSending is how long a request may take to come, and an answer to be taken.
	longestSending = 10 * time.Second
)

// exitRefused is the exit code of a command that the guard refused. Git itself ends with it when it gives up.
const exitRefused = 128

// Limits says how long the guard waits for git. Each must be above zero.
type Limits struct {
	// Command is the longest that one command may run before it is asked to end, with all that the guard asks git first.
	// The time that it waits for other commands does not count.
	Command time.Duration
	// Settings is the longest that git may take to read the user's settings.
	Settings time.Duration
}

// Settings says how a guard works.
type Settings struct {
	Limits Limits
	// RoomMaker is the full path of the Rust program that makes the rooms for a tent whose own maker is not known.
	// When it is empty, the Go code makes the rooms for every tent.
	RoomMaker string
}

// Guard is the git guard of one camp. Guards are made by New, and implement program.Part.
type Guard struct {
	settings Settings
	given    program.Given
	// running holds an element for each command that runs.
	running chan struct{}
	turns   turns
}

// New returns a guard that works as settings says.
func New(settings Settings) *Guard {
	return &Guard{settings: settings, running: make(chan struct{}, mostRunning), turns: turns{byFolder: map[string]*turn{}}}
}

// SocketNames implements program.Part.
func (*Guard) SocketNames(list place.List) []string {
	if slices.ContainsFunc(list.Programs, func(one place.Program) bool { return one.Name == gitName }) {
		return []string{socketName}
	}
	return nil
}

// Start implements program.Part. It clears up after the camp's last daemon when that was killed.
func (guard *Guard) Start(given program.Given) error {
	guard.given = given
	if err := ClearKilled(given.CampFolder); err != nil {
		given.Report("the git guard could not clear up after the last camp daemon: " + err.Error())
	}
	return nil
}

// Stop implements program.Part. When no tent is served, every command is over, and cleared up after or still noted.
func (*Guard) Stop() {}

// Serve implements program.Part.
func (guard *Guard) Serve(ended context.Context, tent program.Tent, listeners []net.Listener) {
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
				defer guard.dropOnFault(connection)
				guard.serveOne(ended, tent, connection)
			})
		default:
			serving.Go(func() {
				defer guard.dropOnFault(connection)
				reply(connection, refusalOf(fmt.Errorf("this tent has %d git commands under way already: try again", mostWaiting)))
			})
		}
	}
}

// dropOnFault, when deferred, ends a panic by reporting it and closing connection.
func (guard *Guard) dropOnFault(connection net.Conn) {
	if caught := recover(); caught != nil {
		guard.reportFault(caught)
		connection.Close()
	}
}

// reportFault tells that a command was cut off by the panic with the value caught.
func (guard *Guard) reportFault(caught any) {
	guard.given.Report("the git guard cut off a command, since tenter has a fault: " + program.DescribePanic(caught))
}

// serveOne answers the one request that comes on connection, and closes it.
func (guard *Guard) serveOne(ended context.Context, tent program.Tent, connection net.Conn) {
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
	reply(connection, guard.answer(asked, tent, request))
}

// answer does what request asks for in the name of tent, and returns what the agent is told.
// It waits until no other command works in the same git folder. When asked is done, it stops the command.
func (guard *Guard) answer(asked context.Context, tent program.Tent, request Request) (answer Answer) {
	defer func() {
		if caught := recover(); caught != nil {
			guard.reportFault(caught)
			answer = refusalOf(errors.New("the git guard has a fault, which .tenter outside the tent tells about"))
		}
	}()
	if err := request.check(); err != nil {
		return refusalOf(err)
	}
	checkout, _, err := findCheckout(tent.List, string(request.Folder))
	if err != nil {
		return refusalOf(err)
	}
	endTurn, err := guard.turns.take(asked, checkout.GitFolder)
	if err != nil {
		return refusalOf(err)
	}
	defer endTurn()
	select {
	case guard.running <- struct{}{}:
		defer func() { <-guard.running }()
	case <-asked.Done():
		return refusalOf(asked.Err())
	}
	limited, cancel := context.WithTimeout(asked, guard.settings.Limits.Command)
	defer cancel()
	did, err := guard.do(limited, asked, tent, request)
	if limited.Err() != nil && (err != nil || did.code != 0) {
		return refusalOf(fmt.Errorf("git had not ended after %v and was stopped: look with git status and git log at what it did",
			guard.settings.Limits.Command))
	}
	if err != nil {
		return refusalOf(err)
	}
	answer = Answer{Version: formVersion, Output: did.output, Errors: did.errors, Code: did.code}
	if did.isCut {
		answer.Errors = append(answer.Errors, "\ntenter: git wrote more than the git guard passes on, and the rest is left out\n"...)
	}
	return answer
}

// do judges the folder of request, and runs git for it. The request must have been checked.
// asked is done when nobody waits for the command any longer, and ctx also when the time of the command is up.
func (guard *Guard) do(ctx, asked context.Context, tent program.Tent, request Request) (outcome, error) {
	// What was there before the command waited for its turn can have changed since.
	checkout, folder, err := findCheckout(tent.List, string(request.Folder))
	if err != nil {
		return outcome{}, err
	}
	// Git would wait until the time limit for a file such as a pipe, and the answer would not name it.
	if err := checkout.CheckFiles(); err != nil {
		return outcome{}, fmt.Errorf("%w: someone must look at the git folder outside the tent", err)
	}
	maker, err := guard.makerFor(tent)
	if err != nil {
		return outcome{}, err
	}
	limits := guard.settings.Limits
	reader := gitsettings.Reader{Git: tent.Git, Home: tent.List.Home, Variable: guard.variable, Limit: limits.Settings}
	room, err := newRoom(tent, maker, checkout, folder, notes{folder: filepath.Join(guard.given.CampFolder, notesFolder),
		longest: limits.Command + graceAfterAsking, report: guard.given.Report})
	if err != nil {
		return outcome{}, err
	}
	// The room for questions holds this file from the start, and only an answer from there tells whether it counts.
	ignored, ignoredErr := room.readIgnoreFile(reader)
	endQuestions, err := room.openQuestions(ctx, asked, ignored)
	if err != nil {
		return outcome{}, err
	}
	defer endQuestions()
	if err := room.takeSettings(ctx); err != nil {
		return outcome{}, err
	}
	if _, hasOwn := room.own[ignoreSetting]; !hasOwn {
		if ignoredErr != nil {
			return outcome{}, ignoredErr
		}
		room.ignored = ignored
	}
	if err := room.takeCovers(ctx); err != nil {
		return outcome{}, err
	}
	if request.Command == commitCommand {
		return room.commit(ctx, reader, request)
	}
	return room.add(ctx, request)
}

// variable returns the value that a variable had where the camp was started, and whether it was set.
func (guard *Guard) variable(name string) (string, bool) {
	for _, one := range guard.given.Environment {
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

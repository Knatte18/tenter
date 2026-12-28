// question.go makes the room for questions, where git tells the guard what it must know before and after the command.
// The questions of one command share that room, and nothing can be written in it.

package door

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/filter"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
)

const (
	// ordersNumber is the number of the socket for orders in the program that makes the room. It comes after the lock's.
	ordersNumber = 4
	// mostSaid is the most bytes that are kept of what that program says about itself.
	mostSaid = 64 << 10
)

// questionRoom is the room where git answers the guard's questions about one command.
type questionRoom struct {
	// folder is the folder of the room.
	folder string
	// orders leads to the room, where each question is an order.
	orders *os.File
	said   *cappedOutput
	// kill ends the room at once, and every question then gives an error. It may be called at any time.
	kill func()
	// wait returns how the program that made the room ended, once it has.
	wait func() error
}

// openQuestions begins to make the room for questions, with ignored as the user's ignore file unless that is nil.
// It does not wait until the room is made: the first question does.
// asked is done when nobody waits for the command any longer, and the room then ends at once.
// The same goroutine must call end when the command is over.
func (room *room) openQuestions(asked context.Context, ignored []byte) (end func(), err error) {
	list, err := handover.ListOf(room.inputForQuestions(ignored))
	if err != nil {
		return nil, couldNotRun(err)
	}
	list.Orders = &handover.Orders{Socket: ordersNumber, Filter: filter.BytesWithoutProcesses()}
	folder, err := room.maker.newFolder()
	if err != nil {
		return nil, err
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(folder))
	}
	ours, theirs := os.NewFile(uintptr(pair[0]), "orders"), os.NewFile(uintptr(pair[1]), "orders of the room")
	killed, kill := context.WithCancel(context.Background())
	said := &cappedOutput{most: mostSaid}
	command := room.maker.command(killed, folder)
	command.Stdout, command.Stderr = said, said
	command.ExtraFiles = []*os.File{theirs}
	runtime.LockOSThread()
	err = startMaking(command, folder, list)
	// The end of the room is seen only when this process does not hold its end too.
	theirs.Close()
	if err != nil {
		runtime.UnlockOSThread()
		kill()
		ours.Close()
		return nil, errors.Join(couldNotRun(err), os.RemoveAll(folder))
	}
	room.questions = &questionRoom{folder: folder, orders: ours, said: said, kill: kill, wait: sync.OnceValue(command.Wait)}
	// The time limit of the command does not end the room, since git may still have to say whether a commit was made.
	stopWatching := context.AfterFunc(asked, kill)
	return func() {
		stopWatching()
		kill()
		// How the room ended was told to whoever asked last.
		_ = room.questions.wait()
		ours.Close()
		runtime.UnlockOSThread()
		err := camp.KillFirstProcess(folder, longestEnding)
		if err == nil {
			err = os.RemoveAll(folder)
		}
		if err != nil {
			room.notes.report("the git guard could not clear up after a command: " + err.Error())
		}
	}, nil
}

// inputForQuestions returns what the room for questions is made from, with ignored as the user's ignore file or nil.
func (room *room) inputForQuestions(ignored []byte) handover.Input {
	input := room.inputWith(room.placesForQuestions(ignored))
	input.Filter, input.IsReadOnly = filter.Bytes(), true
	// Each order names a folder of its own.
	input.List.StartFolder = "/"
	return input
}

// placesForQuestions returns the places of the room for questions.
// The other repositories in the checkout are not covered there, since git itself tells which they are.
func (room *room) placesForQuestions(ignored []byte) []place.Place {
	places := room.withGitFolders(room.places, place.Read)
	if ignored != nil {
		places = put(places, place.Place{Path: ignoreFile, Kind: place.PutIn, Content: ignored})
	}
	return places
}

// question runs a git that changes nothing in the room for questions, and ends that room when ctx is done meanwhile.
func (room *room) question(ctx context.Context, one run) (outcome, error) {
	stop := context.AfterFunc(ctx, room.questions.kill)
	defer stop()
	output, errorsOutput := &cappedOutput{most: one.most}, &cappedOutput{most: one.most}
	order := handover.Order{
		Path:        room.git,
		Arguments:   append([]string{gitName}, one.arguments...),
		Environment: append(room.environment(one), one.variables...),
		Folder:      room.startFolder(one),
	}
	code, err := room.questions.run(order, bytes.NewReader(one.input), output, errorsOutput)
	if err != nil {
		return outcome{}, err
	}
	return outcomeOf(code, output, errorsOutput), nil
}

// run runs the git of order in the room, and returns its exit code when all it wrote is passed on.
// Only one may run at a time.
func (questions *questionRoom) run(order handover.Order, input io.Reader, output, errorsOutput io.Writer) (int, error) {
	code, err := questions.order(order, input, output, errorsOutput)
	if err == nil {
		return code, nil
	}
	if errors.As(err, new(*handover.NotStartedError)) {
		return 0, noAnswer(err)
	}
	// A room that was not made tells why when its program has ended, and any other ends with its socket.
	questions.orders.Close()
	late := time.AfterFunc(longestEnding, questions.kill)
	defer late.Stop()
	ended := questions.wait()
	if _, notMade := howItWent(questions.folder, questions.said.kept, ended); notMade != nil {
		return 0, notMade
	}
	return 0, noAnswer(err)
}

// order gives the room an order for git, and waits for the answer.
// After an error that is no handover.NotStartedError, the room is of no more use.
func (questions *questionRoom) order(order handover.Order, input io.Reader, output, errorsOutput io.Writer) (int, error) {
	opened, err := openPipes()
	if err != nil {
		return 0, err
	}
	defer opened.close()
	err = order.Send(questions.orders, opened.theirs)
	opened.closeTheirs()
	if err != nil {
		return 0, fmt.Errorf("the room ended before git was started: %w", err)
	}
	waitForOutput := opened.carry(input, output, errorsOutput)
	answer, err := handover.ReadAnswer(questions.orders)
	if err != nil {
		return 0, fmt.Errorf("the room ended while git ran in it: %w", err)
	}
	waitForOutput()
	if answer.NotStarted != nil {
		return 0, &handover.NotStartedError{Name: gitName, Err: answer.NotStarted}
	}
	return answer.Code, nil
}

// noAnswer returns the error for a question that got no answer because of err.
func noAnswer(err error) error {
	return fmt.Errorf("the git guard got no answer from git: %w", err)
}

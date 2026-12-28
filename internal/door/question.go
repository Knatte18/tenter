// question.go makes the room for questions, where git tells the guard what it must know before and after the command.
// The questions of one command share that room, and nothing can be written in it.

package door

import (
	"bytes"
	"context"
	"fmt"

	"github.com/Knatte18/tenter/internal/filter"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/tent"
)

// questionRoom is the room where git answers the guard's questions about one command.
type questionRoom struct {
	// run runs one git, and returns its exit code when all it wrote is passed on. Only one may run at a time.
	run func(step tent.Step) (code int, err error)
	// kill ends the room at once, and every question then gives an error. It may be called at any time.
	kill func()
}

// openQuestions makes the room for questions, with ignored as the user's ignore file unless that is nil.
// asked is done when nobody waits for the command any longer, and ctx also when the time of the command is up.
// The room ends at once when asked is done.
// When the time is up, only the making of the room or a question that is under way ends it.
// The guard may still have to ask whether the commit was made.
// The same goroutine must call end when the command is over.
func (room *room) openQuestions(ctx, asked context.Context, ignored []byte) (end func(), err error) {
	if room.maker.isSet() {
		return room.openQuestionsWithMaker(asked, ignored)
	}
	killed, kill := context.WithCancel(context.Background())
	stopMaking := context.AfterFunc(ctx, kill)
	input := room.inputForQuestions(ignored)
	input.Ended = killed.Done()
	made, err := tent.MakeLasting(input)
	stopMaking()
	if err != nil {
		kill()
		return nil, runError(err)
	}
	stopWatching := context.AfterFunc(asked, kill)
	run := func(step tent.Step) (int, error) {
		code, err := made.Run(step)
		return code, noAnswer(err)
	}
	room.questions = questionRoom{run: run, kill: kill}
	return func() {
		stopWatching()
		made.End()
		kill()
	}, nil
}

// noAnswer returns the error for a question that got no answer because of err, and nil when err is nil.
func noAnswer(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("the git guard got no answer from git: %w", err)
}

// inputForQuestions returns what the room for questions is made from, with ignored as in openQuestions.
func (room *room) inputForQuestions(ignored []byte) tent.Input {
	input := room.inputWith(room.placesForQuestions(ignored))
	input.Filter, input.IsReadOnly = filter.Bytes(), true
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
	code, err := room.questions.run(tent.Step{
		Name:        gitName,
		Path:        room.git,
		Arguments:   one.arguments,
		Environment: append(room.environment(one), one.variables...),
		Folder:      room.startFolder(one),
		Input:       bytes.NewReader(one.input),
		Output:      output,
		Errors:      errorsOutput,
	})
	if err != nil {
		return outcome{}, err
	}
	return outcomeOf(code, output, errorsOutput), nil
}

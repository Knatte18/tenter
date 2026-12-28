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
	made *tent.Lasting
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
	killed, kill := context.WithCancel(context.Background())
	stopMaking := context.AfterFunc(ctx, kill)
	input := room.inputWith(room.placesForQuestions(ignored))
	input.Filter, input.IsReadOnly, input.Ended = filter.Bytes(), true, killed.Done()
	made, err := tent.MakeLasting(input)
	stopMaking()
	if err != nil {
		kill()
		return nil, runError(err)
	}
	stopWatching := context.AfterFunc(asked, kill)
	room.questions = questionRoom{made: made, kill: kill}
	return func() {
		stopWatching()
		made.End()
		kill()
	}, nil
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
	code, err := room.questions.made.Run(tent.Step{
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
		return outcome{}, fmt.Errorf("the git guard got no answer from git: %w", err)
	}
	return outcomeOf(code, output, errorsOutput), nil
}

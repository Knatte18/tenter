// room.go decides what the rooms hold, the small tents that git runs in for one command:
// the asking tent's list without its programs, only for reading, and the git folder.
// It also makes the room for the git that does the command.

package door

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/filter"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/repo"
	"github.com/Knatte18/tenter/internal/safepath"
	"github.com/Knatte18/tenter/internal/tent"
)

// Where the files that the guard makes for git lie in a room.
const (
	messageFile = "/run/tenter/message"
	ignoreFile  = "/run/tenter/ignore"
)

const (
	// mostPassedOn is the most bytes that the agent gets of each output.
	mostPassedOn = 1 << 20
	// mostAnswered is the most bytes of an answer that the guard itself reads.
	mostAnswered = 32 << 20
)

// graceAfterAsking is how long a git that may write has to end by itself after it was asked to.
const graceAfterAsking = 2 * time.Second

// room holds what the rooms for one command have in common.
type room struct {
	maker maker
	bwrap string
	// git is the looked-up path of the real git, inside and outside.
	git string
	// asking is the list of the tent that asks.
	asking   place.List
	checkout repo.Checkout
	// folder is the looked-up path of the working folder.
	folder string
	// places are those of the asking tent, without its programs and without anything open for writing.
	places []place.Place
	// questions is the room that every git which changes nothing runs in.
	questions questionRoom
	// covers hide the other repositories in the checkout from the git that does the command. None lies in another.
	covers []place.Place
	// known holds the files that git knows, sorted and as seen from the top folder.
	known []string
	// attributes is what the info/attributes of the repository holds, with every filter turned off after it.
	attributes []byte
	// ignored is the content of the user's own ignore file, and is nil when it does not count.
	ignored []byte
	// own holds what the repository itself sets, by the names that takeSettings asks for.
	own map[string]string
	// hooks holds each hook that the repository's settings name, by its name.
	hooks map[string]*namedHook
	// filters holds the name of each filter that the repository's settings describe.
	filters map[string]bool
	// notes is where a command that may write is noted.
	notes notes
}

// run is one git to run.
type run struct {
	arguments []string
	// folder is where git starts. When it is empty, that is the working folder.
	folder string
	input  []byte
	// message is put in the room as messageFile, unless it is nil. It counts only for a git that changes something.
	message []byte
	// variables are added to the environment, each as NAME=value.
	variables []place.Variable
	// changes is true when git may write in the git folder.
	changes bool
	// hasOwnAttributes lets the attributes file count that the repository's settings name.
	hasOwnAttributes bool
	// most is how many bytes are kept of each output.
	most int
}

// outcome is what came of one git.
type outcome struct {
	output, errors []byte
	code           int
	// isCut is true when output or errors is not all that git wrote.
	isCut bool
}

// newRoom returns what the rooms for a command in folder have in common.
// It makes the info/attributes of the repository when there is none.
func newRoom(asking program.Tent, maker maker, checkout repo.Checkout, folder string, notes notes) (*room, error) {
	git, err := safepath.LookUp(asking.Git)
	if err != nil {
		return nil, err
	}
	places, err := onlyForReading(withoutPrograms(asking.List, git.Path, checkout.Folder))
	if err != nil {
		return nil, err
	}
	attributes, err := takeAttributes(checkout.CommonFolder)
	if err != nil {
		return nil, err
	}
	return &room{maker: maker, bwrap: asking.Bwrap, git: git.Path, asking: asking.List, checkout: checkout, folder: folder,
		places: places, attributes: attributes, notes: notes}, nil
}

// withoutPrograms returns list without the places of its listed programs, and without the links that lead to them.
// It keeps the looked-up path git, what lies in checkout, and what the policy opens by its path.
// Everything that list closes stays closed.
func withoutPrograms(list place.List, git, checkout string) place.List {
	programs := map[string]bool{}
	for _, program := range list.Programs {
		found, err := safepath.LookUp(program.Path)
		if err == nil && found.Path != git && !slices.Contains(list.PolicyFolders, found.Path) {
			programs[found.Path] = true
		}
	}
	list.Places = slices.DeleteFunc(slices.Clone(list.Places), func(one place.Place) bool {
		if place.Covers(checkout, one.Path) {
			return false
		}
		switch one.Kind {
		case place.Read:
			return programs[one.Path]
		case place.Link:
			found, err := safepath.LookUp(one.Path)
			return err == nil && programs[found.Path]
		}
		return false
	})
	return list
}

// onlyForReading returns the places of list that are still there, with those open for writing open for reading.
// No socket is open in them.
// A file that the tent has a copy of its own of is closed.
func onlyForReading(list place.List) ([]place.Place, error) {
	var places []place.Place
	for _, one := range list.Places {
		switch one.Kind {
		case place.Link:
			places = append(places, one)
			continue
		case place.Write, place.Sockets:
			one.Kind = place.Read
		case place.PutIn:
			if around, _ := list.Decide(filepath.Dir(one.Path)); !around.Kind.IsReadable() {
				continue
			}
			one = place.Place{Path: one.Path, Kind: place.ClosedFile, Decider: one.Decider}
		}
		isThere, err := isStillThere(one)
		if err != nil {
			return nil, err
		}
		if isThere {
			places = append(places, one)
		}
	}
	return places, nil
}

// isStillThere reports whether a place can still be opened without following a link.
// It refuses a closed place that has become a link or something of another kind.
// What was closed may then lie elsewhere.
func isStillThere(one place.Place) (bool, error) {
	isClosed := one.Kind == place.ClosedFolder || one.Kind == place.ClosedFile
	file, err := safepath.Open(one.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return false, nil
	case err != nil && isClosed:
		return false, fmt.Errorf("%s was closed when this tent started, and cannot be closed now (%w): %s", one.Path, err, newTentAdvice)
	case err != nil:
		return false, nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if isClosed && info.IsDir() != (one.Kind == place.ClosedFolder) {
		return false, fmt.Errorf("%s was closed when this tent started, and is now of another kind: %s", one.Path, newTentAdvice)
	}
	return true, nil
}

// placesFor returns the places of the room for the git that does the command.
func (room *room) placesFor(one run) []place.Place {
	places := slices.DeleteFunc(slices.Clone(room.places), func(other place.Place) bool {
		_, isCovered := room.coverAround(other.Path)
		return isCovered
	})
	places = room.withGitFolders(append(places, room.covers...), place.Write)
	places = put(places, place.Place{Path: filepath.Join(room.checkout.CommonFolder, infoFolder, attributesFile), Kind: place.PutIn,
		Content: room.attributes})
	if room.ignored != nil {
		places = put(places, place.Place{Path: ignoreFile, Kind: place.PutIn, Content: room.ignored})
	}
	if one.message != nil {
		places = put(places, place.Place{Path: messageFile, Kind: place.PutIn, Content: one.message})
	}
	return places
}

// put returns places with added in them, in the place of one with the same path.
func put(places []place.Place, added place.Place) []place.Place {
	others := slices.DeleteFunc(slices.Clone(places), func(other place.Place) bool { return other.Path == added.Path })
	return append(others, added)
}

// withGitFolders returns places with the git folders of the checkout in them, open as kind says.
// What is closed in those folders stays closed.
func (room *room) withGitFolders(places []place.Place, kind place.Kind) []place.Place {
	common := room.checkout.CommonFolder
	for _, folder := range repo.Checkouts(common) {
		if !place.Covers(common, folder) || folder == common {
			continue
		}
		around, _ := place.List{Places: room.places}.Decide(folder)
		if around.Path != folder && around.Kind.IsReadable() {
			places = put(places, place.Place{Path: folder, Kind: place.Read})
		}
	}
	places = put(places, place.Place{Path: common, Kind: kind})
	if !place.Covers(common, room.checkout.GitFolder) {
		places = put(places, place.Place{Path: room.checkout.GitFolder, Kind: kind})
	}
	return places
}

// ending says how a room of the Go code is ended before git has ended by itself, and what is done before git is started.
type ending struct {
	// asked asks git to end when it is closed.
	asked <-chan struct{}
	// killed kills the room when it is closed.
	killed <-chan struct{}
	// made gets the number that the first process has outside.
	made func(firstProcess int) error
}

// run runs git in the room for questions, or in a room of its own when it changes something.
// It ends git when ctx is done.
func (room *room) run(ctx context.Context, one run) (outcome, error) {
	if !one.changes {
		return room.question(ctx, one)
	}
	// The folder stays empty for a room that the Go code makes.
	var folder string
	if room.maker.isSet() {
		var err error
		if folder, err = room.maker.newFolder(); err != nil {
			return outcome{}, err
		}
	}
	noted, err := room.notes.begin(room.checkout, folder)
	if err != nil {
		return outcome{}, errors.Join(err, os.RemoveAll(folder))
	}
	// After a fault below, git counts as cut off.
	isCutOff := true
	defer func() { noted.end(isCutOff) }()
	if room.maker.isSet() {
		did, err := room.startWithMaker(ctx, folder, one)
		// After an error, git was never started.
		isCutOff = err == nil && leftItsLocks(did.code)
		return did, err
	}
	killed, stop := doneAfter(ctx, graceAfterAsking)
	defer stop()
	did, err := room.start(one, ending{asked: ctx.Done(), killed: killed, made: func(firstProcess int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return noted.addFirstProcess(firstProcess)
	}})
	// After an error, git was never started.
	isCutOff = err == nil && leftItsLocks(did.code)
	return did, err
}

// leftItsLocks reports whether git's exit code says that it was ended by a signal at which it keeps its lock files.
func leftItsLocks(code int) bool {
	// Linux has no signal with a higher number, and git can end with 255 by itself.
	const highestSignal = 64
	signal := syscall.Signal(code - 128)
	removedAt := []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGPIPE, syscall.SIGTERM}
	return signal > 0 && signal <= highestSignal && !slices.Contains(removedAt, signal)
}

// doneAfter returns a channel that is closed when ctx has been done for as long as wait. stop must be called.
func doneAfter(ctx context.Context, wait time.Duration) (late <-chan struct{}, stop func()) {
	waited, end := context.WithCancel(context.Background())
	stopWaiting := context.AfterFunc(ctx, func() {
		select {
		case <-time.After(wait):
			end()
		case <-waited.Done():
		}
	})
	return waited.Done(), func() {
		stopWaiting()
		end()
	}
}

// inputFor returns what the room for the git that does the command is made from, but for what git reads and writes.
func (room *room) inputFor(one run) tent.Input {
	input := room.inputWith(room.placesFor(one))
	input.Filter = filter.BytesWithoutProcesses()
	input.List.StartFolder = room.startFolder(one)
	input.List.Environment = append(room.environment(one), one.variables...)
	input.Program = tent.Program{Name: gitName, Path: room.git, Arguments: one.arguments, ReplacesFirst: true}
	return input
}

// start starts git in a room of its own that the Go code makes, and returns when that is gone.
func (room *room) start(one run, ending ending) (outcome, error) {
	output, errorsOutput := &cappedOutput{most: one.most}, &cappedOutput{most: one.most}
	input := room.inputFor(one)
	input.Input, input.Output, input.Errors = bytes.NewReader(one.input), output, errorsOutput
	input.Made, input.Asked, input.Ended = ending.made, ending.asked, ending.killed
	code, err := tent.Run(input)
	if err != nil {
		return outcome{}, runError(err)
	}
	return outcomeOf(code, output, errorsOutput), nil
}

// inputWith returns what a room with places is made from, but for its filter and what runs in it.
func (room *room) inputWith(places []place.Place) tent.Input {
	return tent.Input{
		Bwrap:       room.bwrap,
		List:        place.List{Places: places, Home: room.asking.Home},
		SystemLinks: compile.SystemLinks,
		User:        tent.User{Name: "tenter", Number: os.Getuid(), Group: os.Getgid(), Home: room.asking.Home},
	}
}

// startFolder returns the folder that one starts in.
func (room *room) startFolder(one run) string {
	if one.folder == "" {
		return room.folder
	}
	return one.folder
}

// runError returns the error for a git that the Go code did not run because of err.
func runError(err error) error {
	if replaced := (*tent.ReplacedError)(nil); errors.As(err, &replaced) {
		// The camp daemon lives on, so running the command again would fail the same way.
		return errors.New("tenter was replaced since the camp was started: someone outside the tent must run tenter up")
	}
	return couldNotRun(err)
}

// couldNotRun returns the error for a git that was not run because of err.
func couldNotRun(err error) error {
	return fmt.Errorf("the git guard could not run git: %w", err)
}

// outcomeOf returns what came of a git that ended with code.
func outcomeOf(code int, output, errorsOutput *cappedOutput) outcome {
	return outcome{output: output.kept, errors: errorsOutput.kept, code: code, isCut: output.isCut || errorsOutput.isCut}
}

// ask runs a git that changes nothing, and returns what it wrote.
// An exit code that is neither 0 nor accepted is an error with what git said.
func (room *room) ask(ctx context.Context, one run, accepted ...int) (outcome, error) {
	one.most = mostAnswered
	did, err := room.run(ctx, one)
	switch {
	case err != nil:
		return outcome{}, err
	case ctx.Err() != nil:
		return outcome{}, ctx.Err()
	case did.isCut:
		return outcome{}, errors.New("the command or the repository is about more files than the git guard can look through: " +
			"name fewer paths, or have the command run outside the tent")
	case did.code != 0 && !slices.Contains(accepted, did.code):
		return outcome{}, &questionError{code: did.code, said: strings.TrimSpace(string(did.errors))}
	}
	return did, nil
}

// questionError means that git could not answer the guard.
type questionError struct {
	code int
	said string
}

// Error implements error.
func (e *questionError) Error() string {
	return fmt.Sprintf("git ended with %d when the git guard asked about the command: %s", e.code, e.said)
}

// cappedOutput keeps the first bytes that are written to it, and takes the rest without keeping it.
type cappedOutput struct {
	most  int
	kept  []byte
	isCut bool
}

// Write implements io.Writer.
func (output *cappedOutput) Write(data []byte) (int, error) {
	fits := min(len(data), output.most-len(output.kept))
	output.kept = append(output.kept, data[:fits]...)
	output.isCut = output.isCut || fits < len(data)
	return len(data), nil
}

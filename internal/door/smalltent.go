// smalltent.go makes the small tent that one git runs in: the asking tent's list, only for reading, and the git folder.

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

	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/filter"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/repo"
	"github.com/Knatte18/tenter/internal/safepath"
	"github.com/Knatte18/tenter/internal/tent"
)

// Where the files that the door makes for git lie in a small tent.
const (
	messageFile = "/run/tenter/message"
	ignoreFile  = "/run/tenter/ignore"
)

const (
	// mostPassedOn is the most bytes that the agent gets of each output.
	mostPassedOn = 1 << 20
	// mostAnswered is the most bytes of an answer that the door itself reads.
	mostAnswered = 32 << 20
)

// smallTent holds what the small tents for one command have in common.
type smallTent struct {
	bwrap string
	// git is the looked-up path of the real git, inside and outside.
	git string
	// asking is the list of the tent that asks.
	asking   place.List
	checkout repo.Checkout
	// folder is the looked-up path of the working folder.
	folder string
	// places are those of the asking tent, without anything open for writing.
	places []place.Place
	// covers hide the other repositories in the checkout. None lies in another.
	covers []place.Place
	// known holds the files that git knows, sorted and as seen from the top folder.
	known []string
	// attributes is what the info/attributes of the repository holds, with every filter turned off after it.
	attributes []byte
	// ignored is the content of the user's own ignore file, and is nil when it does not count.
	ignored []byte
	// own holds what the repository itself sets, by the names that takeSettings asks for.
	own map[string]string
	// hooks holds the name of each hook that the repository's settings have.
	hooks []string
}

// run is one git to run.
type run struct {
	arguments []string
	// folder is where git starts. When it is empty, that is the working folder.
	folder string
	input  []byte
	// message is put in the tent as messageFile, unless it is nil.
	message []byte
	// variables are added to the environment, each as NAME=value.
	variables []place.Variable
	// changes is true when git may write in the git folder.
	changes bool
	// hasFilters keeps the attributes that name a filter.
	hasFilters bool
	// isUncovered lets git see the other repositories in the checkout.
	// It is only for a question for which git looks at no more of them than their HEAD.
	isUncovered bool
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

// newSmallTent returns what the small tents for a command in folder have in common.
// It makes the info/attributes of the repository when there is none.
func newSmallTent(asking program.Tent, checkout repo.Checkout, folder string) (*smallTent, error) {
	git, err := safepath.LookUp(asking.Git)
	if err != nil {
		return nil, err
	}
	places, err := onlyForReading(asking.List)
	if err != nil {
		return nil, err
	}
	attributes, err := takeAttributes(checkout.CommonFolder)
	if err != nil {
		return nil, err
	}
	return &smallTent{bwrap: asking.Bwrap, git: git.Path, asking: asking.List, checkout: checkout, folder: folder,
		places: places, attributes: attributes}, nil
}

// onlyForReading returns the places of list that are still there, with those open for writing open for reading.
// A file that the tent has a copy of its own of is closed.
func onlyForReading(list place.List) ([]place.Place, error) {
	var places []place.Place
	for _, one := range list.Places {
		switch one.Kind {
		case place.Link:
			places = append(places, one)
			continue
		case place.Write:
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

// placesFor returns the places of the small tent that one git runs in.
func (small *smallTent) placesFor(one run) []place.Place {
	common, kind := small.checkout.CommonFolder, place.Read
	if one.changes {
		kind = place.Write
	}
	places := slices.Clone(small.places)
	if !one.isUncovered {
		places = slices.DeleteFunc(places, func(other place.Place) bool { _, isCovered := small.coverAround(other.Path); return isCovered })
		places = append(places, small.covers...)
	}
	put := func(added place.Place) {
		places = slices.DeleteFunc(places, func(other place.Place) bool { return other.Path == added.Path })
		places = append(places, added)
	}
	for _, folder := range repo.Checkouts(common) {
		if !place.Covers(common, folder) || folder == common {
			continue
		}
		around, _ := place.List{Places: small.places}.Decide(folder)
		if around.Path != folder && around.Kind.IsReadable() {
			put(place.Place{Path: folder, Kind: place.Read})
		}
	}
	put(place.Place{Path: common, Kind: kind})
	if !place.Covers(common, small.checkout.GitFolder) {
		put(place.Place{Path: small.checkout.GitFolder, Kind: kind})
	}
	if !one.hasFilters {
		put(place.Place{Path: filepath.Join(common, infoFolder, attributesFile), Kind: place.PutIn, Content: small.attributes})
	}
	if small.ignored != nil {
		put(place.Place{Path: ignoreFile, Kind: place.PutIn, Content: small.ignored})
	}
	if one.message != nil {
		put(place.Place{Path: messageFile, Kind: place.PutIn, Content: one.message})
	}
	return places
}

// run runs git in a small tent of its own.
func (small *smallTent) run(ctx context.Context, one run) (outcome, error) {
	folder := one.folder
	if folder == "" {
		folder = small.folder
	}
	output, errorsOutput := &cappedOutput{most: one.most}, &cappedOutput{most: one.most}
	code, err := tent.Run(tent.Input{
		Bwrap:  small.bwrap,
		Filter: filter.BytesWithoutProcesses(),
		List: place.List{Places: small.placesFor(one), StartFolder: folder, Home: small.asking.Home,
			Environment: append(small.environment(one), one.variables...)},
		SystemLinks: compile.SystemLinks,
		User:        tent.User{Name: "tenter", Number: os.Getuid(), Group: os.Getgid(), Home: small.asking.Home},
		Program:     tent.Program{Name: gitName, Path: small.git, Arguments: one.arguments, ReplacesFirst: true},
		Input:       bytes.NewReader(one.input),
		Output:      output,
		Errors:      errorsOutput,
		Opened:      func() {},
		Ended:       ctx.Done(),
	})
	if replaced := (*tent.ReplacedError)(nil); errors.As(err, &replaced) {
		// The camp's program lives on, so running the command again would fail the same way.
		return outcome{}, errors.New("tenter was replaced since the camp was started: someone outside the tent must run tenter up")
	} else if err != nil {
		return outcome{}, fmt.Errorf("the git door could not run git: %w", err)
	}
	return outcome{output: output.kept, errors: errorsOutput.kept, code: code, isCut: output.isCut || errorsOutput.isCut}, nil
}

// ask runs a git that changes nothing, and returns what it wrote.
// An exit code that is neither 0 nor accepted is an error with what git said.
func (small *smallTent) ask(ctx context.Context, one run, accepted ...int) (outcome, error) {
	one.most = mostAnswered
	did, err := small.run(ctx, one)
	switch {
	case err != nil:
		return outcome{}, err
	case ctx.Err() != nil:
		return outcome{}, ctx.Err()
	case did.isCut:
		return outcome{}, errors.New("the command or the repository is about more files than the git door can look through: " +
			"name fewer paths, or have the command run outside the tent")
	case did.code != 0 && !slices.Contains(accepted, did.code):
		return outcome{}, &questionError{code: did.code, said: strings.TrimSpace(string(did.errors))}
	}
	return did, nil
}

// questionError means that git could not answer the door.
type questionError struct {
	code int
	said string
}

// Error implements error.
func (e *questionError) Error() string {
	return fmt.Sprintf("git ended with %d when the git door asked about the command: %s", e.code, e.said)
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

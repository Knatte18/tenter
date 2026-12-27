// commands.go runs the agent's own add or commit, with only the files that the door can take.

package door

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/gitsettings"
)

// autostash is the file in a git folder that holds the changes that a merge set aside.
const autostash = "MERGE_AUTOSTASH"

// exitAllLeftOut is the exit code of a command that did nothing, since all that it named was left out.
const exitAllLeftOut = 1

// commit makes the commit that request asks for.
func (small *smallTent) commit(ctx context.Context, reader gitsettings.Reader, request Request) (outcome, error) {
	if _, err := os.Lstat(filepath.Join(small.checkout.GitFolder, autostash)); !errors.Is(err, fs.ErrNotExist) {
		// Git would start another program to bring the changes back, and lose them when it cannot.
		return outcome{}, errors.New("a merge with changes set aside is under way: someone must conclude it outside the tent")
	}
	variables, err := small.identity(reader)
	if err != nil {
		return outcome{}, err
	}
	one := run{message: request.Message, variables: variables, changes: true}
	options := slices.Clone(request.Options)
	without := func(option string) {
		options = slices.DeleteFunc(options, func(other string) bool { return other == option })
	}
	var chosen selection
	var paths []string
	switch isAll := request.has("--all"); {
	case request.contradictsItself():
		// Git says so itself, and the first path is enough for that.
		one.changes = false
		for _, path := range request.Paths[:min(1, len(request.Paths))] {
			paths = []string{"--", string(path)}
		}
	case isAll && len(small.known) == 0:
		without("--all")
	case isAll || len(request.Paths) > 0:
		if chosen, err = small.choose(ctx, request); err != nil {
			return ownAnswer(err)
		}
		if isAll {
			// Git takes no paths with --all, and so none that exclude.
			without("--all")
			options = append(options, "--include")
		}
		if !chosen.isEmptied {
			paths = one.takePaths(chosen.paths)
		} else if request.has("--include") {
			without("--include")
		} else {
			return outcome{errors: chosen.left.text(), code: exitAllLeftOut}, nil
		}
	}
	one.arguments = append([]string{commitCommand}, options...)
	if request.Message != nil {
		one.arguments = append(one.arguments, "--file="+messageFile)
	}
	one.arguments = append(one.arguments, paths...)
	did, err := small.do(ctx, one, chosen.left)
	if did.code == 0 && chosen.isEmptied && request.has("--dry-run") {
		did.code = exitAllLeftOut
	}
	return did, err
}

// add adds the files that request asks for.
func (small *smallTent) add(ctx context.Context, request Request) (outcome, error) {
	one := run{arguments: append([]string{addCommand}, request.Options...), changes: true}
	if len(request.Paths) == 0 && !request.has("--all") {
		if !request.has("--update") {
			// Git says itself that nothing was named.
			return small.do(ctx, one, nil)
		}
		if len(small.known) == 0 {
			return outcome{}, nil
		}
	}
	chosen, err := small.choose(ctx, request)
	if err != nil {
		return ownAnswer(err)
	}
	if chosen.isEmptied {
		return outcome{errors: chosen.left.text(), code: exitAllLeftOut}, nil
	}
	one.arguments = append(one.arguments, one.takePaths(chosen.paths)...)
	return small.do(ctx, one, chosen.left)
}

// do runs the agent's own command, and adds the files in left to what git wrote.
func (small *smallTent) do(ctx context.Context, one run, left leftOut) (outcome, error) {
	one.most = mostPassedOn
	did, err := small.run(ctx, one)
	if err != nil {
		return outcome{}, err
	}
	did.errors = append(small.withoutClosedFolders(did.errors), left.text()...)
	return did, nil
}

// takePaths gives git paths on its standard input, and returns the options that make it read them.
func (one *run) takePaths(paths []string) []string {
	one.input = []byte(strings.Join(paths, "\x00") + "\x00")
	return []string{"--pathspec-from-file=-", "--pathspec-file-nul"}
}

// ownAnswer returns what git said when it could not answer the door.
// The agent's own command would fail the same way.
// Any other error comes back as it is.
func ownAnswer(err error) (outcome, error) {
	if failed := (*questionError)(nil); errors.As(err, &failed) {
		return outcome{errors: []byte(failed.said + "\n"), code: failed.code}, nil
	}
	return outcome{}, err
}

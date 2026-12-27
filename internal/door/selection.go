// selection.go decides which files a command takes from the folder, and leaves out those that the guard cannot add.

package door

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/place"
)

// longestGroup is the most bytes of the paths that one question to git holds.
// Linux bounds the arguments of a program.
const longestGroup = 1 << 19

// perArgument is what an argument takes beyond its text: Linux counts its end and the number that leads to it too.
const perArgument = 16

// The text around the name of a folder in git's warning that it cannot search it.
const (
	unsearchedStart = "warning: could not open directory '"
	unsearchedEnd   = "': Permission denied"
)

// selection is what a command takes from the folder.
type selection struct {
	// paths are for git: those of the agent that have something to take, and those that exclude.
	paths []string
	left  leftOut
	// isEmptied is true when the agent named paths, and none of them has anything left to take.
	isEmptied bool
}

// skippedFile is a file that git would take and the guard leaves out.
type skippedFile struct {
	// shown is the name that the agent is told, and reason is why the file is left out.
	shown, reason string
	// isNamed is false for a file that the agent is told nothing about.
	isNamed bool
	// isCovered is true when the file lies in a folder that is left out whole.
	isCovered bool
}

// choose returns what request takes from the folder. A request without paths is about the whole checkout.
func (room *room) choose(ctx context.Context, request Request) (selection, error) {
	var asked, excluding []pathspec
	for _, path := range request.Paths {
		if spec := readPathspec(string(path)); spec.excludes {
			excluding = append(excluding, spec)
		} else {
			asked = append(asked, spec)
		}
	}
	chosen := selection{left: leftOut{}}
	hasNamed := len(asked) > 0
	if hasNamed {
		asked = slices.DeleteFunc(asked, func(spec pathspec) bool { return room.dropShut(spec, chosen.left) })
	} else {
		asked = []pathspec{readPathspec(everything)}
	}
	files, unsearched, err := room.askTaken(ctx, request, asked, excluding)
	if err != nil {
		return selection{}, err
	}
	skipped, err := room.judge(ctx, files)
	if err != nil {
		return selection{}, err
	}
	if hasNamed && len(skipped) > 0 {
		if asked, err = room.dropEmptied(ctx, request, asked, excluding, files, skipped); err != nil {
			return selection{}, err
		}
	}
	for _, one := range skipped {
		if one.isNamed {
			chosen.left.add(one.reason, one.shown)
		}
	}
	for _, folder := range unsearched {
		if around, isClosed := room.closedAround(folder); isClosed && around.Decider != (place.Position{}) {
			chosen.left.add(closedBy(around), room.fromTop(folder)+"/")
		}
	}
	chosen.isEmptied = len(asked) == 0
	chosen.paths = slices.Concat(writtenOf(asked), writtenOf(excluding), room.excluded(skipped, asked))
	return chosen, nil
}

// dropShut reports whether spec leads only to what is closed or covered, and then adds it to left.
func (room *room) dropShut(spec pathspec, left leftOut) bool {
	path, isWhole := room.fixedPart(spec)
	if spec.isOdd || !place.Covers(room.checkout.Folder, path) {
		return false
	}
	shown := spec.written
	if isWhole {
		shown = room.fromTop(path)
	}
	if _, isCovered := room.coverAround(path); isCovered {
		left.add(inRepository, shown)
		return true
	}
	around, isClosed := room.closedAround(path)
	if !isClosed || room.hasOpenBelow(path) {
		return false
	}
	left.add(closedBy(around), shown)
	return true
}

// askTaken returns the files that git would take for the paths asked, sorted and as seen from the top folder.
// Another repository that git would add is among them, with a slash at the end.
// It also returns the full paths of the folders that git could not search.
func (room *room) askTaken(ctx context.Context, request Request, asked, excluding []pathspec) (files, unsearched []string, err error) {
	question := []string{"ls-files", "-z", "--full-name", "--modified", "--deleted"}
	if request.takesNewFiles() {
		question = append(question, "--others")
		if !request.has("--force") {
			question = append(question, "--exclude-standard")
		}
	}
	question = append(question, "--")
	for group := range inGroups(writtenOf(asked)) {
		did, err := room.ask(ctx, run{arguments: slices.Concat(question, group, writtenOf(excluding)), isUncovered: true})
		if err != nil {
			return nil, nil, err
		}
		files = append(files, splitZero(string(did.output))...)
		for line := range strings.Lines(string(did.errors)) {
			if folder, isIt := room.unsearchedFolder(line); isIt {
				unsearched = append(unsearched, folder)
			}
		}
	}
	if request.comparesWithHead() {
		staged, err := room.askStaged(ctx, asked, excluding)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, staged...)
	}
	slices.Sort(files)
	return slices.Compact(files), unsearched, nil
}

// askStaged returns the files that are staged for the paths asked, as seen from the top folder.
// Before the first commit, those are all that the index holds.
func (room *room) askStaged(ctx context.Context, asked, excluding []pathspec) ([]string, error) {
	head, err := room.head(ctx)
	if err != nil {
		return nil, err
	}
	question := []string{"diff-index", "--cached", "--name-only", "--no-relative", "--no-renames", "-z", "HEAD", "--"}
	if head == "" {
		question = []string{"ls-files", "-z", "--full-name", "--cached", "--"}
	}
	var files []string
	for group := range inGroups(writtenOf(asked)) {
		did, err := room.ask(ctx, run{arguments: slices.Concat(question, group, writtenOf(excluding)), isUncovered: true})
		if err != nil {
			return nil, err
		}
		files = append(files, splitZero(string(did.output))...)
	}
	return files, nil
}

// inGroups gives paths in groups that each fit in one question.
func inGroups(paths []string) func(yield func([]string) bool) {
	return func(yield func([]string) bool) {
		start, size := 0, 0
		for i, path := range paths {
			size += len(path) + perArgument
			if size > longestGroup && i > start {
				if !yield(paths[start:i]) {
					return
				}
				start, size = i, len(path)+perArgument
			}
		}
		if start < len(paths) {
			yield(paths[start:])
		}
	}
}

// unsearchedFolder returns the full path of the folder that git warns about in line, and false for any other line.
func (room *room) unsearchedFolder(line string) (string, bool) {
	rest, isWarning := strings.CutPrefix(strings.TrimSuffix(line, "\n"), unsearchedStart)
	folder, isAboutRights := strings.CutSuffix(rest, unsearchedEnd)
	return filepath.Join(room.checkout.Folder, folder), isWarning && isAboutRights
}

// judge returns those of files that the guard leaves out.
func (room *room) judge(ctx context.Context, files []string) (map[string]skippedFile, error) {
	skipped := map[string]skippedFile{}
	var rest []string
	for _, file := range files {
		path := filepath.Join(room.checkout.Folder, file)
		if cover, isCovered := room.coverAround(path); isCovered {
			skipped[file] = skippedFile{shown: room.fromTop(cover.Path), reason: inRepository, isNamed: true, isCovered: true}
		} else if around, isClosed := room.closedAround(path); isClosed {
			skipped[file] = skippedFile{shown: file, reason: closedBy(around), isNamed: around.Decider != (place.Position{}),
				isCovered: !room.hasOpenBelow(around.Path)}
		} else if strings.HasSuffix(file, "/") {
			skipped[file] = skippedFile{shown: room.fromTop(path), reason: inRepository, isNamed: true}
		} else {
			rest = append(rest, file)
		}
	}
	if len(rest) == 0 {
		return skipped, nil
	}
	did, err := room.ask(ctx, run{arguments: []string{"check-attr", "-z", "--stdin", "filter"},
		folder: room.checkout.Folder, input: room.presentOf(rest), hasFilters: true})
	if err != nil {
		return nil, err
	}
	// Each file has three texts: its name, the name of the attribute and the value.
	for one := range slices.Chunk(splitZero(string(did.output)), 3) {
		if value := one[len(one)-1]; value != "unspecified" && value != "unset" {
			skipped[one[0]] = skippedFile{shown: one[0], reason: needsFilter(value), isNamed: true}
		}
	}
	return skipped, nil
}

// presentOf returns those of files that have not been removed from the checkout, each followed by a zero byte.
func (room *room) presentOf(files []string) []byte {
	var present []byte
	for _, file := range files {
		info, err := os.Lstat(filepath.Join(room.checkout.Folder, file))
		// Where a folder has the name of a file, the file is removed too.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && info.IsDir() {
			continue
		}
		present = append(append(present, file...), 0)
	}
	return present
}

// dropEmptied returns those of asked that still have something to take when skipped is left out.
// One that git finds nothing for stays, so that git says so itself.
// Every file of one that is dropped is named. The files must be all that git would take, sorted.
func (room *room) dropEmptied(ctx context.Context, request Request, asked, excluding []pathspec, files []string,
	skipped map[string]skippedFile) ([]pathspec, error) {
	var kept []pathspec
	for _, spec := range asked {
		matched, err := room.matchedBy(ctx, request, spec, excluding, files)
		if err != nil {
			return nil, err
		}
		isTaken := func(file string) bool { _, isSkipped := skipped[file]; return !isSkipped }
		if len(matched) == 0 || slices.ContainsFunc(matched, isTaken) {
			kept = append(kept, spec)
			continue
		}
		for _, file := range matched {
			one := skipped[file]
			one.isNamed = true
			skipped[file] = one
		}
	}
	return kept, nil
}

// matchedBy returns those of files that git would take for spec alone. The files must be sorted.
func (room *room) matchedBy(ctx context.Context, request Request, spec pathspec, excluding []pathspec, files []string) ([]string, error) {
	path, isWhole := room.fixedPart(spec)
	if !isWhole || spec.isOdd || !place.Covers(room.checkout.Folder, path) {
		matched, _, err := room.askTaken(ctx, request, []pathspec{spec}, excluding)
		return matched, err
	}
	if path == room.checkout.Folder {
		return files, nil
	}
	name := room.fromTop(path)
	var matched []string
	if _, isThere := slices.BinarySearch(files, name); isThere {
		matched = append(matched, name)
	}
	first, _ := slices.BinarySearch(files, name+"/")
	for _, file := range files[first:] {
		if !strings.HasPrefix(file, name+"/") {
			break
		}
		matched = append(matched, file)
	}
	return matched, nil
}

// excluded returns the paths that keep git from taking what is closed, covered or among skipped when it gets asked.
func (room *room) excluded(skipped map[string]skippedFile, asked []pathspec) []string {
	var paths []string
	exclude := func(path string) {
		isReached := func(spec pathspec) bool {
			from, _ := room.fixedPart(spec)
			// Git follows a link that leads into the checkout, so a path from outside can reach anything there.
			return spec.isOdd || !place.Covers(room.checkout.Folder, from) || place.Covers(from, path) || place.Covers(path, from)
		}
		// Beside any other path, git does not find a new file in an open folder that lies in a closed one.
		if slices.ContainsFunc(asked, isReached) {
			paths = append(paths, ":(exclude,top,literal)"+room.fromTop(path))
		}
	}
	for _, one := range room.places {
		isInside := one.Path != room.checkout.Folder && place.Covers(room.checkout.Folder, one.Path)
		if _, isCovered := room.coverAround(one.Path); isInside && isClosed(one) && !isCovered && !room.hasOpenBelow(one.Path) {
			exclude(one.Path)
		}
	}
	for _, cover := range room.covers {
		if filepath.Base(cover.Path) != gitFileName {
			exclude(cover.Path)
		}
	}
	for file, one := range skipped {
		if !one.isCovered {
			exclude(filepath.Join(room.checkout.Folder, file))
		}
	}
	return paths
}

// fixedPart returns the full path of spec up to its first wildcard, and whether that is all of it.
func (room *room) fixedPart(spec pathspec) (path string, isWhole bool) {
	if spec.isFromTop {
		return spec.fixedPart(room.checkout.Folder)
	}
	return spec.fixedPart(room.folder)
}

// decide returns the place among those kept of the asking tent that decides for path, and false when there is none.
func (room *room) decide(path string) (place.Place, bool) {
	return place.List{Places: room.places}.Decide(path)
}

// closedAround returns the closed place that decides for path, and false when path is not closed.
func (room *room) closedAround(path string) (place.Place, bool) {
	around, _ := room.decide(path)
	return around, isClosed(around)
}

// hasOpenBelow reports whether something open lies below folder.
func (room *room) hasOpenBelow(folder string) bool {
	return place.List{Places: room.places}.HasOpenPlaceBelow(folder)
}

// isClosed reports whether nothing in one can be read.
func isClosed(one place.Place) bool {
	return one.Kind == place.ClosedFile || one.Kind == place.ClosedFolder
}

// withoutClosedFolders returns what git wrote without its warnings about the folders that are closed.
func (room *room) withoutClosedFolders(written []byte) []byte {
	var kept []byte
	for line := range strings.Lines(string(written)) {
		if folder, isIt := room.unsearchedFolder(line); isIt {
			if _, isClosed := room.closedAround(folder); isClosed {
				continue
			}
		}
		kept = append(kept, line...)
	}
	return kept
}

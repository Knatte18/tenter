// commands.go runs the agent's own add or commit, and first refuses an add that would take what the door cannot add.

package door

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/gitsettings"
	"github.com/Knatte18/tenter/internal/place"
)

// mostNamed is how many files of one kind a refusal names.
const mostNamed = 50

// autostash is the file in a git folder that holds the changes that a merge set aside.
const autostash = "MERGE_AUTOSTASH"

// commit makes the commit that request asks for, of what is staged.
func (small *smallTent) commit(ctx context.Context, reader gitsettings.Reader, request Request) (outcome, error) {
	if _, err := os.Lstat(filepath.Join(small.checkout.GitFolder, autostash)); !errors.Is(err, fs.ErrNotExist) {
		// Git would start another program to bring the changes back, and lose them when it cannot.
		return outcome{}, errors.New("a merge with changes set aside is under way: someone must conclude it outside the tent")
	}
	variables, err := small.identity(reader)
	if err != nil {
		return outcome{}, err
	}
	arguments := append([]string{commitCommand}, request.Options...)
	if request.Message != nil {
		arguments = append(arguments, "--file="+messageFile)
	}
	return small.run(ctx, run{arguments: arguments, message: request.Message, variables: variables, changes: true, most: mostPassedOn})
}

// add adds the files that request asks for.
func (small *smallTent) add(ctx context.Context, request Request) (outcome, error) {
	err := small.checkAdded(ctx, request)
	if failed := (*questionError)(nil); errors.As(err, &failed) {
		return outcome{errors: []byte(failed.said + "\n"), code: failed.code}, nil
	} else if err != nil {
		return outcome{}, err
	}
	arguments := slices.Concat([]string{addCommand}, request.Options, []string{"--"}, request.paths())
	return small.run(ctx, run{arguments: arguments, changes: true, most: mostPassedOn})
}

// checkAdded refuses request when it would add a closed file, a file that needs a filter, or another repository.
func (small *smallTent) checkAdded(ctx context.Context, request Request) error {
	isAll, isUpdate := request.has("--all"), request.has("--update")
	if len(request.Paths) == 0 && !isAll && !isUpdate {
		return nil
	}
	about := append([]string{"--"}, request.paths()...)
	folder := small.folder
	if len(request.Paths) == 0 {
		folder = small.checkout.Folder
	}
	list := []string{"ls-files", "-z", "--full-name", "--modified"}
	if !isUpdate {
		list = append(list, "--others")
		if !request.has("--force") {
			list = append(list, "--exclude-standard")
		}
	}
	changed, err := small.ask(ctx, run{arguments: append(list, about...), folder: folder})
	if err != nil {
		return err
	}
	staged := []string{"ls-files", "-z", "--full-name", "--stage"}
	known, err := small.ask(ctx, run{arguments: append(staged, about...), folder: folder})
	if err != nil {
		return err
	}
	files := splitZero(changed)
	attributes, err := small.ask(ctx, run{arguments: []string{"check-attr", "-z", "--stdin", "filter"},
		folder: small.checkout.Folder, input: small.presentOf(files), hasFilters: true})
	if err != nil {
		return err
	}
	reasons := slices.Concat(
		describe(small.closedOf(files), "closed in this tent"),
		describe(needingFilter(attributes), "in need of a filter, which is a program that the git door does not start"),
		describe(slices.Concat(small.repositoriesOf(files), small.submodulesOf(known)), "in another repository"),
	)
	if len(reasons) == 0 {
		return nil
	}
	return fmt.Errorf("nothing was added, since the git door does not add these files: %s. Name only other files, as in git add <file>",
		strings.Join(reasons, "; "))
}

// presentOf returns those of files that have not been removed from the checkout, each followed by a zero byte.
func (small *smallTent) presentOf(files []string) []byte {
	var present []byte
	for _, file := range files {
		info, err := os.Lstat(filepath.Join(small.checkout.Folder, file))
		// Where a folder has the name of a file, the file is removed too.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && info.IsDir() {
			continue
		}
		present = append(append(present, file...), 0)
	}
	return present
}

// closedOf returns those of files that are closed in the small tent.
func (small *smallTent) closedOf(files []string) []string {
	var closed []string
	for _, file := range files {
		around, _ := place.List{Places: small.places}.Decide(filepath.Join(small.checkout.Folder, file))
		if around.Kind == place.ClosedFile || around.Kind == place.ClosedFolder {
			closed = append(closed, file)
		}
	}
	return closed
}

// repositoriesOf returns those of files that are repositories of their own, or lie in one.
func (small *smallTent) repositoriesOf(files []string) []string {
	known := map[string]bool{".": false}
	var isInOne func(folder string) bool
	isInOne = func(folder string) bool {
		isIn, isKnown := known[folder]
		if !isKnown {
			isIn = small.hasGitFile(folder) || isInOne(filepath.Dir(folder))
			known[folder] = isIn
		}
		return isIn
	}
	var others []string
	for _, file := range files {
		// Git names only a repository with a slash at the end.
		if strings.HasSuffix(file, "/") || isInOne(filepath.Dir(file)) {
			others = append(others, file)
		}
	}
	return others
}

// submodulesOf returns the submodules in the output of ls-files --stage that have files checked out.
func (small *smallTent) submodulesOf(printed string) []string {
	const submodule = "160000 "
	var submodules []string
	for _, entry := range splitZero(printed) {
		_, file, _ := strings.Cut(entry, "\t")
		if strings.HasPrefix(entry, submodule) && small.hasGitFile(file) {
			submodules = append(submodules, file)
		}
	}
	return submodules
}

// hasGitFile reports whether folder, seen from the top of the checkout, has a .git of its own.
func (small *smallTent) hasGitFile(folder string) bool {
	_, err := os.Lstat(filepath.Join(small.checkout.Folder, folder, gitFileName))
	return err == nil
}

// needingFilter returns the files that have a filter in the output of check-attr.
func needingFilter(printed string) []string {
	var files []string
	// Each file has three texts: its name, the name of the attribute and the value.
	for one := range slices.Chunk(splitZero(printed), 3) {
		if value := one[len(one)-1]; value != "unspecified" && value != "unset" {
			files = append(files, one[0])
		}
	}
	return files
}

// describe returns one text that says what files are, and none when there are no files.
func describe(files []string, what string) []string {
	if len(files) == 0 {
		return nil
	}
	rest := ""
	if len(files) > mostNamed {
		rest = fmt.Sprintf(" and %d more", len(files)-mostNamed)
		files = files[:mostNamed]
	}
	return []string{what + ": " + strings.Join(files, ", ") + rest}
}

// splitZero returns the texts in printed, each of which ends with a zero byte.
func splitZero(printed string) []string {
	if printed == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(printed, "\x00"), "\x00")
}

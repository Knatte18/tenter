// covers.go finds the other repositories in a checkout, and decides what of each is covered in the small tent.

package door

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// takeCovers learns which files git knows, and finds what to cover of each submodule and of every other repository.
// It refuses a working folder that lies in one of them.
func (small *smallTent) takeCovers(ctx context.Context) error {
	did, err := small.ask(ctx, run{arguments: []string{"ls-files", "-z", "--stage"}, folder: small.checkout.Folder})
	if err != nil {
		return err
	}
	const submodule = "160000 "
	for _, entry := range splitZero(string(did.output)) {
		_, file, _ := strings.Cut(entry, "\t")
		small.known = append(small.known, file)
		path := filepath.Join(small.checkout.Folder, file)
		if !strings.HasPrefix(entry, submodule) || !isRealFolder(path) {
			continue
		}
		if around, _ := small.decide(path); around.Kind.IsReadable() {
			small.addCover(place.Place{Path: path, Kind: place.EmptyFolder})
		}
	}
	gitFiles := compile.GitNames(small.asking, small.checkout.Folder)
	// A folder sorts before what lies in it, so the outermost repository is covered first.
	slices.SortFunc(gitFiles, func(a, b string) int { return strings.Compare(filepath.Dir(a), filepath.Dir(b)) })
	for _, gitFile := range gitFiles {
		if folder := filepath.Dir(gitFile); folder != small.checkout.Folder {
			small.coverRepository(folder, gitFile)
		}
	}
	if cover, isCovered := small.coverAround(small.folder); isCovered {
		return fmt.Errorf("%s lies in %s, which is another repository than %s", small.folder, cover.Path, small.checkout.Folder)
	}
	return nil
}

// coverRepository covers folder, which holds gitFile, or gitFile alone when files of the project lie in folder too.
func (small *smallTent) coverRepository(folder, gitFile string) {
	if !small.knowsFileIn(folder) {
		small.addCover(place.Place{Path: folder, Kind: place.EmptyFolder})
		return
	}
	info, err := os.Lstat(gitFile)
	switch {
	case err != nil:
	case info.IsDir():
		small.addCover(place.Place{Path: gitFile, Kind: place.EmptyFolder})
	case info.Mode().IsRegular():
		small.addCover(place.Place{Path: gitFile, Kind: place.PutIn})
	}
}

// addCover adds a cover, unless one around it is there already.
func (small *smallTent) addCover(cover place.Place) {
	if _, isCovered := small.coverAround(cover.Path); !isCovered {
		small.covers = append(small.covers, cover)
	}
}

// coverAround returns the cover that path lies at or below, and false when there is none.
func (small *smallTent) coverAround(path string) (place.Place, bool) {
	at := slices.IndexFunc(small.covers, func(cover place.Place) bool { return place.Covers(cover.Path, path) })
	if at < 0 {
		return place.Place{}, false
	}
	return small.covers[at], true
}

// knowsFileIn reports whether git knows a file below folder.
func (small *smallTent) knowsFileIn(folder string) bool {
	below := small.fromTop(folder) + "/"
	// Git gives the files sorted by their bytes.
	at, _ := slices.BinarySearch(small.known, below)
	return at < len(small.known) && strings.HasPrefix(small.known[at], below)
}

// fromTop returns path, which must lie in the checkout, as seen from the top folder.
func (small *smallTent) fromTop(path string) string {
	if path == small.checkout.Folder {
		return "."
	}
	return strings.TrimPrefix(path, strings.TrimSuffix(small.checkout.Folder, "/")+"/")
}

// isRealFolder reports whether path is a folder that no link leads to.
func isRealFolder(path string) bool {
	folder, err := safepath.Open(path)
	if err != nil {
		return false
	}
	defer folder.Close()
	info, err := folder.Stat()
	return err == nil && info.IsDir()
}

// splitZero returns the texts in printed, each of which ends with a zero byte.
func splitZero(printed string) []string {
	if printed == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(printed, "\x00"), "\x00")
}

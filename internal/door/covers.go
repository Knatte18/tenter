// covers.go finds the other repositories in a checkout, and decides what of each is covered in the room for the command.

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
func (room *room) takeCovers(ctx context.Context) error {
	did, err := room.ask(ctx, run{arguments: []string{"ls-files", "-z", "--stage"}, folder: room.checkout.Folder})
	if err != nil {
		return err
	}
	const submodule = "160000 "
	for _, entry := range splitZero(string(did.output)) {
		_, file, _ := strings.Cut(entry, "\t")
		room.known = append(room.known, file)
		path := filepath.Join(room.checkout.Folder, file)
		if !strings.HasPrefix(entry, submodule) || !isRealFolder(path) {
			continue
		}
		if around, _ := room.decide(path); around.Kind.IsReadable() {
			room.addCover(place.Place{Path: path, Kind: place.EmptyFolder})
		}
	}
	gitFiles := compile.GitNames(room.asking, room.checkout.Folder)
	// A folder sorts before what lies in it, so the outermost repository is covered first.
	slices.SortFunc(gitFiles, func(a, b string) int { return strings.Compare(filepath.Dir(a), filepath.Dir(b)) })
	for _, gitFile := range gitFiles {
		if folder := filepath.Dir(gitFile); folder != room.checkout.Folder {
			room.coverRepository(folder, gitFile)
		}
	}
	if cover, isCovered := room.coverAround(room.folder); isCovered {
		return fmt.Errorf("%s lies in %s, which is another repository than %s", room.folder, cover.Path, room.checkout.Folder)
	}
	return nil
}

// coverRepository covers folder, which holds gitFile, or gitFile alone when files of the project lie in folder too.
func (room *room) coverRepository(folder, gitFile string) {
	if !room.knowsFileIn(folder) {
		room.addCover(place.Place{Path: folder, Kind: place.EmptyFolder})
		return
	}
	info, err := os.Lstat(gitFile)
	switch {
	case err != nil:
	case info.IsDir():
		room.addCover(place.Place{Path: gitFile, Kind: place.EmptyFolder})
	case info.Mode().IsRegular():
		room.addCover(place.Place{Path: gitFile, Kind: place.PutIn})
	}
}

// addCover adds a cover, unless one around it is there already.
func (room *room) addCover(cover place.Place) {
	if _, isCovered := room.coverAround(cover.Path); !isCovered {
		room.covers = append(room.covers, cover)
	}
}

// coverAround returns the cover that path lies at or below, and false when there is none.
func (room *room) coverAround(path string) (place.Place, bool) {
	at := slices.IndexFunc(room.covers, func(cover place.Place) bool { return place.Covers(cover.Path, path) })
	if at < 0 {
		return place.Place{}, false
	}
	return room.covers[at], true
}

// knowsFileIn reports whether git knows a file below folder.
func (room *room) knowsFileIn(folder string) bool {
	below := room.fromTop(folder) + "/"
	// Git gives the files sorted by their bytes.
	at, _ := slices.BinarySearch(room.known, below)
	return at < len(room.known) && strings.HasPrefix(room.known[at], below)
}

// fromTop returns path, which must lie in the checkout, as seen from the top folder.
func (room *room) fromTop(path string) string {
	if path == room.checkout.Folder {
		return "."
	}
	return strings.TrimPrefix(path, strings.TrimSuffix(room.checkout.Folder, "/")+"/")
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

// gitnames.go finds each .git that a tent can see in a folder, new or not.

package compile

import (
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/internal/place"
)

// gitSearch goes through what a list opens in one folder.
type gitSearch struct {
	// kinds holds the kind of each place of the list, by its path.
	kinds map[string]place.Kind
	names []string
}

// GitNames returns the path of each .git in folder, as it is now, that a tent with list can see.
// Those that were there when list was made are among them.
// It does not look for more in those, and leaves out what lies in a folder that cannot be searched.
// The path of folder must be looked up, and list must open it.
func GitNames(list place.List, folder string) []string {
	search := &gitSearch{kinds: map[string]place.Kind{}}
	for _, one := range list.Places {
		search.kinds[one.Path] = one.Kind
	}
	search.searchBelow(folder)
	for _, one := range list.Places {
		if one.Path == folder || !place.Covers(folder, one.Path) || !one.Kind.IsReadable() {
			continue
		}
		// The search came to every other open place from the folder around it.
		around, _ := list.Decide(filepath.Dir(one.Path))
		if around.Kind.IsReadable() || slices.Contains(namesOf(filepath.Dir(one.Path)[len(folder):]), gitName) {
			continue
		}
		if filepath.Base(one.Path) == gitName {
			search.names = append(search.names, one.Path)
		} else if isFolder(one.Path) {
			search.searchBelow(one.Path)
		}
	}
	return search.names
}

// searchBelow goes through folder, but not through what is closed in it.
func (search *gitSearch) searchBelow(folder string) {
	entries, err := readFolder(folder)
	if err != nil {
		return
	}
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if entry.Name() == gitName {
			search.names = append(search.names, path)
			continue
		}
		kind, isPlace := search.kinds[path]
		if entry.IsDir() && (!isPlace || kind.IsReadable()) {
			search.searchBelow(path)
		}
	}
}

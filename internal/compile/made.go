// made.go finds the protected names that came into being in a tent, which outside may start a program.

package compile

import (
	"path/filepath"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// madeNames goes through what a list opens for writing.
type madeNames struct {
	// places and known hold the paths of the list's places and of its protected names.
	places, known map[string]bool
	// policyFolders holds the folders that the policy itself opens, and closed those that the list closes.
	policyFolders, closed map[string]bool

	names, unsearched []string
}

// MadeNames goes through the folders that list opens for writing, as they are now.
// It returns the paths of the protected names there that were not there when list was made.
// It does not look for more in those.
// It also returns the folders that cannot be searched, as when a program in the tent took away the right.
func MadeNames(list place.List) (names, unsearched []string) {
	made := &madeNames{places: map[string]bool{}, known: setOf(list.ProtectedNames),
		policyFolders: setOf(list.PolicyFolders), closed: map[string]bool{}}
	for _, one := range list.Places {
		made.places[one.Path] = true
		if one.Kind == place.ClosedFolder {
			made.closed[one.Path] = true
		}
	}
	for _, region := range list.Places {
		if region.Kind != place.Write || !isFolder(region.Path) {
			continue
		}
		made.search(region.Path, made.isInPolicyFolder(region.Path))
	}
	return made.names, made.unsearched
}

// isInPolicyFolder reports whether the policy itself opens folder, or a folder around it with nothing closed on the way.
func (made *madeNames) isInPolicyFolder(folder string) bool {
	for ; !made.policyFolders[folder]; folder = filepath.Dir(folder) {
		if made.closed[folder] || folder == "/" {
			return false
		}
	}
	return true
}

// search goes through folder, but not through the places in it.
// inPolicyFolder is true when the policy itself opens folder.
func (made *madeNames) search(folder string, inPolicyFolder bool) {
	entries, err := readFolder(folder)
	if err != nil {
		made.unsearched = append(made.unsearched, folder)
		return
	}
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if made.places[path] {
			continue
		}
		if isGuarded(entry.Name(), inPolicyFolder) && !made.known[path] {
			made.names = append(made.names, path)
			continue
		}
		if entry.IsDir() {
			made.search(path, inPolicyFolder || made.policyFolders[path])
		}
	}
}

// isGuarded reports whether tenter protects name in a folder that the policy opens, or that only a pack does.
func isGuarded(name string, inPolicyFolder bool) bool {
	return isAlwaysLocked(name) || inPolicyFolder && policy.IsProtected(name)
}

// setOf returns the texts as the keys of a map.
func setOf(texts []string) map[string]bool {
	set := map[string]bool{}
	for _, text := range texts {
		set[text] = true
	}
	return set
}

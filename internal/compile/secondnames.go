// secondnames.go finds the closed and locked files that an agent could reach by another name, a so-called hard link.

package compile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/repo"
)

// fileNumber tells one file on the machine from every other, whatever names it has.
type fileNumber struct {
	device, number uint64
}

// guardedFile is a closed or locked file that has more than one name.
type guardedFile struct {
	// closedName is a name by which the file is closed, and empty when there is none.
	closedName string
	// closedBy is the line that closes closedName.
	closedBy place.Position
	// lockedName is a name by which the file is locked, and empty when there is none.
	lockedName string
	// names holds the names seen so far.
	names map[string]bool
	// count is how many names the file has.
	count uint64
}

// checkSecondNames refuses a closed file that decided opens by another name,
// and a locked one that can be written by another name.
func (c *compiler) checkSecondNames(decided decisions) error {
	guarded := map[fileNumber]*guardedFile{}
	for _, root := range mapKeys(decided) {
		// A git folder outside the open folders is only read, but its files must not be changed either.
		guard, isOutside := decided[root], c.outside[root]
		if guard.Kind == place.PutIn {
			guard = c.decisionUnder(decided, root)
			isOutside = c.outside[guard.Path]
		}
		isClosed := guard.Kind == place.ClosedFolder || guard.Kind == place.ClosedFile
		if !isClosed && guard.Kind != place.Locked && !isOutside {
			continue
		}
		err := decided.visitFiles(root, true, func(path string, info *syscall.Stat_t) {
			if info.Nlink < 2 {
				return
			}
			number := fileNumber{uint64(info.Dev), info.Ino}
			file, isKnown := guarded[number]
			if !isKnown {
				file = &guardedFile{names: map[string]bool{}, count: uint64(info.Nlink)}
				guarded[number] = file
			}
			file.names[path] = true
			if isClosed {
				file.closedName, file.closedBy = path, guard.Decider
			} else {
				file.lockedName = path
			}
		})
		if err != nil {
			return err
		}
	}
	if err := decided.findMissingNames(guarded); err != nil {
		return err
	}
	return decided.refuseSecondNames(guarded)
}

// decisionUnder returns what decided would say about the file outside at path, where a file is put in.
func (c *compiler) decisionUnder(decided decisions, path string) decision {
	others := slices.DeleteFunc(slices.Clone(c.rules[path]), func(r rule) bool { return r.level == putIn })
	if len(others) == 0 {
		around, _ := decided.nearest(filepath.Dir(path))
		return around
	}
	wins := strongestOf(others)
	under := decision{Place: place.Place{Path: path, Kind: place.Read, Decider: wins.from.Position}, from: wins.from}
	switch wins.level {
	case closed:
		under.Kind = place.ClosedFile
	case locked:
		under.Kind = place.Locked
	}
	return under
}

// findMissingNames goes through all that is open when a file in guarded has more names than those seen.
func (decided decisions) findMissingNames(guarded map[fileNumber]*guardedFile) error {
	isMissing := false
	for _, file := range guarded {
		isMissing = isMissing || uint64(len(file.names)) < file.count
	}
	if !isMissing {
		return nil
	}
	for _, root := range mapKeys(decided) {
		if !decided[root].Kind.IsReadable() {
			continue
		}
		err := decided.visitFiles(root, false, func(path string, info *syscall.Stat_t) {
			if file, isGuarded := guarded[fileNumber{uint64(info.Dev), info.Ino}]; isGuarded {
				file.names[path] = true
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// refuseSecondNames refuses the names in guarded that let an agent past what decided closes or locks.
func (decided decisions) refuseSecondNames(guarded map[fileNumber]*guardedFile) error {
	// The names are gone through in order, so that the same fault is named each time.
	byName := map[string]*guardedFile{}
	for _, file := range guarded {
		for name := range file.names {
			byName[name] = file
		}
	}
	for _, name := range mapKeys(byName) {
		around, isFound := decided.nearest(name)
		// The tent holds a file put in there, and not the file with this name.
		if !isFound || around.Kind == place.PutIn {
			continue
		}
		file := byName[name]
		if file.closedName != "" && around.Kind.IsReadable() {
			return refuseAt(file.closedBy, fmt.Sprintf(
				"%s is closed, but the same file can be read as %s: remove that name, or close it too", file.closedName, name))
		}
		if file.lockedName != "" && around.Kind == place.Write {
			return refuseAt(around.Decider, fmt.Sprintf(
				"%s is locked, but the same file can be changed as %s: remove that name", file.lockedName, name))
		}
	}
	return nil
}

// objectFile matches a path under a name that git gives a file in an objects folder, which a local clone shares.
// Those of files that git was stopped from finishing count too.
// It captures the folder that holds objects.
// The name info/alternates is none of them.
var objectFile = regexp.MustCompile(`(?s)^(.*)/objects/(?:(?:incoming|tmp_objdir)-[^/]*/)?` +
	`(?:[0-9a-f]{2}/(?:[0-9a-f]{38}|[0-9a-f]{62})|(?:[0-9a-f]{2}/)?tmp_obj_[^/]*` +
	`|pack/(?:pack-|multi-pack-index|tmp_|\.tmp-).*|info/(?:packs|commit-graph|commit-graphs/[^/]*))$`)

// isGitObjectFile reports whether path is a file of a git folder's objects, under a name that git gives such a file.
func isGitObjectFile(path string) bool {
	found := objectFile.FindStringSubmatch(path)
	return found != nil && repo.IsGitFolder(found[1])
}

// visitFiles calls visit for each file that root decides for, which is root itself when that is a file.
// It leaves out links, and git's object files when withoutObjects is true.
func (decided decisions) visitFiles(root string, withoutObjects bool, visit func(path string, info *syscall.Stat_t)) error {
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) || isOutOfReach(err) {
		return nil
	} else if err != nil {
		return fmt.Errorf("tenter cannot look for second names of files: %w", err)
	}
	if !info.IsDir() {
		system, isKnown := info.Sys().(*syscall.Stat_t)
		if !isKnown || info.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
		if withoutObjects && system.Nlink > 1 && isGitObjectFile(root) {
			return nil
		}
		visit(root, system)
		return nil
	}
	entries, err := readFolder(root)
	if err != nil {
		return fmt.Errorf("tenter cannot look for second names of files: %w", err)
	}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if _, decidesItself := decided[path]; decidesItself {
			continue
		}
		if err := decided.visitFiles(path, withoutObjects, visit); err != nil {
			return err
		}
	}
	return nil
}

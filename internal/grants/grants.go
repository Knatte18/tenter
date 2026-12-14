// grants.go is the pure core of a grant list: the path grant, its access names, its check and the expansion of its path.

package grants

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/landlock"
)

// GrantKindPath is the kind of a grant that grants its access on its path, the one kind a grant may have.
const GrantKindPath = "path"

// The access names a path grant takes, each with the Landlock rights it grants.
// Write grants every right but executing and connecting; socket grants making a unix socket and removing a file alone.
var grantAccess = map[string]uint64{
	"read":    landlock.AccessRead,
	"write":   landlock.HandledAccess &^ landlock.AccessResolveUnix &^ landlock.AccessExecute,
	"exec":    landlock.AccessReadExec,
	"ioctl":   landlock.AccessIoctlDev,
	"connect": landlock.AccessResolveUnix,
	"socket":  landlock.AccessMakeSocket | landlock.AccessRemoveFile,
}

// homePlaceholder opens a path that lies under the user's home directory.
const homePlaceholder = "~"

// globMeta is the character that, in the last element of a path grant's path, matches files.
const globMeta = "*"

// Grant is one entry of a grant list.
type Grant struct {
	// Kind is GrantKindPath.
	Kind string `yaml:"kind"`
	// Path is the path the grant covers.
	// It is absolute, or opens with `~` or a declared placeholder `${<name>}`, and a `*` in its last element matches files.
	Path string `yaml:"path,omitempty"`
	// Access lists the access names the grant grants.
	Access []string `yaml:"access,omitempty"`
	// Except lists names directly under a directory's path that the grant leaves out.
	// A start then grants the access on each other child the directory holds when it begins.
	// On the directory itself it grants only listing it.
	Except []string `yaml:"except,omitempty"`
}

// GrantPlaces carries the directories the placeholders of a grant's path stand for.
type GrantPlaces struct {
	// Home is the user's home directory.
	Home string
	// Placeholders maps each placeholder's name to the value it stands for in this start.
	Placeholders map[string]string
}

// PathGrant is a path grant resolved on the machine: one existing path and the Landlock rights it takes.
type PathGrant struct {
	// Name is the name of the grant the path comes from.
	Name string
	// Path is the absolute path the grant covers, every symbolic link resolved.
	Path string
	// Named is the absolute path as the grant names it, which may pass through a link.
	Named string
	// Access is the mask of Landlock ABI 9 filesystem rights the grant gives.
	Access uint64
	// Dir reports whether Path is a directory.
	Dir bool
	// Listed marks a path read from its directory's listing, which may be gone by the time a start restricts itself.
	Listed bool
	// Identity is the file resolution found at Path.
	Identity landlock.FileIdentity
}

// Writes reports whether the grant lets a process write files at its path.
func (grant PathGrant) Writes() bool {
	return grant.Access&landlock.AccessWriteFile != 0
}

// Removes reports whether the grant lets a process remove files beneath its path, which only a directory's grant can.
func (grant PathGrant) Removes() bool {
	return grant.Dir && grant.Access&landlock.AccessRemoveFile != 0
}

// Executes reports whether the grant lets a process execute files at its path.
func (grant PathGrant) Executes() bool {
	return grant.Access&landlock.AccessExecute != 0
}

// checkGrant refuses a grant of an unknown kind, and one with no access or an unknown access name.
// It refuses an excepted name that is empty, holds a `/`, or is `.` or `..`.
// It refuses a path checkGrantPath refuses against declared, the file's placeholders.
func checkGrant(grant Grant, declared map[string]Placeholder) error {
	if grant.Kind != GrantKindPath {
		return fmt.Errorf("has the kind %q; must be %s", grant.Kind, GrantKindPath)
	}
	if len(grant.Access) == 0 {
		return fmt.Errorf("names no access; must hold some of %s", slices.Sorted(maps.Keys(grantAccess)))
	}
	for _, access := range grant.Access {
		if _, known := grantAccess[access]; !known {
			return fmt.Errorf("names the access %q; must be one of %s", access, slices.Sorted(maps.Keys(grantAccess)))
		}
	}
	for _, child := range grant.Except {
		if child == "" || child == "." || child == ".." || strings.Contains(child, "/") {
			return fmt.Errorf("lists %q under except; an excepted name is one name directly under the grant's path, "+
				"holding no / and other than . and ..", child)
		}
	}
	return checkGrantPath(grant.Path, declared)
}

// checkGrantPath refuses a path that is empty, or that is neither absolute nor opens with `~` or a placeholder.
// It refuses a `${` anywhere but at the path's opening, and a placeholder declared does not declare.
// It refuses a `.` or `..` element after a placeholder.
// It refuses a path whose last element holds a `*` and is no valid pattern.
func checkGrantPath(path string, declared map[string]Placeholder) error {
	name, _, err := splitPlaceholder(path)
	if err != nil {
		return err
	}
	if _, known := declared[name]; name != "" && !known {
		return fmt.Errorf("holds the path %q, whose placeholder ${%s} the grants file does not declare under placeholders",
			path, name)
	}
	expanded, err := ExpandGrantPath(path, placeholderStand(declared))
	if err != nil {
		return err
	}
	if last := filepath.Base(expanded); strings.Contains(last, globMeta) {
		if err := checkPattern(last); err != nil {
			return fmt.Errorf("holds the path %q, whose last element is no valid pattern: %w", path, err)
		}
	}
	return nil
}

// placeholderStand answers places that fill `~` and each placeholder declared declares with an absolute stand-in,
// so a path's form can be checked before any start gives the values.
func placeholderStand(declared map[string]Placeholder) GrantPlaces {
	stand := GrantPlaces{Home: "/h", Placeholders: map[string]string{}}
	for name := range declared {
		stand.Placeholders[name] = "/p"
	}
	return stand
}

// checkPattern refuses a pattern that filepath.Match finds malformed in any of its chunks.
// Match parses a chunk after a star only when the chunks before it match the name,
// so each chunk after a star is checked on its own.
// A star inside a character class or after a backslash opens no chunk.
func checkPattern(pattern string) error {
	if _, err := filepath.Match(pattern, ""); err != nil {
		return err
	}
	inClass := false
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '*':
			if inClass {
				continue
			}
			if _, err := filepath.Match(pattern[i+1:], ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// ExpandGrantPath answers path with its opening `~` replaced by the home directory places names.
// An opening placeholder `${<name>}`, alone or followed by `/` and more path, is replaced by the value places gives it.
// It fails for an empty path, and for one that is not absolute and opens with neither a placeholder nor a whole `~`.
// It fails for a `${` anywhere but at the path's opening, and for a placeholder places gives no value.
// It fails for a `.` or `..` element after a placeholder.
func ExpandGrantPath(path string, places GrantPlaces) (string, error) {
	name, rest, err := splitPlaceholder(path)
	if err != nil {
		return "", err
	}
	expanded := path
	if name != "" {
		value, filled := places.Placeholders[name]
		if !filled {
			return "", fmt.Errorf("holds the path %q, whose placeholder ${%s} has no value", path, name)
		}
		expanded = value + rest
	} else if opening, rest, _ := strings.Cut(path, "/"); opening == homePlaceholder {
		expanded = filepath.Join(places.Home, rest)
	}
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("holds the path %q, which is neither absolute nor opens with %s", path, homePlaceholder)
	}
	return filepath.Clean(expanded), nil
}

// GrantsOf answers the grants of grants whose kind is kind, in the order of their names.
func GrantsOf(grants map[string]Grant, kind string) []Grant {
	var found []Grant
	for _, name := range slices.Sorted(maps.Keys(grants)) {
		if grants[name].Kind == kind {
			found = append(found, grants[name])
		}
	}
	return found
}

// GrantAccess answers the Landlock rights the access names grant together.
func GrantAccess(names []string) uint64 {
	var access uint64
	for _, name := range names {
		access |= grantAccess[name]
	}
	return access
}

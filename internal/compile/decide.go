// decide.go weighs the rules against each other: the most precise wins, and of equally precise ones the strictest.

package compile

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
)

// decision is what the rules for one path come to.
type decision struct {
	place.Place
	from source
	// isRedundant is true when what lies around the path already gives the same.
	isRedundant bool
}

// decisions holds the decision for each path that has one.
type decisions map[string]decision

// nearest returns the decision for path, or else for the nearest folder around it.
func (decided decisions) nearest(path string) (decision, bool) {
	for {
		if found, exists := decided[path]; exists {
			return found, true
		}
		if path == "/" {
			return decision{}, false
		}
		path = filepath.Dir(path)
	}
}

// policyWriteAround returns the line of the policy that opens path for writing, and false when none does.
func (decided decisions) policyWriteAround(path string) (source, bool) {
	for {
		around, found := decided.nearest(path)
		if !found || around.Kind != place.Write {
			return source{}, false
		}
		if around.from.inPolicy {
			return around.from, true
		}
		if around.Path == "/" {
			return source{}, false
		}
		path = filepath.Dir(around.Path)
	}
}

// strongest returns the rule that wins for path, which must have one.
func (c *compiler) strongest(path string) rule {
	return strongestOf(c.rules[path])
}

// strongestOf returns the rule of rules with the highest level, and the zero rule when there is none.
func strongestOf(rules []rule) rule {
	if len(rules) == 0 {
		return rule{}
	}
	return slices.MaxFunc(rules, func(a, b rule) int { return int(a.level) - int(b.level) })
}

// decide weighs the rules for every path.
func (c *compiler) decide() (decisions, error) {
	decided := decisions{}
	// A folder sorts before what lies in it, so what lies around a path is decided before the path.
	for _, path := range slices.Sorted(maps.Keys(c.rules)) {
		wins := c.strongest(path)
		around, isCovered := decided.nearest(path)
		isReadable := isCovered && around.Kind.IsReadable()
		next := decision{Place: place.Place{Path: path, Decider: wins.from.Position}, from: wins.from}
		switch wins.level {
		case readUnlessOpen:
			if isReadable {
				continue
			}
			next.Kind = place.Read
		case write:
			next.Kind = place.Write
			next.isRedundant = isCovered && around.Kind == place.Write
		case read:
			next.Kind = place.Read
			next.isRedundant = isReadable && around.Kind != place.Write
		case sockets:
			next.Kind = place.Sockets
			next.isRedundant = isCovered && around.Kind == place.Sockets
		case locked:
			next.Kind = place.Locked
			next.isRedundant = isReadable && around.Kind != place.Write
		case closed:
			kind, err := closedKind(path)
			if err != nil {
				return nil, err
			}
			next.Kind = kind
			next.isRedundant = !isReadable
		case putIn:
			next.Kind = place.PutIn
			next.Content = wins.content
		}
		decided[path] = next
	}
	return decided, nil
}

// closedKind returns the kind of a closed path. A missing one is to be made as a folder.
func closedKind(path string) (place.Kind, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return place.ClosedFolder, nil
	} else if err != nil {
		return 0, err
	}
	if info.IsDir() {
		return place.ClosedFolder, nil
	}
	return place.ClosedFile, nil
}

// places returns the places that make a difference in decided, with the links that lead to them, sorted by path.
func (c *compiler) places(decided decisions) []place.Place {
	var places []place.Place
	for _, d := range decided {
		if !d.isRedundant {
			places = append(places, d.Place)
		}
	}
	for path, link := range c.links {
		if around, found := decided.nearest(path); !found || !around.Kind.IsReadable() {
			places = append(places, link)
		}
	}
	slices.SortFunc(places, func(a, b place.Place) int { return strings.Compare(a.Path, b.Path) })
	return places
}

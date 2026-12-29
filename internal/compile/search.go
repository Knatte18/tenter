// search.go goes through the open folders for the names that are locked or closed wherever they lie.

package compile

import (
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// search adds a rule for each name that is locked or closed in what the rules so far open.
// It also closes what links under exclude lead to, and finds the repositories.
func (c *compiler) search() error {
	given := c.rules
	// What a link closes, or a repository opens, changes which names count, so each such rule starts the search anew.
	for c.hasNewRule = true; c.hasNewRule; {
		c.hasNewRule = false
		c.rules = map[string][]rule{}
		for _, rules := range []map[string][]rule{given, c.found} {
			for path, some := range rules {
				c.rules[path] = slices.Concat(c.rules[path], some)
			}
		}
		c.searched, c.gitPaths, c.linkedNames, c.list.ProtectedNames = map[string]bool{}, nil, nil, nil
		if err := c.searchOnce(); err != nil {
			return err
		}
		if c.hasNewRule {
			// A repository in a folder that a link has just closed must be neither locked nor opened.
			continue
		}
		if err := c.findRepositories(); err != nil {
			return err
		}
	}
	for _, path := range mapKeys(c.rules) {
		for _, r := range c.rules[path] {
			c.addLinks(r.links, r.from)
		}
	}
	return nil
}

// addFound adds a rule that holds from the next round of the search.
func (c *compiler) addFound(path string, added rule) {
	if !slices.ContainsFunc(c.found[path], func(r rule) bool { return r.level == added.level }) {
		c.found[path] = append(c.found[path], added)
		c.hasNewRule = true
	}
}

// searchOnce goes through what the rules open, and adds the rules for the names in it.
func (c *compiler) searchOnce() error {
	// A folder sorts before what lies in it, so what closes a folder is known before the search comes to its inside.
	paths := slices.Sorted(maps.Keys(c.rules))
	// The targets of links that a * matched come last, when the folders that names close are known.
	slices.SortStableFunc(paths, func(a, b string) int { return c.searchPass(a) - c.searchPass(b) })
	for _, path := range paths {
		c.dropStarredInClosed(path)
		if isOpen, _ := c.opens(path); !isOpen || c.searched[path] {
			continue
		}
		if slices.Contains(namesOf(filepath.Dir(path)), gitName) {
			continue
		}
		if err := c.searchBelow(path, isFolder(path) || c.isToBeMade(path), false); err != nil {
			return err
		}
	}
	return nil
}

// searchPass returns 1 for a path that only lines with a * lead to, each through a link, and 0 for any other.
func (c *compiler) searchPass(path string) int {
	isDirect := func(r rule) bool { return r.starred == "" || r.named == path }
	if slices.ContainsFunc(c.rules[path], isDirect) {
		return 0
	}
	return 1
}

// searchBelow adds the rules for path and for all that lies in it.
// inPolicyFolder is true when the policy itself opens the folder that path lies in.
func (c *compiler) searchBelow(path string, isDir, inPolicyFolder bool) error {
	if _, hasRules := c.rules[path]; hasRules {
		c.searched[path] = true
	}
	_, isOpenedByPolicy := c.opens(path)
	byPolicy := inPolicyFolder || isOpenedByPolicy

	name := filepath.Base(path)
	// A git folder outside the open folders is only opened for reading: it is no checkout of the tent.
	isOutside := c.outside[path]
	if isGuarded(name, inPolicyFolder) {
		c.list.ProtectedNames = append(c.list.ProtectedNames, path)
	}
	switch {
	case name == recordsName:
		c.addRule(path, rule{level: closed})
	case isAlwaysLocked(name) && !isOutside, inPolicyFolder && policy.IsProtected(name) && !c.isOpened(name):
		c.addRule(path, rule{level: locked})
	}
	if byPolicy {
		c.matchBareNames(path, name, isDir)
	}
	isClosed := len(c.rules[path]) > 0 && c.strongest(path).level == closed
	// A closed .git counts too: the repository that its worktree belongs to must still be locked.
	if name == gitName && !isOutside && !slices.Contains(c.gitPaths, path) {
		c.gitPaths = append(c.gitPaths, path)
	}
	if !isDir || name == gitName || isClosed {
		return nil
	}

	entries, err := readFolder(path)
	if err != nil {
		return fmt.Errorf("tenter cannot look for names to lock and close: %w", err)
	}
	for _, entry := range entries {
		inner := filepath.Join(path, entry.Name())
		if entry.Type()&fs.ModeSymlink != 0 {
			if err := c.matchLink(inner, byPolicy); err != nil {
				return err
			}
			continue
		}
		if err := c.searchBelow(inner, entry.IsDir(), byPolicy); err != nil {
			return err
		}
	}
	return nil
}

// isGuarded reports whether tenter protects name in a folder that the policy opens, or that only a pack does.
func isGuarded(name string, inPolicyFolder bool) bool {
	return isAlwaysLocked(name) || inPolicyFolder && policy.IsProtected(name)
}

// matchBareNames adds a rule for path for each bare name that covers it.
func (c *compiler) matchBareNames(path, name string, isDir bool) {
	for i := range c.names {
		bare := &c.names[i]
		if bare.onlyFolder && !isDir || !matches(bare.pattern, name) {
			continue
		}
		if bare.level == write && slices.Contains(namesOf(path), tenterName) {
			continue
		}
		bare.matched = true
		c.addRule(path, rule{level: bare.level, from: bare.from, starred: path, named: path})
	}
}

// opens reports whether the rules for path open it, and whether one of the policy's own does.
func (c *compiler) opens(path string) (isOpen, byPolicy bool) {
	rules := c.rules[path]
	if len(rules) == 0 || c.strongest(path).level == closed {
		return false, false
	}
	return true, slices.ContainsFunc(rules, func(r rule) bool { return r.from.inPolicy })
}

// dropStarredInClosed drops the rules for path whose * matched something in a closed folder.
// This covers a match that a link led from to path.
// A rule whose * matched the closed folder itself stays.
func (c *compiler) dropStarredInClosed(path string) {
	c.rules[path] = slices.DeleteFunc(c.rules[path], func(r rule) bool {
		if r.starred == "" {
			return false
		}
		for folder := filepath.Dir(r.named); place.Covers(r.starred, folder); folder = filepath.Dir(folder) {
			if len(c.rules[folder]) > 0 && c.strongest(folder).level == closed {
				return true
			}
		}
		return false
	})
	if len(c.rules[path]) == 0 {
		delete(c.rules, path)
	}
}

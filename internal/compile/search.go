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
func (c *compiler) search() error {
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
	for _, path := range slices.Sorted(maps.Keys(c.rules)) {
		for _, r := range c.rules[path] {
			c.addLinks(r.links, r.from)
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
	switch {
	case name == recordsName:
		c.addRule(path, rule{level: closed})
	case isAlwaysLocked(name), inPolicyFolder && policy.IsProtected(name) && !c.isOpened(name):
		c.addRule(path, rule{level: locked})
	}
	if byPolicy {
		c.matchBareNames(path, name, isDir)
	}
	if !isDir || name == gitName || c.strongest(path).level == closed && len(c.rules[path]) > 0 {
		return nil
	}

	entries, err := readFolder(path)
	if err != nil {
		return fmt.Errorf("tenter cannot look for names to lock and close: %w", err)
	}
	for _, entry := range entries {
		if entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		if err := c.searchBelow(filepath.Join(path, entry.Name()), entry.IsDir(), byPolicy); err != nil {
			return err
		}
	}
	return nil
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
		c.addRule(path, rule{level: bare.level, from: bare.from})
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

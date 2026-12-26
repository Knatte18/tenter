// links.go refuses the links an agent could have made to open something, and closes what links under exclude lead to.

package compile

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/safepath"
)

// usedLink is a link that a line opens something through.
type usedLink struct {
	link safepath.Link
	from source
}

// targetFate is what a line under exclude does with what a link leads to.
type targetFate int

const (
	// closedTarget is closed when it is open in the tent.
	closedTarget targetFate = iota
	// refusedTarget is left as it is, since it is a place of tenter's own.
	refusedTarget
	// outsideTarget is left as it is, since the policy itself does not open the folder it lies in.
	outsideTarget
	// shutTarget is left as it is, since it cannot be looked up. The last link on the way stands for it.
	shutTarget
)

// excludedLink is one or more links that lead a line under exclude to target.
type excludedLink struct {
	from   source
	text   string
	links  []safepath.Link
	target string
	fate   targetFate
}

// checkLinks refuses the links that decided lets an agent replace.
// They are those that a line opens something through, and those that have the place of a protected name.
func (c *compiler) checkLinks(decided decisions) error {
	for _, used := range c.usedLinks {
		folder := filepath.Dir(used.link.Path)
		if around, found := decided.nearest(folder); found && around.Kind == place.Write {
			return policy.Position(used.from.Position).Refuse("the path leads through the link " + used.link.Path +
				", which an agent could have made: " + openedText(around) + ". Name what the link leads to instead")
		}
	}
	for _, path := range c.linkedNames {
		if around, found := decided.nearest(filepath.Dir(path)); found && around.Kind == place.Write {
			return policy.Position(around.Decider).Refuse(path +
				" is a link, and tenter cannot lock or close a name that an agent can replace: remove the link")
		}
	}
	return nil
}

// openedText says which line opens the folder that opened decides for.
func openedText(opened decision) string {
	return positionText(opened.Decider) + " opens " + opened.Path + " for writing"
}

// matchLink closes what the link at path leads to for each bare name under exclude that covers the link.
// It also keeps a link that has the place of a protected name.
// inPolicyFolder is true when the policy itself opens the folder that the link lies in.
func (c *compiler) matchLink(path string, inPolicyFolder bool) error {
	name := filepath.Base(path)
	if isGuarded(name, inPolicyFolder) {
		c.list.ProtectedNames = append(c.list.ProtectedNames, path)
	}
	if name == recordsName || isGuarded(name, inPolicyFolder) && !c.isOpened(name) {
		c.linkedNames = append(c.linkedNames, path)
	}
	if !inPolicyFolder {
		return nil
	}
	for i := range c.names {
		bare := &c.names[i]
		if bare.level != closed || !matches(bare.pattern, name) {
			continue
		}
		found, err := safepath.LookUp(path)
		var shut *shutPathError
		if errors.As(behindLinks(err, found.Links), &shut) {
			bare.matched = true
			c.leaveShut(bare.from, bare.line.Text, shut.links)
			continue
		}
		if err != nil && !isDeadEnd(err) && !isOutOfReach(err) {
			return bare.line.Refuse("the link " + path + " cannot be looked up: " + err.Error())
		}
		if err == nil && found.Exists && bare.onlyFolder && !isFolder(found.Path) {
			continue
		}
		bare.matched = true
		if err != nil || !found.Exists {
			continue
		}
		excluded := excludedLink{from: bare.from, text: bare.line.Text, links: found.Links, target: found.Path}
		switch {
		case c.refusedPlace(found.Path) != "":
			excluded.fate = refusedTarget
		case !c.isClosedByLink(found.Path) && !c.isOpenedByPolicy(found.Path):
			excluded.fate = outsideTarget
		default:
			c.addFound(found.Path, rule{level: closed, from: bare.from, throughLink: true})
		}
		c.excludedLinks = append(c.excludedLinks, excluded)
	}
	return nil
}

// leaveShut records that the line under exclude with text leads through links to what cannot be looked up.
func (c *compiler) leaveShut(from source, text string, links []safepath.Link) {
	c.excludedLinks = append(c.excludedLinks,
		excludedLink{from: from, text: text, links: links, target: links[len(links)-1].Path, fate: shutTarget})
}

// isClosedByLink reports whether an earlier round of the search closed path through a link.
func (c *compiler) isClosedByLink(path string) bool {
	return slices.ContainsFunc(c.found[path], func(r rule) bool { return r.level == closed && r.throughLink })
}

// addLinkWarnings tells the user what the links under exclude closed in decided, and what they left as it is.
func (c *compiler) addLinkWarnings(decided decisions) {
	for _, excluded := range c.excludedLinks {
		var paths []string
		for _, link := range excluded.links {
			paths = append(paths, link.Path)
		}
		start := "exclude: " + excluded.text + " (" + positionText(excluded.from.Position) + ") leads through the link " +
			strings.Join(paths, " and the link ") + " to "
		around, isDecided := decided.nearest(excluded.target)
		switch {
		case excluded.fate == shutTarget:
			c.addWarning(start + "a place that cannot be looked up, which is left as it is")
		case excluded.fate == refusedTarget:
			c.addWarning(start + c.refusedPlace(excluded.target) + ", which tenter makes for every tent and leaves as it is")
		case excluded.fate == outsideTarget && isDecided && around.Kind.IsReadable():
			c.addWarning(start + excluded.target + ", which is left open, since the policy itself does not open it: " +
				"list its full path under exclude to close it")
		case excluded.fate == closedTarget && c.isClosedOnlyThroughLinks(decided, excluded.target):
			c.addWarning(start + excluded.target + ", which is closed only while the link is there: " +
				"list that path itself under exclude")
		}
	}
}

// isClosedOnlyThroughLinks reports whether path would be open in decided without the links under exclude.
func (c *compiler) isClosedOnlyThroughLinks(decided decisions, path string) bool {
	found, isDecided := decided[path]
	isClosed := isDecided && (found.Kind == place.ClosedFile || found.Kind == place.ClosedFolder)
	return isClosed && !found.isRedundant && !slices.ContainsFunc(c.rules[path], func(r rule) bool {
		return r.level == closed && !r.throughLink
	})
}

// addWarning adds a line about something that the user should look at, once.
func (c *compiler) addWarning(warning string) {
	if !slices.Contains(c.list.Warnings, warning) {
		c.list.Warnings = append(c.list.Warnings, warning)
	}
}

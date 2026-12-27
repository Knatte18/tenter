// lines.go turns the lines under write, read, sockets, exclude and scripts into rules for looked-up paths.

package compile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	gitName     = ".git"
	tenterName  = "_tenter"
	recordsName = ".tenter"
)

// The reasons why a line under a list of paths is skipped.
const (
	unusedReason     = "nothing that the line can cover exists"
	outOfReachReason = "the path lies in a folder of another user's that is closed to you, " +
		"so no program in the tent can open it either"
	socketReason = "it is a socket, which only a line under sockets opens, with the folder it lies in"
)

// levels holds what a line under each key does with its path.
var levels = map[string]level{
	"write": write, "read": read, "sockets": sockets, "exclude": closed, "scripts": readUnlessOpen,
}

// opensOnlyFolders reports whether a line under key opens no file by itself.
func opensOnlyFolders(key string) bool {
	return key == "scripts" || key == "sockets"
}

// hit is a path that a line covers.
type hit struct {
	safepath.Found
	// starred is the path that the first * of the line matched, and empty for a line without one.
	starred string
	// named is the path that the line led to before its last link was followed.
	named string
	// written is the path as the line names it, with no link followed and each * filled in.
	written string
	// shut is set for a path that cannot be looked up beyond its links, and then only shut says anything.
	shut *shutPathError
}

// shutPathError is the error of a path that cannot be looked up beyond its links, because of the user's own rights.
type shutPathError struct {
	links []safepath.Link
	err   error
}

// Error returns the message of the lookup that failed.
func (shut *shutPathError) Error() string { return shut.err.Error() }

// Unwrap returns the error of the lookup that failed.
func (shut *shutPathError) Unwrap() error { return shut.err }

// behindLinks marks err as a shutPathError when it is about rights that the user can change, met beyond links.
func behindLinks(err error, links []safepath.Link) error {
	if len(links) == 0 || !errors.Is(err, fs.ErrPermission) || isOutOfReach(err) {
		return err
	}
	return &shutPathError{links: links, err: err}
}

// addPathLine adds the rules of a line under write, read, sockets, exclude or scripts.
func (c *compiler) addPathLine(line policy.PathLine, inPolicy bool) error {
	path, err := line.Resolve(policy.Environment{Home: c.input.Home, Variable: c.input.Variable})
	if err != nil {
		return err
	}
	from := source{place.Position(line.Position), inPolicy}
	text := strings.ReplaceAll(path.Text, policy.FolderAsName, c.startName)
	if path.Form == policy.Bare {
		c.names = append(c.names,
			bareName{pattern: text, onlyFolder: path.Folder, level: levels[line.Key], line: line, from: from})
		return nil
	}
	start := "/"
	if path.Form == policy.Relative {
		start = c.input.ProjectFolder
	}
	hits, err := expand(hit{Found: safepath.Found{Path: start}, written: start}, namesOf(text))
	reason := unusedReason
	var shut *shutPathError
	switch {
	case isOutOfReach(err) && line.Key == "exclude":
		hits, reason = nil, outOfReachReason
	case isDeadEnd(err) && line.Key != "write":
		hits = nil
	case errors.As(err, &shut):
		hits = []hit{{shut: shut}}
	case err != nil:
		return line.Refuse("the path cannot be looked up: " + err.Error())
	case slices.ContainsFunc(hits, func(h hit) bool { return isSocketFor(line, h) }):
		reason = socketReason
	}
	if err == nil && line.Key != "exclude" && strings.Contains(text, "*") {
		if err := c.keepStarredLine(line, from, start, namesOf(text)); err != nil {
			return line.Refuse("the path cannot be looked up: " + err.Error())
		}
	}
	return c.addHits(line, path.Folder, from, hits, reason)
}

// addHits adds the rules of line for the paths it covers, and holds back those whose rule depends on folders to make.
// A line without a use for any path is recorded as skipped for unusedBecause.
// namesFolder is true when the line ends in a slash.
func (c *compiler) addHits(line policy.PathLine, namesFolder bool, from source, hits []hit, unusedBecause string) error {
	isUsed := false
	var missing []hit
	for _, h := range hits {
		if h.shut != nil {
			if line.Key != "exclude" {
				return line.Refuse("the path cannot be looked up: " + h.shut.Error())
			}
			c.leaveShut(from, line.Text, h.shut.links)
			isUsed = true
			continue
		}
		if refused := c.refusedPlace(h.Path); refused != "" {
			// An agent can make a link, and one that leads here must not stop every later tent.
			if line.Key != "exclude" || c.refusedPlace(h.written) != "" {
				return line.Refuse(refusedReason(h.Path, refused))
			}
			c.excludedLinks = append(c.excludedLinks,
				excludedLink{from: from, text: line.Text, links: h.Links, target: h.Path, fate: refusedTarget})
			isUsed = true
			continue
		}
		// Whether a missing path gets a rule is known only when every folder to make is.
		if !h.Exists && (line.Key == "read" || line.Key == "sockets" || line.Key == "exclude" && !namesFolder) {
			missing = append(missing, h)
			continue
		}
		covers, err := c.addHit(line, namesFolder, from, h)
		if err != nil {
			return err
		}
		isUsed = isUsed || covers
	}
	if len(missing) > 0 {
		c.held = append(c.held, heldLine{line: line, from: from, missing: missing, isUsed: isUsed})
	} else if !isUsed {
		c.skip(from, line.Key, line.Text, unusedBecause)
	}
	return nil
}

// keepStarredLine records line, whose names lead from the folder start and hold a *.
// For a line under write, the folder that the names before the first * lead to counts as written, whatever the * matches.
func (c *compiler) keepStarredLine(line policy.PathLine, from source, start string, names []string) error {
	first := slices.IndexFunc(names, func(name string) bool { return strings.Contains(name, "*") })
	folder, err := safepath.LookUp(filepath.Join(append([]string{start}, names[:first]...)...))
	if err != nil {
		return err
	}
	c.starredLines = append(c.starredLines, starredLine{from: from, folder: folder.Path,
		names: namesOf(filepath.Join(names[first:]...)), onlyFolders: opensOnlyFolders(line.Key)})
	if line.Key == "write" {
		c.written = append(c.written, writtenPath{line: line, path: folder.Path})
	}
	return nil
}

// addHit adds the rule of line for one path it covers, and reports whether the line has a use for the path.
// namesFolder is true when the line ends in a slash.
func (c *compiler) addHit(line policy.PathLine, namesFolder bool, from source, h hit) (bool, error) {
	added := c.ruleFor(line, from, h)
	switch {
	case !h.Exists && line.Key == "exclude" && namesFolder:
		c.missing = append(c.missing, missingFolder{path: h.Path, line: line, rule: added})
		return true, nil
	case !h.Exists && (line.Key != "write" || h.starred != ""):
		c.missingHits = append(c.missingHits,
			missingHit{path: h.Path, from: from, onlyFolders: opensOnlyFolders(line.Key)})
		return false, nil
	case line.Key == "sockets" && h.starred == "" && !isFolder(h.Path):
		return false, line.Refuse(h.Path + " is no folder: sockets takes the folder that the sockets lie in")
	case opensOnlyFolders(line.Key) && !isFolder(h.Path), isSocketFor(line, h):
		return false, nil
	}
	if line.Key != "exclude" {
		usable, reason := c.guardOwnNames(h, &added)
		if reason != "" {
			return false, line.Refuse(reason)
		}
		if !usable {
			return false, nil
		}
		c.keepLinks(h, &added)
	}
	if line.Key == "scripts" {
		if strings.Contains(h.Path, ":") {
			return false, line.Refuse(h.Path + " has a : in its path, so it cannot stand in PATH")
		}
		c.scripts = append(c.scripts, h.Path)
	}
	if line.Key == "write" && h.starred == "" {
		c.written = append(c.written, writtenPath{line: line, path: h.Path})
	}
	if !h.Exists {
		c.makeFolder(h.Path, from)
	}
	c.addRule(h.Path, added)
	return true, nil
}

// isSocketFor reports whether h is a socket itself, and line one under write or read, which open none.
func isSocketFor(line policy.PathLine, h hit) bool {
	if line.Key != "write" && line.Key != "read" || !h.Exists {
		return false
	}
	info, err := os.Lstat(h.Path)
	return err == nil && info.Mode()&fs.ModeSocket != 0
}

// ruleFor returns the rule that line gives for h, and records the links that lead a line under exclude there.
func (c *compiler) ruleFor(line policy.PathLine, from source, h hit) rule {
	added := rule{level: levels[line.Key], from: from, starred: h.starred, named: h.named}
	if line.Key == "exclude" && len(h.Links) > 0 {
		added.throughLink = true
		c.excludedLinks = append(c.excludedLinks,
			excludedLink{from: from, text: line.Text, links: h.Links, target: h.Path, fate: closedTarget})
	}
	return added
}

// keepLinks puts the links that lead to h in the tent.
// Those of a line with a * stay with added, since a closed folder may yet drop the rule.
func (c *compiler) keepLinks(h hit, added *rule) {
	if h.starred == "" {
		c.addLinks(h.Links, added.from)
	} else {
		added.links = h.Links
	}
}

// guardOwnNames keeps a rule that opens a path from opening what tenter closes or locks wherever it lies.
// A path that a * matched is left out, or locked in added, and usable is false for one that is left out.
// Any other such path gives the reason to refuse the line.
func (c *compiler) guardOwnNames(h hit, added *rule) (usable bool, reason string) {
	names := namesOf(h.Path)
	if slices.Contains(names, recordsName) {
		if h.starred != "" {
			return false, ""
		}
		return false, h.Path + " lies in a " + recordsName + ", which is always closed"
	}
	if added.level != write || len(names) == 0 {
		return true, ""
	}
	if h.starred != "" {
		// A name before the first * is written out in the line, so those do not count, also when a link leads elsewhere.
		above := namesOf(filepath.Dir(h.starred))
		first := 0
		for first < len(above) && first < len(names) && above[first] == names[first] {
			first++
		}
		isHeldLocked := func(name string) bool {
			return isAlwaysLocked(name) || policy.IsProtected(name) && !c.isOpened(name)
		}
		if slices.ContainsFunc(names[first:], isHeldLocked) {
			added.level = locked
			return true, ""
		}
	}
	if first := slices.IndexFunc(names, isAlwaysLocked); first >= 0 {
		return false, h.Path + " lies in a " + names[first] + ", which nothing opens for writing"
	}
	return true, ""
}

// isAlwaysLocked reports whether name is one that no line opens for writing.
func isAlwaysLocked(name string) bool {
	return name == gitName || name == tenterName
}

// isOpened reports whether the policy opens the protected name for writing.
func (c *compiler) isOpened(name string) bool {
	return slices.ContainsFunc(c.input.Policy.Write, func(line policy.PathLine) bool {
		return strings.TrimRight(line.Text, "/") == name
	})
}

// expand returns every path that names lead to from the folder in start, where a * stands for a part of one name.
// Without a * there is always one, which may not exist.
// A * matches no link and no .git but as the last name.
func expand(start hit, names []string) ([]hit, error) {
	first := slices.IndexFunc(names, func(name string) bool { return strings.Contains(name, "*") })
	fixed := names
	if first >= 0 {
		fixed = names[:first]
	}
	named := filepath.Join(append([]string{start.Path}, fixed...)...)
	found, err := safepath.LookUp(named)
	if err != nil {
		return nil, behindLinks(err, slices.Concat(start.Links, found.Links))
	}
	reached := hit{Found: found, starred: start.starred, named: named}
	reached.written = filepath.Join(append([]string{start.written}, fixed...)...)
	reached.Links = slices.Concat(start.Links, found.Links)
	if first < 0 {
		return []hit{reached}, nil
	}
	if !found.Exists || !isFolder(found.Path) {
		return nil, nil
	}

	entries, err := readFolder(found.Path)
	if err != nil {
		return nil, behindLinks(err, reached.Links)
	}
	pattern, rest := names[first], names[first+1:]
	var hits []hit
	for _, entry := range entries {
		if !matches(pattern, entry.Name()) || len(rest) > 0 && (!entry.IsDir() || entry.Name() == gitName) {
			continue
		}
		next := reached
		next.Path = filepath.Join(found.Path, entry.Name())
		next.written = filepath.Join(reached.written, entry.Name())
		if next.starred == "" {
			next.starred = next.Path
		}
		below, err := expand(next, rest)
		var shut *shutPathError
		switch {
		case isDeadEnd(err) || isOutOfReach(err) || errors.Is(err, fs.ErrPermission) && !isOwn(next.Path):
			continue
		case errors.As(err, &shut):
			below = []hit{{shut: shut}}
		case err != nil:
			return nil, err
		}
		hits = append(hits, below...)
	}
	return hits, nil
}

// matches reports whether name fits pattern, where each * stands for any part of a name.
func matches(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	first, last := parts[0], parts[len(parts)-1]
	if len(name) < len(first)+len(last) || !strings.HasPrefix(name, first) || !strings.HasSuffix(name, last) {
		return false
	}
	middle := name[len(first) : len(name)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		_, after, found := strings.Cut(middle, part)
		if !found {
			return false
		}
		middle = after
	}
	return true
}

// readFolder returns what lies in folder.
// It returns nothing for a folder that is gone, and for one of another user's that is closed to this user:
// no program in a tent can open that one either.
func readFolder(folder string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) && !isOwn(folder) {
		return nil, nil
	}
	return entries, err
}

// isOwn reports whether path belongs to the user who runs tenter, who can then change its rights.
func isOwn(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	system, known := info.Sys().(*syscall.Stat_t)
	return known && int(system.Uid) == os.Geteuid()
}

// isFolder reports whether path is a folder.
func isFolder(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// isDeadEnd reports whether err means that a path leads nowhere.
func isDeadEnd(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) ||
		errors.Is(err, syscall.ENAMETOOLONG)
}

// isOutOfReach reports whether err means that a folder of another user's is closed to this user,
// so that no program in a tent can open what lies in it either.
func isOutOfReach(err error) bool {
	var failed *fs.PathError
	return errors.Is(err, fs.ErrPermission) && errors.As(err, &failed) && !isOwn(filepath.Dir(failed.Path))
}

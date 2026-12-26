// lines.go turns the lines under write, read, exclude and scripts into rules for looked-up paths.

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

// unusedReason is why a line under a list of paths is skipped.
const unusedReason = "nothing that the line can cover exists"

// levels holds what a line under each key does with its path.
var levels = map[string]level{"write": write, "read": read, "exclude": closed, "scripts": readUnlessOpen}

// hit is a path that a line covers.
type hit struct {
	safepath.Found
	// starred is the path that the first * of the line matched, and empty for a line without one.
	starred string
	// named is the path that the line led to before its last link was followed.
	named string
}

// addPathLine adds the rules of a line under write, read, exclude or scripts.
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
	hits, err := expand(hit{Found: safepath.Found{Path: start}}, namesOf(text))
	if isDeadEnd(err) && line.Key != "write" {
		hits = nil
	} else if err != nil {
		return line.Refuse("the path cannot be looked up: " + err.Error())
	}

	isUsed := false
	var missing []hit
	for _, h := range hits {
		// Whether a missing path gets a rule is known only when every folder to make is.
		if !h.Exists && (line.Key == "read" || line.Key == "exclude" && !path.Folder) {
			missing = append(missing, h)
			continue
		}
		covers, err := c.addHit(line, path.Folder, from, h)
		if err != nil {
			return err
		}
		isUsed = isUsed || covers
	}
	if len(missing) > 0 {
		c.held = append(c.held, heldLine{line: line, from: from, missing: missing, isUsed: isUsed})
	} else if !isUsed {
		c.skip(from, line.Key, line.Text, unusedReason)
	}
	return nil
}

// addHit adds the rule of line for one path it covers, and reports whether the line has a use for the path.
// namesFolder is true when the line ends in a slash.
func (c *compiler) addHit(line policy.PathLine, namesFolder bool, from source, h hit) (bool, error) {
	added := rule{level: levels[line.Key], from: from, starred: h.starred, named: h.named}
	switch {
	case !h.Exists && line.Key == "exclude" && namesFolder:
		c.missing = append(c.missing, missingFolder{path: h.Path, line: line, from: from})
		return true, nil
	case !h.Exists && (line.Key != "write" || h.starred != ""):
		return false, nil
	case line.Key == "scripts" && !isFolder(h.Path):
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
	if !h.Exists {
		c.makeFolder(h.Path, from)
	}
	c.addRule(h.Path, added)
	return true, nil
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
	if slices.Contains(names, tenterName) {
		return false, h.Path + " lies in a " + tenterName + ", which nothing opens for writing"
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
		return nil, err
	}
	reached := hit{Found: found, starred: start.starred, named: named}
	reached.Links = slices.Concat(start.Links, found.Links)
	if first < 0 {
		return []hit{reached}, nil
	}
	if !found.Exists || !isFolder(found.Path) {
		return nil, nil
	}

	entries, err := readFolder(found.Path)
	if err != nil {
		return nil, err
	}
	pattern, rest := names[first], names[first+1:]
	var hits []hit
	for _, entry := range entries {
		if !matches(pattern, entry.Name()) || len(rest) > 0 && (!entry.IsDir() || entry.Name() == gitName) {
			continue
		}
		next := reached
		next.Path = filepath.Join(found.Path, entry.Name())
		if next.starred == "" {
			next.starred = next.Path
		}
		below, err := expand(next, rest)
		if isDeadEnd(err) || errors.Is(err, fs.ErrPermission) && !isOwn(next.Path) {
			continue
		} else if err != nil {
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
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP)
}

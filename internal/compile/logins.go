// logins.go looks up the login files, and refuses every line that would let the tent reach one.
// It also gathers the entries with a login as they are written.

package compile

import (
	"errors"
	"fmt"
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

// Logins returns each entry with a login in the policy and the packs, as it is written, with the variables of its file.
// The order of what a list or a map holds makes no two entries differ.
func Logins(project policy.Policy, packs []Pack) place.WrittenLogins {
	logins := writtenLogins(project.Lines)
	for _, pack := range packs {
		logins = append(logins, writtenLogins(pack.Lines)...)
	}
	return logins
}

// writtenLogins returns the entries with a login that one file holds.
func writtenLogins(lines policy.Lines) place.WrittenLogins {
	var environment []string
	for _, variable := range lines.Env {
		text := variable.Name
		if variable.HasValue {
			text += "=" + variable.Value
		}
		environment = append(environment, text)
	}
	slices.Sort(environment)
	var logins place.WrittenLogins
	for _, entry := range lines.Entries {
		if entry.Login != nil {
			logins = append(logins, place.WrittenLogin{File: entry.File, Address: fmt.Sprintf("%s:%d", entry.Host, entry.Port),
				Rules: writtenRules(entry), Environment: environment})
		}
	}
	return logins
}

// writtenRules returns what an entry with a login says beside its address, one text for each part.
func writtenRules(entry policy.Entry) []string {
	rules := []string{"via: " + entry.Variable}
	if entry.Trust != "" {
		rules = []string{"trust: " + entry.Trust}
	}
	var allowed, added []string
	for _, request := range entry.Allow {
		allowed = append(allowed, "allow: "+request.Method+" "+request.Path)
	}
	for _, header := range entry.Login.Adds {
		added = append(added, "adds: "+header.Name+" from "+strings.Join(header.Field, "."))
	}
	slices.Sort(allowed)
	slices.Sort(added)
	rules = append(rules, slices.Compact(allowed)...)
	rules = append(rules, "file: "+entry.Login.File.Text, "key: "+strings.Join(entry.Login.Key, "."), "header: "+entry.Login.Header)
	rules = append(rules, added...)
	if entry.Login.Expires != nil {
		rules = append(rules, "expires: "+strings.Join(entry.Login.Expires, "."))
	}
	if entry.Login.Renew != nil {
		rules = append(rules, "renew: "+strings.Join(entry.Login.Renew, " "))
	}
	return rules
}

// loginFile is the file of a login that a line names.
type loginFile struct {
	line policy.PathLine
	// path is looked up, and the file need not exist.
	path string
}

// missingHit is a missing path that a line would open, and that has no rule.
type missingHit struct {
	path string
	from source
	// onlyFolders is true for a line that opens no file.
	onlyFolders bool
}

// starredLine is a line with a * that opens what it matches.
type starredLine struct {
	from source
	// folder is the looked-up path of the folder before the first name with a *.
	folder string
	// names are the names of the line from that one on.
	names []string
	// onlyFolders is true for a line that opens no file.
	onlyFolders bool
}

// opened returns the path that the line would open to reach the file at path, which is the file or a folder above it.
// It reports false for a file that the line does not reach.
func (line starredLine) opened(path string) (string, bool) {
	if path == line.folder || !place.Covers(line.folder, path) {
		return "", false
	}
	below := namesOf(strings.TrimPrefix(path, line.folder))
	count := len(line.names)
	if len(below) < count || line.onlyFolders && len(below) == count {
		return "", false
	}
	for i, pattern := range line.names {
		// A * matches no .git but as the last name.
		isPassedOver := below[i] == gitName && i < count-1 && strings.Contains(pattern, "*")
		if isPassedOver || !matches(pattern, below[i]) {
			return "", false
		}
	}
	return filepath.Join(append([]string{line.folder}, below[:count]...)...), true
}

// addLogin returns the looked-up path of the file that holds the login of entry, and tells the user when it is missing.
// It refuses anything but an ordinary file of the user's with one name.
func (c *compiler) addLogin(entry policy.Entry, inPolicy bool) (string, error) {
	line := entry.Login.File
	resolved, err := line.Resolve(policy.Environment{Home: c.input.Home, Variable: c.input.Variable})
	if err != nil {
		return "", err
	}
	written := strings.ReplaceAll(resolved.Text, policy.FolderAsName, c.startName)
	if resolved.Form == policy.Relative {
		written = filepath.Join(c.input.ProjectFolder, written)
	}
	folder, err := safepath.LookUp(filepath.Dir(written))
	if err != nil {
		return "", line.Refuse("the login file cannot be looked up: " + err.Error())
	}
	from := source{place.Position(line.Position), inPolicy}
	for _, link := range folder.Links {
		c.usedLinks = append(c.usedLinks, usedLink{link: link, from: from})
	}
	path := filepath.Join(folder.Path, filepath.Base(written))
	c.logins = append(c.logins, loginFile{line: line, path: path})

	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		c.addWarning("the login file " + path + " is missing, so requests to " + entry.Host +
			" are refused until you have logged in outside the tents")
		return path, nil
	} else if err != nil {
		return "", line.Refuse("the login file cannot be looked up: " + err.Error())
	}
	system, isKnown := info.Sys().(*syscall.Stat_t)
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		return "", line.Refuse("the login file " + path + " is a link: name the file it leads to")
	case !info.Mode().IsRegular() || !isKnown || int(system.Uid) != os.Geteuid():
		return "", line.Refuse("the login file " + path + " is not an ordinary file of yours")
	case system.Nlink > 1:
		return "", line.Refuse("the login file " + path +
			" has a second name, by which an agent could read it: remove that name")
	}
	return path, nil
}

// checkLogins refuses a rule or a line that opens a login file or a folder above it, also when the file is missing.
// A second rule or line that closes it again does not help.
func (c *compiler) checkLogins() error {
	for _, login := range c.logins {
		for _, path := range mapKeys(c.rules) {
			if !place.Covers(path, login.path) {
				continue
			}
			for _, r := range c.rules[path] {
				if r.level != closed && r.level != putIn {
					return login.refuseOpened(r.from.Position, path)
				}
			}
		}
		for _, held := range c.held {
			for _, h := range held.missing {
				if held.line.Key != "exclude" && place.Covers(h.Path, login.path) {
					return login.refuseOpened(held.from.Position, h.Path)
				}
			}
		}
		for _, h := range c.missingHits {
			if place.Covers(h.path, login.path) && !(h.onlyFolders && h.path == login.path) {
				return login.refuseOpened(h.from.Position, h.path)
			}
		}
		for _, line := range c.starredLines {
			if path, reaches := line.opened(login.path); reaches {
				return login.refuseOpened(line.from.Position, path)
			}
		}
	}
	return nil
}

// refuseOpened refuses the line at opener, which opens path. It names the line of the login for a rule of tenter's own.
func (login loginFile) refuseOpened(opener place.Position, path string) error {
	if opener == (place.Position{}) {
		return login.line.Refuse("the login file " + login.path + " lies in " + path + ", which tenter opens in the tent")
	}
	return refuseAt(opener, "the line opens "+path+", and with it the login file "+login.path+" ("+
		positionText(place.Position(login.line.Position))+"), which no tent may hold, also when another line closes it")
}

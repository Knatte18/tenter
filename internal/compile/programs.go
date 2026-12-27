// programs.go finds the listed programs and the folders of PATH in the tent.
// It also checks where the programs lie that tenter itself starts.

package compile

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/safepath"
)

// commandsKey is the key that programs are listed under.
const commandsKey = "commands"

// SystemLinks holds the links that every tent has, whatever the policy opens.
var SystemLinks = []string{"/bin", "/sbin", "/lib", "/lib64"}

// foundProgram is a listed program that is on the machine.
type foundProgram struct {
	from source
	// path is where the name was found, before any link is followed.
	path string
	// file is the looked-up path.
	file string
}

// Absence says why a program is not found in a tent.
type Absence int

// The reasons why a program is not found.
const (
	// Unknown is a program that is neither listed nor on the machine.
	Unknown Absence = iota
	// NotListed is a program that is on the machine, and that no line lists.
	NotListed
	// ListedButMissing is a program that a line lists, and that the tent does not hold.
	// The skipped lines of the list say why.
	ListedButMissing
)

// WhyAbsent returns why the program name is not found in the tent of list.
// outsidePath is the value of PATH outside, and name holds no slash.
func WhyAbsent(list place.List, name, outsidePath string) Absence {
	isSkipped := slices.ContainsFunc(list.Skipped, func(skipped place.Skipped) bool {
		return skipped.Key == commandsKey && skipped.Text == name
	})
	if isSkipped {
		return ListedButMissing
	}
	if _, _, found := safepath.FindProgram(safepath.FullFolders(outsidePath), name); found {
		return NotListed
	}
	return Unknown
}

// sortOutsidePath puts the folders of PATH that a line under exclude covers after the others.
// Those with scripts come last.
// The rules of every line that names a path must be known.
func (c *compiler) sortOutsidePath() {
	var others, excluded, withScripts []string
	for _, folder := range c.outsidePath {
		found, err := safepath.LookUp(folder)
		switch {
		case err == nil && slices.Contains(c.scripts, found.Path):
			withScripts = append(withScripts, folder)
		case err == nil && c.isExcluded(found):
			excluded = append(excluded, folder)
		default:
			others = append(others, folder)
		}
	}
	c.outsidePath = slices.Concat(others, excluded, withScripts)
}

// isExcluded reports whether a line under exclude closes the looked-up folder or a folder around it.
// The line may cover it by its path, its name or a link that leads to it.
func (c *compiler) isExcluded(folder safepath.Found) bool {
	for path := folder.Path; path != "/"; path = filepath.Dir(path) {
		isNamed := slices.ContainsFunc(c.rules[path], func(r rule) bool {
			// A rule of tenter's own has no position.
			return r.level == closed && r.from.Position != place.Position{}
		})
		if isNamed || c.hasClosedBareName(filepath.Base(path)) && c.isOpenedByPolicy(path) {
			return true
		}
	}
	return slices.ContainsFunc(folder.Links, func(link safepath.Link) bool {
		if !c.hasClosedBareName(filepath.Base(link.Path)) || !c.isOpenedByPolicy(filepath.Dir(link.Path)) {
			return false
		}
		target, err := safepath.LookUp(link.Path)
		return err == nil && place.Covers(target.Path, folder.Path) && c.isOpenedByPolicy(target.Path)
	})
}

// hasClosedBareName reports whether a bare name under exclude covers name.
func (c *compiler) hasClosedBareName(name string) bool {
	return slices.ContainsFunc(c.names, func(bare bareName) bool {
		return bare.level == closed && matches(bare.pattern, name)
	})
}

// addCommands adds the listed programs. The rules of every line that names a path must be known.
// A script never takes the place of a listed program of the same name.
func (c *compiler) addCommands() error {
	c.sortOutsidePath()
	for _, name := range c.input.Policy.Commands {
		if err := c.addCommand(name, true); err != nil {
			return err
		}
	}
	for _, pack := range c.input.Packs {
		for _, name := range pack.Commands {
			if err := c.addCommand(name, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// addCommand adds the rule for a listed program, and the links that lead to it.
func (c *compiler) addCommand(name policy.Name, inPolicy bool) error {
	from := source{place.Position(name.Position), inPolicy}
	if _, known := c.programs[name.Text]; known {
		return nil
	}
	path, found, exists := safepath.FindProgram(c.outsidePath, name.Text)
	if !exists {
		c.skip(from, commandsKey, name.Text, "no folder in PATH has this program")
		return nil
	}
	if refused := c.refusedPlace(found.Path); refused != "" {
		return name.Refuse(refusedReason(found.Path, refused))
	}
	// A program counts as opened by a pack, since a bare name reaches only what lies in the folders the policy opens.
	added := rule{level: readUnlessOpen, from: source{Position: from.Position}}
	if _, reason := c.guardOwnNames(hit{Found: found}, &added); reason != "" {
		return name.Refuse(reason)
	}
	c.addRule(found.Path, added)
	c.addLinks(found.Links, from)
	c.programs[name.Text] = foundProgram{from: from, path: path, file: found.Path}
	return nil
}

// settlePrograms fills in the programs and the PATH of the tent from the places of the list.
func (c *compiler) settlePrograms() {
	var folders []string
	for _, name := range mapKeys(c.programs) {
		program := c.programs[name]
		if decider, found := c.list.Decide(program.file); !found || !decider.Kind.IsReadable() {
			c.skip(program.from, commandsKey, name, program.file+" is closed")
			continue
		}
		c.list.Programs = append(c.list.Programs, place.Program{Name: name, Path: program.path})
		folders = append(folders, filepath.Dir(program.path))
	}

	var withPrograms, others []string
	for _, folder := range c.outsidePath {
		found, err := safepath.LookUp(folder)
		switch {
		case err != nil || slices.Contains(c.scripts, found.Path):
		case slices.Contains(folders, folder):
			withPrograms = append(withPrograms, folder)
		case c.isInTent(found):
			others = append(others, folder)
		}
	}
	for _, folder := range slices.Concat(withPrograms, others, c.scripts) {
		if !slices.Contains(c.list.SearchPath, folder) {
			c.list.SearchPath = append(c.list.SearchPath, folder)
		}
	}
}

// isInTent reports whether the tent of the list has the folder found, and every link that leads to it.
func (c *compiler) isInTent(found safepath.Found) bool {
	if !found.Exists {
		return false
	}
	for _, link := range found.Links {
		if !c.list.HasLink(link.Path) && !slices.Contains(SystemLinks, link.Path) {
			return false
		}
	}
	decider, isDecided := c.list.Decide(found.Path)
	return isDecided && decider.Kind.IsReadable() || c.list.HasOpenPlaceBelow(found.Path)
}

// checkRenewals refuses a renew line whose program an agent in the tent of the list could replace.
// It warns about one whose program cannot be started, since the login is then not renewed.
func (c *compiler) checkRenewals() error {
	for _, entry := range c.list.Entries {
		if entry.Login == nil || entry.Login.Renew == nil {
			continue
		}
		_, err := login.CheckProgram(entry.Login.Renew, c.list.OutsidePath, []login.Writer{{List: c.list}})
		var open *login.OpenProgramError
		if errors.As(err, &open) {
			return policy.Position(open.Opened.Decider).Refuse(open.Error())
		} else if err != nil {
			c.addWarning(fmt.Sprintf("the login for %s is not renewed (%s): %v", entry.Host, positionText(entry.Decider), err))
		}
	}
	return nil
}

// checkOwnPrograms refuses a program of tenter's own that lies where decided lets an agent write,
// or that is found through a link there.
func (c *compiler) checkOwnPrograms(decided decisions) error {
	for _, program := range c.input.OwnPrograms {
		found, err := safepath.LookUp(program)
		if err != nil {
			return err
		}
		ways := []string{found.Path}
		for _, link := range found.Links {
			ways = append(ways, link.Path)
		}
		for _, way := range ways {
			if around, covered := decided.nearest(way); covered && around.Kind == place.Write {
				return policy.Position(around.Decider).Refuse(fmt.Sprintf(
					"the line opens %s for writing, and an agent could then replace %s, which tenter itself starts",
					around.Path, program))
			}
		}
	}
	return nil
}

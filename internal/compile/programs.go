// programs.go finds the listed programs and the folders of PATH in the tent.
// It also checks where the programs lie that tenter itself starts.

package compile

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/safepath"
)

// commandsKey is the key that programs are listed under.
const commandsKey = "commands"

// executable is the right to start a file, as the access call takes it.
const executable = 1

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
	if _, _, found := findProgram(fullFolders(outsidePath), name); found {
		return NotListed
	}
	return Unknown
}

// addCommands adds the listed programs. The folders with scripts must be known.
// A script never takes the place of a listed program of the same name.
func (c *compiler) addCommands() error {
	var others, withScripts []string
	for _, folder := range c.outsidePath {
		if found, err := safepath.LookUp(folder); err == nil && slices.Contains(c.scripts, found.Path) {
			withScripts = append(withScripts, folder)
		} else {
			others = append(others, folder)
		}
	}
	c.outsidePath = slices.Concat(others, withScripts)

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
	path, found, exists := findProgram(c.outsidePath, name.Text)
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

// findProgram returns the first program called name in folders, and what its path leads to.
func findProgram(folders []string, name string) (path string, found safepath.Found, exists bool) {
	for _, folder := range folders {
		path := filepath.Join(folder, name)
		found, err := safepath.LookUp(path)
		if err != nil || !found.Exists {
			continue
		}
		info, err := os.Lstat(found.Path)
		if err == nil && info.Mode().IsRegular() && syscall.Access(found.Path, executable) == nil {
			return path, found, true
		}
	}
	return "", safepath.Found{}, false
}

// fullFolders returns the folders in a value of PATH, each once, without the relative and the empty ones.
func fullFolders(value string) []string {
	var folders []string
	for _, folder := range filepath.SplitList(value) {
		if folder = filepath.Clean(folder); filepath.IsAbs(folder) && !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	return folders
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

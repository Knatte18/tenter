// putin.go turns the lines under files into places that hold a ready-made file.

package compile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/repo"
	"github.com/Knatte18/tenter/internal/safepath"
)

// repositoryWord is the word in a ready-made file that stands for the top folder of the repository.
const repositoryWord = "${repository}"

// viaWord matches the word in a ready-made file that stands for the address a variable under via gets.
// It captures the name of the variable.
var viaWord = regexp.MustCompile(regexp.QuoteMeta(policy.ViaStart) + `([^}]*)\}`)

// addFiles adds the ready-made files that the policy and the packs put in the tent.
// All other rules must be known, but for the missing folders under exclude.
func (c *compiler) addFiles() error {
	decided, err := c.decide()
	if err != nil {
		return err
	}
	readIn := func(folder string) readReadyMade {
		return func(name string, from source) ([]byte, error) { return c.readyMade(filepath.Join(folder, name), from) }
	}
	for _, file := range c.input.Policy.Files {
		if err := c.addFile(file, readIn(filepath.Join(c.input.TenterFolder, "files")), true, decided); err != nil {
			return err
		}
	}
	for _, pack := range c.input.Packs {
		read := readIn(filepath.Join(c.input.TenterFolder, "packs", pack.Name))
		if pack.Uncopied != nil {
			read = func(name string, _ source) ([]byte, error) { return fs.ReadFile(pack.Uncopied, name) }
		}
		for _, file := range pack.Files {
			if err := c.addFile(file, read, false, decided); err != nil {
				return err
			}
		}
	}
	return nil
}

// readReadyMade returns the content of the ready-made file called name, for the line that from is.
type readReadyMade func(name string, from source) ([]byte, error)

// addFile adds one ready-made file, whose content read gives.
func (c *compiler) addFile(file policy.PutInFile, read readReadyMade, inPolicy bool, decided decisions) error {
	line := file.Place
	from := source{place.Position(line.Position), inPolicy}
	path, err := line.Resolve(policy.Environment{Home: c.input.Home, Variable: c.input.Variable})
	if err != nil {
		return err
	}
	written := strings.ReplaceAll(path.Text, policy.FolderAsName, c.startName)
	if path.Form == policy.Relative {
		written = filepath.Join(c.input.ProjectFolder, written)
	}
	found, err := safepath.LookUp(written)
	if err != nil {
		return line.Refuse("the path cannot be looked up: " + err.Error())
	}
	if reason := c.whyNoFileAt(found, decided); reason != "" {
		return line.Refuse(reason)
	}
	content, err := read(file.Source, from)
	if err != nil {
		return line.Refuse("the ready-made file cannot be read: " + err.Error())
	}
	if content, err = c.fillIn(content); err != nil {
		return line.Refuse("the ready-made file " + file.Source + " holds " + err.Error())
	}
	// The links of an equal second line count too.
	c.addLinks(found.Links, from)
	if earlier := c.strongest(found.Path); earlier.level == putIn {
		if !bytes.Equal(earlier.content, content) {
			return line.Refuse(positionText(earlier.from.Position) + " puts another file in as " + found.Path)
		}
		return nil
	}
	c.addRule(found.Path, rule{level: putIn, from: from, content: content})
	return nil
}

// whyNoFileAt returns the reason why no file can be put in at found, and nothing when one can.
func (c *compiler) whyNoFileAt(found safepath.Found, decided decisions) string {
	if refused := c.refusedPlace(found.Path); refused != "" {
		return refusedReason(found.Path, refused)
	}
	for _, name := range namesOf(found.Path) {
		if name == tenterName || name == recordsName {
			return found.Path + " lies in a " + name + ", where no file can be put in"
		}
	}
	for folder := filepath.Dir(found.Path); folder != "/"; folder = filepath.Dir(folder) {
		if above := c.strongest(folder); above.level == putIn {
			return positionText(above.from.Position) + " puts a file in as " + folder + ", so nothing can lie in it"
		}
	}
	isAtOrBelow := func(folder place.Folder) bool { return place.Covers(found.Path, folder.Path) }
	if at := slices.IndexFunc(c.foldersToMake, isAtOrBelow); at >= 0 {
		return positionText(c.foldersToMake[at].Decider) + " makes a folder at " + c.foldersToMake[at].Path +
			", so " + found.Path + " cannot be a file"
	}
	info, err := os.Lstat(found.Path)
	if err == nil && !info.Mode().IsRegular() {
		return found.Path + " is not an ordinary file outside, so no file can take its place"
	}
	isBelow := func(path string) bool { return path != found.Path && place.Covers(found.Path, path) }
	if slices.ContainsFunc(mapKeys(c.rules), isBelow) {
		return "another line opens or closes something in " + found.Path + ", so it cannot be a file"
	}
	around, isCovered := decided.nearest(filepath.Dir(found.Path))
	if !found.Exists && isCovered && around.Kind.IsReadable() {
		return "there is no file " + found.Path + " outside, and " + positionText(around.Decider) +
			" opens the folder it would lie in, so the copy would leave an empty file there: make the file first"
	}
	return ""
}

// fillIn returns content with its words filled in. The error says which word the tent has nothing for.
func (c *compiler) fillIn(content []byte) ([]byte, error) {
	var words []string
	if bytes.Contains(content, []byte(repositoryWord)) {
		words = append(words, repositoryWord, repo.TopFolder(c.input.StartFolder))
	}
	if bytes.Contains(content, []byte(policy.FalseKeyWord)) {
		if !slices.ContainsFunc(c.list.Entries, func(entry place.Entry) bool { return entry.Login != nil }) {
			return nil, errors.New(policy.FalseKeyWord + ", and no address in this tent has a login")
		}
		words = append(words, policy.FalseKeyWord, c.input.FalseKey)
	}
	for _, found := range viaWord.FindAllSubmatch(content, -1) {
		word, name := string(found[0]), string(found[1])
		at := slices.IndexFunc(c.list.Entries, func(entry place.Entry) bool { return entry.Trust == "" && entry.Variable == name })
		if at < 0 {
			return nil, errors.New(word + ", and no address in this tent has that name under via")
		}
		words = append(words, word, c.list.Entries[at].LocalAddress())
	}
	if len(words) == 0 {
		return content, nil
	}
	return []byte(strings.NewReplacer(words...).Replace(string(content))), nil
}

// readyMade returns the content of the ready-made file at path, as it lies there.
func (c *compiler) readyMade(path string, from source) ([]byte, error) {
	found, err := safepath.LookUp(path)
	if err != nil {
		return nil, err
	}
	for _, link := range found.Links {
		c.usedLinks = append(c.usedLinks, usedLink{link: link, from: from})
	}
	if slices.ContainsFunc(c.logins, func(login loginFile) bool { return login.path == found.Path }) {
		return nil, errors.New("it is the login file " + found.Path + ", which no tent may hold")
	}
	// Opening a pipe would wait for a writer.
	if info, err := os.Lstat(found.Path); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, &fs.PathError{Op: "read", Path: found.Path, Err: fs.ErrInvalid}
	}
	content, err := os.ReadFile(found.Path)
	if err != nil {
		return nil, err
	}
	if c.input.Used != nil {
		c.input.Used(path, content)
	}
	return content, nil
}

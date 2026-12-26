// show.go holds tenter show, which prints the finished list of a tent started in the current folder.

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/safepath"
	"github.com/Knatte18/tenter/internal/tent"
)

// kindTexts says what a tent does with a place of each kind.
var kindTexts = map[place.Kind]string{
	place.Read:         "read",
	place.Write:        "read and change",
	place.ClosedFolder: "closed folder",
	place.ClosedFile:   "closed file",
	place.Locked:       "locked, read only",
	place.Link:         "link",
	place.PutIn:        "file put in",
}

// show prints the finished list, or what it says about the one path given.
func (p program) show(arguments []string) error {
	path, err := pathArgument("show", arguments)
	if err != nil {
		return err
	}
	if len(arguments) == 1 && slices.Contains(strings.Split(arguments[0], "/"), "..") {
		if path, err = fullPath(arguments[0]); err != nil {
			return err
		}
	}
	folder, found, err := p.currentCamp(": tenter up starts one")
	if err != nil {
		return err
	}
	// Without bwrap the list is the same, and tenter up says that it is missing.
	bwrap, _ := findBwrap()
	input, err := p.compileInput(folder, found, bwrap)
	if err != nil {
		return err
	}
	list, err := compile.Compile(input)
	if err != nil {
		return err
	}
	if err := tent.CheckOwnPlaces(list); err != nil {
		return err
	}
	if len(arguments) == 0 {
		return p.printList(list)
	}
	answer, err := explainPath(list, path)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(p.output, escape(answer))
	return err
}

// compileInput gathers what the finished list of a tent started in startFolder is made from.
// bwrap is the path that tents are made with, and may be empty when none is made.
// It changes nothing on the disk: a shipped pack that is not copied yet is read from tenter itself.
func (p program) compileInput(startFolder string, found camp.Camp, bwrap string) (compile.Input, error) {
	project, err := readPolicy(found.TenterFolder)
	if err != nil {
		return compile.Input{}, err
	}
	used, err := readPacks(project.Packs, found.TenterFolder)
	if err != nil {
		return compile.Input{}, err
	}
	home, err := homeFolder()
	if err != nil {
		return compile.Input{}, err
	}
	owner, err := userName(p.settings.UserNumber)
	if err != nil {
		return compile.Input{}, err
	}
	own, err := os.Executable()
	if err != nil {
		return compile.Input{}, err
	}
	ownPrograms := []string{own}
	if bwrap != "" {
		ownPrograms = append(ownPrograms, bwrap)
	}
	return compile.Input{
		Policy:        project,
		Packs:         used,
		ProjectFolder: found.Path,
		TenterFolder:  found.TenterFolder,
		RuntimeFolder: p.settings.RuntimeFolder,
		StartFolder:   startFolder,
		Home:          home,
		User:          owner,
		Variable:      os.LookupEnv,
		OwnPrograms:   ownPrograms,
	}, nil
}

// readPacks returns the default pack and those named, each once.
func readPacks(names []policy.Name, tenterFolder string) ([]compile.Pack, error) {
	var used []compile.Pack
	for _, name := range append([]policy.Name{{Text: defaultPack}}, names...) {
		if slices.ContainsFunc(used, func(pack compile.Pack) bool { return pack.Name == name.Text }) {
			continue
		}
		file := filepath.Join(tenterFolder, "packs", packs.FileName(name.Text))
		content, err := readOrdinaryFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			if !packs.IsShipped(name.Text) {
				return nil, refuseMissingPack(name, file)
			}
			content, err = packs.Shipped(name.Text)
		}
		if err != nil {
			return nil, err
		}
		lines, err := policy.ReadPack(file, content)
		if err != nil {
			return nil, err
		}
		used = append(used, compile.Pack{Name: name.Text, Lines: lines})
	}
	return used, nil
}

// printList prints all that the finished list holds.
func (p program) printList(list place.List) error {
	output := bufio.NewWriter(p.output)
	line := func(format string, arguments ...any) {
		fmt.Fprintln(output, escape(fmt.Sprintf(format, arguments...)))
	}

	line("%d places:", len(list.Places))
	for _, shown := range list.Places {
		text := shown.Path
		if shown.Kind == place.Link {
			text += " -> " + shown.Target
		}
		line("  %-17s  %s  (%s)", kindTexts[shown.Kind], text, deciderText(shown.Decider))
	}
	line("folders to make before the tent:")
	for _, folder := range list.FoldersToMake {
		line("  %s  (%s)", folder.Path, deciderText(folder.Decider))
	}
	line("skipped:")
	for _, skipped := range list.Skipped {
		line("  %s: %s  (%s): %s", skipped.Key, skipped.Text, deciderText(skipped.Position), skipped.Reason)
	}
	line("repositories:")
	for _, repository := range list.Repositories {
		folders := "git folder " + repository.GitFolder
		if repository.CommonFolder != repository.GitFolder {
			folders += ", common folder " + repository.CommonFolder
		}
		line("  %s  (%s)", repository.Folder, folders)
	}
	line("programs:")
	for _, listed := range list.Programs {
		line("  %s  %s", listed.Name, listed.Path)
	}
	line("notes:")
	for _, note := range list.Notes {
		line("  %s", note)
	}
	line("variables:")
	for _, variable := range list.Environment {
		line("  %s=%s", variable.Name, variable.Value)
	}
	line("folders of PATH:")
	for _, folder := range list.SearchPath {
		line("  %s", folder)
	}
	line("starts in:")
	line("  %s", list.StartFolder)
	return output.Flush()
}

// deciderText names the line at position, or tenter itself for a rule of its own.
func deciderText(position place.Position) string {
	if position == (place.Position{}) {
		return "tenter's own rule"
	}
	return fmt.Sprintf("%s:%d", position.File, position.Line)
}

// explainPath says in one line whether path is open in the tent of list, and what decides it.
func explainPath(list place.List, path string) (string, error) {
	found, err := safepath.LookUp(path)
	if err != nil {
		return "", err
	}
	name := path
	if found.Path != path {
		name += ", which leads to " + found.Path + ","
	}
	if !found.Exists {
		name += " does not exist, and"
	}
	for _, link := range found.Links {
		if list.HasLink(link.Path) || slices.Contains(compile.SystemLinks, link.Path) {
			continue
		}
		around, isDecided := list.Decide(link.Path)
		if isDecided && (around.Kind == place.ClosedFolder || around.Kind == place.ClosedFile) {
			return decidedAnswer(name, around), nil
		}
		return name + " is not in the tent: no line opens the link " + link.Path, nil
	}
	decider, isDecided := list.Decide(found.Path)
	switch {
	case isDecided:
		return decidedAnswer(name, decider), nil
	case list.HasOpenPlaceBelow(found.Path):
		return name + " is not open: no line opens it, but only something in it", nil
	}
	return name + " is not in the tent: no line opens it", nil
}

// decidedAnswer says in one line what the place decider does with the path called name.
func decidedAnswer(name string, decider place.Place) string {
	return fmt.Sprintf("%s is %s: %s decides, for %s",
		name, answerTexts[decider.Kind], deciderText(decider.Decider), decider.Path)
}

// answerTexts says what an agent can do with a path that a place of each kind decides for.
var answerTexts = map[place.Kind]string{
	place.Read:         "open for reading",
	place.Write:        "open for writing",
	place.ClosedFolder: "closed",
	place.ClosedFile:   "closed",
	place.Locked:       "open for reading and locked against changes",
	place.PutIn:        "a file that each tent has a copy of",
}

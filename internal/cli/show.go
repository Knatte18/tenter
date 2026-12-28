// show.go holds tenter show, which prints the finished list of a tent started in the current folder.

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/escape"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
	"github.com/Knatte18/tenter/internal/sockets"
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
	place.Sockets:      "read, and sockets",
}

// newShow returns the command tenter show.
func (p program) newShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show [path]",
		Short: "show all that a tent started here would open, or whether one path is open and why",
		Long: `Shows all that a tent started here would open, or whether one path is open and why.
It makes no tent and changes nothing.`,
		Example: `  tenter show
  tenter show .env`,
		Args: takeOnePath,
		RunE: func(_ *cobra.Command, arguments []string) error { return p.show(arguments) },
	}
}

// show prints the finished list, or what it says about the one path given.
func (p program) show(arguments []string) error {
	path, err := pathArgument(arguments)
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
	records, err := camp.ShareRecords(found.TenterFolder)
	if err == nil {
		defer records.Release()
		if hasMove, err := packs.HasMove(records.Folder); err != nil {
			return err
		} else if hasMove {
			return errors.New("the copying of a pack was cut off: run tenter up to finish it")
		}
	} else if !errors.Is(err, camp.ErrNoRecords) {
		return err
	}
	used, err := readSources(found.TenterFolder)
	if err != nil {
		return err
	}
	// Without bwrap the list is the same, and tenter up says that it is missing.
	started, _ := findStartedPrograms()
	input, err := p.compileInput(used, folder, found, started)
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
	covered, err := sockets.Covered(list)
	if err != nil {
		return err
	}
	if len(arguments) == 0 {
		if err := p.printPacks(used, found.TenterFolder); err != nil {
			return err
		}
		return p.printList(list, covered)
	}
	answer, err := explainPath(list, covered, path)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(p.output, escape.Text(answer))
	return err
}

// compileInput gathers what the finished list of a tent started in startFolder is made from.
// The path of bwrap in started may be empty when no tent is made.
// The ready-made files that the list puts in are added to the files of used when the list is made.
func (p program) compileInput(used *sources, startFolder string, found camp.Camp, started startedPrograms) (compile.Input, error) {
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
	for _, path := range []string{started.bwrap, started.git, p.settings.TentMaker.Path} {
		if path != "" {
			ownPrograms = append(ownPrograms, path)
		}
	}
	return compile.Input{
		Policy:        used.policy,
		Packs:         used.packs,
		ProjectFolder: found.Path,
		TenterFolder:  found.TenterFolder,
		RuntimeFolder: p.settings.RuntimeFolder,
		StartFolder:   startFolder,
		Home:          home,
		User:          owner,
		Variable:      os.LookupEnv,
		OwnPrograms:   ownPrograms,
		Used: func(path string, content []byte) {
			used.files[strings.TrimPrefix(path, found.TenterFolder+"/")] = content
		},
	}, nil
}

// printPacks prints the packs in use, and which of them are not as some version of tenter shipped them.
func (p program) printPacks(used *sources, tenterFolder string) error {
	text := "packs:\n"
	for _, pack := range used.packs {
		about := "as tenter shipped it"
		if slices.Contains(used.missing, pack.Name) {
			about = "not copied yet"
		} else if isUnchanged, err := packs.Shipped().IsUnchanged(pack.Name, filepath.Join(tenterFolder, packsName)); err != nil {
			return err
		} else if !isUnchanged {
			about = "not one that this tenter has shipped"
		}
		text += "  " + escape.Text(pack.Name+"  ("+about+")") + "\n"
	}
	_, err := io.WriteString(p.output, text)
	return err
}

// printList prints all that the finished list holds, and the sockets in covered, which a tent with the list would cover.
func (p program) printList(list place.List, covered []string) error {
	output := bufio.NewWriter(p.output)
	line := func(format string, arguments ...any) {
		fmt.Fprintln(output, escape.Text(fmt.Sprintf(format, arguments...)))
	}

	line("addresses with rules:")
	for _, entry := range loginsFirst(list.Entries) {
		way := "through " + entry.Variable
		if entry.Trust != "" {
			way = "with the certificates in " + entry.Trust
		}
		line("  %s:%d  %s  (%s)", entry.Host, entry.Port, way, deciderText(entry.Decider))
		if login := entry.Login; login != nil {
			line("    login: %s of %s, in the header %s", strings.Join(login.Key, "."), login.File, login.Header)
			for _, added := range login.Adds {
				line("    adds: %s of the same file, in the header %s", strings.Join(added.Field, "."), added.Name)
			}
			if login.Expires != nil {
				line("    expires: %s of the same file", strings.Join(login.Expires, "."))
			}
			if login.Renew != nil {
				line("    renew: %s", strings.Join(login.Renew, " "))
			}
		}
		for _, request := range entry.Allow {
			line("    allow: %s %s", request.Method, request.Path)
		}
	}
	line("open addresses:")
	if list.EveryAddress {
		line("  every address on the internet")
	}
	for _, open := range list.Network {
		line("  %s:%d  (%s)", open.Host, open.Port, deciderText(open.Decider))
	}
	line("%d places:", len(list.Places))
	for _, shown := range list.Places {
		text := shown.Path
		if shown.Kind == place.Link {
			text += " -> " + shown.Target
		}
		line("  %-17s  %s  (%s)", kindTexts[shown.Kind], text, deciderText(shown.Decider))
	}
	line("covered sockets:")
	for _, path := range covered {
		line("  %s  (%s)", path, opensSocket(list, path))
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
	line("warnings:")
	for _, warning := range list.Warnings {
		line("  %s", warning)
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

// loginsFirst returns entries with those that have a login first, and otherwise in the same order.
func loginsFirst(entries []place.Entry) []place.Entry {
	return slices.SortedStableFunc(slices.Values(entries), func(a, b place.Entry) int {
		switch {
		case a.Login != nil && b.Login == nil:
			return -1
		case a.Login == nil && b.Login != nil:
			return 1
		}
		return 0
	})
}

// deciderText names the line at position, or tenter itself for a rule of its own.
func deciderText(position place.Position) string {
	if position == (place.Position{}) {
		return "tenter's own rule"
	}
	return fmt.Sprintf("%s:%d", position.File, position.Line)
}

// opensSocket says which line would open the socket at path in the tent of list, or that no line would.
func opensSocket(list place.List, path string) string {
	folder := filepath.Dir(path)
	if isLockedFolder(list, folder) {
		return "no line that names its folder opens it, since tenter locks the folder"
	}
	return "sockets: [" + folder + "] would open it"
}

// isLockedFolder reports whether list locks folder by a protected name, or as the git folder that worktrees belong to.
func isLockedFolder(list place.List, folder string) bool {
	if around, _ := list.Decide(folder); around.Kind != place.Write && slices.Contains(list.ProtectedNames, folder) {
		return true
	}
	// A repository of its own, or a submodule, has its files checked out and is its own common folder.
	return slices.ContainsFunc(list.Repositories, func(one place.Repository) bool {
		return one.CommonFolder == folder && (one.GitFolder != folder || one.Folder == "")
	})
}

// explainPath says in one line whether path is open in the tent of list, and what decides it.
// covered holds the sockets that the tent covers.
func explainPath(list place.List, covered []string, path string) (string, error) {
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
	case slices.Contains(covered, found.Path):
		return name + " is a covered socket: " + opensSocket(list, found.Path), nil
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
	place.Sockets:      "open for reading, and so are its sockets for use",
}

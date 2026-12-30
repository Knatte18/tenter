// tent.go gathers what every tent is made with.

package cli

import (
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/gitsettings"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// policyName is the name of the policy in the _tenter folder.
const policyName = "policy.yaml"

// gitName is the name that git is listed and found by.
const gitName = "git"

// explanation is what an agent can read about its tent. It has room for the path of the policy.
//
//go:embed explanation.txt
var explanation string

// startedPrograms holds the full paths of the programs that tenter starts outside the tents.
type startedPrograms struct {
	bwrap string
	// git is empty when no folder in PATH has it.
	git string
	// maker is the program that makes the tents.
	maker string
	// proxy is the program that carries the network traffic of the tents.
	proxy string
}

// findStartedPrograms looks bwrap and git up in PATH, and looks for tenter's own programs where they must lie.
// When one of them other than git cannot be found, the others come beside the error.
func (p program) findStartedPrograms() (startedPrograms, error) {
	var found startedPrograms
	searchPath := safepath.FullFolders(os.Getenv("PATH"))
	found.git, _, _ = safepath.FindProgram(searchPath, gitName)
	var bwrapErr, makerErr, proxyErr error
	var hasBwrap bool
	if found.bwrap, _, hasBwrap = safepath.FindProgram(searchPath, "bwrap"); !hasBwrap {
		bwrapErr = errors.New("tenter makes tents with bwrap, and no folder in PATH has it: install the package bubblewrap")
	}
	found.maker, makerErr = p.findMaker()
	found.proxy, proxyErr = findOwnProgram(p.settings.Proxy, "carries the network traffic of tents")
	return found, cmp.Or(bwrapErr, makerErr, proxyErr)
}

// findMaker returns the full path of the program that makes the tents, when it lies where it must.
func (p program) findMaker() (string, error) {
	return findOwnProgram(p.settings.TentMaker, "makes tents")
}

// findOwnProgram returns path when a program of tenter's own lies there. does says what tenter does with it.
func findOwnProgram(path, does string) (string, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("tenter %s with %s, and there is no such file: install it from the same version as tenter", does, path)
	} else if err != nil {
		return "", err
	}
	return path, nil
}

// tentFrom returns the list that a tent with the finished list given is made from, but for its program and its way out.
// started must hold the paths that the finished list was checked with.
func (p program) tentFrom(finished place.List, started startedPrograms, found camp.Camp) (handover.List, error) {
	home, err := homeFolder()
	if err != nil {
		return handover.List{}, err
	}
	name, err := userName(p.settings.UserNumber)
	if err != nil {
		return handover.List{}, err
	}
	list := handover.List{
		Kind:        handover.Tent,
		Finished:    finished,
		Bwrap:       started.bwrap,
		User:        handover.User{Name: name, Number: p.settings.UserNumber, Group: os.Getgid(), Home: home},
		Explanation: fmt.Sprintf(explanation, filepath.Join(found.TenterFolder, policyName)),
	}
	if listed := pathOf(gitName, finished); listed != "" {
		file, err := safepath.LookUp(listed)
		if err != nil {
			return handover.List{}, err
		}
		list.Git, list.GitSettings = file.Path, p.gitConfig(started.git, home, finished)
	}
	return list, nil
}

// gitConfig returns a git config file with the user's own name and address for commits.
// They are the ones that hold in the start folder of the finished list.
// It returns nothing when there are none.
// When not all can be read, it tells the user and returns those that can.
func (p program) gitConfig(git, home string, finished place.List) string {
	const longest = 5 * time.Second
	reader := gitsettings.Reader{Git: git, Home: home, Variable: os.LookupEnv, Limit: longest,
		Repository: repositoryAround(finished, finished.StartFolder)}
	settings, err := reader.Read(finished.StartFolder)
	if err != nil {
		p.warn("the tent's /etc/gitconfig may lack your name and address: %v", err)
	}
	return settings.Config()
}

// repositoryAround returns the innermost repository of the list that folder lies in, and an empty one when there is none.
// The path of folder must be looked up.
func repositoryAround(list place.List, folder string) place.Repository {
	var around place.Repository
	longest := ""
	for _, repository := range list.Repositories {
		// A bare repository has no checked-out files, so what lies in its git folder is in it.
		top := cmp.Or(repository.Folder, repository.GitFolder)
		if place.Covers(top, folder) && len(top) > len(longest) {
			around, longest = repository, top
		}
	}
	return around
}

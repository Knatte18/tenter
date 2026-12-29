// tent.go gathers what every tent is made with, and says what the user can do when one cannot be made.

package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/gitsettings"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// gitName is the name that git is listed and found by.
const gitName = "git"

// explanation is what an agent can read about its tent. It has room for the path of the policy.
const explanation = `You are in a tent: you see and reach only what a policy opens.

- "Permission denied", or a file or program that is missing: it may be closed on purpose. Do not look for a way round.
- "Read-only file system": you can read it, not change it.
- A socket of a program outside refuses you unless a line under sockets opens the folder it lies in.
- A .git that was here at the start is locked, but git add and git commit -m work, and name each file they leave out.
  What else changes it fails, such as git switch and stash. Ask for it to be run outside.
  Undo a change with git show HEAD:<file> > <file>, and use rm and mv, not git rm and git mv.
  In a repository you make yourself, all of git works.
- The network goes only through the proxy in HTTPS_PROXY and HTTP_PROXY.
  403: refused, and the answer says why. 503: try again, or do what the answer says.
- Logins here are false and work only here. 401 from the proxy: if the answer says so, someone must log in outside the tent.
- /tmp, and the home folder outside the opened folders, are gone when the tent ends.

The policy is %s. Read it to see what is open.
Need more? Say which line is missing and why.
Only someone outside can change the policy, and a change holds from the next tent.
`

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
	found.git, _, _ = safepath.FindProgram(safepath.FullFolders(os.Getenv("PATH")), gitName)
	bwrap, bwrapErr := exec.LookPath("bwrap")
	if bwrapErr == nil {
		found.bwrap = bwrap
	} else if errors.Is(bwrapErr, exec.ErrNotFound) {
		bwrapErr = errors.New("tenter makes tents with bwrap, and no folder in PATH has it: install the package bubblewrap")
	}
	var makerErr, proxyErr error
	found.maker, makerErr = p.findMaker()
	found.proxy, proxyErr = findOwnProgram(p.settings.Proxy, "carries the network traffic of tents")
	return found, cmp.Or(bwrapErr, makerErr, proxyErr)
}

// findMaker returns the full path of the program that makes the tents, when it lies where it must.
func (p program) findMaker() (string, error) {
	return findOwnProgram(p.settings.TentMaker.Path, "makes tents")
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

// tryTent makes a tent with nothing opened in it and ends it again, to see that this machine can make tents.
// When the lines in read give no tent, it tells the user and starts no program.
// started holds the paths that the list was checked with, and pathLine is the line that names the camp's folder.
func (p program) tryTent(read readList, started startedPrograms, found camp.Camp, pathLine place.Position) error {
	// The finished list is made only for its checks: no program may be started from where an agent can write.
	if read.Refused != nil {
		p.warn("tenter has not tried whether this machine can make tents, since this policy gives none here: %v",
			read.Refused.asError())
		return nil
	}
	// Such a line stops every program, but says nothing about where bwrap lies, so the machine is still tried.
	if err := place.CheckOwnPlaces(read.list); err != nil {
		p.warn("%v", err)
	}
	empty, err := p.tentFrom(place.List{StartFolder: found.Path}, started, found)
	if err != nil {
		return err
	}
	return p.explain(explainBwrap(p.tryWithMaker(empty)), pathLine)
}

// explainBwrap adds what is missing on the machine to an error from bwrap, when the error shows it.
func explainBwrap(err error) error {
	var failed *handover.BwrapError
	if !errors.As(err, &failed) {
		return err
	}
	says := func(text string) bool { return strings.Contains(failed.Said, text) }
	switch {
	case says("Unknown option"):
		return fmt.Errorf("%w: this bwrap lacks an option that version 0.10 and newer have, so install a newer one", err)
	case says("new namespace"), says("uid map"), says("RTM_NEWADDR"):
		return fmt.Errorf("%w: this machine does not let bwrap make tents without sudo, "+
			"and on Ubuntu 24.04 an administrator allows it by turning on Ubuntu's own profile for bwrap", err)
	}
	return err
}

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
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/filter"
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
}

// findStartedPrograms looks bwrap and git up in PATH, and looks for the program that makes the tents where it must lie.
// When bwrap or that program cannot be found, the others come beside the error.
func (p program) findStartedPrograms() (startedPrograms, error) {
	var found startedPrograms
	found.git, _, _ = safepath.FindProgram(safepath.FullFolders(os.Getenv("PATH")), gitName)
	bwrap, bwrapErr := exec.LookPath("bwrap")
	if bwrapErr == nil {
		found.bwrap = bwrap
	} else if errors.Is(bwrapErr, exec.ErrNotFound) {
		bwrapErr = errors.New("tenter makes tents with bwrap, and no folder in PATH has it: install the package bubblewrap")
	}
	maker, makerErr := p.findMaker()
	found.maker = maker
	return found, cmp.Or(bwrapErr, makerErr)
}

// findMaker returns the full path of the program that makes the tents, when it lies where it must.
func (p program) findMaker() (string, error) {
	maker := p.settings.TentMaker.Path
	_, err := os.Stat(maker)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("tenter makes tents with %s, and there is no such file: install it from the same version as tenter", maker)
	} else if err != nil {
		return "", err
	}
	return maker, nil
}

// tentInput returns what a tent with the places of list is made from, but for its program and its way out.
// started must hold the paths that the list was checked with.
func (p program) tentInput(list place.List, started startedPrograms, found camp.Camp) (handover.Input, error) {
	home, err := homeFolder()
	if err != nil {
		return handover.Input{}, err
	}
	name, err := userName(p.settings.UserNumber)
	if err != nil {
		return handover.Input{}, err
	}
	input := handover.Input{
		Bwrap:       started.bwrap,
		Filter:      filter.Bytes(),
		List:        list,
		SystemLinks: compile.SystemLinks,
		User:        handover.User{Name: name, Number: p.settings.UserNumber, Group: os.Getgid(), Home: home},
		Explanation: fmt.Sprintf(explanation, filepath.Join(found.TenterFolder, policyName)),
	}
	if listed := pathOf(gitName, list); listed != "" {
		file, err := safepath.LookUp(listed)
		if err != nil {
			return handover.Input{}, err
		}
		input.Git, input.GitConfig = file.Path, p.gitConfig(started.git, home, list.StartFolder)
	}
	return input, nil
}

// gitConfig returns the user's own name and address for commits in folder, in the form of a git config file.
// It returns nothing when there are none. When not all can be read, it tells the user and returns those that can.
func (p program) gitConfig(git, home, folder string) string {
	const longest = 5 * time.Second
	reader := gitsettings.Reader{Git: git, Home: home, Variable: os.LookupEnv, Limit: longest}
	settings, err := reader.Read(folder)
	if err != nil {
		p.warn("the tent's /etc/gitconfig may lack your name and address: %v", err)
	}
	return settings.Config()
}

// tryTent has the program in Rust check the camp's path.
// It then makes a tent with nothing opened in it and ends it again, to see that this machine can make tents.
// lock must be the one on .tenter, for one writer.
// When the policy and packs in used give no tent, it tells the user and starts no program.
func (p program) tryTent(used *sources, found camp.Camp, lock *camp.Lock) error {
	started, err := p.findStartedPrograms()
	if err != nil {
		return err
	}
	// The finished list is made only for its checks: no program may be started from where an agent can write.
	input, err := p.compileInput(used, found.Path, found, started)
	var list place.List
	if err == nil {
		list, err = compile.Compile(input)
	}
	if err != nil {
		p.warn("tenter has not tried whether this machine can make tents, since this policy gives none here: %v", err)
		return nil
	}
	if err := p.checkPath(found, lock); err != nil {
		return err
	}
	// Such a line stops every program, but says nothing about where bwrap lies, so the machine is still tried.
	if err := place.CheckOwnPlaces(list); err != nil {
		p.warn("%v", err)
	}
	empty, err := p.tentInput(place.List{StartFolder: found.Path}, started, found)
	if err != nil {
		return err
	}
	return p.explain(explainBwrap(p.tryWithMaker(empty)), used.policy.Path)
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

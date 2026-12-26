// tent.go gathers what every tent is made with, and says what the user can do when one cannot be made.

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/filter"
	"github.com/Knatte18/tenter/internal/gitsettings"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
	"github.com/Knatte18/tenter/internal/tent"
)

// gitName is the name that git is listed and found by.
const gitName = "git"

// explanation is what an agent can read about its tent. It has room for the path of the policy.
const explanation = `This is a tent: a closed area that holds only the files and programs that a policy opens.

- A file or program that you miss may exist outside, where you cannot reach it.
- Some files are closed on purpose, and give "Permission denied".
- Some files can be read and not changed, and give "Read-only file system".
- A .git that was here when the tent started cannot be changed. All that changes it fails there,
  such as git add, git commit, git switch and git stash: ask for it to be run outside the tent.
  Undo a change with git show HEAD:<file> > <file>, and use rm or mv in place of git rm or git mv.
- In a new repository that you make, as in /tmp, all of git works.
- The only way to the network is tenter's proxy, which HTTPS_PROXY and HTTP_PROXY name. It lets through what the policy opens.
- A 403 from the proxy means that it refuses the address or the request, and the answer says why.
  For an address that a line can open, it holds that line.
- A 503 from the proxy means that you should try again,
  or, when the answer says so, that someone outside the tent must run tenter up.
- A login that was here when the tent started is a false one, and works only here.
  The proxy puts the real one in on the way out. A 401 from the proxy says when someone must log in outside the tent.
- What you write in /tmp, or in the home folder outside the opened folders, is gone when the tent ends.

The policy is %s.
Only someone outside the tent can change it, and a change holds from the next tent.
If you need more, say which line is missing and why.
`

// startedPrograms holds the full paths of the programs that tenter starts outside the tents.
type startedPrograms struct {
	bwrap string
	// git is empty when no folder in PATH has it.
	git string
}

// findStartedPrograms looks the programs up in PATH. When bwrap cannot be found, git comes beside the error.
func findStartedPrograms() (startedPrograms, error) {
	git, _, _ := safepath.FindProgram(safepath.FullFolders(os.Getenv("PATH")), gitName)
	bwrap, err := exec.LookPath("bwrap")
	if errors.Is(err, exec.ErrNotFound) {
		err = errors.New("tenter makes tents with bwrap, and no folder in PATH has it: install the package bubblewrap")
	}
	if err != nil {
		return startedPrograms{git: git}, err
	}
	return startedPrograms{bwrap: bwrap, git: git}, nil
}

// tentInput returns what a tent with the places of list is made from, but for the program and its input and output.
// started must hold the paths that the list was checked with.
func (p program) tentInput(list place.List, started startedPrograms, found camp.Camp) (tent.Input, error) {
	home, err := homeFolder()
	if err != nil {
		return tent.Input{}, err
	}
	name, err := userName(p.settings.UserNumber)
	if err != nil {
		return tent.Input{}, err
	}
	input := tent.Input{
		Bwrap:       started.bwrap,
		Filter:      filter.Bytes(),
		List:        list,
		SystemLinks: compile.SystemLinks,
		User:        tent.User{Name: name, Number: p.settings.UserNumber, Group: os.Getgid(), Home: home},
		Explanation: fmt.Sprintf(explanation, filepath.Join(found.TenterFolder, policyName)),
		Opened:      p.settings.Opened,
	}
	if listed := pathOf(gitName, list); listed != "" {
		file, err := safepath.LookUp(listed)
		if err != nil {
			return tent.Input{}, err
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

// tryTent makes a tent with nothing opened in it and ends it again, to see that this machine can make tents.
// It tells the user when the policy and packs in used give no tent.
func (p program) tryTent(used *sources, found camp.Camp) error {
	started, err := findStartedPrograms()
	if err != nil {
		return err
	}
	// The finished list is made only for its checks: bwrap and git must not be started from where an agent can write.
	input, err := p.compileInput(used, found.Path, found, started)
	var list place.List
	if err == nil {
		list, err = compile.Compile(input)
	}
	if err != nil {
		p.warn("tenter has not tried whether this machine can make tents, since this policy gives none here: %v", err)
		return nil
	}
	// Such a line stops every program, but says nothing about where bwrap lies, so the machine is still tried.
	if err := tent.CheckOwnPlaces(list); err != nil {
		p.warn("%v", err)
	}
	empty, err := p.tentInput(place.List{StartFolder: found.Path}, started, found)
	if err != nil {
		return err
	}
	return explainBwrap(tent.Try(empty))
}

// explainBwrap adds what is missing on the machine to an error from bwrap, when the error shows it.
func explainBwrap(err error) error {
	var failed *tent.BwrapError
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

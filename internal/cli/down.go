// down.go holds tenter down, which stops the tents and the camp of the current folder.

package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/form"
)

// clearUpWord is the argument that asks to clear up after the git commands of a camp whose daemon was killed.
const clearUpWord = "clear-up-after-git"

// clearUpQuestion asks for that in the camp with the folder given.
type clearUpQuestion struct {
	CampFolder form.Bytes `json:"camp_folder"`
}

// clearUpAnswer says what is left for the user to look at. Error is nil when nothing is.
type clearUpAnswer struct {
	Error *form.Bytes `json:"error"`
}

// newDown returns the command tenter down.
func (p program) newDown() *cobra.Command {
	var isSure bool
	command := &cobra.Command{
		Use:   "down",
		Short: "stop the camp and its tents",
		Long: `Stops the camp and its tents.
The camp is the one that covers the folder you stand in.
tenter down asks before it stops running tents.`,
		Example: `  tenter down
  tenter down --yes`,
		Args: takeNothing,
		RunE: func(*cobra.Command, []string) error { return p.down(isSure) },
	}
	command.Flags().BoolVar(&isSure, sureName, false, "stop running tents without asking")
	return command
}

// down stops the camp that covers the current folder, with its live tents and its daemon.
// It asks before it stops a tent, unless isSure is true.
func (p program) down(isSure bool) error {
	_, found, err := p.currentCamp("")
	if err != nil {
		return err
	}
	if err := p.markStopping(found.TenterFolder, isSure); err != nil {
		return err
	}
	if err := p.camps.StopTents(found.TenterFolder, p.settings.AskedWait, p.settings.KilledWait); err != nil {
		return fmt.Errorf("%w: run tenter down again to finish", err)
	}
	if err := p.camps.StopProgram(found.TenterFolder, p.settings.AskedWait, p.settings.KilledWait); err != nil {
		return fmt.Errorf("%w: run tenter down again to finish", err)
	}
	clear := func(campFolder string) error {
		if err := p.clearUpAfterGit(campFolder); err != nil {
			return fmt.Errorf("%w: run tenter down again to finish", err)
		}
		return nil
	}
	if err := p.camps.RemoveStopped(found.TenterFolder, clear); err != nil {
		return err
	}
	p.tell("the camp that covered %s is stopped", found.Path)
	return nil
}

// clearUpAfterGit ends the git commands that a killed daemon of the camp left running, and removes their locks.
// It warns of what it could not clear up, and returns an error only when nothing is known to be cleared up.
func (p program) clearUpAfterGit(campFolder string) error {
	var answer clearUpAnswer
	if err := p.askRust(clearUpWord, nil, clearUpQuestion{CampFolder: form.Bytes(campFolder)}, &answer); err != nil {
		return err
	}
	if answer.Error != nil {
		p.warn("a git command that was cut off left something behind: %s", *answer.Error)
	}
	return nil
}

// markStopping marks the camp of tenterFolder as stopping.
// Unless isSure is true, it first asks about every tent that is live then, also one that started during a question.
func (p program) markStopping(tenterFolder string, isSure bool) error {
	// A tent is known by its process, since the rest of what is written about it is filled in while it is made.
	agreed := map[int]bool{}
	for {
		err := p.camps.MarkStopping(tenterFolder, func(tent camp.Tent) bool { return isSure || agreed[tent.ProcessID] })
		var unasked *camp.LiveTentsError
		if !errors.As(err, &unasked) {
			return err
		}
		if err := p.askToStop(unasked.Tents); err != nil {
			return err
		}
		for _, tent := range unasked.Tents {
			agreed[tent.ProcessID] = true
		}
	}
}

// askToStop asks whether the live tents are to be stopped. Every answer but a yes is an error.
func (p program) askToStop(live []camp.Tent) error {
	named := make([]string, len(live))
	for i, tent := range live {
		named[i] = tent.Describe()
	}
	text := "the camp has live tents: " + strings.Join(named, "; ")
	if !p.canAsk() {
		return fmt.Errorf("%s. There is no terminal to ask in, so run tenter down %s to stop them", text, sureOption)
	}
	p.tell("%s", text)
	isYes, err := p.ask("stop them?")
	if err == nil && !isYes {
		err = errors.New("nothing was stopped, since the answer was not y")
	}
	return err
}

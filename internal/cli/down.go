// down.go holds tenter down, which stops the tents and the camp of the current folder.

package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/door"
)

// down stops the camp that covers the current folder, with its live tents and its program.
// It asks before it stops a tent, unless it gets --yes.
func (p program) down(arguments []string) error {
	isSure := slices.Equal(arguments, []string{sureOption})
	if len(arguments) > 0 && !isSure {
		return fmt.Errorf("tenter down takes nothing but %s, and got %s", sureOption, strings.Join(arguments, " "))
	}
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
	if err := p.camps.StopProgram(found.TenterFolder, p.settings.AskedWait); err != nil {
		return fmt.Errorf("%w: run tenter down again to finish", err)
	}
	clear := func(campFolder string) {
		if err := door.ClearKilled(campFolder); err != nil {
			p.warn("a git command that was cut off left something behind: %v", err)
		}
	}
	if err := p.camps.RemoveStopped(found.TenterFolder, clear); err != nil {
		return err
	}
	p.tell("the camp that covered %s is stopped", found.Path)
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

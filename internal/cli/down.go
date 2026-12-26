// down.go holds tenter down, which stops the tents and the camp of the current folder.

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/terminal"
)

// down stops the camp that covers the current folder, with its live tents and its program.
// It asks before it stops a tent, unless it gets --yes.
func (p program) down(arguments []string) error {
	const sureOption = "--yes"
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
	if err := p.camps.RemoveStopped(found.TenterFolder); err != nil {
		return err
	}
	p.note("the camp that covered %s is stopped", found.Path)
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

// describeTent returns the words that tell the user which live tent is meant.
// They leave out the program and the start folder when either is unknown.
func describeTent(tent camp.Tent) string {
	if tent.Program == "" || tent.StartFolder == "" {
		return fmt.Sprintf("a tent, which process %d runs", tent.ProcessID)
	}
	return fmt.Sprintf("the tent of %s in %s, which process %d runs", tent.Program, tent.StartFolder, tent.ProcessID)
}

// askToStop asks whether the live tents are to be stopped. Every answer but a yes is an error.
func (p program) askToStop(live []camp.Tent) error {
	named := make([]string, len(live))
	for i, tent := range live {
		named[i] = describeTent(tent)
	}
	text := "the camp has live tents: " + strings.Join(named, "; ")
	if !terminal.IsTerminal(p.input) || !terminal.IsTerminal(p.errors) {
		return fmt.Errorf("%s. There is no terminal to ask in, so run tenter down --yes to stop them", text)
	}
	p.note("%s", text)
	fmt.Fprint(p.errors, "tenter: note: stop them? [y/N] ")
	answer, err := bufio.NewReader(p.input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
		return errors.New("nothing was stopped, since the answer was not y")
	}
	return nil
}

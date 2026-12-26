// list.go holds tenter list, which prints the live tents of the camp.

package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
)

// list prints the live tents of the camp that covers the current folder, oldest first.
// It says so when the camp has crashed, since its tents then have no network.
func (p program) list(arguments []string) error {
	if len(arguments) > 0 {
		return fmt.Errorf("tenter list takes no arguments, and got %s", strings.Join(arguments, " "))
	}
	_, found, err := p.currentCamp(": tenter up starts one")
	if err != nil {
		return err
	}
	if found.State == camp.Crashed {
		p.note("%v, so its tents have no network: run tenter up to start it again", &camp.CrashedError{Camp: found})
	}
	tents, err := p.camps.LiveTents(found.TenterFolder)
	if err != nil {
		return err
	}
	if len(tents) == 0 {
		p.note("the camp has no live tents")
	}
	var errs []error
	for _, tent := range tents {
		_, err := fmt.Fprintln(p.output, escape(listedTent(tent)))
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// listedTent returns the line that is printed about a tent.
func listedTent(tent camp.Tent) string {
	started := "an unknown time"
	if tent.Started != 0 {
		started = time.Unix(tent.Started, 0).Format(timeForm)
	}
	orUnknown := func(text string) string {
		if text == "" {
			return "unknown"
		}
		return text
	}
	return fmt.Sprintf("%s  in %s  since %s  process %d", orUnknown(tent.Program), orUnknown(tent.StartFolder), started, tent.ProcessID)
}

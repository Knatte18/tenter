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
		p.warn("%v, so its tents have no network: run tenter up to start it again", &camp.CrashedError{Camp: found})
	}
	tents, err := p.camps.LiveTents(found.TenterFolder)
	if err != nil {
		return err
	}
	if len(tents) == 0 {
		p.tell("the camp has no live tents")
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
	return fmt.Sprintf("%s  in %s  since %s  process %d",
		orUnknown(tent.Program), orUnknown(tent.StartFolder), startedText(tent.Started), tent.ProcessID)
}

// startedText returns a time in seconds since 1970 as it is printed. It is 0 when it is unknown.
func startedText(seconds int64) string {
	if seconds == 0 {
		return "an unknown time"
	}
	return time.Unix(seconds, 0).Format(timeForm)
}

// orUnknown returns text, or a word in its place when it is empty.
func orUnknown(text string) string {
	if text == "" {
		return "unknown"
	}
	return text
}

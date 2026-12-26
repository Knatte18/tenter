// camps.go holds tenter camps, which prints every camp of the user.

package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/tenter/internal/camp"
)

// listCamps prints every camp, sorted by the path it covers. The current folder makes no difference.
func (p program) listCamps(arguments []string) error {
	if len(arguments) > 0 {
		return fmt.Errorf("tenter camps takes no arguments, and got %s", strings.Join(arguments, " "))
	}
	listed, err := p.camps.List()
	if err != nil {
		return err
	}
	if len(listed) == 0 {
		p.tell("there is no camp")
	}
	var errs []error
	for _, one := range listed {
		if one.Fault != nil {
			p.warn("not all is known about a camp: %v", one.Fault)
		}
		_, err := fmt.Fprintln(p.output, escape(listedCamp(one)))
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// listedCamp returns the line that is printed about a camp.
func listedCamp(one camp.ListedCamp) string {
	state := "running"
	switch one.State {
	case camp.Stopping, camp.Crashed:
		state = string(one.State)
	}
	from := ""
	if one.TenterFolder != filepath.Join(one.Path, tenterName) {
		from = "  from " + orUnknown(one.TenterFolder)
	}
	return fmt.Sprintf("%s%s  %s  live tents: %d  since %s",
		orUnknown(one.Path), from, state, one.LiveTents, startedText(one.Started))
}

// camps.go holds tenter camps, which prints every camp of the user.

package cli

import (
	"fmt"
	"strconv"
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
	var rows [][]string
	for _, one := range listed {
		if one.Fault != nil {
			p.warn("not all is known about a camp: %v", one.Fault)
		}
		state := "running"
		switch one.State {
		case camp.Stopping, camp.Crashed:
			state = string(one.State)
		}
		rows = append(rows, []string{orUnknown(one.Path), state, strconv.Itoa(one.LiveTents), startedText(one.Started),
			orUnknown(one.TenterFolder)})
	}
	return printTable(p.output, []string{"PATH", "STATE", "TENTS", "STARTED", "POLICY"}, rows)
}

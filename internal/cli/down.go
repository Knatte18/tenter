// down.go holds tenter down, which stops the camp of the current folder.

package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/tenter/internal/camp"
)

// down stops the camp that covers the current folder, which must have no live tents.
func (p program) down(arguments []string) error {
	if len(arguments) > 0 {
		return fmt.Errorf("tenter down takes no arguments, and got %s", arguments[0])
	}
	_, found, err := p.currentCamp("")
	if err != nil {
		return err
	}
	err = p.camps.MarkStopping(found.TenterFolder)
	var live *camp.LiveTentsError
	if errors.As(err, &live) {
		named := make([]string, len(live.Tents))
		for i, tent := range live.Tents {
			named[i] = fmt.Sprintf("%s in %s, which process %d runs", tent.Program, tent.StartFolder, tent.ProcessID)
		}
		return fmt.Errorf("this version of tenter stops no live tent, so end these first: %s", strings.Join(named, "; "))
	} else if err != nil {
		return err
	}
	if err := p.camps.RemoveStopped(found.TenterFolder); err != nil {
		return err
	}
	p.note("the camp that covered %s is stopped", found.Path)
	return nil
}

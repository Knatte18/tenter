// down.go holds tenter down, which stops the camp of the current folder.

package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/tenter/internal/camp"
)

// down stops the camp that covers the current folder.
func (p program) down(arguments []string) error {
	if len(arguments) > 0 {
		return fmt.Errorf("tenter down takes no arguments, and got %s", arguments[0])
	}
	current, err := os.Getwd()
	if err != nil {
		return err
	}
	folder, err := filepath.EvalSymlinks(current)
	if err != nil {
		return err
	}
	found, err := p.camps.Find(folder)
	if errors.Is(err, camp.ErrNoCamp) {
		return fmt.Errorf("no camp covers %s", folder)
	} else if err != nil {
		return err
	}
	if err := p.camps.MarkStopping(found.TenterFolder); err != nil {
		return err
	}
	if err := p.camps.RemoveStopped(found.TenterFolder); err != nil {
		return err
	}
	p.note("the camp that covered %s is stopped", found.Path)
	return nil
}

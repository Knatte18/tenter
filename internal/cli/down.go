// down.go holds tenter down, which stops the camp of the current folder.

package cli

import "fmt"

// down stops the camp that covers the current folder.
func (p program) down(arguments []string) error {
	if len(arguments) > 0 {
		return fmt.Errorf("tenter down takes no arguments, and got %s", arguments[0])
	}
	_, found, err := p.currentCamp("")
	if err != nil {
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

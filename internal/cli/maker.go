// maker.go has the program for it make the tents.

package cli

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"syscall"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
)

// makeWord is the argument that has the program make a tent. The path of the list follows it.
const makeWord = "make"

// becomeMaker turns this process into the program that makes the tent of list, whose record is own.
// It returns only when that fails.
func (p program) becomeMaker(list handover.List, own *camp.OwnTent) error {
	maker, files := p.settings.TentMaker, own.HandedFiles()
	if err := place.CheckOwnPlaces(list.Finished); err != nil {
		return err
	}
	list.OutcomeFile, list.FirstProcessFile = files.Outcome, files.FirstProcess
	atEnd := append(slices.Clone(p.settings.CommandLine), endWord, own.Folder(), strconv.Itoa(own.LockNumber()))
	list.AtEnd = &handover.Command{Path: atEnd[0], Arguments: atEnd[1:]}
	if err := writeList(files, list); err != nil {
		return err
	}
	if err := own.KeepWhenReplaced(); err != nil {
		return err
	}
	err := syscall.Exec(maker, []string{maker, makeWord, files.List}, os.Environ())
	return fmt.Errorf("%s, which makes the tents, cannot be started: %w", maker, err)
}

// writeList puts the list in the file for it.
func writeList(files camp.HandedFiles, list handover.List) error {
	content, err := list.Encode()
	if err != nil {
		return err
	}
	return files.WriteList(content)
}

// maker.go has the program for it make the tents.

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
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

// tryWithMaker has the program that makes the tents make that of list, which has no program, and end it again.
func (p program) tryWithMaker(list handover.List) (err error) {
	tried, err := p.camps.AddTriedTent()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, tried.Remove()) }()
	files := tried.HandedFiles()
	list.OutcomeFile = files.Outcome
	if err := writeList(files, list); err != nil {
		return err
	}
	said, runErr := runMaker(p.settings.TentMaker, files.List)
	outcome, err := handover.ReadOutcome(files.Outcome)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("this machine was not tried: %w", whyNothingTold(said, runErr))
	} else if err != nil {
		return err
	}
	return outcome.Refusal
}

// runMaker has the program at path make the tent of the list in file, and returns what it wrote when it has ended.
// The program is killed when this process ends.
func runMaker(path, file string) (said string, err error) {
	var written bytes.Buffer
	command := exec.Command(path, makeWord, file)
	command.Stdout, command.Stderr = &written, &written
	err = runBound(command)
	return written.String(), err
}

// whyNothingTold returns what a program wrote about its failure as an error, or how it ended when it wrote nothing.
func whyNothingTold(said string, ended error) error {
	if reason := strings.TrimPrefix(strings.TrimSpace(said), "tenter: error: "); reason != "" {
		return errors.New(reason)
	}
	if ended != nil {
		return ended
	}
	return errors.New("the program that makes the tents told nothing")
}

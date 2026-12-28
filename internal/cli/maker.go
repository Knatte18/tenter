// maker.go has another program make the tents in the place of tenter, and does what is left when such a tent is gone.

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/tent"
)

const (
	// makeWord is the argument that has the other program make a tent. The path of the list follows it.
	makeWord = "make"
	// endWord is the argument that has tenter do what is left when a tent of the other program is gone.
	// The tent's folder, the number of the open lock on its record and the exit code follow it.
	endWord = "end-of-the-tent"
)

// TentMaker is a program that makes the tents in the place of tenter. The zero value stands for none.
type TentMaker struct {
	// Path is the full path of the program.
	Path string
	// Tenter begins the command that the program becomes when a tent is gone.
	// It holds the full path of tenter's own file, and the arguments that go before those of tenter.
	Tenter []string
}

// isSet reports whether there is such a program.
func (maker TentMaker) isSet() bool {
	return maker.Path != ""
}

// becomeMaker turns this process into the program that makes the tent of input, whose record is own.
// It returns only when that fails.
func (p program) becomeMaker(input tent.Input, own *camp.OwnTent) error {
	maker, files := p.settings.TentMaker, own.HandedFiles()
	list, err := handover.ListOf(input)
	if err != nil {
		return err
	}
	list.OutcomeFile, list.FirstProcessFile = files.Outcome, files.FirstProcess
	list.AtEnd = &handover.Command{
		Path:      maker.Tenter[0],
		Arguments: append(slices.Clone(maker.Tenter[1:]), endWord, own.Folder(), strconv.Itoa(own.LockNumber())),
	}
	if err := writeList(files, list); err != nil {
		return err
	}
	if err := own.KeepWhenReplaced(); err != nil {
		return err
	}
	err = syscall.Exec(maker.Path, []string{maker.Path, makeWord, files.List}, os.Environ())
	return fmt.Errorf("%s, which makes the tents, cannot be started: %w", maker.Path, err)
}

// writeList puts the list in the file for it.
func writeList(files camp.HandedFiles, list handover.List) error {
	content, err := list.Encode()
	if err != nil {
		return err
	}
	return files.WriteList(content)
}

// endTent does what is left when a tent of the other program is gone, and returns the exit code of the whole run.
// arguments are those that follow the word for it.
// It changes nothing when they do not lead to a record that this process holds.
func (p program) endTent(arguments []string) int {
	defer keepWhenPipesBreak()()
	const count = 3
	if len(arguments) != count {
		return exitRefused
	}
	code, err := strconv.Atoi(arguments[2])
	if err != nil {
		return exitRefused
	}
	number, err := strconv.Atoi(arguments[1])
	if err != nil {
		return code
	}
	own, err := p.camps.TakeOver(arguments[0], number)
	if err != nil {
		p.warn("the record of the tent stays as it is: %v", err)
		return code
	}
	refusal := p.tellOutcome(own)
	p.removeRecord(own)
	if refusal != nil {
		p.say("error: ", refusal.Error())
	}
	return code
}

// tellOutcome tells the user what must be known about a tent that is gone, but for the reason why no program was started.
// It returns that reason, with what the user can do.
func (p program) tellOutcome(own *camp.OwnTent) (refusal error) {
	signals := notifySignals()
	outcome, err := handover.ReadOutcome(own.HandedFiles().Outcome)
	if err != nil {
		p.warn("tenter does not know how the tent went: %v", err)
		return nil
	}
	if outcome.LostOutput != nil {
		p.warnOfLostOutput(outcome.LostOutput)
	}
	content, err := own.List()
	var list place.List
	if err == nil {
		list, err = place.Decode(content)
	}
	if err != nil {
		p.warn("tenter cannot look for new protected names, or say what to do about an error: %v", err)
		return outcome.Refusal
	}
	if outcome.Refusal != nil {
		return explainStart(outcome.Refusal, list)
	}
	p.noteMade(list, signals)
	return nil
}

// tryWithMaker has the other program make the tent of input and end it again.
func (p program) tryWithMaker(input tent.Input) (err error) {
	tried, err := p.camps.AddTriedTent()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, tried.Remove()) }()
	list, err := handover.ListOf(input)
	if err != nil {
		return err
	}
	files := tried.HandedFiles()
	list.OutcomeFile = files.Outcome
	if err := writeList(files, list); err != nil {
		return err
	}
	said, runErr := runMaker(p.settings.TentMaker.Path, files.List)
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
	// The kernel kills it with the thread that started it, not with the process.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var written bytes.Buffer
	command := exec.Command(path, makeWord, file)
	command.Stdout, command.Stderr = &written, &written
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	err = command.Run()
	return strings.TrimPrefix(strings.TrimSpace(written.String()), "tenter: error: "), err
}

// whyNothingTold returns what a program wrote about its failure as an error, or how it ended when it wrote nothing.
func whyNothingTold(said string, ended error) error {
	if said != "" {
		return errors.New(said)
	}
	if ended != nil {
		return ended
	}
	return errors.New("the program that makes the tents told nothing")
}

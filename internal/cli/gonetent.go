// gonetent.go asks the program in Rust about a tent that is gone, and tells the user what it answers:
// which protected names were made in the tent, and why the tent did not find a program.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/place"
)

// goneTentWord is the argument that asks about a tent that is gone.
const goneTentWord = "about-a-gone-tent"

// goneTentQuestion asks which protected names were made in a tent, or why the tent did not find a program.
type goneTentQuestion struct {
	// List is the finished list of the tent.
	List json.RawMessage `json:"list"`
	// Program is the name of the program that was not found. It is nil when the made names are asked for.
	Program *form.Bytes `json:"program"`
}

// goneTentAnswer says what a tent has left behind, or why it did not find a program.
type goneTentAnswer struct {
	// Names holds the paths of the protected names that were made.
	Names []form.Bytes `json:"names"`
	// Unsearched holds the folders that could not be searched for them to the end.
	Unsearched []form.Bytes `json:"unsearched"`
	// Absence is nil when no program was asked about.
	Absence *absence `json:"absence"`
}

// absence says why a program was not found in a tent.
type absence string

// The reasons why a program was not found.
const (
	// unknownProgram is a program that is neither listed nor on the machine.
	unknownProgram absence = "unknown"
	// notListed is a program that is on the machine, and that no line lists.
	notListed absence = "not-listed"
	// listedButMissing is a program that a line lists, and that the tent did not hold.
	listedButMissing absence = "listed-but-missing"
)

// noteMade names the protected names that came into being while the tent of list was live.
// A signal from signals that would end a program cuts the search for them off, and noteMade says so instead.
func (p program) noteMade(list place.List, signals <-chan os.Signal) {
	made, err := p.askAboutGoneTent(list, "", signals)
	var cut *cutOffError
	if errors.As(err, &cut) {
		p.warn("the search for new protected names was cut off by a signal: %v", cut.signal)
		return
	} else if err != nil {
		p.warn("tenter cannot look for new protected names: %v", err)
		return
	}
	for _, name := range made.Names {
		p.warn("%s was not there when the tent started, and can start a program outside: look at it first", name)
	}
	for _, folder := range made.Unsearched {
		p.warn("%s cannot be searched, so tenter does not know whether a name it protects was made there", folder)
	}
}

// explainAbsence adds to err why the tent of list did not find the program name, and what the user can do.
func (p program) explainAbsence(err error, list place.List, name string, signals <-chan os.Signal) error {
	about, askErr := p.askAboutGoneTent(list, name, signals)
	if askErr != nil {
		return fmt.Errorf("%w: tenter cannot say why: %v", err, askErr)
	}
	switch form.OrZero(about.Absence) {
	case notListed:
		return fmt.Errorf("%w: it is on this machine, but no line under commands lists it", err)
	case listedButMissing:
		return fmt.Errorf("%w: a line under commands lists it, but it was skipped, and tenter show says why", err)
	case unknownProgram:
		return fmt.Errorf("%w: it is neither listed under commands nor found in PATH on this machine", err)
	}
	return fmt.Errorf("%w: %w", err, doesNotFit(p.settings.TentMaker.Path, errors.New("did not say why")))
}

// askAboutGoneTent asks which protected names were made in the tent of list, or why it did not find the program name.
// An empty name asks for the first.
// A signal from signals that would end a program ends the asking, and the error is then a cutOffError.
// The program that is asked has ended when askAboutGoneTent returns.
func (p program) askAboutGoneTent(list place.List, name string, signals <-chan os.Signal) (goneTentAnswer, error) {
	content, err := list.Encode()
	if err != nil {
		return goneTentAnswer{}, err
	}
	question := goneTentQuestion{List: content, Program: form.OrNull(form.Bytes(name))}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var answer goneTentAnswer
	done := make(chan error, 1)
	go func() { done <- p.askRustUntil(ctx, goneTentWord, nil, question, &answer) }()
	for {
		select {
		case err := <-done:
			return answer, err
		case got := <-signals:
			switch got {
			case syscall.SIGTSTP:
				stopSelf()
			case syscall.SIGCONT, syscall.SIGWINCH:
			default:
				cancel()
				<-done
				return goneTentAnswer{}, &cutOffError{got}
			}
		}
	}
}

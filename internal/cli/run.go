// run.go holds tenter run, which makes a tent in the camp of the current folder and runs one program in it.

package cli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	campprogram "github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
	"github.com/Knatte18/tenter/internal/safepath"
	"github.com/Knatte18/tenter/internal/tent"
	"github.com/Knatte18/tenter/internal/terminal"
)

// errNoWriteFolder refuses a --write that names no folder.
var errNoWriteFolder = errors.New("--write needs a folder, as in tenter run --write ./docs claude")

// newRun returns the command tenter run, which writes the exit code of the program to code.
func (p program) newRun(code *int) *cobra.Command {
	var onlyWrite []string
	command := &cobra.Command{
		Use:   "run [--write <folder>]... <program> [argument]...",
		Short: "run the program in a new tent",
		Long: `Runs the program in a new tent.
The program starts in the folder you stand in, which the camp must cover.
tenter run first copies a shipped pack in use that is missing in _tenter/packs.
Everything after the program's name goes to the program, also --help.
The exit code is the program's own, or 128 and the signal's number when a signal ended it.
It is 125 when tenter could not start the program.`,
		Example: `  tenter run bash
  tenter run --write ./docs claude --resume`,
		DisableFlagsInUseLine: true,
		RunE: func(_ *cobra.Command, arguments []string) error {
			asked, err := readRunArguments(onlyWrite, arguments)
			if err != nil {
				return err
			}
			*code, err = p.runProgram(asked)
			return err
		},
	}
	command.Flags().StringArrayVar(&onlyWrite, "write", nil,
		"let the program change only this `folder` of the project; can be given several times")
	command.Flags().SetInterspersed(false)
	return command
}

// runArguments is what tenter run was asked for.
type runArguments struct {
	// onlyWrite holds the folders given with --write, as full paths.
	onlyWrite []string
	program   string
	// rest belongs to the program.
	rest []string
}

// runProgram runs a program in a tent of its own, and returns the program's exit code.
// An error means that the program was never started.
func (p program) runProgram(asked runArguments) (int, error) {
	handOverSignals := p.catchSignals()
	folder, found, err := p.settledCamp()
	if err != nil {
		return 0, err
	}
	ready, err := p.prepareList(asked.onlyWrite, folder, found)
	if err != nil {
		return 0, err
	}
	list := ready.list

	content, err := list.Encode()
	if err != nil {
		return 0, err
	}
	own, err := p.camps.AddTent(found.TenterFolder,
		camp.Tent{ProcessID: os.Getpid(), Program: asked.program, StartFolder: folder, Started: time.Now().Unix(),
			Bwrap: ready.started.bwrap, Git: ready.started.git, Maker: p.settings.TentMaker.Path}, content,
		func(settled []byte) error { return checkSettled(list.Logins, settled) })
	if err != nil {
		return 0, explainState(err)
	}
	defer p.removeRecord(own)

	input, err := p.readyTent(asked, ready, own, found)
	if err != nil {
		return 0, err
	}
	if p.settings.TentMaker.isSet() {
		return 0, p.becomeMaker(input, own)
	}
	return p.runInTent(input, own, handOverSignals())
}

// removeRecord removes the record of a tent that is gone, and tells the user when that fails.
func (p program) removeRecord(own *camp.OwnTent) {
	if err := own.Remove(); err != nil {
		p.warn("the record of the tent cannot be removed: %v", err)
	}
}

// readyTent has the tent served, tells what has changed since the last one, and makes the folders that are missing.
// It returns what the tent is made from, but for its input and output.
func (p program) readyTent(asked runArguments, ready preparedList, own *camp.OwnTent, found camp.Camp) (tent.Input, error) {
	if err := p.askToBeServed(own, found.TenterFolder); err != nil {
		return tent.Input{}, err
	}
	if err := p.noteChanges(found.TenterFolder, ready.files); err != nil {
		return tent.Input{}, err
	}
	list := ready.list
	for _, missing := range list.FoldersToMake {
		if err := safepath.MakeFolder(missing.Path); err != nil {
			return tent.Input{}, policy.Position(missing.Decider).Refuse("the folder cannot be made: " + err.Error())
		}
	}
	input, err := p.tentInput(list, ready.started, found)
	if err != nil {
		return tent.Input{}, err
	}
	input.Program = tent.Program{Name: asked.program, Path: pathOf(asked.program, list), Arguments: asked.rest}
	input.SocketFolder = own.SocketFolder()
	input.Relays = relaysFor(list)
	input.Certificates, err = certificatesFor(list, own.CampFolder())
	return input, err
}

// runInTent makes the tent of input in this process, runs its program and returns the program's exit code.
// It tells the user what must be known when the tent is gone. signals gives the signals for the program.
func (p program) runInTent(input tent.Input, own *camp.OwnTent, signals <-chan os.Signal) (int, error) {
	output, errorOutput := &outsideWriter{to: p.output}, &outsideWriter{to: p.errors}
	input.Input, input.Output, input.Errors = p.input, output, errorOutput
	input.Made = own.SetFirstProcess
	input.FreesMemory = true
	input.Outer = terminal.Look(p.input, p.output, p.errors)
	input.Signals, input.Stop = signals, stopSelf
	defer keepWhenPipesBreak()()
	code, err := tent.Run(input)
	if err != nil {
		return code, explainStart(err, input.List)
	}
	for _, written := range []*outsideWriter{output, errorOutput} {
		// A reader that is gone is an ordinary end.
		if written.err != nil && !errors.Is(written.err, syscall.EPIPE) {
			p.warnOfLostOutput(written.err)
		}
	}
	p.noteMade(input.List, signals)
	return code, nil
}

// warnOfLostOutput says that a part of the program's output is lost, and why.
func (p program) warnOfLostOutput(err error) {
	var number syscall.Errno
	if errors.As(err, &number) {
		err = number
	}
	p.warn("the program's output could not all be written: %v", err)
}

// relaysFor returns the ports in the tent that lead to the proxy:
// one for ordinary requests, and one for each entry that has a port of its own.
func relaysFor(list place.List) []inside.Relay {
	relays := []inside.Relay{{Port: place.ProxyPort, Socket: proxy.SocketName}}
	for _, entry := range list.Entries {
		if entry.Trust == "" {
			relays = append(relays, inside.Relay{Port: entry.LocalPort, Socket: proxy.EntrySocketName(entry)})
		}
	}
	return relays
}

// askToBeServed has the daemon of the camp of tenterFolder serve the tent, and returns when it does.
// It asks again when the camp may have got another daemon meanwhile.
func (p program) askToBeServed(own *camp.OwnTent, tenterFolder string) error {
	// asked is the daemon that the camp had before the last ask, and none before the first.
	var asked camp.Program
	for {
		failed := campprogram.AskToServe(own.CampFolder(), own.Name())
		if failed == nil || errors.As(failed, new(*campprogram.NotServedError)) {
			return failed
		}
		_, found, err := p.settledCamp()
		if err != nil {
			return err
		}
		if found.State == camp.Stopping {
			return explainState(&camp.StoppingError{Camp: found})
		}
		now, err := p.camps.ProgramOf(tenterFolder)
		if err != nil {
			return err
		}
		// A daemon that is replaced closes the connection, so one that let the time run out is not asked again.
		if now == asked || errors.Is(failed, os.ErrDeadlineExceeded) {
			return fmt.Errorf("the camp daemon does not answer, so run tenter up to replace it: %w", failed)
		}
		asked = now
	}
}

// settledCamp returns the looked-up path of the current folder, and the camp that covers it.
// It waits while that camp is being replaced, and refuses one that has crashed.
func (p program) settledCamp() (string, camp.Camp, error) {
	for {
		folder, found, err := p.currentCamp(": run tenter up first")
		if err != nil {
			return "", camp.Camp{}, err
		}
		switch found.State {
		case camp.Crashed:
			return "", camp.Camp{}, explainState(&camp.CrashedError{Camp: found})
		case camp.Replacing:
			if err := p.camps.WaitWhileReplaced(found.TenterFolder); err != nil {
				return "", camp.Camp{}, err
			}
		default:
			return folder, found, nil
		}
	}
}

// explainState adds what the user can do to an error that the state of a camp gives, and returns any other as it is.
func explainState(err error) error {
	switch {
	case errors.As(err, new(*camp.StoppingError)):
		return fmt.Errorf("%w: run tenter down to finish that, and then tenter up", err)
	case errors.As(err, new(*camp.CrashedError)):
		return fmt.Errorf("%w: run tenter up to start it again", err)
	}
	return err
}

// outsideWriter writes to a stream of whoever started tenter, and waits while that stream is full.
// It keeps the first error that a write gives.
type outsideWriter struct {
	to  io.Writer
	err error
}

// Write implements io.Writer.
func (w *outsideWriter) Write(data []byte) (count int, err error) {
	const pause = 10 * time.Millisecond
	for {
		var written int
		written, err = w.to.Write(data[count:])
		count += written
		// Another program can make the stream non-blocking, and a write then fails for as long as it is full.
		if !errors.Is(err, syscall.EAGAIN) {
			break
		}
		time.Sleep(pause)
	}
	if w.err == nil {
		w.err = err
	}
	return count, err
}

// readRunArguments returns what is asked for by the folders given with --write and the arguments after the options.
func readRunArguments(folders, arguments []string) (runArguments, error) {
	if len(arguments) == 0 || arguments[0] == "" {
		return runArguments{}, errors.New("name a program, as in tenter run bash")
	}
	asked := runArguments{program: arguments[0], rest: arguments[1:]}
	for _, folder := range folders {
		if folder == "" {
			return runArguments{}, errNoWriteFolder
		}
		path, err := fullPath(folder)
		if err != nil {
			return runArguments{}, err
		}
		asked.onlyWrite = append(asked.onlyWrite, path)
	}
	return asked, nil
}

// preparedList is a finished list, with what it was made from.
type preparedList struct {
	list place.List
	// started holds the paths that the list was checked with.
	started startedPrograms
	// files holds the content of the policy, the packs and the ready-made files, by their paths in the _tenter folder.
	files map[string][]byte
}

// prepareList copies the packs that are missing, and returns the finished list.
// It tells the user what the list leaves out, and refuses a list that does not open the start folder.
func (p program) prepareList(onlyWrite []string, folder string, found camp.Camp) (preparedList, error) {
	records, used, err := p.openSources(found.TenterFolder)
	if err != nil {
		return preparedList{}, err
	}
	defer records.Release()
	started, err := findStartedPrograms()
	if err != nil {
		return preparedList{}, err
	}
	input, err := p.compileInput(used, folder, found, started)
	if err != nil {
		return preparedList{}, err
	}
	input.OnlyWrite = onlyWrite
	// Its capital letters and digits can stand in every form of a key, and it is no secret.
	input.FalseKey = rand.Text()
	list, err := compile.Compile(input)
	if err != nil {
		return preparedList{}, err
	}
	if err := p.checkRenewals(list); err != nil {
		return preparedList{}, err
	}
	if around, isDecided := list.Decide(folder); !isDecided || !around.Kind.IsReadable() {
		return preparedList{}, fmt.Errorf("the tent does not open %s, where the program would start: "+
			"go to a folder that the policy opens", folder)
	}
	p.noteList(list)
	return preparedList{list: list, started: started, files: used.files}, nil
}

// noteList tells the user what the list says about itself, and which lines of the policy open nothing.
// It also says so when every address is open.
func (p program) noteList(list place.List) {
	for _, note := range list.Notes {
		p.tell("%s", note)
	}
	for _, warning := range list.Warnings {
		p.warn("%s", warning)
	}
	for _, skipped := range list.Skipped {
		if skipped.InPolicy {
			p.warn("skipped %s under %s (%s): %s", skipped.Text, skipped.Key, deciderText(skipped.Position), skipped.Reason)
		}
	}
	if list.EveryAddress {
		p.warn("every address on the internet is open to this tent, since the policy says network: all")
	}
}

// pathOf returns where the program called name lies in the tent, and nothing when it must be looked up there.
func pathOf(name string, list place.List) string {
	if strings.Contains(name, "/") {
		return name
	}
	i := slices.IndexFunc(list.Programs, func(listed place.Program) bool { return listed.Name == name })
	if i < 0 {
		return ""
	}
	return list.Programs[i].Path
}

// explainStart adds the reason and what the user can do to an error from a tent that did not start its program.
func explainStart(err error, list place.List) error {
	var notFound *tent.NotFoundError
	if errors.As(err, &notFound) {
		switch compile.WhyAbsent(list, notFound.Name, os.Getenv("PATH")) {
		case compile.NotListed:
			return fmt.Errorf("%w: it is on this machine, but no line under commands lists it", err)
		case compile.ListedButMissing:
			return fmt.Errorf("%w: a line under commands lists it, but it was skipped, and tenter show says why", err)
		}
		return fmt.Errorf("%w: it is neither listed under commands nor found in PATH on this machine", err)
	}
	if errors.As(err, new(*tent.NotStartedError)) && errors.Is(err, syscall.ENOENT) {
		return fmt.Errorf("%w: the tent does not open it, or lacks the program that its first line names", err)
	}
	if explained := explainBwrap(err); explained != err {
		return explained
	}
	if errors.As(err, new(*tent.MisplacedError)) || errors.As(err, new(*tent.BwrapError)) {
		return fmt.Errorf("%w: something may have changed a folder while the tent was made, so run the command again. "+
			"An empty file or folder, or a link, can then have been left on the real disk, in any place you can write", err)
	}
	return err
}

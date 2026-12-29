// up.go holds tenter up, which checks the policy, updates its packs, tries a tent and gives the camp a new daemon.
// It settles the logins before that.

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/place"
	campprogram "github.com/Knatte18/tenter/internal/program"
)

// The names of the folder that holds a project's policy, and of the policy in it.
const (
	tenterName = "_tenter"
	policyName = "policy.yaml"
)

// configVariable names the _tenter folder, or the folder around it, that a camp is started from without an argument.
const configVariable = "TENTER_CONFIG_DIR"

// newUp returns the command tenter up.
func (p program) newUp() *cobra.Command {
	var isSure bool
	command := &cobra.Command{
		Use:   "up [folder]",
		Short: "start the camp of the project in the folder",
		Long: `Starts the camp of the project in the folder.
The folder is a _tenter folder, or one that holds a _tenter folder.
Without a folder, it is the one that the variable TENTER_CONFIG_DIR names, or else the one you stand in.
A camp that is already started gets a new camp daemon, and its tents live on.
It also copies the shipped packs in use to _tenter/packs, and replaces an older copy that nobody has changed.
tenter up asks before it lets the tents use a login that is new or changed.`,
		Example: `  tenter up
  tenter up ./shop`,
		Args: takeOnePath,
		RunE: func(_ *cobra.Command, arguments []string) error { return p.up(arguments, isSure) },
	}
	command.Flags().BoolVar(&isSure, sureName, false, "agree to the logins it shows, without asking")
	return command
}

// up starts the camp of the _tenter folder given, or of the one in the folder given.
// Without either, the variable for it names the folder, and else the current one holds it.
// A camp that is already started gets a new daemon, and an error in a check leaves the old one running.
// It asks before it lets the tents use a login that is new or changed, unless isSure is true.
func (p program) up(arguments []string, isSure bool) error {
	tenterFolder, err := namedTenterFolder(arguments)
	if err != nil {
		return err
	}
	// agreed holds the logins that the user was shown last and said yes to.
	var agreed place.WrittenLogins
	for isFirst := true; ; isFirst = false {
		ready, err := p.prepareCamp(tenterFolder)
		if err != nil {
			return err
		}
		isAgreed := len(ready.changed.NotIn(agreed)) == 0
		if isFirst || !isAgreed {
			p.noteLogins(ready.changed, ready.settled)
			if err := p.noteOldTents(tenterFolder, ready.logins); err != nil {
				ready.records.Release()
				return err
			}
		}
		if isSure || isAgreed {
			defer ready.records.Release()
			return p.startCamp(ready)
		}
		// Every tenter run would otherwise wait for the answer too, so the files are read again after it.
		ready.records.Release()
		if err := p.askToSettle(); err != nil {
			return err
		}
		agreed = ready.changed
	}
}

// preparedCamp is a camp that has passed every check and can be started.
type preparedCamp struct {
	// records is locked for one writer, so that nobody changes the files that were read.
	records      camp.Records
	tenterFolder string
	pathLine     place.Position
	// path is the looked-up path of the folder that the camp covers.
	path string
	// logins holds every login of the policy and the packs, and settled those that were settled before.
	logins, settled place.WrittenLogins
	// changed holds those among logins that are not settled as they are.
	changed place.WrittenLogins
}

// prepareCamp reads and checks what the camp of tenterFolder is started with, and brings its packs up to date.
func (p program) prepareCamp(tenterFolder string) (ready preparedCamp, err error) {
	records, err := camp.LockRecords(tenterFolder)
	if err != nil {
		return preparedCamp{}, err
	}
	defer func() {
		if err != nil {
			records.Release()
		}
	}()
	// The program in Rust is asked first, so that every policy it refuses stops here.
	var answer campPathAnswer
	question := campPathQuestion{TenterFolder: form.Bytes(tenterFolder)}
	if err := p.askRust(campPathWord, records.Lock, question, &answer); err != nil {
		return preparedCamp{}, err
	}
	switch {
	case answer.Refusal != nil:
		return preparedCamp{}, answer.Refusal.asError()
	case answer.Settled == nil:
		return preparedCamp{}, errors.New("the program that reads the policy settled no path, and did not say why")
	}
	path, pathLine := string(answer.Settled.Path), answer.Settled.Position.read()
	if err := p.updatePacks(answer.Settled.Packs, tenterFolder, records); err != nil {
		return preparedCamp{}, err
	}
	found := camp.Camp{TenterFolder: tenterFolder, Path: path}
	read, started, startedErr, err := p.askForCampList(records.Lock, found)
	if err != nil {
		return preparedCamp{}, err
	}
	// The lock binds only tenter, so an editor can have saved the policy since the path was settled from it.
	if string(read.files()[policyName]) != string(answer.Settled.Policy) {
		return preparedCamp{}, refuseAt(pathLine, "the policy was changed while tenter up read it, so run tenter up again")
	}
	if startedErr != nil {
		return preparedCamp{}, startedErr
	}
	if err := p.tryTent(read, started, found, pathLine); err != nil {
		return preparedCamp{}, err
	}
	settled, err := p.settledLogins(tenterFolder)
	if err != nil {
		return preparedCamp{}, err
	}
	return preparedCamp{records: records, tenterFolder: tenterFolder, pathLine: pathLine, path: path,
		logins: read.logins, settled: settled, changed: read.logins.NotIn(settled)}, nil
}

// askForCampList returns what was read for a tent that starts where the camp found lies, once its packs are up to date.
// It also returns the programs that start the tents, and in startedErr why not all of them were found.
// lock is the lock on .tenter.
func (p program) askForCampList(lock *camp.Lock, found camp.Camp) (read readList, started startedPrograms, startedErr, err error) {
	started, startedErr = p.findStartedPrograms()
	question, err := p.listQuestion(found.Path, found, started)
	if err != nil {
		return readList{}, started, startedErr, err
	}
	question.WithUncopied = true
	answer, err := p.askForList(lock, question)
	if err != nil {
		return readList{}, started, startedErr, err
	}
	// Every copying that was cut off is finished by now, and no pack is left to copy.
	if answer.Unready != nil {
		return readList{}, started, startedErr, fmt.Errorf("%s, which must be from the same version as tenter, "+
			"asks for packs to be copied after they were brought up to date", p.settings.TentMaker.Path)
	}
	return *answer.Read, started, startedErr, nil
}

// startCamp settles the logins of the camp, gives it a new daemon and tells the user about it.
func (p program) startCamp(ready preparedCamp) error {
	replacement, err := p.camps.Replace(ready.tenterFolder, ready.path)
	if err != nil {
		return p.explain(err, ready.pathLine)
	}
	defer replacement.Release()
	if err := p.replaceProgram(replacement, ready); err != nil {
		return err
	}
	switch replacement.Before {
	case camp.Started:
		p.tell("the camp of %s was already started, has a new camp daemon, and covers %s", ready.tenterFolder, ready.path)
	case camp.Crashed:
		p.warn("the camp of %s had crashed, is started again, and covers %s", ready.tenterFolder, ready.path)
	default:
		p.tell("the camp of %s is started, and covers %s", ready.tenterFolder, ready.path)
	}
	for _, tent := range replacement.Unserved {
		p.warn("%s, was made by another version of tenter, so it has no network until you start it again",
			tent.Describe())
	}
	p.noteLinger()
	return p.noteOpenFiles()
}

// replaceProgram stops the old daemon of a camp when it has one, settles the logins, and starts a new daemon.
func (p program) replaceProgram(replacement *camp.Replacement, ready preparedCamp) error {
	if err := replacement.StopProgram(p.settings.AskedWait, p.settings.KilledWait); err != nil {
		return fmt.Errorf("the old camp daemon cannot be stopped: %w: run tenter up again", err)
	}
	// They are written also when none has changed, since those from before can have an older form.
	content, err := ready.logins.Encode()
	if err == nil {
		err = replacement.Settle(content)
	}
	if err != nil {
		return fmt.Errorf("the camp has crashed, since its logins could not be settled: %w", err)
	}
	folders := campprogram.Place{CampFolder: replacement.Folder, Records: ready.records.Folder}
	if err := campprogram.Start(folders, os.Environ()); err != nil {
		return fmt.Errorf("the camp has crashed, since its new daemon did not start: %w", err)
	}
	return nil
}

// namedTenterFolder returns the looked-up path of the _tenter folder that a camp is to be started from.
func namedTenterFolder(arguments []string) (string, error) {
	named := os.Getenv(configVariable)
	if len(arguments) > 0 || named == "" {
		folder, err := pathArgument(arguments)
		if err != nil {
			return "", err
		}
		return findTenterFolder(folder)
	}
	if !filepath.IsAbs(named) {
		return "", fmt.Errorf("%s must hold a full path, and holds %s", configVariable, named)
	}
	found, err := findTenterFolder(filepath.Clean(named))
	if err != nil {
		return "", fmt.Errorf("%s holds %s: %w", configVariable, named, err)
	}
	return found, nil
}

// findTenterFolder returns the looked-up path of folder when it is a _tenter folder, and otherwise of the one in it.
func findTenterFolder(folder string) (string, error) {
	tenterFolder := folder
	if filepath.Base(folder) != tenterName {
		tenterFolder = filepath.Join(folder, tenterName)
	}
	info, err := os.Lstat(tenterFolder)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("there is no %s: run tenter init to make one", tenterFolder)
	} else if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s must be a folder, and not a link or a file", tenterFolder)
	}
	return filepath.EvalSymlinks(tenterFolder)
}

// explain adds what the user can do to an error from the camps, and names pathLine when that line is the reason.
func (p program) explain(err error, pathLine place.Position) error {
	var overlap *camp.OverlapError
	var moved *camp.MovedError
	switch {
	case errors.As(err, &overlap):
		return refuseAt(pathLine, fmt.Sprintf("%v: a folder has at most one camp, so stop that one with tenter down first", err))
	case errors.As(err, &moved):
		return refuseAt(pathLine, fmt.Sprintf("%v: run tenter down in %s first", err, moved.Camp.Path))
	case errors.Is(err, camp.ErrNoSession):
		return fmt.Errorf("there is no folder %s, which the system makes when you log in: log in as this user, and not with su or sudo",
			filepath.Dir(p.settings.RuntimeFolder))
	}
	return explainState(err)
}

// noteOpenFiles says so when the camp's proxy cannot have the open files that several busy tents take.
func (p program) noteOpenFiles() error {
	// A tent has at most this many connections at once.
	const connections = 256
	// Each connection of a tent takes one open file towards the tent and one towards the server.
	const tents, filesOfProgram = 8, 64
	const needed = tents*2*connections + filesOfProgram
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return err
	}
	if limit.Max < needed {
		p.warn("the hard limit on open files, which ulimit -Hn shows, is %d, "+
			"and %d tents that use the network as much as they can need %d: raise it, and run tenter up again",
			limit.Max, tents, needed)
	}
	return nil
}

// noteLinger says so when the camp ends with the user's last login.
func (p program) noteLinger() {
	owner, err := userName(p.settings.UserNumber)
	if err == nil {
		_, err = os.Stat(filepath.Join(p.settings.LingerFolder, owner))
	}
	if errors.Is(err, fs.ErrNotExist) {
		p.warn("the camp is gone when you log out everywhere: run loginctl enable-linger once to keep it")
	} else if err != nil {
		p.warn("tenter cannot tell whether the camp lives on when you log out: %v", err)
	}
}

// up.go holds tenter up, which checks the policy, updates its packs, tries a tent and gives the camp a new daemon.
// It settles the logins before that.

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	campprogram "github.com/Knatte18/tenter/internal/program"
)

// maxFileSize is the most bytes a policy or a pack can hold,
// and the most a file put in a tent can hold for its changed lines to be printed.
const maxFileSize = 1 << 20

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
	pathLine     policy.PathLine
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
	folders := packFolders(records, tenterFolder)
	if err := packs.Shipped().FinishMove(folders); err != nil {
		return preparedCamp{}, err
	}
	used, err := readPolicy(tenterFolder)
	if err != nil {
		return preparedCamp{}, err
	}
	path, err := settlePath(used.policy.Path, tenterFolder)
	if err != nil {
		return preparedCamp{}, err
	}
	if err := p.updatePacks(used.policy.Packs, folders); err != nil {
		return preparedCamp{}, err
	}
	if err := used.readPacks(tenterFolder); err != nil {
		return preparedCamp{}, err
	}
	if err := p.tryTent(used, camp.Camp{TenterFolder: tenterFolder, Path: path}); err != nil {
		return preparedCamp{}, err
	}
	settled, err := p.settledLogins(tenterFolder)
	if err != nil {
		return preparedCamp{}, err
	}
	logins := compile.Logins(used.policy, used.packs)
	return preparedCamp{records: records, tenterFolder: tenterFolder, pathLine: used.policy.Path, path: path,
		logins: logins, settled: settled, changed: logins.NotIn(settled)}, nil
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
	if err := replacement.StopProgram(p.settings.AskedWait); err != nil {
		return fmt.Errorf("the old camp daemon cannot be stopped: %w", err)
	}
	// A new camp has none settled, also when the camp that they were read from was stopped since then.
	if replacement.Before == "" || len(ready.changed) > 0 || len(ready.settled.NotIn(ready.logins)) > 0 {
		content, err := ready.logins.Encode()
		if err == nil {
			err = replacement.Settle(content)
		}
		if err != nil {
			return fmt.Errorf("the camp has crashed, since its logins could not be settled: %w", err)
		}
	}
	folders := campprogram.Place{CampFolder: replacement.Folder, Records: ready.records.Folder}
	if err := campprogram.Start(folders, os.Environ()); err != nil {
		return fmt.Errorf("the camp has crashed, since its new daemon did not start: %w", err)
	}
	return nil
}

// readOrdinaryFile returns the content of file.
// It must be an ordinary file or a link to one, and hold at most maxFileSize bytes.
func readOrdinaryFile(file string) ([]byte, error) {
	// Without O_NONBLOCK, opening a pipe waits until something writes to it.
	opened, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be an ordinary file", file)
	}
	// Some files of the system count as ordinary and hold far more than memory does, whatever size they report.
	content, err := io.ReadAll(io.LimitReader(opened, maxFileSize+1))
	if err == nil && len(content) > maxFileSize {
		return nil, fmt.Errorf("%s holds more than %d bytes, which no policy or pack does", file, maxFileSize)
	}
	return content, err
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

// settlePath returns the looked-up path of the folder that the policy's path line names.
func settlePath(line policy.PathLine, tenterFolder string) (string, error) {
	home, err := homeFolder()
	if err != nil {
		return "", err
	}
	resolved, err := line.Resolve(policy.Environment{Home: home, Variable: os.LookupEnv})
	if err != nil {
		return "", err
	}
	start := resolved.Text
	if resolved.Form == policy.Relative {
		// Joined as text, since filepath.Join would drop a .. together with a link before it.
		start = tenterFolder + "/" + resolved.Text
	}
	path, err := filepath.EvalSymlinks(start)
	if err != nil {
		return "", line.Refuse("the path cannot be used: " + err.Error())
	}
	if info, err := os.Stat(path); err != nil {
		return "", line.Refuse("the path cannot be used: " + err.Error())
	} else if !info.IsDir() {
		return "", line.Refuse(path + " is not a folder")
	}
	return path, nil
}

// explain adds what the user can do to an error from the camps, and names pathLine when that line is the reason.
func (p program) explain(err error, pathLine policy.PathLine) error {
	var overlap *camp.OverlapError
	var moved *camp.MovedError
	switch {
	case errors.As(err, &overlap):
		return pathLine.Refuse(fmt.Sprintf("%v: a folder has at most one camp, so stop that one with tenter down first", err))
	case errors.As(err, &moved):
		return pathLine.Refuse(fmt.Sprintf("%v: run tenter down in %s first", err, moved.Camp.Path))
	case errors.Is(err, camp.ErrNoSession):
		return fmt.Errorf("there is no folder %s, which the system makes when you log in: log in as this user, and not with su or sudo",
			filepath.Dir(p.settings.RuntimeFolder))
	}
	return explainState(err)
}

// noteOpenFiles says so when the camp daemon cannot have the open files that several busy tents take.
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

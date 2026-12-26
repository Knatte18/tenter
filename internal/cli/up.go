// up.go holds tenter up, which checks the policy, updates its packs, tries a tent and gives the camp a new program.

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/policy"
	campprogram "github.com/Knatte18/tenter/internal/program"
)

// maxFileSize is the most bytes a policy or a pack can hold,
// and the most a file put in a tent can hold for its changed lines to be printed.
const maxFileSize = 1 << 20

// up starts the camp of the _tenter folder given, or of the one in the folder given.
// A camp that is already started gets a new program, and an error in a check leaves the old one running.
func (p program) up(arguments []string) error {
	folder, err := pathArgument("up", arguments)
	if err != nil {
		return err
	}
	tenterFolder, err := findTenterFolder(folder)
	if err != nil {
		return err
	}
	records, err := camp.LockRecords(tenterFolder)
	if err != nil {
		return err
	}
	defer records.Release()
	folders := packFolders(records, tenterFolder)
	if err := packs.Shipped().FinishMove(folders); err != nil {
		return err
	}
	used, err := readPolicy(tenterFolder)
	if err != nil {
		return err
	}
	path, err := settlePath(used.policy.Path, tenterFolder)
	if err != nil {
		return err
	}
	if err := p.updatePacks(used.policy.Packs, folders); err != nil {
		return err
	}
	if err := used.readPacks(tenterFolder); err != nil {
		return err
	}
	if err := p.tryTent(used, camp.Camp{TenterFolder: tenterFolder, Path: path}); err != nil {
		return err
	}

	replacement, err := p.camps.Replace(tenterFolder, path)
	if err != nil {
		return p.explain(err, used.policy.Path)
	}
	defer replacement.Release()
	if err := p.replaceProgram(replacement, records.Folder); err != nil {
		return err
	}
	switch replacement.Before {
	case camp.Started:
		p.note("the camp was already started, has a new program, and covers %s", path)
	case camp.Crashed:
		p.note("the camp had crashed, is started again, and covers %s", path)
	default:
		p.note("the camp is started, and covers %s", path)
	}
	for _, tent := range replacement.Unserved {
		p.note("%s, was made by another version of tenter, so it has no network until you start it again",
			describeTent(tent))
	}
	p.noteLinger()
	return p.noteOpenFiles()
}

// replaceProgram stops the old program of a camp when it has one, and starts a new one.
// recordsFolder is the path of the project's .tenter folder.
func (p program) replaceProgram(replacement *camp.Replacement, recordsFolder string) error {
	if err := replacement.StopProgram(p.settings.AskedWait); err != nil {
		return fmt.Errorf("the camp's old program cannot be stopped: %w", err)
	}
	if err := campprogram.Start(campprogram.Place{CampFolder: replacement.Folder, Records: recordsFolder}, os.Environ()); err != nil {
		return fmt.Errorf("the camp has crashed, since its new program did not start: %w", err)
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

// noteOpenFiles says so when the camp's program cannot have the open files that several busy tents take.
func (p program) noteOpenFiles() error {
	// Each connection of a tent takes one open file towards the tent and one towards the server.
	const tents, filesOfProgram = 8, 64
	const needed = tents*2*inside.MostConnections + filesOfProgram
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return err
	}
	if limit.Max < needed {
		p.note("the hard limit on open files, which ulimit -Hn shows, is %d, "+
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
		p.note("the camp is gone when you log out everywhere: run loginctl enable-linger once to keep it")
	} else if err != nil {
		p.note("tenter cannot tell whether the camp lives on when you log out: %v", err)
	}
}

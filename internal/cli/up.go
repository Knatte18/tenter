// up.go holds tenter up, which checks the policy, copies the packs it lacks, tries a tent and marks the camp as started.

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/packs"
	"github.com/Knatte18/tenter/internal/policy"
)

// defaultPack is the pack that is always in, without being listed.
const defaultPack = "default"

// maxFileSize is the most bytes a policy or a pack can hold.
const maxFileSize = 1 << 20

// up starts the camp of the _tenter folder given, or of the one in the folder given.
func (p program) up(arguments []string) error {
	folder, err := pathArgument("up", arguments)
	if err != nil {
		return err
	}
	tenterFolder, err := findTenterFolder(folder)
	if err != nil {
		return err
	}
	project, err := readPolicy(tenterFolder)
	if err != nil {
		return err
	}
	path, err := settlePath(project.Path, tenterFolder)
	if err != nil {
		return err
	}
	if err := p.preparePacks(project.Packs, tenterFolder); err != nil {
		return err
	}
	if err := p.tryTent(camp.Camp{TenterFolder: tenterFolder, Path: path}); err != nil {
		return err
	}

	isNew, err := p.camps.Start(tenterFolder, path)
	if err != nil {
		return p.explain(err, project.Path)
	}
	if isNew {
		p.note("the camp is started, and covers %s", path)
	} else {
		p.note("the camp was already started, and covers %s", path)
	}
	p.noteLinger()
	return nil
}

// readPolicy returns the policy in tenterFolder.
func readPolicy(tenterFolder string) (policy.Policy, error) {
	file := filepath.Join(tenterFolder, policyName)
	content, err := readOrdinaryFile(file)
	if err != nil {
		return policy.Policy{}, err
	}
	return policy.ReadPolicy(file, content)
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

// preparePacks copies the shipped packs that the _tenter folder lacks, and checks the form of every pack in use.
func (p program) preparePacks(names []policy.Name, tenterFolder string) error {
	packsFolder := filepath.Join(tenterFolder, "packs")
	inUse := []string{defaultPack}
	toCopy := []string{defaultPack}
	for _, name := range names {
		if slices.Contains(inUse, name.Text) {
			continue
		}
		inUse = append(inUse, name.Text)
		if packs.IsShipped(name.Text) {
			toCopy = append(toCopy, name.Text)
			continue
		}
		file := filepath.Join(packsFolder, packs.FileName(name.Text))
		if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
			return refuseMissingPack(name, file)
		} else if err != nil {
			return err
		}
	}

	records, err := camp.LockRecords(tenterFolder)
	if err != nil {
		return err
	}
	defer records.Release()
	copied, err := packs.CopyMissing(toCopy, packsFolder, filepath.Join(records.Folder, "ready"))
	for _, name := range copied {
		p.note("copied the pack %s to %s", name, filepath.Join(packsFolder, packs.FileName(name)))
	}
	if err != nil {
		return err
	}
	for _, name := range inUse {
		file := filepath.Join(packsFolder, packs.FileName(name))
		content, err := readOrdinaryFile(file)
		if err != nil {
			return err
		}
		if _, err := policy.ReadPack(file, content); err != nil {
			return err
		}
	}
	return nil
}

// refuseMissingPack returns the error for a pack that is neither shipped nor at file.
func refuseMissingPack(name policy.Name, file string) error {
	return name.Refuse("the pack " + name.Text + " is not shipped with tenter, and there is no " + file)
}

// explain adds what the user can do to an error from the camps, and names pathLine when that line is the reason.
func (p program) explain(err error, pathLine policy.PathLine) error {
	var overlap *camp.OverlapError
	var stopping *camp.StoppingError
	var moved *camp.MovedError
	switch {
	case errors.As(err, &overlap):
		return pathLine.Refuse(fmt.Sprintf("%v: a folder has at most one camp, so stop that one with tenter down first", err))
	case errors.As(err, &stopping):
		return fmt.Errorf("%w: run tenter down to finish that, and then tenter up", err)
	case errors.As(err, &moved):
		return pathLine.Refuse(fmt.Sprintf("%v: run tenter down in %s first", err, moved.Camp.Path))
	case errors.Is(err, camp.ErrNoSession):
		return fmt.Errorf("there is no folder %s, which the system makes when you log in: log in as this user, and not with su or sudo",
			filepath.Dir(p.settings.RuntimeFolder))
	}
	return err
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

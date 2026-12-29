// serve.go holds the live tents that a camp daemon serves, and tells one such daemon from another.

package camp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Program tells one daemon of a camp from another. The zero value stands for none.
type Program struct {
	ProcessID int
	// Start is when the process started, in the kernel's clock ticks since the machine did.
	Start uint64
}

// ProgramOf returns the last daemon that the camp of tenterFolder has had, which may have ended.
func (camps Camps) ProgramOf(tenterFolder string) (Program, error) {
	read, err := readProgram(camps.folderOf(tenterFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return Program{}, nil
	}
	return Program{ProcessID: read.ProcessID, Start: read.ProcessStart}, err
}

// HeldTent is a live tent, whose maker is held so that its end is noticed.
type HeldTent struct {
	// Name is the name that the tent has in its camp.
	Name string
	// List is the tent's finished list, in the form it has in a file.
	List []byte
	// SocketFolder is the path of the folder for the sockets that lead out of the tent.
	SocketFolder string
	// Bwrap and Git are the full paths of those programs, as they were recorded with the tent. Git may be empty.
	Bwrap, Git string
	maker      *process
}

// WaitForEnd waits until the process that made the tent has ended, and lets go of it.
func (held *HeldTent) WaitForEnd() error {
	defer held.maker.release()
	_, err := held.maker.waitForEnd(forEver)
	return err
}

// HasEnded reports whether the process that made the tent has ended. The tent must not have been let go of.
func (held *HeldTent) HasEnded() (bool, error) {
	return held.maker.waitForEnd(0)
}

// Release lets go of the tent, when nobody waits for its end.
func (held *HeldTent) Release() {
	held.maker.release()
}

// HoldTent calls serve with the live tent called name, in the camp whose folder is given.
// Until serve returns, nobody removes the folder of the tent. serve must let go of the tent, now or later.
func (camps Camps) HoldTent(campFolder, name string, serve func(*HeldTent) error) error {
	lock, err := camps.lock()
	if err != nil {
		return err
	}
	defer lock.Release()
	held, err := holdTent(filepath.Join(campFolder, tentsFolder, name))
	if err != nil {
		return err
	}
	return serve(held)
}

// HoldTents calls serve with each live tent of the camp whose folder is given.
// It leaves out those whose records have another form.
// Until it returns, nobody removes the folder of a tent. serve must let go of each tent, now or later.
// The error joins those of the single tents, and the others are served all the same.
func (camps Camps) HoldTents(campFolder string, serve func(*HeldTent) error) error {
	lock, err := camps.lock()
	if err != nil {
		return err
	}
	defer lock.Release()
	recorded, err := readableTents(campFolder)
	if err != nil {
		return err
	}
	var errs []error
	for _, one := range recorded {
		if !one.isLive || one.tent.HasOtherForm {
			continue
		}
		held, err := holdTent(one.folder)
		if err == nil {
			err = serve(held)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// holdTent holds the live tent that has the folder given. The caller must hold the lock on all camps.
func holdTent(folder string) (*HeldTent, error) {
	tent, err := readTent(folder)
	if err != nil {
		return nil, err
	}
	if tent.HasOtherForm {
		return nil, fmt.Errorf("the tent in %s was made by another version of tenter", folder)
	}
	list, err := os.ReadFile(filepath.Join(folder, listFile))
	if err != nil {
		return nil, err
	}
	maker, err := holdProcess(tent.ProcessID)
	if err != nil {
		return nil, err
	}
	// Another process can have got the number before it was held, but then the lock is free.
	isLive, err := isLocked(filepath.Join(folder, lockFile))
	if err == nil && (!isLive || maker == nil) {
		err = fmt.Errorf("the tent in %s has ended", folder)
	}
	if err != nil {
		maker.release()
		return nil, err
	}
	return &HeldTent{Name: filepath.Base(folder), List: list, SocketFolder: filepath.Join(folder, socketsFolder),
		Bwrap: tent.Bwrap, Git: tent.Git, maker: maker}, nil
}

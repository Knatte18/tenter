// move.go puts a pack in place in two moves, first its folder and then its file.
// What is left to move lies in a folder of its own until both are done, so that a move that was cut off can be finished.

package packs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	// readyName is the folder where a pack is made ready.
	readyName = "ready"
	// moveName is the folder that holds what is left to move of a pack that is made ready.
	moveName = "move"
)

// HasMove reports whether a pack in recordsFolder was cut off on its way into place.
func HasMove(recordsFolder string) (bool, error) {
	_, err := os.Lstat(filepath.Join(recordsFolder, moveName))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// place puts the shipped pack in place of the copy, or where one is missing.
func (shipped Collection) place(name string, folders Folders) error {
	ready := filepath.Join(folders.Records, readyName)
	if err := os.RemoveAll(ready); err != nil {
		return err
	}
	if err := os.Mkdir(ready, 0o755); err != nil {
		return err
	}
	if err := shipped.write(name, ready); err != nil {
		return err
	}
	// A pack without a folder gets an empty one here, so that the folder of an earlier version goes away.
	if err := os.MkdirAll(filepath.Join(ready, name), 0o755); err != nil {
		return err
	}
	if err := os.Rename(ready, filepath.Join(folders.Records, moveName)); err != nil {
		return err
	}
	return shipped.FinishMove(folders)
}

// FinishMove finishes a move that was cut off, and does nothing when there is none.
// It refuses to put a pack in place that was never shipped, since an agent could have made it.
// The caller must be the only one that uses the folders.
func (shipped Collection) FinishMove(folders Folders) error {
	move := filepath.Join(folders.Records, moveName)
	if hasMove, err := HasMove(folders.Records); err != nil || !hasMove {
		return err
	}
	if err := errors.Join(makeFolder(move), makeFolder(folders.Packs)); err != nil {
		return err
	}
	entries, err := os.ReadDir(move)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		// The file is moved last, so a pack without one here is in place.
		if name, isFile := strings.CutSuffix(entry.Name(), FileName("")); isFile {
			if err := shipped.finishPack(name, move, folders.Packs); err != nil {
				return fmt.Errorf("finish the move of the pack %s: %w", name, err)
			}
		}
	}
	return os.RemoveAll(move)
}

// finishPack moves what is left of the pack in move to packsFolder.
func (shipped Collection) finishPack(name, move, packsFolder string) error {
	folder, target := filepath.Join(move, name), filepath.Join(packsFolder, name)
	folders := os.DirFS(move)
	_, err := os.Lstat(folder)
	isFolderLeft := err == nil
	if errors.Is(err, fs.ErrNotExist) {
		folders = os.DirFS(packsFolder)
	} else if err != nil {
		return err
	}
	sum, err := checksum(os.DirFS(move), folders, name)
	if err != nil {
		return err
	}
	if !slices.Contains(shipped.Checksums[name], sum) {
		return fmt.Errorf("%s holds a pack that this tenter does not know: finish with the tenter that began, "+
			"or remove that folder and see that the pack in %s is whole", move, packsFolder)
	}
	if isFolderLeft {
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		if err := os.Rename(folder, target); err != nil {
			return err
		}
	}
	// An empty folder is that of a pack without one.
	err = os.Remove(target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
		return err
	}
	return os.Rename(filepath.Join(move, FileName(name)), filepath.Join(packsFolder, FileName(name)))
}

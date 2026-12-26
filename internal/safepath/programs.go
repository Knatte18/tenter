// programs.go finds programs by their names in the folders of a PATH.

package safepath

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// executable is the right to start a file, as the access call takes it.
const executable = 1

// FindProgram returns the first program called name in folders, and what its path leads to.
func FindProgram(folders []string, name string) (path string, found Found, exists bool) {
	for _, folder := range folders {
		path := filepath.Join(folder, name)
		found, err := LookUp(path)
		if err != nil || !found.Exists {
			continue
		}
		info, err := os.Lstat(found.Path)
		if err == nil && info.Mode().IsRegular() && syscall.Access(found.Path, executable) == nil {
			return path, found, true
		}
	}
	return "", Found{}, false
}

// FullFolders returns the folders in a value of PATH, each once, without the relative and the empty ones.
func FullFolders(value string) []string {
	var folders []string
	for _, folder := range filepath.SplitList(value) {
		if folder = filepath.Clean(folder); filepath.IsAbs(folder) && !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	return folders
}

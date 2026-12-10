// configdir.go finds the config directory from the working directory and the variable, and reads its regular files.

package configdir

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/tenter/internal/beneath"
)

const (
	// Variable names the environment variable that, set and not empty, names the config directory.
	Variable = "TENTER_CONFIG_DIR"
	// DirName is the name of the config directory in the start root.
	DirName = "_tenter"
	// GrantsFileName is the name of the grants file in the config directory.
	GrantsFileName = "grants.yaml"
)

// gitEntry is the name whose presence, of any type, marks a directory as the start root.
const gitEntry = ".git"

// Directory is a config directory as a start found and read it.
type Directory struct {
	// Path is the directory's absolute path, every symbolic link resolved.
	Path string
	// Named is the directory's absolute path as the variable or the start root names it, its links unresolved.
	Named string
	// StartRoot is the start root of the working directory the directory was found from.
	StartRoot string
	// Files maps the name of each regular file of the directory to its content, read once.
	Files map[string][]byte
}

// GrantsPath answers the path of the directory's grants file.
func (directory Directory) GrantsPath() string {
	return filepath.Join(directory.Path, GrantsFileName)
}

// Grants answers the content of the directory's grants file.
func (directory Directory) Grants() []byte {
	return directory.Files[GrantsFileName]
}

// StartRoot answers the first directory up from workDir, an absolute path, that holds a `.git` entry of any type.
// It answers workDir when none up to `/` does.
// It fails when a `.git` entry cannot be looked up for another reason than its absence.
func StartRoot(workDir string) (string, error) {
	for dir := filepath.Clean(workDir); ; dir = filepath.Dir(dir) {
		_, err := os.Lstat(filepath.Join(dir, gitEntry))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("tenter: look for %s in %s to find the start root: %w", gitEntry, dir, err)
		}
		if dir == filepath.Dir(dir) {
			return filepath.Clean(workDir), nil
		}
	}
}

// Locate answers the path of the config directory for workDir, the absolute working directory, and its start root.
// variable is the value of TENTER_CONFIG_DIR; set and not empty, it names the directory.
// Otherwise the directory is `_tenter` in the start root of workDir.
// It refuses a variable that is no absolute path, and looks at nothing in the directory.
func Locate(workDir, variable string) (dir, startRoot string, err error) {
	startRoot, err = StartRoot(workDir)
	if err != nil {
		return "", "", err
	}
	if variable == "" {
		return filepath.Join(startRoot, DirName), startRoot, nil
	}
	if !filepath.IsAbs(variable) {
		return "", "", fmt.Errorf("tenter: %s is %q, which is no absolute path", Variable, variable)
	}
	return filepath.Clean(variable), startRoot, nil
}

// Find finds the config directory from workDir, the absolute working directory, and reads its files.
// It takes the directory Locate answers for workDir and variable, the value of TENTER_CONFIG_DIR.
// It refuses a directory that does not exist or holds no grants file.
// That refusal names the path it looked at, the variable and `tenter init`.
// It refuses a directory holding any entry other than a regular file, such as a subdirectory or a symbolic link.
func Find(workDir, variable string) (Directory, error) {
	dir, startRoot, err := Locate(workDir, variable)
	if err != nil {
		return Directory{}, err
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Directory{}, fmt.Errorf("tenter: no config directory at %s; "+
			"name one with %s, or make one with `tenter init`", dir, Variable)
	case err != nil:
		return Directory{}, fmt.Errorf("tenter: look at the config directory %s: %w", dir, err)
	case !info.IsDir():
		return Directory{}, fmt.Errorf("tenter: the config directory %s is no directory; "+
			"name one with %s, or make one with `tenter init`", dir, Variable)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Directory{}, fmt.Errorf("tenter: resolve the config directory %s: %w", dir, err)
	}
	files, err := readRegularFiles(resolved)
	if err != nil {
		return Directory{}, err
	}
	if _, found := files[GrantsFileName]; !found {
		return Directory{}, fmt.Errorf("tenter: no grants file at %s; "+
			"name another config directory with %s, or make one with `tenter init`", filepath.Join(dir, GrantsFileName), Variable)
	}
	return Directory{Path: resolved, Named: dir, StartRoot: startRoot, Files: files}, nil
}

// readRegularFiles answers the content of each entry of dir by name, refusing an entry that is no regular file.
// Each file is opened beneath dir following no symbolic link, so an entry swapped for a link after the listing fails.
func readRegularFiles(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("tenter: list the config directory %s: %w", dir, err)
	}
	files := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if !entry.Type().IsRegular() {
			return nil, fmt.Errorf("tenter: the config directory %s holds %s, which is no regular file; "+
				"a config directory holds regular files alone", dir, path)
		}
		file, err := beneath.OpenRegularBeneath(dir, path)
		if err != nil {
			return nil, fmt.Errorf("tenter: read the config directory's file %s: %w", path, err)
		}
		content, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			return nil, fmt.Errorf("tenter: read the config directory's file %s: %w", path, err)
		}
		files[entry.Name()] = content
	}
	return files, nil
}

// repository.go locates the repository a directory lies in and reads names from a record and an index, without git.

package gitcheck

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Repository is the repository a directory lies in, each path absolute and clean.
// The zero Repository means no repository holds the directory.
type Repository struct {
	// WorkTree is the directory holding the .git entry, empty for a bare layout.
	WorkTree string
	// GitDir is the git directory the repository's .git entry or bare layout names.
	GitDir string
	// CommonDir is the last git directory of GitDir's commondir chain, GitDir itself where none names another.
	CommonDir string
}

// Locate finds the repository dir lies in as git's discovery does, without running git.
// From dir upwards it takes the first directory holding a .git entry or being a bare layout.
// It resolves that repository's git directories as the snapshot does: a .git file's gitdir: line and the commondir chain.
// It stops at the filesystem root and answers the zero Repository, and no error, where no repository holds dir.
// It honours no GIT_DIR or GIT_DISCOVERY_ACROSS_FILESYSTEM.
// A read it cannot make, other than of a missing name, fails with that error.
func Locate(dir string) (Repository, error) {
	current, err := filepath.Abs(dir)
	if err != nil {
		return Repository{}, err
	}
	for {
		found, err := placeIn(current)
		if err != nil {
			return Repository{}, err
		}
		for _, candidate := range found {
			gitDirs, err := gitDirectoriesOf(candidate, func(string) error { return nil })
			if err != nil {
				return Repository{}, err
			}
			if len(gitDirs) == 0 {
				continue
			}
			repository := Repository{GitDir: gitDirs[0], CommonDir: gitDirs[len(gitDirs)-1]}
			if !candidate.bare {
				repository.WorkTree = current
			}
			return repository, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return Repository{}, nil
		}
		current = parent
	}
}

// placeIn answers the places dir holds, its .git entry first and then dir itself as a bare layout.
func placeIn(dir string) ([]place, error) {
	var found []place
	info, err := os.Lstat(filepath.Join(dir, dotGit))
	switch {
	case err == nil:
		found = append(found, place{path: filepath.Join(dir, dotGit), kind: info.Mode().Type()})
	case !isMissing(err):
		return nil, fmt.Errorf("cannot read %s: %w", filepath.Join(dir, dotGit), err)
	}
	var lookupErr error
	if holdsBareLayout(func(name string) bool {
		_, err := os.Lstat(filepath.Join(dir, name))
		if err != nil && !isMissing(err) {
			lookupErr = fmt.Errorf("cannot read %s: %w", filepath.Join(dir, name), err)
		}
		return err == nil
	}) {
		found = append(found, place{path: dir, bare: true})
	}
	return found, lookupErr
}

// ReadIndexGitlinks answers the paths of the gitlink entries, mode 160000, of the index at path.
// A missing index answers none.
// It fails at an index holding the split-index or sparse-index extension.
// It fails at one of a version other than 2, 3 or 4, at one larger than 256 MiB, and at one it cannot read or parse.
func ReadIndexGitlinks(path string) ([]string, error) {
	return readIndexGitlinks(path)
}

// GitDirectories answers the path of each git directory the record holds, in the order the snapshot found them.
func (record *Record) GitDirectories() []string {
	paths := make([]string, 0, len(record.gitDirs))
	for _, gitDir := range record.gitDirs {
		paths = append(paths, gitDir.path)
	}
	return paths
}

// RedirectPaths answers each redirect path the record holds, sorted.
func (record *Record) RedirectPaths() []string {
	return slices.Sorted(maps.Keys(record.redirects))
}

// Package repo knows git repositories, worktrees and submodules by the files git keeps for them.
// It runs no git and changes nothing.
// An agent may have made every file it reads, so a .git file counts only when the git folder it names points back.
// What cannot be read is not known as anything.
package repo

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	gitName = ".git"
	// linkPrefix is what a .git file begins with.
	linkPrefix = "gitdir: "
)

// Checkout is a repository, or a worktree or submodule of one. Its paths are looked up.
type Checkout struct {
	// Folder is the top folder of the checked-out files, and empty when there are none.
	Folder string
	// GitFolder is the git folder of this checkout. For a worktree it lies in CommonFolder.
	GitFolder string
	// CommonFolder is the git folder that holds the history, and equals GitFolder but for a worktree.
	CommonFolder string
}

// IsGitFolder reports whether path is a folder that holds a history of its own, whatever it is called.
func IsGitFolder(path string) bool {
	return isFile(filepath.Join(path, "HEAD")) && isFolder(filepath.Join(path, "objects")) &&
		isFolder(filepath.Join(path, "refs")) && !exists(filepath.Join(path, "commondir"))
}

// Repository returns the repository whose .git is a folder in folder, and false when there is none.
// The path of folder must be looked up.
func Repository(folder string) (Checkout, bool) {
	gitFolder := filepath.Join(folder, gitName)
	if !isFolder(gitFolder) || !IsGitFolder(gitFolder) {
		return Checkout{}, false
	}
	return Checkout{Folder: folder, GitFolder: gitFolder, CommonFolder: gitFolder}, true
}

// Worktree returns the worktree whose top folder is folder, and false when it is not a real one.
// The path of folder must be looked up.
func Worktree(folder string) (Checkout, bool) {
	gitFile := filepath.Join(folder, gitName)
	gitFolder, isRead := readPath(gitFile, linkPrefix)
	if !isRead || filepath.Base(filepath.Dir(gitFolder)) != "worktrees" || covers(gitFolder, folder) {
		return Checkout{}, false
	}
	common := filepath.Dir(filepath.Dir(gitFolder))
	if named, isRead := readPath(filepath.Join(gitFolder, "commondir"), ""); !isRead || named != common {
		return Checkout{}, false
	}
	if back, isRead := readPath(filepath.Join(gitFolder, "gitdir"), ""); !isRead || back != gitFile {
		return Checkout{}, false
	}
	if !IsGitFolder(common) {
		return Checkout{}, false
	}
	return Checkout{Folder: folder, GitFolder: gitFolder, CommonFolder: common}, true
}

// Submodule returns the submodule whose top folder is folder, and false when it is not a real one.
// It must belong to a checkout that has one of gitFolders, or to a submodule of such a checkout.
// All the paths must be looked up.
func Submodule(folder string, gitFolders []string) (Checkout, bool) {
	gitFolder, isRead := readPath(filepath.Join(folder, gitName), linkPrefix)
	if !isRead || !IsGitFolder(gitFolder) {
		return Checkout{}, false
	}
	isModuleOf := func(outer string) bool {
		modules := filepath.Join(outer, "modules")
		return gitFolder != modules && covers(modules, gitFolder)
	}
	if !slices.ContainsFunc(gitFolders, isModuleOf) {
		return Checkout{}, false
	}
	if back, isSet := configuredFolder(gitFolder); !isSet || back != folder {
		return Checkout{}, false
	}
	return Checkout{Folder: folder, GitFolder: gitFolder, CommonFolder: gitFolder}, true
}

// Checkouts returns the top folders of the worktrees that the repository with gitFolder keeps a record of.
// Those that are gone are left out.
func Checkouts(gitFolder string) []string {
	var folders []string
	for _, record := range foldersIn(filepath.Join(gitFolder, "worktrees")) {
		if gitFile, isRead := readPath(filepath.Join(record, "gitdir"), ""); isRead {
			folders = append(folders, filepath.Dir(gitFile))
		}
	}
	return folders
}

// TopFolder returns the top folder of the repository that folder lies in, and folder itself when it lies in none.
// In a worktree it is that of the main checkout, or the git folder itself when the repository is bare.
// The path of folder must be looked up.
func TopFolder(folder string) string {
	checkout, isFound := Around(folder)
	switch {
	case !isFound:
		return folder
	case checkout.GitFolder == checkout.CommonFolder && checkout.Folder != "":
		return checkout.Folder
	case filepath.Base(checkout.CommonFolder) == gitName:
		return filepath.Dir(checkout.CommonFolder)
	}
	if main, isSet := configuredFolder(checkout.CommonFolder); isSet {
		return main
	}
	return checkout.CommonFolder
}

// Around returns the innermost checkout that folder lies in, or the bare repository, and false when it lies in none.
// The path of folder must be looked up.
func Around(folder string) (Checkout, bool) {
	if checkout, isFound := Repository(folder); isFound {
		return checkout, true
	}
	if checkout, isFound := Worktree(folder); isFound {
		return checkout, true
	}
	if filepath.Base(folder) != gitName && IsGitFolder(folder) {
		return Checkout{GitFolder: folder, CommonFolder: folder}, true
	}
	parent := filepath.Dir(folder)
	if parent == folder {
		return Checkout{}, false
	}
	outer, isFound := Around(parent)
	if isFound {
		if checkout, isSubmodule := Submodule(folder, []string{outer.GitFolder}); isSubmodule {
			return checkout, true
		}
	}
	return outer, isFound
}

// configuredFolder returns the folder that core.worktree names in the config of gitFolder, and false when none is there.
func configuredFolder(gitFolder string) (string, bool) {
	content, isRead := readSmallFile(filepath.Join(gitFolder, "config"))
	if !isRead {
		return "", false
	}
	value, isSet := coreWorktree(content)
	if !isSet {
		return "", false
	}
	return lookUpFrom(gitFolder, value)
}

// readPath returns the looked-up path that file holds after prefix, and false when it leads to nothing.
func readPath(file, prefix string) (string, bool) {
	content, isRead := readSmallFile(file)
	if !isRead || !strings.HasPrefix(content, prefix) {
		return "", false
	}
	return lookUpFrom(filepath.Dir(file), strings.TrimRight(content[len(prefix):], "\r\n"))
}

// lookUpFrom looks up path, which starts in folder when it is relative, and returns false when it leads to nothing.
func lookUpFrom(folder, path string) (string, bool) {
	if path == "" {
		return "", false
	}
	if !filepath.IsAbs(path) {
		path = folder + "/" + path
	}
	found, err := safepath.LookUp(path)
	return found.Path, err == nil && found.Exists
}

// covers reports whether inner is outer or lies in it.
func covers(outer, inner string) bool {
	return inner == outer || strings.HasPrefix(inner, strings.TrimSuffix(outer, "/")+"/")
}

// Package gitchecktest lays out the generated tree the git check's benchmarks measure.
// Only tests and benchmarks import it.
package gitchecktest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const (
	// topDirectories are the directories directly in the generated tree's root.
	topDirectories = 100
	// subdirectories are the directories in each top directory.
	subdirectories = 99
	// filesPerDirectory are the files in each directory of the tree.
	filesPerDirectory = 10
	// repositories are the top directories that hold a repository's .git.
	repositories = 10
)

// GenerateTree lays out a tree of 100,000 files in 10,000 directories at root, which must exist.
// Each of the first 10 top directories holds a .git directory with a HEAD, a config, objects, refs and a hook.
// It fails tb when a file or directory cannot be made.
func GenerateTree(tb testing.TB, root string) {
	tb.Helper()
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	makeDirectory := func(path string) {
		if err := os.MkdirAll(path, 0o700); err != nil {
			tb.Fatal(err)
		}
	}
	fill := func(dir string) {
		makeDirectory(dir)
		for file := range filesPerDirectory {
			write(filepath.Join(dir, fmt.Sprintf("f%d", file)), "f\n")
		}
	}
	for top := range topDirectories {
		topDir := filepath.Join(root, fmt.Sprintf("d%03d", top))
		fill(topDir)
		for sub := range subdirectories {
			fill(filepath.Join(topDir, fmt.Sprintf("s%03d", sub)))
		}
		if top >= repositories {
			continue
		}
		gitDir := filepath.Join(topDir, ".git")
		for _, dir := range []string{"objects", filepath.Join("refs", "heads"), "hooks"} {
			makeDirectory(filepath.Join(gitDir, dir))
		}
		write(filepath.Join(gitDir, "HEAD"), "ref: refs/heads/main\n")
		write(filepath.Join(gitDir, "config"), "[core]\n\trepositoryformatversion = 0\n")
		write(filepath.Join(gitDir, "hooks", "pre-commit.sample"), "#!/bin/sh\n")
	}
}

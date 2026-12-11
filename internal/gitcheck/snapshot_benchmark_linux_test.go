//go:build linux

// snapshot_benchmark_linux_test.go measures the two walks the git check adds to a start, on a generated tree.
// It measures them with the snapshot's watches armed and without.

package gitcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/grants"
)

const (
	// benchmarkTopDirectories are the directories directly in the generated tree's root.
	benchmarkTopDirectories = 100
	// benchmarkSubdirectories are the directories in each top directory.
	benchmarkSubdirectories = 99
	// benchmarkFilesPerDirectory are the files in each directory of the tree.
	benchmarkFilesPerDirectory = 10
	// benchmarkRepositories are the top directories that hold a repository's .git.
	benchmarkRepositories = 10
)

// BenchmarkSnapshotAndCheckOfAGeneratedTree times a snapshot and a check of a tree the start leaves unchanged.
// It runs once with the snapshot arming no watch and once with it arming a real inotify instance.
// The tree holds 100,000 files in 10,000 directories, 10 of them nested repositories.
// It reports the places the snapshot recorded, and the watches it added.
func BenchmarkSnapshotAndCheckOfAGeneratedTree(b *testing.B) {
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	generateBenchmarkTree(b, root)
	resolved := []grants.PathGrant{
		{Name: "tree", Path: root, Named: root, Access: grants.GrantAccess([]string{"read", "write"}), Dir: true},
	}
	trees := []grants.GitCheckTree{{Name: "tree", Path: root}}
	rename := func(_, path string) (string, error) {
		return "", fmt.Errorf("nothing changed, yet %s is renamed", path)
	}
	measure := func(b *testing.B, armed bool) {
		places, watches := 0, 0
		for b.Loop() {
			var addWatch AddWatch
			closeWatches := func() {}
			if armed {
				descriptor, err := unix.InotifyInit1(unix.IN_CLOEXEC)
				if err != nil {
					b.Fatal(err)
				}
				closeWatches = func() { unix.Close(descriptor) }
				addWatch = func(path string, kind WatchKind) (int32, error) {
					mask := uint32(
						unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW,
					)
					if kind == WatchWrites {
						mask = unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_DONT_FOLLOW
					}
					id, err := unix.InotifyAddWatch(descriptor, path, mask)
					if err == nil {
						watches++
					}
					return int32(id), err
				}
			}
			record, err := Snapshot(trees, resolved, nil, addWatch)
			if err != nil {
				b.Fatal(err)
			}
			if findings := Check(record, nil, rename); len(findings) != 0 {
				b.Fatalf("Check() findings = %+v; want none", findings)
			}
			closeWatches()
			places = len(record.places)
		}
		b.ReportMetric(float64(places), "places")
		if armed {
			b.ReportMetric(float64(watches)/float64(b.N), "watches")
		}
	}
	b.Run("Unarmed", func(b *testing.B) { measure(b, false) })
	b.Run("Armed", func(b *testing.B) { measure(b, true) })
}

// generateBenchmarkTree lays out the benchmark's tree at root.
// Each of the first top directories holds a .git directory with a HEAD, a config, objects, refs and a hook.
func generateBenchmarkTree(b *testing.B, root string) {
	b.Helper()
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	makeDirectory := func(path string) {
		if err := os.MkdirAll(path, 0o700); err != nil {
			b.Fatal(err)
		}
	}
	fill := func(dir string) {
		makeDirectory(dir)
		for file := range benchmarkFilesPerDirectory {
			write(filepath.Join(dir, fmt.Sprintf("f%d", file)), "f\n")
		}
	}
	for top := range benchmarkTopDirectories {
		topDir := filepath.Join(root, fmt.Sprintf("d%03d", top))
		fill(topDir)
		for sub := range benchmarkSubdirectories {
			fill(filepath.Join(topDir, fmt.Sprintf("s%03d", sub)))
		}
		if top >= benchmarkRepositories {
			continue
		}
		gitDir := filepath.Join(topDir, dotGit)
		for _, dir := range []string{"objects", filepath.Join("refs", "heads"), "hooks"} {
			makeDirectory(filepath.Join(gitDir, dir))
		}
		write(filepath.Join(gitDir, "HEAD"), "ref: refs/heads/main\n")
		write(filepath.Join(gitDir, "config"), "[core]\n\trepositoryformatversion = 0\n")
		write(filepath.Join(gitDir, "hooks", "pre-commit.sample"), "#!/bin/sh\n")
	}
}

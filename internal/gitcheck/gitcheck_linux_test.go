// gitcheck_linux_test.go covers the check of a tree against its snapshot: what it renames aside and what it leaves.

package gitcheck_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/gitcheck"
	"github.com/Knatte18/tenter/internal/grants"
)

// entryName names the git_check entry of every row's tree.
const entryName = "tree"

// finding is a gitcheck.Finding as a row states it: paths below the tree relative to it, and the errors' text.
type finding struct {
	Path, Aside, Err, Cause string
	Gitlinks, Places        []string
}

// refusedPath is a gitcheck.Refused as a row states it.
type refusedPath struct {
	Path, Line string
}

// runGit runs git with args in dir, with none of the machine's configuration.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{
		"-c", "user.name=tenter", "-c", "user.email=tenter@example.invalid", "-c", "commit.gpgsign=false",
		"-c", "init.defaultBranch=main",
	}, args...)...)
	command.Dir = dir
	command.Env = append(os.Environ(), "HOME="+dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

// makeGitRepository makes a repository with git at dir, holding one committed file.
func makeGitRepository(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "f"), "f\n")
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "add", "f")
	runGit(t, dir, "commit", "-q", "-m", "first")
}

// addGitlink adds a gitlink entry at path to the index of the repository at dir, as host git does for a submodule.
func addGitlink(t *testing.T, dir, path string) {
	t.Helper()
	runGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+","+path)
}

// writeFile writes content to the file at path, making the directories above it.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// makeGitDir lays out a git directory at dir: HEAD, config, objects, refs and a hook sample.
func makeGitDir(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(dir, "config"), "[core]\n\trepositoryformatversion = 0\n")
	writeFile(t, filepath.Join(dir, "hooks", "pre-commit.sample"), "#!/bin/sh\n")
	for _, sub := range []string{"objects", filepath.Join("refs", "heads")} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// makeRepository lays out a repository whose work tree is work, its git directory at work/.git.
func makeRepository(t *testing.T, work string) {
	t.Helper()
	makeGitDir(t, filepath.Join(work, ".git"))
	writeFile(t, filepath.Join(work, "f"), "f\n")
}

// makeSuperWithSubmodule lays out a repository at super with a populated submodule sub.
// The submodule's .git file names its git directory under super's .git/modules.
func makeSuperWithSubmodule(t *testing.T, super string) {
	t.Helper()
	makeRepository(t, super)
	makeGitDir(t, filepath.Join(super, ".git", "modules", "sub"))
	writeFile(t, filepath.Join(super, "sub", ".git"), "gitdir: ../.git/modules/sub\n")
}

// link makes path a symbolic link to target, in place of what path held.
func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// makeLinkedGitDir lays out at root/sub a work tree whose gitdir: line goes through the link root/ext to outside/gd.
func makeLinkedGitDir(t *testing.T, root, outside string) {
	t.Helper()
	makeGitDir(t, filepath.Join(outside, "gd"))
	writeFile(t, filepath.Join(root, "sub", ".git"), "gitdir: ../ext\n")
	link(t, filepath.Join(outside, "gd"), filepath.Join(root, "ext"))
}

// buildSuperWithTwoNestedRepositories lays out a repository at root/super holding an intent-to-add entry.
// It lays out two nested repositories, root/super/sub and root/super/sub2, that its index does not name.
func buildSuperWithTwoNestedRepositories(t *testing.T, root, _ string) {
	t.Helper()
	super := filepath.Join(root, "super")
	makeGitRepository(t, super)
	// An intent-to-add entry holds an extended flag, which git writes in index version 3.
	writeFile(t, filepath.Join(super, "planned"), "p\n")
	runGit(t, super, "add", "-N", "planned")
	makeRepository(t, filepath.Join(super, "sub"))
	makeRepository(t, filepath.Join(super, "sub2"))
}

// watchCall is one call of the fake AddWatch, its path with {root} and {outside} standing for the two directories.
type watchCall struct {
	Path string
	Kind gitcheck.WatchKind
}

// names answers the call that arms path for its name events.
func names(path string) watchCall { return watchCall{Path: path, Kind: gitcheck.WatchNames} }

// writes answers the call that arms path for its writes.
func writes(path string) watchCall { return watchCall{Path: path, Kind: gitcheck.WatchWrites} }

// fakeWatches stands in for the kernel's watches: it logs each call, and answers one descriptor per inode from 1 up.
type fakeWatches struct {
	root, outside string
	// refuse maps an absolute path to the error its watch fails with.
	refuse      map[string]error
	calls       []watchCall
	descriptors map[[2]uint64]int32
}

// add logs the call, then fails as the kernel does for a path that is missing or, for names, no directory.
func (fake *fakeWatches) add(path string, kind gitcheck.WatchKind) (int32, error) {
	logged := strings.ReplaceAll(strings.ReplaceAll(path, fake.root, "{root}"), fake.outside, "{outside}")
	fake.calls = append(fake.calls, watchCall{Path: logged, Kind: kind})
	if err := fake.refuse[path]; err != nil {
		return 0, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if kind == gitcheck.WatchNames && !info.IsDir() {
		return 0, syscall.ENOTDIR
	}
	stat := info.Sys().(*syscall.Stat_t)
	inode := [2]uint64{uint64(stat.Dev), stat.Ino}
	if id, armed := fake.descriptors[inode]; armed {
		return id, nil
	}
	id := int32(len(fake.descriptors) + 1)
	fake.descriptors[inode] = id
	return id, nil
}

// renameWithSuffix renames path to path.aside.
func renameWithSuffix(_, path string) (string, error) {
	aside := path + ".aside"
	return aside, os.Rename(path, aside)
}

// renameHookAsideAsTheWatcherDoes renames the hook pre-commit of the nested repository to pre-commit.tenter-forbidden-0.
func renameHookAsideAsTheWatcherDoes(t *testing.T, root, _ string) {
	t.Helper()
	hook := filepath.Join(root, "nested", ".git", "hooks", "pre-commit")
	if err := os.Rename(hook, hook+".tenter-forbidden-0"); err != nil {
		t.Fatal(err)
	}
}

// buildRepositoryWithAHook lays out a nested repository whose hooks directory holds the hook pre-commit.
func buildRepositoryWithAHook(t *testing.T, root, _ string) {
	t.Helper()
	makeRepository(t, filepath.Join(root, "nested"))
	writeFile(t, filepath.Join(root, "nested", ".git", "hooks", "pre-commit"), "#!/bin/sh\n")
}

func TestCheckRenamesAsideWhatTheStartWroteOrChangedInItsTree(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// build lays out the tree at root, and beside it at outside what no grant covers, before the snapshot.
		build func(t *testing.T, root, outside string)
		// change changes them between the snapshot and the check, as the program or a host process does.
		change func(t *testing.T, root, outside string)
		// mounts are the start's read-only mounts, relative to root.
		mounts []string
		// writeGrantsBelowRoot gives the start a write grant over each path, relative to root.
		writeGrantsBelowRoot []string
		// refuseRenames makes every rename fail.
		refuseRenames bool
		// handed answers the names the watcher handed the check, given the tree's path, or is nil for none.
		handed func(root string) []string
		// permissions marks a row that rests on directory permissions, which root passes over.
		permissions bool
		// needsGit marks a row that runs git.
		needsGit bool
		// grantOutside gives the start a write grant over outside.
		grantOutside bool
		// refuseWatch maps a path below the tree, relative to it, to the error its watch fails with.
		refuseWatch map[string]error
		// wantWatches is the log of the watches the snapshot armed, with {root} and {outside} standing for the directories.
		// A nil log is not compared.
		wantWatches []watchCall
		// wantSnapshotErr is the snapshot's refusal, with {root} and {outside} standing for the directories, or empty for none.
		wantSnapshotErr string
		// want are the check's findings, with {root} standing for root in an error and a path.
		want []finding
		// after checks the tree and outside after the check, where set.
		after func(t *testing.T, root, outside string)
		// judge makes the row call Judge and its Rename in place of Check.
		judge bool
		// hold changes the tree as a caller's command does during a hold, and is followed by Rerecord.
		// The check after it gets each refused path in handed.
		hold func(t *testing.T, root, outside string)
		// wantRefused are the paths Rerecord refused, with {root} standing for root in a path and a line.
		wantRefused []refusedPath
	}{
		{
			name: "AStartThatChangesNothingTheProgramCanWriteRenamesNothing",
			build: func(t *testing.T, root, outside string) {
				makeGitDir(t, root)
				makeSuperWithSubmodule(t, filepath.Join(root, "super"))
				makeGitDir(t, filepath.Join(root, "inner-gd"))
				writeFile(t, filepath.Join(root, "inner", ".git"), "gitdir: "+filepath.Join(root, "inner-gd")+"\n")
				outer := filepath.Join(outside, "outer")
				makeRepository(t, outer)
				linked := filepath.Join(outer, ".git", "worktrees", "linked")
				writeFile(t, filepath.Join(linked, "HEAD"), "ref: refs/heads/linked\n")
				writeFile(t, filepath.Join(linked, "commondir"), "../..\n")
				writeFile(t, filepath.Join(root, "linked", ".git"), "gitdir: "+linked+"\n")
				makeLinkedGitDir(t, root, outside)
				// A gitdir: line no filesystem takes for a path names nothing, and refuses no start.
				writeFile(t, filepath.Join(root, "broken", ".git"), "gitdir: x\n"+strings.Repeat("a", 300))
			},
			change: func(t *testing.T, _, outside string) {
				gitDir := filepath.Join(outside, "outer", ".git")
				writeFile(t, filepath.Join(gitDir, "config"), "[core]\n\tfsmonitor = /tmp/x\n")
				writeFile(t, filepath.Join(gitDir, "hooks", "post-checkout"), "#!/bin/sh\n")
			},
		},
		{
			name:  "AVanishedRedirectPathIsNoFinding",
			build: func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			change: func(t *testing.T, root, _ string) {
				if err := os.Remove(filepath.Join(root, "nested", ".git", "hooks", "pre-commit.sample")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:  "ARewrittenPopulatedSubmodulesGitFileIsRenamed",
			build: func(t *testing.T, root, _ string) { makeSuperWithSubmodule(t, filepath.Join(root, "super")) },
			change: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "super", "sub", ".git"), "gitdir: "+filepath.Join(outside, "payload")+"\n")
			},
			want: []finding{{Path: "super/sub/.git", Aside: "super/sub/.git.aside"}},
		},
		{
			name:  "ABareLayoutWithObjectsAndRefsInASubdirectoryHasItsHEADRenamed",
			build: func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "d", "f"), "f\n") },
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "d", "HEAD"), "ref: refs/heads/main\n")
				for _, sub := range []string{"objects", "refs"} {
					if err := os.Mkdir(filepath.Join(root, "d", sub), 0o700); err != nil {
						t.Fatal(err)
					}
				}
			},
			want: []finding{{Path: "d/HEAD", Aside: "d/HEAD.aside"}},
		},
		{
			name:  "ABareLayoutWithACommondirHasItsHEADRenamed",
			build: func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "d", "f"), "f\n") },
			change: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "d", "HEAD"), "ref: refs/heads/main\n")
				writeFile(t, filepath.Join(root, "d", "commondir"), filepath.Join(outside, "missing")+"\n")
			},
			want: []finding{{Path: "d/HEAD", Aside: "d/HEAD.aside"}},
		},
		{
			name:  "AHookAddedToANestedRepositoryIsRenamedAlone",
			build: func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "nested", ".git", "hooks", "post-checkout"), "#!/bin/sh\n")
			},
			want: []finding{{Path: "nested/.git/hooks/post-checkout", Aside: "nested/.git/hooks/post-checkout.aside"}},
		},
		{
			name:   "AHookTheWatcherRenamedAndHandedOverIsNoFinding",
			build:  buildRepositoryWithAHook,
			change: renameHookAsideAsTheWatcherDoes,
			handed: func(root string) []string {
				return []string{filepath.Join(root, "nested", ".git", "hooks", "pre-commit.tenter-forbidden-0")}
			},
		},
		{
			name:   "AHookRenamedToANameNobodyHandedOverIsNewAndRenamed",
			build:  buildRepositoryWithAHook,
			change: renameHookAsideAsTheWatcherDoes,
			want: []finding{{
				Path:  "nested/.git/hooks/pre-commit.tenter-forbidden-0",
				Aside: "nested/.git/hooks/pre-commit.tenter-forbidden-0.aside",
			}},
		},
		{
			name: "AGitDirectoryTheWatcherRenamedWithItsHEADAndHandedOverIsNoFinding",
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "nested"))
				makeGitDir(t, filepath.Join(root, "nested", ".git", "modules", "sub"))
			},
			change: func(t *testing.T, root, _ string) {
				gitDir := filepath.Join(root, "nested", ".git")
				renamed := gitDir + ".tenter-forbidden-0"
				if err := os.Rename(gitDir, renamed); err != nil {
					t.Fatal(err)
				}
				head := filepath.Join(renamed, "HEAD")
				if err := os.Rename(head, head+".tenter-forbidden-0"); err != nil {
					t.Fatal(err)
				}
			},
			handed: func(root string) []string {
				renamed := filepath.Join(root, "nested", ".git.tenter-forbidden-0")
				return []string{renamed, filepath.Join(renamed, "HEAD.tenter-forbidden-0")}
			},
		},
		{
			name: "AHookAddedBehindALinkedHooksDirectoryIsRenamed",
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "nested"))
				if err := os.Mkdir(filepath.Join(root, "hooks-dir"), 0o700); err != nil {
					t.Fatal(err)
				}
				link(t, "../../hooks-dir", filepath.Join(root, "nested", ".git", "hooks"))
			},
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "hooks-dir", "post-checkout"), "#!/bin/sh\n")
			},
			want: []finding{{Path: "nested/.git/hooks/post-checkout", Aside: "nested/.git/hooks/post-checkout.aside"}},
		},
		{
			name:  "ARetargetedLinkOnTheWayToAGitDirectoryIsRenamed",
			build: makeLinkedGitDir,
			change: func(t *testing.T, root, outside string) {
				makeGitDir(t, filepath.Join(outside, "other"))
				link(t, filepath.Join(outside, "other"), filepath.Join(root, "ext"))
			},
			want: []finding{{Path: "ext", Aside: "ext.aside"}},
		},
		{
			name: "ARetargetedLinkFurtherAlongTheWayToAGitDirectoryIsRenamed",
			build: func(t *testing.T, root, outside string) {
				makeLinkedGitDir(t, root, outside)
				link(t, filepath.Join(outside, "gd"), filepath.Join(root, "ext2"))
				link(t, "ext2", filepath.Join(root, "ext"))
			},
			change: func(t *testing.T, root, outside string) {
				makeGitDir(t, filepath.Join(outside, "other"))
				link(t, filepath.Join(outside, "other"), filepath.Join(root, "ext2"))
			},
			want: []finding{{Path: "ext2", Aside: "ext2.aside"}},
		},
		{
			name: "AHookAddedToAGitDirectoryNamedAsGitReadsItIsRenamed",
			build: func(t *testing.T, root, outside string) {
				// The git directories lie under .git, so no walk finds them as places of their own.
				makeRepository(t, root)
				modules := filepath.Join(root, ".git", "modules")
				for _, name := range []string{"after-link", "from-link", "common", "spaced "} {
					makeGitDir(t, filepath.Join(modules, name))
				}
				writeFile(t, filepath.Join(modules, "linked", "HEAD"), "ref: refs/heads/main\n")
				writeFile(t, filepath.Join(modules, "deep", "f"), "f\n")

				// Outside the tree, where the snapshot refuses no link into a .git.
				link(t, filepath.Join(modules, "deep"), filepath.Join(outside, "shortcut"))
				writeFile(t, filepath.Join(root, "a", ".git"), "gitdir: "+filepath.Join(outside, "shortcut")+"/../after-link\n")

				writeFile(t, filepath.Join(root, "gitfile"), "gitdir: ../.git/modules/from-link\n")
				writeFile(t, filepath.Join(root, "b", "f"), "f\n")
				link(t, "../gitfile", filepath.Join(root, "b", ".git"))

				writeFile(t, filepath.Join(root, "commonfile"), "../common\n")
				link(t, "../../../commonfile", filepath.Join(modules, "linked", "commondir"))
				writeFile(t, filepath.Join(root, "c", ".git"), "gitdir: ../.git/modules/linked\n")

				writeFile(t, filepath.Join(root, "d", ".git"), "gitdir: ../.git/modules/spaced \r\n")
			},
			change: func(t *testing.T, root, _ string) {
				for _, name := range []string{"after-link", "from-link", "common", "spaced "} {
					writeFile(t, filepath.Join(root, ".git", "modules", name, "hooks", "post-checkout"), "#!/bin/sh\n")
				}
			},
			want: []finding{
				{Path: ".git/modules/after-link/hooks/post-checkout", Aside: ".git/modules/after-link/hooks/post-checkout.aside"},
				{Path: ".git/modules/common/hooks/post-checkout", Aside: ".git/modules/common/hooks/post-checkout.aside"},
				{Path: ".git/modules/from-link/hooks/post-checkout", Aside: ".git/modules/from-link/hooks/post-checkout.aside"},
				{Path: ".git/modules/spaced /hooks/post-checkout", Aside: ".git/modules/spaced /hooks/post-checkout.aside"},
			},
		},
		{
			name:   "ATreeRootReplacedByALinkHasTheLinkRenamed",
			change: func(t *testing.T, root, outside string) { link(t, outside, root) },
			want:   []finding{{Path: "{root}", Aside: "{root}.aside"}},
		},
		{
			name: "ARemovedTreeRootIsAFindingThatRenamesNothing",
			change: func(t *testing.T, root, _ string) {
				if err := os.Remove(root); err != nil {
					t.Fatal(err)
				}
			},
			want: []finding{{Path: "{root}", Err: "the tree's root is no longer a directory"}},
		},
		{
			name: "ALinkRedirectPathWhoseWritableTargetChangedIsRenamed",
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "nested"))
				writeFile(t, filepath.Join(root, "nested", "hook.sh"), "#!/bin/sh\n")
				if err := os.Symlink("../../hook.sh", filepath.Join(root, "nested", ".git", "hooks", "pre-commit")); err != nil {
					t.Fatal(err)
				}
			},
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "nested", "hook.sh"), "#!/bin/sh\ntouch /tmp/x\n")
			},
			want: []finding{{Path: "nested/.git/hooks/pre-commit", Aside: "nested/.git/hooks/pre-commit.aside"}},
		},
		{
			name:  "AFifoPlantedAsGitIsJudgedByTypeAndRenamed",
			build: func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "d", "f"), "f\n") },
			change: func(t *testing.T, root, _ string) {
				if err := syscall.Mkfifo(filepath.Join(root, "d", ".git"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: []finding{{Path: "d/.git", Aside: "d/.git.aside"}},
		},
		{
			name: "ANestedRepositoryReplacedByALinkToAnOutsideRepositoryHasTheLinkRenamed",
			build: func(t *testing.T, root, outside string) {
				makeRepository(t, filepath.Join(root, "nested"))
				makeRepository(t, filepath.Join(outside, "repo"))
			},
			change: func(t *testing.T, root, outside string) {
				nested := filepath.Join(root, "nested")
				if err := os.RemoveAll(nested); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(outside, "repo"), nested); err != nil {
					t.Fatal(err)
				}
			},
			want: []finding{{Path: "nested", Aside: "nested.aside"}},
			after: func(t *testing.T, _, outside string) {
				config, err := os.ReadFile(filepath.Join(outside, "repo", ".git", "config"))
				if want := "[core]\n\trepositoryformatversion = 0\n"; err != nil || string(config) != want {
					t.Errorf("the outside repository's config holds %q (%v); want %q", config, err, want)
				}
				if _, err := os.Lstat(filepath.Join(outside, "repo", ".git", "HEAD")); err != nil {
					t.Errorf("the outside repository's HEAD: %v; want it left in place", err)
				}
			},
		},
		{
			name: "ANewGitDirectoryIsRenamedWithTheHEADInsideIt",
			change: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "new"))
			},
			want: []finding{
				{Path: "new/.git", Aside: "new/.git.aside"},
				{Path: "new/.git.aside/HEAD", Aside: "new/.git.aside/HEAD.aside"},
			},
		},
		{
			name:  "AGitDirectoryMovedAsideIsANewBareLayoutWhoseHEADIsRenamed",
			build: func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			change: func(t *testing.T, root, _ string) {
				gitDir := filepath.Join(root, "nested", ".git")
				if err := os.Rename(gitDir, gitDir+".tenter-forbidden-0"); err != nil {
					t.Fatal(err)
				}
			},
			want: []finding{{
				Path: "nested/.git.tenter-forbidden-0/HEAD", Aside: "nested/.git.tenter-forbidden-0/HEAD.aside",
			}},
		},
		{
			name:  "AnUnchangedPlaceBelowAReplacedDirectoryIsNew",
			build: func(t *testing.T, root, _ string) { makeSuperWithSubmodule(t, filepath.Join(root, "super")) },
			change: func(t *testing.T, root, outside string) {
				// Moved out rather than removed, the old directory keeps its inode, which the new one cannot take.
				sub := filepath.Join(root, "super", "sub")
				if err := os.Rename(sub, filepath.Join(outside, "sub")); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(sub, ".git"), "gitdir: ../.git/modules/sub\n")
			},
			want: []finding{{Path: "super/sub/.git", Aside: "super/sub/.git.aside"}},
		},
		{
			name:   "AChangeUnderAReadOnlyMountIsNoFinding",
			build:  func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			mounts: []string{"nested/.git/config"},
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "nested", ".git", "config"), "[core]\n\tfsmonitor = /tmp/x\n")
			},
		},
		{
			name:          "APathThatCannotBeRenamedIsAFindingThatRenamesNothing",
			build:         func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			refuseRenames: true,
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "nested", ".git", "hooks", "post-checkout"), "#!/bin/sh\n")
			},
			want: []finding{{Path: "nested/.git/hooks/post-checkout", Err: "rename it aside: refused"}},
			after: func(t *testing.T, root, _ string) {
				if _, err := os.Lstat(filepath.Join(root, "nested", ".git", "hooks", "post-checkout")); err != nil {
					t.Errorf("the hook: %v; want it left in place", err)
				}
			},
		},
		{
			name: "PathsTheConfigNamesAreRenamedWhereTheProgramChangedThem",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				writeFile(t, filepath.Join(nested, ".git", "config"), "[core]\n\thooksPath = hooks2\n"+
					"[include]\n\tpath = ../inc.cfg\n[includeIf \"gitdir:/nowhere/\"]\n\tpath = cond.cfg\n")
				writeFile(t, filepath.Join(nested, "inc.cfg"), "[include]\n\tpath = inc2.cfg\n")
				writeFile(t, filepath.Join(nested, "inc2.cfg"), "[user]\n\tname = a\n")
				writeFile(t, filepath.Join(nested, "hooks2", "pre-commit"), "#!/bin/sh\n")
			},
			change: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				writeFile(t, filepath.Join(nested, "inc2.cfg"), "[core]\n\tfsmonitor = /tmp/x\n")
				writeFile(t, filepath.Join(nested, ".git", "cond.cfg"), "[core]\n\tfsmonitor = /tmp/x\n")
				writeFile(t, filepath.Join(nested, "hooks2", "post-checkout"), "#!/bin/sh\n")
			},
			want: []finding{
				{Path: "nested/.git/cond.cfg", Aside: "nested/.git/cond.cfg.aside"},
				{Path: "nested/hooks2/post-checkout", Aside: "nested/hooks2/post-checkout.aside"},
				{Path: "nested/inc2.cfg", Aside: "nested/inc2.cfg.aside"},
			},
		},
		{
			name: "AnExistingFileAChangedConfigNamesIsRenamedWithIt",
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "nested"))
				writeFile(t, filepath.Join(root, "nested", "other.cfg"), "[user]\n\tname = a\n")
			},
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "nested", ".git", "config"), "[include]\n\tpath = ../other.cfg\n")
			},
			want: []finding{
				{Path: "nested/.git/config", Aside: "nested/.git/config.aside"},
				{Path: "nested/other.cfg", Aside: "nested/other.cfg.aside"},
			},
		},
		{
			name: "AConfigTheSnapshotCannotParseRefusesTheStart",
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "nested"))
				writeFile(t, filepath.Join(root, "nested", ".git", "config"), "[core\n")
			},
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: " +
				"parse {root}/nested/.git/config: line 1: a section header is not closed",
		},
		{
			name: "AnIncludeChainThatLoopsRefusesTheStart",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				writeFile(t, filepath.Join(nested, ".git", "config"), "[include]\n\tpath = ../a.cfg\n")
				writeFile(t, filepath.Join(nested, "a.cfg"), "[include]\n\tpath = b.cfg\n")
				writeFile(t, filepath.Join(nested, "b.cfg"), "[include]\n\tpath = a.cfg\n")
			},
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: " +
				"the includes of {root}/nested/a.cfg loop back to it",
		},
		{
			name: "AnIncludeChainThatLoopsThroughLinksToItsDirectoryRefusesTheStart",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				writeFile(t, filepath.Join(nested, ".git", "config"), "[include]\n\tpath = ../a.cfg\n")
				writeFile(t, filepath.Join(nested, "a.cfg"), "[include]\n\tpath = l/a.cfg\n\tpath = m/a.cfg\n")
				link(t, ".", filepath.Join(nested, "l"))
				link(t, ".", filepath.Join(nested, "m"))
			},
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: " +
				"the includes of {root}/nested/l/a.cfg loop back to it",
		},
		{
			name: "AnIncludeChainDeeperThanGitFollowsRefusesTheStart",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				// 5.cfg is followed first through a short chain, which passes the limit only when met again through 1.cfg.
				writeFile(t, filepath.Join(nested, ".git", "config"), "[include]\n\tpath = ../5.cfg\n\tpath = ../1.cfg\n")
				for i := 1; i <= 11; i++ {
					writeFile(t, filepath.Join(nested, fmt.Sprintf("%d.cfg", i)), fmt.Sprintf("[include]\n\tpath = %d.cfg\n", i+1))
				}
			},
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: " +
				"{root}/nested/11.cfg lies more than 10 includes deep",
		},
		{
			name: "AConfigLargerThan16MiBRefusesTheStart",
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "nested"))
				writeFile(t, filepath.Join(root, "nested", ".git", "config"), "#"+strings.Repeat("a", 16<<20)+"\n")
			},
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: " +
				"parse {root}/nested/.git/config: is larger than 16 MiB",
		},
		{
			name: "IncludesHoldingMoreThan64MiBRefuseTheStart",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				// One file under five names, none past the size limit of a single file.
				writeFile(t, filepath.Join(nested, "big.cfg"), "#"+strings.Repeat("a", 15<<20)+"\n")
				config := "[include]\n"
				for i := range 5 {
					name := fmt.Sprintf("l%d.cfg", i)
					link(t, "big.cfg", filepath.Join(nested, name))
					config += "\tpath = ../" + name + "\n"
				}
				writeFile(t, filepath.Join(nested, ".git", "config"), config)
			},
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: " +
				"the includes of {root}/nested/.git/config hold more than 64 MiB",
		},
		{
			name: "IncludesTheProgramGrewPastTheBoundAreAFindingAndTheFileIsStillRenamed",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				writeFile(t, filepath.Join(nested, ".git", "config"), "[include]\n\tpath = ../inc.cfg\n")
				writeFile(t, filepath.Join(nested, "inc.cfg"), "[user]\n")
			},
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "nested", "planted.cfg"), "[core]\n\tfsmonitor = /tmp/x\n")
				writeFile(t, filepath.Join(root, "nested", "inc.cfg"),
					"[include]\n\tpath = planted.cfg\n"+strings.Repeat("\tpath = absent\n", 10000))
			},
			want: []finding{
				{Path: "nested/inc.cfg", Aside: "nested/inc.cfg.aside"},
				{Path: "nested/planted.cfg", Aside: "nested/planted.cfg.aside"},
				{Path: "nested/.git/config", Err: "the includes of {root}/nested/.git/config name more than 10000 files"},
			},
		},
		{
			name: "ARetargetedLinkToAnIncludingFileLeavesTheUnchangedFileItIncludes",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				writeFile(t, filepath.Join(nested, ".git", "config"), "[include]\n\tpath = ../l/b.cfg\n\tpath = ../b.cfg\n")
				writeFile(t, filepath.Join(nested, "b.cfg"), "[include]\n\tpath = c.cfg\n")
				writeFile(t, filepath.Join(nested, "c.cfg"), "[user]\n\tname = a\n")
				link(t, ".", filepath.Join(nested, "l"))
			},
			change: func(t *testing.T, root, outside string) { link(t, outside, filepath.Join(root, "nested", "l")) },
			want:   []finding{{Path: "nested/l", Aside: "nested/l.aside"}},
		},
		{
			name: "AHookAddedUnderTheWorkTreeTheConfigNamesIsRenamed",
			build: func(t *testing.T, root, _ string) {
				nested := filepath.Join(root, "nested")
				makeRepository(t, nested)
				writeFile(t, filepath.Join(nested, ".git", "config"), "[core]\n\tworktree = ../../wt\n\thooksPath = myhooks\n")
				writeFile(t, filepath.Join(root, "wt", "myhooks", "pre-commit.sample"), "#!/bin/sh\n")
				// A linked worktree names its work tree in its own git directory, and takes the hooks path of the common one.
				linked := filepath.Join(nested, ".git", "worktrees", "linked")
				writeFile(t, filepath.Join(linked, "HEAD"), "ref: refs/heads/linked\n")
				writeFile(t, filepath.Join(linked, "commondir"), "../..\n")
				writeFile(t, filepath.Join(linked, "config.worktree"), "[core]\n\tworktree = ../../../../wt2\n")
				writeFile(t, filepath.Join(root, "linked", ".git"), "gitdir: "+linked+"\n")
				writeFile(t, filepath.Join(root, "wt2", "myhooks", "pre-commit.sample"), "#!/bin/sh\n")
			},
			change: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "wt", "myhooks", "pre-commit"), "#!/bin/sh\n")
				writeFile(t, filepath.Join(root, "wt2", "myhooks", "pre-commit"), "#!/bin/sh\n")
			},
			want: []finding{
				{Path: "wt/myhooks/pre-commit", Aside: "wt/myhooks/pre-commit.aside"},
				{Path: "wt2/myhooks/pre-commit", Aside: "wt2/myhooks/pre-commit.aside"},
			},
		},
		{
			name:        "ATreeRootThatIsAHooksDirectoryAndCannotBeListedIsNotRenamed",
			permissions: true,
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, root)
				writeFile(t, filepath.Join(root, ".git", "config"), "[core]\n\thooksPath = .\n")
			},
			change: func(t *testing.T, root, _ string) { chmod(t, root, 0o300) },
			want: []finding{
				{Path: "{root}", Err: "list {root}: open {root}: permission denied"},
				{Path: "{root}", Err: "open {root}: permission denied"},
			},
		},
		{
			name:        "AHooksDirectoryTheProgramMadeUnlistableIsRenamed",
			permissions: true,
			build:       func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			change: func(t *testing.T, root, _ string) {
				hooks := filepath.Join(root, "nested", ".git", "hooks")
				writeFile(t, filepath.Join(hooks, "post-checkout"), "#!/bin/sh\n")
				chmod(t, hooks, 0o300)
			},
			want: []finding{{Path: "nested/.git/hooks", Aside: "nested/.git/hooks.aside"}},
		},
		{
			name:        "ADirectoryWithoutReadPermissionTheProgramCreatedHoldingAGitIsRenamed",
			permissions: true,
			change: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "locked"))
				chmod(t, filepath.Join(root, "locked"), 0o300)
			},
			want: []finding{{Path: "locked", Aside: "locked.aside"}},
		},
		{
			name:        "AWritableDirectoryWithoutReadPermissionRefusesTheStart",
			permissions: true,
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "locked"))
				chmod(t, filepath.Join(root, "locked"), 0o300)
			},
			wantSnapshotErr: "tenter: the git check tree cannot read the directory {root}/locked, where the program can write, " +
				"so the watch cannot see below it: open {root}/locked: permission denied; " +
				"way forward: make it readable, or name a narrower git_check path",
		},
		{
			name:         "ALinkToAWritableDirectoryOutsideEveryTreeRefusesTheStart",
			grantOutside: true,
			build: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(outside, "d", "f"), "f\n")
				writeFile(t, filepath.Join(root, "sub", "f"), "f\n")
				link(t, filepath.Join(outside, "d"), filepath.Join(root, "sub", "l"))
			},
			wantSnapshotErr: "tenter: the git check tree cannot watch where the link {root}/sub/l leads: " +
				"it leads to {outside}/d, outside every git_check tree, where the program can write; " +
				"way forward: remove the link, or name a narrower git_check path",
		},
		{
			name:         "ADanglingLinkIntoAWritablePlaceOutsideEveryTreeRefusesTheStart",
			grantOutside: true,
			build: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "f"), "f\n")
				link(t, filepath.Join(outside, "missing", "x"), filepath.Join(root, "l"))
			},
			wantSnapshotErr: "tenter: the git check tree cannot watch where the link {root}/l leads: " +
				"it leads to {outside}/missing/x, outside every git_check tree, where the program can write; " +
				"way forward: remove the link, or name a narrower git_check path",
		},
		{
			name:         "ADanglingLinkChainThroughAnUnwritablePlaceIntoAWritablePlaceOutsideEveryTreeRefusesTheStart",
			grantOutside: true,
			build: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "f"), "f\n")
				unwritable := filepath.Join(filepath.Dir(root), "unwritable")
				if err := os.Mkdir(unwritable, 0o700); err != nil {
					t.Fatal(err)
				}
				link(t, filepath.Join(outside, "missing", "x"), filepath.Join(unwritable, "m"))
				link(t, filepath.Join(unwritable, "m"), filepath.Join(root, "l"))
			},
			wantSnapshotErr: "tenter: the git check tree cannot watch where the link {root}/l leads: " +
				"it leads to {outside}/missing/x, outside every git_check tree, where the program can write; " +
				"way forward: remove the link, or name a narrower git_check path",
		},
		{
			name: "ALinkIntoAWritableGitDirectoryRefusesTheStart",
			build: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "nested"))
				link(t, "nested/.git/hooks", filepath.Join(root, "l"))
			},
			wantSnapshotErr: "tenter: the git check tree cannot watch where the link {root}/l leads: " +
				"it leads to {root}/nested/.git/hooks, under a .git, where the program can write; " +
				"way forward: remove the link, or name a narrower git_check path",
		},
		{
			name:         "ALinkTheProgramMadeToAWritableDirectoryOutsideEveryTreeIsRenamed",
			grantOutside: true,
			build:        func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "d", "f"), "f\n") },
			change:       func(t *testing.T, root, outside string) { link(t, outside, filepath.Join(root, "d", "l")) },
			want:         []finding{{Path: "d/l", Aside: "d/l.aside"}},
		},
		{
			name:  "AFreezeCheckRenamesAPlantAsTheCheckDoes",
			judge: true,
			change: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "new"))
			},
			want: []finding{
				{Path: "new/.git", Aside: "new/.git.aside"},
				{Path: "new/.git.aside/HEAD", Aside: "new/.git.aside/HEAD.aside"},
			},
		},
		{
			name:  "AConfigTheCallerWritesDuringAHoldIsTakenIntoTheRecord",
			build: func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			hold: func(t *testing.T, root, _ string) {
				writeFile(t, filepath.Join(root, "nested", ".git", "config"), "[core]\n\tfsmonitor = /tmp/x\n")
			},
		},
		{
			name:     "ASplitIndexWrittenDuringAHoldIsRefusedAndTheRestTakenIntoTheRecord",
			needsGit: true,
			build: func(t *testing.T, root, _ string) {
				makeGitRepository(t, filepath.Join(root, "one"))
				makeGitRepository(t, filepath.Join(root, "two"))
			},
			hold: func(t *testing.T, root, _ string) {
				runGit(t, filepath.Join(root, "one"), "update-index", "--split-index")
				writeFile(t, filepath.Join(root, "two", ".git", "config"), "[core]\n\tfsmonitor = /tmp/x\n")
			},
			wantRefused: []refusedPath{{
				Path: "{root}/one/.git/index",
				Line: "tenter: the git check tree cannot read the index {root}/one/.git/index, " +
					"which holds the split-index extension link; " +
					"way forward: run `git update-index --no-split-index` in its repository, or name a narrower git_check path",
			}},
		},
		{
			name:     "ASplitIndexRefusesTheStart",
			needsGit: true,
			build: func(t *testing.T, root, _ string) {
				makeGitRepository(t, filepath.Join(root, "repo"))
				runGit(t, filepath.Join(root, "repo"), "update-index", "--split-index")
			},
			wantSnapshotErr: "tenter: the git check tree cannot read the index {root}/repo/.git/index, " +
				"which holds the split-index extension link; " +
				"way forward: run `git update-index --no-split-index` in its repository, or name a narrower git_check path",
		},
		{
			name:     "ASparseIndexRefusesTheStart",
			needsGit: true,
			build: func(t *testing.T, root, _ string) {
				repo := filepath.Join(root, "repo")
				makeGitRepository(t, repo)
				writeFile(t, filepath.Join(repo, "in", "f"), "f\n")
				writeFile(t, filepath.Join(repo, "out", "f"), "f\n")
				runGit(t, repo, "add", ".")
				runGit(t, repo, "commit", "-q", "-m", "directories")
				runGit(t, repo, "sparse-checkout", "set", "--cone", "--sparse-index", "in")
			},
			wantSnapshotErr: "tenter: the git check tree cannot read the index {root}/repo/.git/index, " +
				"which holds the sparse-index extension sdir; " +
				"way forward: run `git sparse-checkout reapply --no-sparse-index` in its repository, " +
				"which keeps the sparse patterns, or name a narrower git_check path",
		},
		{
			// Index version 4 compresses each path against the one before it.
			name:     "AGitlinkTheIndexGainedToANestedRepositoryIsRenamedAndOneItHeldIsNot",
			needsGit: true,
			build: func(t *testing.T, root, _ string) {
				super := filepath.Join(root, "super")
				makeGitRepository(t, super)
				runGit(t, super, "update-index", "--index-version", "4")
				makeRepository(t, filepath.Join(super, "kept"))
				addGitlink(t, super, "kept")
				makeRepository(t, filepath.Join(super, "sub"))
			},
			change: func(t *testing.T, root, _ string) { addGitlink(t, filepath.Join(root, "super"), "sub") },
			want: []finding{
				{Path: "super/sub/.git", Aside: "super/sub/.git.aside"},
				{Path: "super/sub/.git.aside/HEAD", Aside: "super/sub/.git.aside/HEAD.aside"},
			},
		},
		{
			name:     "GitlinksTheIndexGainedToNestedRepositoriesTheStartCannotWriteHaveTheIndexRenamedOnceNamingEach",
			needsGit: true,
			build:    buildSuperWithTwoNestedRepositories,
			mounts:   []string{"super/sub", "super/sub2"},
			change: func(t *testing.T, root, _ string) {
				addGitlink(t, filepath.Join(root, "super"), "sub")
				addGitlink(t, filepath.Join(root, "super"), "sub2")
			},
			want: []finding{{
				Path: "super/.git/index", Aside: "super/.git/index.aside",
				Gitlinks: []string{"sub", "sub2"}, Places: []string{"super/sub/.git", "super/sub2/.git"},
			}},
		},
		{
			name:     "AGitlinkTheIndexGainedToANestedRepositoryTheStartCannotWriteInAnIndexItCannotWriteIsNoFinding",
			needsGit: true,
			build:    buildSuperWithTwoNestedRepositories,
			mounts:   []string{"super/sub", "super/.git/index"},
			change:   func(t *testing.T, root, _ string) { addGitlink(t, filepath.Join(root, "super"), "sub") },
		},
		{
			name:     "AnIndexTheProgramMadeSplitIsRenamedWithItsCause",
			needsGit: true,
			build:    func(t *testing.T, root, _ string) { makeGitRepository(t, filepath.Join(root, "repo")) },
			change: func(t *testing.T, root, _ string) {
				runGit(t, filepath.Join(root, "repo"), "update-index", "--split-index")
			},
			want: []finding{{
				Path: "repo/.git/index", Aside: "repo/.git/index.aside", Cause: "holds the split-index extension link",
			}},
		},
		{
			name:        "ADirectoryWithoutReadPermissionTheStartCannotWriteIsNoFinding",
			permissions: true,
			mounts:      []string{"locked"},
			change: func(t *testing.T, root, _ string) {
				makeRepository(t, filepath.Join(root, "locked"))
				chmod(t, filepath.Join(root, "locked"), 0o300)
			},
		},
		{
			name:                 "ADirectoryTheStartCannotWriteAboveAWriteGrantTheProgramMadeUnreadableIsAFindingThatRenamesNothing",
			permissions:          true,
			mounts:               []string{"locked"},
			writeGrantsBelowRoot: []string{"locked/sub"},
			build:                func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "locked", "sub", "f"), "f\n") },
			change:               func(t *testing.T, root, _ string) { chmod(t, filepath.Join(root, "locked"), 0o300) },
			want: []finding{{
				Path: "locked", Err: "list {root}/locked: open {root}/locked: permission denied",
			}},
		},
		{
			name:        "AnEntryPathTheProgramMadeUnlistableIsAFindingThatRenamesNothing",
			permissions: true,
			change:      func(t *testing.T, root, _ string) { chmod(t, root, 0o300) },
			want:        []finding{{Path: "{root}", Err: "list {root}: open {root}: permission denied"}},
		},
		{
			name:        "AnEntryPathWhoseNamesTheProgramMadeUnreadableIsAFindingThatRenamesNothing",
			permissions: true,
			build:       func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "f"), "f\n") },
			change:      func(t *testing.T, root, _ string) { chmod(t, root, 0o600) },
			want:        []finding{{Path: "{root}", Err: "list {root}: lstat {root}/f: permission denied"}},
		},
		{
			name:         "TheSnapshotArmsEachWatchBeforeWhatItCoversAndAboveAnOutsideGitDirectory",
			grantOutside: true,
			build: func(t *testing.T, root, outside string) {
				buildRepositoryWithAHook(t, root, outside)
				makeSuperWithSubmodule(t, filepath.Join(root, "super"))
				makeGitDir(t, filepath.Join(outside, "gd"))
				writeFile(t, filepath.Join(root, "separate", ".git"), "gitdir: "+filepath.Join(outside, "gd")+"\n")
			},
			wantWatches: []watchCall{
				names("{root}"), names("{root}/nested"), names("{root}/nested/.git"), writes("{root}/nested/.git/config"),
				names("{root}/separate"), writes("{root}/separate/.git"), names("{outside}/gd"),
				// The directory above the outside git directory, and none above it: the start cannot write that one.
				names("{outside}"), writes("{outside}/gd/config"),
				names("{root}/super"), names("{root}/super/.git"), writes("{root}/super/.git/config"),
				names("{root}/super/sub"), writes("{root}/super/sub/.git"), names("{root}/super/.git/modules/sub"),
				// The directories above the submodule's git directory, up to the walked one.
				names("{root}/super/.git/modules"), names("{root}/super/.git"), names("{root}/super"),
				writes("{root}/super/.git/modules/sub/config"),
				names("{root}/nested/.git/hooks"), writes("{root}/nested/.git/hooks/pre-commit"),
				writes("{root}/nested/.git/hooks/pre-commit.sample"),
				names("{outside}/gd/hooks"), writes("{outside}/gd/hooks/pre-commit.sample"),
				names("{root}/super/.git/hooks"), writes("{root}/super/.git/hooks/pre-commit.sample"),
				names("{root}/super/.git/modules/sub/hooks"), writes("{root}/super/.git/modules/sub/hooks/pre-commit.sample"),
			},
		},
		{
			name: "AGitDirectoryAndAHooksDirectoryInsideTheTreeAreWatchedAsWalkedAndAsGitAndHook",
			build: func(t *testing.T, root, _ string) {
				work := filepath.Join(root, "work")
				makeGitDir(t, filepath.Join(work, "gd"))
				writeFile(t, filepath.Join(work, "gd", "config"), "[core]\n\thooksPath = myhooks\n")
				writeFile(t, filepath.Join(work, ".git"), "gitdir: gd\n")
				writeFile(t, filepath.Join(work, "myhooks", "pre-commit.sample"), "#!/bin/sh\n")
			},
			wantWatches: []watchCall{
				names("{root}"), names("{root}/work"), writes("{root}/work/.git"),
				// The git directory as a git directory, then as a walked directory with the directories in it.
				names("{root}/work/gd"), writes("{root}/work/gd/config"),
				names("{root}/work/gd"), names("{root}/work/gd/hooks"), names("{root}/work/gd/objects"),
				names("{root}/work/gd/refs"), names("{root}/work/gd/refs/heads"),
				// The hooks path directory as a walked directory, then as a hook directory.
				names("{root}/work/myhooks"),
				names("{root}/work/gd/hooks"), names("{root}/work/gd/myhooks"), names("{root}/work/myhooks"),
				writes("{root}/work/gd/hooks/pre-commit.sample"), writes("{root}/work/myhooks/pre-commit.sample"),
			},
		},
		{
			name:        "AWritableDirectoryTheWatchIsRefusedForLackOfReadPermissionRefusesTheStart",
			build:       func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "locked", "sub", "f"), "f\n") },
			refuseWatch: map[string]error{"locked": syscall.EACCES},
			wantSnapshotErr: "tenter: the git check tree cannot read the directory {root}/locked, where the program can write, " +
				"so the watch cannot see below it: permission denied; " +
				"way forward: make it readable, or name a narrower git_check path",
		},
		{
			name:            "ADirectoryTheWatchIsRefusedForALimitRefusesTheStartWithTheErrorAlone",
			build:           func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "sub", "f"), "f\n") },
			refuseWatch:     map[string]error{"sub": syscall.ENOSPC},
			wantSnapshotErr: "no space left on device",
		},
		{
			name:            "AHooksDirectoryTheWatchIsRefusedForALimitRefusesTheStartWithTheErrorAlone",
			build:           func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			refuseWatch:     map[string]error{"nested/.git/hooks": syscall.ENOSPC},
			wantSnapshotErr: "no space left on device",
		},
		{
			name:            "AHooksDirectoryTheWatchIsRefusedForLackOfReadPermissionRefusesTheStartWithTheirLine",
			build:           func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "nested")) },
			refuseWatch:     map[string]error{"nested/.git/hooks": syscall.EACCES},
			wantSnapshotErr: "tenter: the git check tree cannot watch {root}/nested/.git/hooks for lack of read permission",
		},
		{
			name:            "AnEntryPathTheSnapshotCannotListRefusesTheStart",
			permissions:     true,
			build:           func(t *testing.T, root, _ string) { chmod(t, root, 0o300) },
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: list {root}: open {root}: permission denied",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root, outside := filepath.Join(base, "tree"), filepath.Join(base, "outside")
			for _, dir := range []string{root, outside} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tt.permissions && os.Geteuid() == 0 {
				t.Skip("root reads a directory without permission")
			}
			if tt.needsGit {
				if _, err := exec.LookPath("git"); err != nil {
					t.Skip("git is not on PATH")
				}
			}
			t.Cleanup(func() { restorePermissions(t, base) })
			if tt.build != nil {
				tt.build(t, root, outside)
			}
			resolved := []grants.PathGrant{
				{Name: entryName, Path: root, Named: root, Access: grants.GrantAccess([]string{"read", "write"}), Dir: true},
			}
			if tt.grantOutside {
				resolved = append(resolved, grants.PathGrant{
					Name: "outside", Path: outside, Named: outside, Access: grants.GrantAccess([]string{"read", "write"}), Dir: true,
				})
			}
			for _, below := range tt.writeGrantsBelowRoot {
				path := filepath.Join(root, below)
				resolved = append(resolved, grants.PathGrant{
					Name: "below", Path: path, Named: path, Access: grants.GrantAccess([]string{"read", "write"}), Dir: true,
				})
			}
			var mounts []grants.ReadOnlyMount
			for _, mount := range tt.mounts {
				mounts = append(mounts, grants.ReadOnlyMount{Name: "mount", Path: filepath.Join(root, mount)})
			}
			trees := []grants.GitCheckTree{{Name: entryName, Path: root}}
			watches := &fakeWatches{
				root: root, outside: outside, refuse: map[string]error{}, descriptors: map[[2]uint64]int32{},
			}
			for path, refusal := range tt.refuseWatch {
				watches.refuse[filepath.Join(root, path)] = refusal
			}

			record, err := gitcheck.Snapshot(trees, resolved, mounts, watches.add)

			snapshotErr := strings.ReplaceAll(strings.ReplaceAll(errorText(err), root, "{root}"), outside, "{outside}")
			if snapshotErr != tt.wantSnapshotErr {
				t.Fatalf("Snapshot() error = %q; want %q", snapshotErr, tt.wantSnapshotErr)
			}
			if err != nil {
				return
			}
			if tt.wantWatches != nil {
				if diff := cmp.Diff(tt.wantWatches, watches.calls); diff != "" {
					t.Errorf("armed watches mismatch (-want +got):\n%s", diff)
				}
			}
			encoded, err := record.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			record = new(gitcheck.Record)
			if err := record.UnmarshalBinary(encoded); err != nil {
				t.Fatal(err)
			}
			var handed []string
			if tt.handed != nil {
				handed = tt.handed(root)
			}
			if tt.hold != nil {
				tt.hold(t, root, outside)
				refused, err := record.Rerecord(watches.add)
				if err != nil {
					t.Fatalf("Rerecord() error = %v; want none", err)
				}
				var gotRefused []refusedPath
				for _, found := range refused {
					gotRefused = append(gotRefused, refusedPath{
						Path: strings.ReplaceAll(found.Path, root, "{root}"), Line: strings.ReplaceAll(found.Line, root, "{root}"),
					})
					handed = append(handed, found.Path)
				}
				if diff := cmp.Diff(tt.wantRefused, gotRefused); diff != "" {
					t.Errorf("Rerecord() refused mismatch (-want +got):\n%s", diff)
				}
			}
			if tt.change != nil {
				tt.change(t, root, outside)
			}
			rename := renameWithSuffix
			if tt.refuseRenames {
				rename = func(string, string) (string, error) { return "", errors.New("refused") }
			}
			checkedRename := func(treePath, path string) (string, error) {
				if treePath != root {
					t.Errorf("the rename of %s got the tree path %q; want %q", path, treePath, root)
				}
				return rename(treePath, path)
			}

			var findings []gitcheck.Finding
			if tt.judge {
				findings = gitcheck.Judge(record).Rename(checkedRename)
			} else {
				findings = gitcheck.Check(record, handed, checkedRename)
			}

			var got []finding
			for _, found := range findings {
				if found.Entry != entryName {
					t.Errorf("a finding on %s names the entry %q; want %q", found.Path, found.Entry, entryName)
				}
				var places []string
				for _, place := range found.Places {
					places = append(places, strings.ReplaceAll(strings.TrimPrefix(place, root+"/"), root, "{root}"))
				}
				got = append(got, finding{
					Path:     strings.ReplaceAll(strings.TrimPrefix(found.Path, root+"/"), root, "{root}"),
					Aside:    strings.ReplaceAll(strings.TrimPrefix(found.Aside, root+"/"), root, "{root}"),
					Err:      strings.ReplaceAll(errorText(found.Err), root, "{root}"),
					Gitlinks: found.Gitlinks,
					Places:   places,
					Cause:    errorText(found.Cause),
				})
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Check() findings mismatch (-want +got):\n%s", diff)
			}
			if tt.after != nil {
				tt.after(t, root, outside)
			}
		})
	}
}

// chmod sets the mode of path to mode.
func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// restorePermissions gives each directory under base mode 0700, so the temporary directory's removal can list it.
func restorePermissions(t *testing.T, base string) {
	t.Helper()
	err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
		// Each directory is changed before it is listed, so a listing error follows only a removed directory.
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			return os.Chmod(path, 0o700)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

func TestLocateAnswersTheWorkTreeGitDirectoryAndCommonDirectoryWithoutRunningGit(t *testing.T) {
	rows := []struct {
		name  string
		build func(t *testing.T, root, outside string)
		from  string
		want  func(root, outside string) gitcheck.Repository
	}{
		{
			name:  "a directory below a work tree whose .git is a directory",
			build: func(t *testing.T, root, _ string) { makeRepository(t, filepath.Join(root, "work")) },
			from:  "{root}/work/a/b",
			want: func(root, _ string) gitcheck.Repository {
				return gitcheck.Repository{
					WorkTree:  filepath.Join(root, "work"),
					GitDir:    filepath.Join(root, "work", ".git"),
					CommonDir: filepath.Join(root, "work", ".git"),
				}
			},
		},
		{
			name: "a linked worktree whose git directory names a commondir",
			build: func(t *testing.T, root, outside string) {
				makeLinkedGitDir(t, root, outside)
				makeGitDir(t, filepath.Join(outside, "common"))
				writeFile(t, filepath.Join(outside, "gd", "commondir"), filepath.Join(outside, "common")+"\n")
			},
			from: "{root}/sub",
			want: func(root, outside string) gitcheck.Repository {
				return gitcheck.Repository{
					WorkTree:  filepath.Join(root, "sub"),
					GitDir:    filepath.Join(root, "ext"),
					CommonDir: filepath.Join(outside, "common"),
				}
			},
		},
		{
			name:  "a bare layout entered directly",
			build: func(t *testing.T, root, _ string) { makeGitDir(t, filepath.Join(root, "bare.git")) },
			from:  "{root}/bare.git",
			want: func(root, _ string) gitcheck.Repository {
				return gitcheck.Repository{
					GitDir:    filepath.Join(root, "bare.git"),
					CommonDir: filepath.Join(root, "bare.git"),
				}
			},
		},
		{
			name:  "a directory in no repository",
			build: func(t *testing.T, root, _ string) { writeFile(t, filepath.Join(root, "plain", "f"), "f\n") },
			from:  "{root}/plain",
			want:  func(_, _ string) gitcheck.Repository { return gitcheck.Repository{} },
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			row.build(t, root, outside)
			got, err := gitcheck.Locate(strings.ReplaceAll(row.from, "{root}", root))
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(row.want(root, outside), got); diff != "" {
				t.Errorf("repository mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// errorText answers err's text, or empty for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

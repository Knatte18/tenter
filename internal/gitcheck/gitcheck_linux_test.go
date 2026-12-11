// gitcheck_linux_test.go covers the check of a tree against its snapshot: what it renames aside and what it leaves.

package gitcheck_test

import (
	"errors"
	"os"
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

// finding is a gitcheck.Finding as a row states it: paths below the tree relative to it, and the error's text.
type finding struct {
	Path, Aside, Err string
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

// renameWithSuffix renames path to path.aside.
func renameWithSuffix(path string) (string, error) {
	aside := path + ".aside"
	return aside, os.Rename(path, aside)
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
		// refuseRenames makes every rename fail.
		refuseRenames bool
		// wantSnapshotErr is the snapshot's refusal, with {root} standing for root, or empty for none.
		wantSnapshotErr string
		// want are the check's findings, with {root} standing for root in an error and a path.
		want []finding
		// after checks the tree and outside after the check, where set.
		after func(t *testing.T, root, outside string)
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
			build: func(t *testing.T, root, _ string) {
				// The git directories lie under .git, so no walk finds them as places of their own.
				makeRepository(t, root)
				modules := filepath.Join(root, ".git", "modules")
				for _, name := range []string{"after-link", "from-link", "common", "spaced "} {
					makeGitDir(t, filepath.Join(modules, name))
				}
				writeFile(t, filepath.Join(modules, "linked", "HEAD"), "ref: refs/heads/main\n")
				writeFile(t, filepath.Join(modules, "deep", "f"), "f\n")

				link(t, ".git/modules/deep", filepath.Join(root, "shortcut"))
				writeFile(t, filepath.Join(root, "a", ".git"), "gitdir: ../shortcut/../after-link\n")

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
			name: "ADirectoryTheCheckCannotListIsAFindingThatRenamesNothing",
			change: func(t *testing.T, root, _ string) {
				if err := os.Mkdir(filepath.Join(root, "locked"), 0); err != nil {
					t.Fatal(err)
				}
			},
			want: []finding{{
				Path: "locked", Err: "list {root}/locked: open {root}/locked: permission denied",
			}},
		},
		{
			name: "ADirectoryTheSnapshotCannotListRefusesTheStart",
			build: func(t *testing.T, root, _ string) {
				if err := os.Mkdir(filepath.Join(root, "locked"), 0); err != nil {
					t.Fatal(err)
				}
			},
			wantSnapshotErr: "tenter: the git check tree cannot record its tree: " +
				"list {root}/locked: open {root}/locked: permission denied",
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
			if strings.Contains(tt.wantSnapshotErr+tt.name, "CannotList") && os.Geteuid() == 0 {
				t.Skip("root lists a directory without permission")
			}
			if tt.build != nil {
				tt.build(t, root, outside)
			}
			resolved := []grants.PathGrant{
				{Name: entryName, Path: root, Named: root, Access: grants.GrantAccess([]string{"read", "write"}), Dir: true},
			}
			var mounts []grants.ReadOnlyMount
			for _, mount := range tt.mounts {
				mounts = append(mounts, grants.ReadOnlyMount{Name: "mount", Path: filepath.Join(root, mount)})
			}
			trees := []grants.GitCheckTree{{Name: entryName, Path: root}}

			record, err := gitcheck.Snapshot(trees, resolved, mounts)

			if got := strings.ReplaceAll(errorText(err), root, "{root}"); got != tt.wantSnapshotErr {
				t.Fatalf("Snapshot() error = %q; want %q", got, tt.wantSnapshotErr)
			}
			if err != nil {
				return
			}
			if tt.change != nil {
				tt.change(t, root, outside)
			}
			rename := renameWithSuffix
			if tt.refuseRenames {
				rename = func(string) (string, error) { return "", errors.New("refused") }
			}

			findings := gitcheck.Check(record, rename)

			var got []finding
			for _, found := range findings {
				if found.Entry != entryName {
					t.Errorf("a finding on %s names the entry %q; want %q", found.Path, found.Entry, entryName)
				}
				got = append(got, finding{
					Path:  strings.ReplaceAll(strings.TrimPrefix(found.Path, root+"/"), root, "{root}"),
					Aside: strings.ReplaceAll(strings.TrimPrefix(found.Aside, root+"/"), root, "{root}"),
					Err:   strings.ReplaceAll(errorText(found.Err), root, "{root}"),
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

// errorText answers err's text, or empty for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

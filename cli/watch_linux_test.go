//go:build linux

// watch_linux_test.go covers the rename of a path aside beneath a git_check entry's tree, as watch_linux.go does it.
// It also covers the git watch loop, which renames what the program makes in those trees while the start runs.
// The loop ends the start before it renames, so a program that would undo a rename never gets the chance.

package cli

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

func TestRenameAsideBeneathRestoresTheOwnersPermissionsFromTheEntryPathDown(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root passes over permission bits")
	}
	tests := []struct {
		name string
		// path is the path to rename, relative to the tree's root.
		path string
		// modes are the modes set before the rename, by directory relative to the temporary directory.
		modes map[string]os.FileMode
		// wantDenied is whether the rename fails with permission denied, where it renames nothing.
		wantDenied bool
		// wantModes are the modes of directories after the rename, by directory relative to the temporary directory.
		wantModes map[string]os.FileMode
	}{
		{
			name:      "AParentWithoutWritePermissionGetsItBack",
			path:      "a/.git",
			modes:     map[string]os.FileMode{"tree/a": 0o500},
			wantModes: map[string]os.FileMode{"tree/a": 0o700},
		},
		{
			name:      "AnAncestorWithoutSearchPermissionGetsItBack",
			path:      "a/b/.git",
			modes:     map[string]os.FileMode{"tree/a": 0o600},
			wantModes: map[string]os.FileMode{"tree/a": 0o700},
		},
		{
			name:       "ADirectoryAboveTheTreeIsLeftAsItIs",
			path:       "a/.git",
			modes:      map[string]os.FileMode{".": 0o600},
			wantDenied: true,
			wantModes:  map[string]os.FileMode{".": 0o600},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(base, "tree")
			path := filepath.Join(root, tt.path)
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
					_ = os.Chmod(dir, 0o700)
					if dir == base {
						return
					}
				}
			})
			for dir, mode := range tt.modes {
				if err := os.Chmod(filepath.Join(base, dir), mode); err != nil {
					t.Fatal(err)
				}
			}

			aside, err := renameAsideBeneath(root, path)

			if tt.wantDenied {
				if !errors.Is(err, unix.EACCES) || aside != "" {
					t.Errorf("renameAsideBeneath() = %q, %v; want no path and permission denied", aside, err)
				}
			} else {
				wantPrefix := path + forbiddenSuffix
				if err != nil || !strings.HasPrefix(aside, wantPrefix) || len(aside) != len(wantPrefix)+16 {
					t.Errorf("renameAsideBeneath() = %q, %v; want %s and 16 hex digits", aside, err, wantPrefix)
				}
				if _, err := os.Lstat(aside); err != nil {
					t.Errorf("the new name: %v; want it to exist", err)
				}
			}
			for dir, want := range tt.wantModes {
				info, err := os.Stat(filepath.Join(base, dir))
				if err != nil {
					t.Fatal(err)
				}
				if got := info.Mode().Perm(); got != want {
					t.Errorf("the mode of %s is %o; want %o", dir, got, want)
				}
			}
		})
	}
}

// inotifyEvent answers the bytes of one inotify event, its name padded with NULs to a multiple of 16 bytes.
func inotifyEvent(watchDescriptor int32, mask uint32, name string) []byte {
	length := 0
	if name != "" {
		length = (len(name) + 1 + 15) / 16 * 16
	}
	encoded := make([]byte, unix.SizeofInotifyEvent+length)
	binary.NativeEndian.PutUint32(encoded[0:4], uint32(watchDescriptor))
	binary.NativeEndian.PutUint32(encoded[4:8], mask)
	binary.NativeEndian.PutUint32(encoded[12:16], uint32(length))
	copy(encoded[unix.SizeofInotifyEvent:], name)
	return encoded
}

// gitWatchLayout is the directories of one row of the git watch test.
type gitWatchLayout struct {
	// base holds the tree and everything else of the row, and is the start's write grant.
	base string
	// tree is the git_check entry's tree.
	tree string
	// stage holds what the row's change moves into place, so the change is one rename.
	stage string
}

// forbiddenNamePattern matches the suffix of a name renamed aside, with its random hex digits.
var forbiddenNamePattern = regexp.MustCompile(`\.tenter-forbidden-[0-9a-f]{16}`)

// normalizeGitWatchLine answers line with the row's directories and the random digits of renamed names replaced.
func normalizeGitWatchLine(layout gitWatchLayout, line string) string {
	line = strings.ReplaceAll(line, layout.tree, "{tree}")
	line = strings.ReplaceAll(line, layout.base, "{base}")
	return forbiddenNamePattern.ReplaceAllString(line, ".tenter-forbidden-HEX")
}

// renamedLine answers the line of path renamed aside, with {tree} and {base} for the directories and HEX for the digits.
func renamedLine(path string) string {
	return "tenter: the git check tree found " + path + " new or changed since the start; it is renamed to " + path +
		".tenter-forbidden-HEX; check what it holds before you run git where it leads"
}

// gitDirectoryRenamedLines answers the lines of the .git directory at rel, below the tree, renamed with its HEAD.
func gitDirectoryRenamedLines(rel string) []string {
	return []string{renamedLine("{tree}/" + rel), renamedLine("{tree}/" + rel + ".tenter-forbidden-HEX/HEAD")}
}

// writeLayoutFile writes content to the file at path, making the directories above it.
func writeLayoutFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// makeGitLayout lays out a git directory at dir: HEAD, config, objects, refs and a hook sample.
func makeGitLayout(t *testing.T, dir string) {
	t.Helper()
	writeLayoutFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
	writeLayoutFile(t, filepath.Join(dir, "config"), "[core]\n\trepositoryformatversion = 0\n")
	writeLayoutFile(t, filepath.Join(dir, "hooks", "pre-commit.sample"), "#!/bin/sh\n")
	for _, sub := range []string{"objects", filepath.Join("refs", "heads")} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// moveTo renames from to to, making the directories above to.
func moveTo(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

// makeDirectoryWithMode makes the directory path with exactly mode.
func makeDirectoryWithMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// fakeInotifyAdds stands in for the kernel's add of watches: one descriptor per path from 1 up, or the row's error.
type fakeInotifyAdds struct {
	refuse map[string]error
	ids    map[string]int
}

func (fake *fakeInotifyAdds) add(_ int, path string, _ uint32) (int, error) {
	if err := fake.refuse[path]; err != nil {
		return 0, err
	}
	if id, armed := fake.ids[path]; armed {
		return id, nil
	}
	id := len(fake.ids) + 1
	fake.ids[path] = id
	return id, nil
}

// gitWatchRow is one row of TestGitWatchRenamesEachChangeOnceAndEndsTheStart.
type gitWatchRow struct {
	name string
	// build lays out the tree, and beside it what the change moves in, before the snapshot.
	build func(t *testing.T, layout gitWatchLayout)
	// change makes the change the program or a host process makes while the watcher runs.
	change func(t *testing.T, layout gitWatchLayout)
	// changeBeforeLoop makes the change before the watch loop starts reading, so its events meet the state the change leaves.
	changeBeforeLoop bool
	// again runs once the first report has arrived, for a second change after the watcher's first rename.
	again func(t *testing.T, layout gitWatchLayout)
	// appearing are the forbidden elements the watcher watches for, given the tree's path.
	appearing func(tree string) []tenter.ForbiddenPath
	// refuseRenames makes every rename of the watcher fail.
	refuseRenames bool
	// program stands in for the program, which runs until the watcher ends the start.
	// It acts after each rename the watcher makes while the program runs, given the path renamed.
	program func(t *testing.T, layout gitWatchLayout, path string)
	// after checks the trees once the check after the start has run.
	after func(t *testing.T, layout gitWatchLayout)
	// permissions marks a row that rests on directory permissions, which root passes over.
	permissions bool
	// needsGit marks a row that runs git.
	needsGit bool
	// fakeRefused maps a path below the tree to the error a fake add of watches fails with, in a row with fakeEvents.
	fakeRefused map[string]error
	// fakeEvents are the events a row with a fake add of watches hands the loop, in place of the inotify descriptor's.
	fakeEvents func(layout gitWatchLayout) [][]byte
	// wantReports is how many reports the watcher makes.
	wantReports int
	// wantEnds is how many times the watcher ends the start.
	wantEnds int
	// want are the watcher's lines followed by the check's, with {tree}, {base} and HEX standing for what varies.
	want []string
}

func TestGitWatchRenamesEachChangeOnceAndEndsTheStart(t *testing.T) {
	t.Parallel()
	const submoduleGitFile = "gitdir: ../.git/modules/sub\n"
	const plantedHEAD = "ref: refs/heads/planted\n"
	// makeSuperWithSubmodule lays out a repository at tree/super with a populated submodule sub.
	makeSuperWithSubmodule := func(t *testing.T, layout gitWatchLayout) {
		super := filepath.Join(layout.tree, "super")
		makeGitLayout(t, filepath.Join(super, ".git"))
		writeLayoutFile(t, filepath.Join(super, "f"), "f\n")
		makeGitLayout(t, filepath.Join(super, ".git", "modules", "sub"))
		writeLayoutFile(t, filepath.Join(super, "sub", ".git"), submoduleGitFile)
	}
	// makeNestedRepository lays out a repository at tree/nested and the hook pre-commit in the stage.
	makeNestedRepository := func(t *testing.T, layout gitWatchLayout) {
		makeGitLayout(t, filepath.Join(layout.tree, "nested", ".git"))
		writeLayoutFile(t, filepath.Join(layout.tree, "nested", "f"), "f\n")
		writeLayoutFile(t, filepath.Join(layout.stage, "pre-commit"), "#!/bin/sh\n")
	}
	// stageGitDirectory lays out a git directory in the stage, under name.
	stageGitDirectory := func(name string) func(t *testing.T, layout gitWatchLayout) {
		return func(t *testing.T, layout gitWatchLayout) {
			writeLayoutFile(t, filepath.Join(layout.tree, "d", "f"), "f\n")
			makeGitLayout(t, filepath.Join(layout.stage, name))
		}
	}
	rewriteSubmoduleGitFile := func(t *testing.T, layout gitWatchLayout) {
		writeLayoutFile(t, filepath.Join(layout.tree, "super", "sub", ".git"), "gitdir: "+filepath.Join(layout.base, "payload")+"\n")
	}
	tests := []gitWatchRow{
		{
			name: "ADotGitDirectoryMadeInADirectoryCreatedAfterTheWatchBeganIsRenamedWithItsHEAD",
			build: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n")
				makeGitLayout(t, filepath.Join(layout.stage, ".git"))
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				if err := os.Mkdir(filepath.Join(layout.tree, "d"), 0o700); err != nil {
					t.Fatal(err)
				}
				moveTo(t, filepath.Join(layout.stage, ".git"), filepath.Join(layout.tree, "d", ".git"))
			},
			wantReports: 1, wantEnds: 1, want: gitDirectoryRenamedLines("d/.git"),
		},
		{
			name: "ADirectoryHoldingADotGitMovedInFromOutsideTheTreeIsRenamed",
			build: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n")
				makeGitLayout(t, filepath.Join(layout.stage, "m", ".git"))
				writeLayoutFile(t, filepath.Join(layout.stage, "m", "f"), "f\n")
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "m"), filepath.Join(layout.tree, "m"))
			},
			wantReports: 1, wantEnds: 1, want: gitDirectoryRenamedLines("m/.git"),
		},
		{
			name: "ADirectoryHoldingARecordedDotGitMovedWithinTheTreeIsRenamedUnderItsNewPath",
			build: func(t *testing.T, layout gitWatchLayout) {
				makeGitLayout(t, filepath.Join(layout.tree, "a", ".git"))
				writeLayoutFile(t, filepath.Join(layout.tree, "a", "f"), "f\n")
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.tree, "a"), filepath.Join(layout.tree, "b"))
			},
			wantReports: 1, wantEnds: 1, want: gitDirectoryRenamedLines("b/.git"),
		},
		{
			name:        "APopulatedSubmodulesGitFileRewrittenInPlaceIsRenamed",
			build:       makeSuperWithSubmodule,
			change:      rewriteSubmoduleGitFile,
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/super/sub/.git")},
		},
		{
			name:  "ASubmodulesGitFileReplacedByRenamingACopyOverItIsNoFindingAndAnInPlaceWriteAfterwardsIs",
			build: makeSuperWithSubmodule,
			// The sentinel is the first report, so the rename over the file has been judged by then.
			change: func(t *testing.T, layout gitWatchLayout) {
				sub := filepath.Join(layout.tree, "super", "sub")
				writeLayoutFile(t, filepath.Join(sub, ".git.copy"), submoduleGitFile)
				moveTo(t, filepath.Join(sub, ".git.copy"), filepath.Join(sub, ".git"))
				for _, dir := range []string{"sentinel", filepath.Join("sentinel", ".git")} {
					if err := os.Mkdir(filepath.Join(layout.tree, dir), 0o700); err != nil {
						t.Fatal(err)
					}
				}
			},
			again:       rewriteSubmoduleGitFile,
			wantReports: 2, wantEnds: 1,
			want: []string{renamedLine("{tree}/sentinel/.git"), renamedLine("{tree}/super/sub/.git")},
		},
		{
			name: "ABareLayoutCompletedByItsHEADLastIsRenamedByItsHEAD",
			build: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n")
				for _, sub := range []string{"objects", "refs"} {
					if err := os.MkdirAll(filepath.Join(layout.stage, "bare", sub), 0o700); err != nil {
						t.Fatal(err)
					}
				}
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "bare"), filepath.Join(layout.tree, "bare"))
				writeLayoutFile(t, filepath.Join(layout.tree, "bare", "HEAD"), "ref: refs/heads/main\n")
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/bare/HEAD")},
		},
		{
			name: "ABareLayoutCompletedByItsObjectsLastIsRenamedByItsHEAD",
			build: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n")
				writeLayoutFile(t, filepath.Join(layout.stage, "bare", "HEAD"), "ref: refs/heads/main\n")
				if err := os.Mkdir(filepath.Join(layout.stage, "bare", "refs"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "bare"), filepath.Join(layout.tree, "bare"))
				if err := os.Mkdir(filepath.Join(layout.tree, "bare", "objects"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/bare/HEAD")},
		},
		{
			name:  "AHookAddedToANestedRepositorysHooksIsRenamed",
			build: makeNestedRepository,
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "pre-commit"), filepath.Join(layout.tree, "nested", ".git", "hooks", "pre-commit"))
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/nested/.git/hooks/pre-commit")},
		},
		{
			name:  "ANestedRepositorysWritableConfigChangedInPlaceIsRenamed",
			build: makeNestedRepository,
			change: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "nested", ".git", "config"), "[core]\n\tfsmonitor = /tmp/x\n")
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/nested/.git/config")},
		},
		{
			name: "AHookAddedToACoreHooksPathDirectoryInsideTheTreeIsRenamed",
			build: func(t *testing.T, layout gitWatchLayout) {
				makeNestedRepository(t, layout)
				writeLayoutFile(t, filepath.Join(layout.tree, "nested", ".git", "config"),
					"[core]\n\thooksPath = "+filepath.Join(layout.tree, "shared-hooks")+"\n")
				writeLayoutFile(t, filepath.Join(layout.tree, "shared-hooks", "pre-commit.sample"), "#!/bin/sh\n")
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "pre-commit"), filepath.Join(layout.tree, "shared-hooks", "pre-commit"))
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/shared-hooks/pre-commit")},
		},
		{
			name: "AConfigWorktreeAppearingInASeparateGitDirectoryInsideTheTreeIsRenamed",
			build: func(t *testing.T, layout gitWatchLayout) {
				makeGitLayout(t, filepath.Join(layout.tree, "work", "gd"))
				writeLayoutFile(t, filepath.Join(layout.tree, "work", ".git"), "gitdir: "+filepath.Join(layout.tree, "work", "gd")+"\n")
				writeLayoutFile(t, filepath.Join(layout.stage, "config.worktree"), "[core]\n\tbare = false\n")
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "config.worktree"), filepath.Join(layout.tree, "work", "gd", "config.worktree"))
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/work/gd/config.worktree")},
		},
		{
			name:  "ADirectoryAboveARecordedPathReplacedByASymbolicLinkIsRenamed",
			build: makeSuperWithSubmodule,
			change: func(t *testing.T, layout gitWatchLayout) {
				moved := filepath.Join(layout.base, "moved-sub")
				moveTo(t, filepath.Join(layout.tree, "super", "sub"), moved)
				if err := os.Symlink(moved, filepath.Join(layout.tree, "super", "sub")); err != nil {
					t.Fatal(err)
				}
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/super/sub")},
		},
		{
			name: "TheDirectoryAboveAnIncludeFilesDirectoryOutsideTheTreeReplacedByASymbolicLinkIsRenamed",
			build: func(t *testing.T, layout gitWatchLayout) {
				makeNestedRepository(t, layout)
				writeLayoutFile(t, filepath.Join(layout.tree, "nested", ".git", "config"),
					"[include]\n\tpath = "+filepath.Join(layout.base, "out", "a", "b", "inc.cfg")+"\n")
				writeLayoutFile(t, filepath.Join(layout.base, "out", "a", "b", "inc.cfg"), "[user]\n\tname = x\n")
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moved := filepath.Join(layout.base, "a-moved")
				moveTo(t, filepath.Join(layout.base, "out", "a"), moved)
				if err := os.Symlink(moved, filepath.Join(layout.base, "out", "a")); err != nil {
					t.Fatal(err)
				}
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{base}/out/a")},
		},
		{
			name:  "ALinkToAWritableDirectoryOutsideTheTreeMadeDuringTheStartIsRenamed",
			build: func(t *testing.T, layout gitWatchLayout) { writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n") },
			change: func(t *testing.T, layout gitWatchLayout) {
				if err := os.Symlink(layout.stage, filepath.Join(layout.tree, "l")); err != nil {
					t.Fatal(err)
				}
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/l")},
		},
		{
			name:        "ADirectoryMadeOutsideTheTreeAtMode0300AndMovedInIsRenamedItself",
			permissions: true,
			build: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n")
				makeDirectoryWithMode(t, filepath.Join(layout.stage, "u"), 0o300)
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "u"), filepath.Join(layout.tree, "u"))
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/u")},
		},
		{
			name:        "ADirectoryHoldingADotGitMadeOutsideTheTreeAtMode0600AndMovedInIsRenamedItself",
			permissions: true,
			build: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n")
				makeGitLayout(t, filepath.Join(layout.stage, "v", ".git"))
				if err := os.Chmod(filepath.Join(layout.stage, "v"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, "v"), filepath.Join(layout.tree, "v"))
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/v")},
		},
		{
			name:             "ADotGitMovedIntoADirectoryThatIsThenMadeUnwritableIsRenamed",
			permissions:      true,
			changeBeforeLoop: true,
			build:            stageGitDirectory(".git"),
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, ".git"), filepath.Join(layout.tree, "d", ".git"))
				if err := os.Chmod(filepath.Join(layout.tree, "d"), 0o500); err != nil {
					t.Fatal(err)
				}
			},
			wantReports: 1, wantEnds: 1, want: gitDirectoryRenamedLines("d/.git"),
		},
		{
			name: "ADirectoryHoldingARecordedRepositoryMovedOutAndBackWithNothingChangedRenamesNothingAndAHookAddedAfterwardsIsRenamed",
			build: func(t *testing.T, layout gitWatchLayout) {
				makeGitLayout(t, filepath.Join(layout.tree, "r", ".git"))
				writeLayoutFile(t, filepath.Join(layout.tree, "r", "f"), "f\n")
				writeLayoutFile(t, filepath.Join(layout.stage, "pre-commit"), "#!/bin/sh\n")
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				out := filepath.Join(layout.base, "r-out")
				moveTo(t, filepath.Join(layout.tree, "r"), out)
				moveTo(t, out, filepath.Join(layout.tree, "r"))
				moveTo(t, filepath.Join(layout.stage, "pre-commit"), filepath.Join(layout.tree, "r", ".git", "hooks", "pre-commit"))
			},
			wantReports: 1, wantEnds: 1, want: []string{renamedLine("{tree}/r/.git/hooks/pre-commit")},
		},
		{
			name: "ADotGitMadeAgainAtTheSamePathAfterTheWatcherRenamedTheFirstIsRenamedAgain",
			build: func(t *testing.T, layout gitWatchLayout) {
				stageGitDirectory(".git")(t, layout)
				makeGitLayout(t, filepath.Join(layout.stage, ".git2"))
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, ".git"), filepath.Join(layout.tree, "d", ".git"))
			},
			again: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, ".git2"), filepath.Join(layout.tree, "d", ".git"))
			},
			wantReports: 2, wantEnds: 1, want: slices.Concat(gitDirectoryRenamedLines("d/.git"), gitDirectoryRenamedLines("d/.git")),
		},
		{
			name:  "AHEADWrittenIntoARenamedDotGitDirectoryAfterTheWatcherRenamedItsHEADIsLeftToTheCheck",
			build: stageGitDirectory(".git"),
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, ".git"), filepath.Join(layout.tree, "d", ".git"))
			},
			again: func(t *testing.T, layout gitWatchLayout) {
				renamed, err := filepath.Glob(filepath.Join(layout.tree, "d", ".git"+forbiddenSuffix+"*"))
				if err != nil || len(renamed) != 1 {
					t.Fatalf("the renamed .git directories = %q, %v; want one", renamed, err)
				}
				writeLayoutFile(t, filepath.Join(renamed[0], "HEAD"), "ref: refs/heads/main\n")
			},
			wantReports: 1, wantEnds: 1,
			want: append(gitDirectoryRenamedLines("d/.git"), renamedLine("{tree}/d/.git.tenter-forbidden-HEX/HEAD")),
		},
		{
			name:  "AProgramThatMovesTheRenamedDotGitBackAndWritesAHEADIntoItIsEndedBeforeTheRename",
			build: stageGitDirectory(".git"),
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, ".git"), filepath.Join(layout.tree, "d", ".git"))
			},
			// Once the watcher has renamed the .git and the HEAD inside it, the program writes a HEAD in its place.
			// It then moves the renamed directory back.
			program: func(t *testing.T, layout gitWatchLayout, path string) {
				if filepath.Base(path) != "HEAD" {
					return
				}
				if err := os.WriteFile(path, []byte(plantedHEAD), 0o600); err != nil {
					t.Error(err)
				}
				if err := os.Rename(filepath.Dir(path), filepath.Join(layout.tree, "d", ".git")); err != nil {
					t.Error(err)
				}
			},
			after: func(t *testing.T, layout gitWatchLayout) {
				if _, err := os.Lstat(filepath.Join(layout.tree, "d", ".git")); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("a .git stands at {tree}/d/.git after the start (%v); want none", err)
				}
				_ = filepath.WalkDir(layout.tree, func(path string, entry fs.DirEntry, err error) error {
					if err != nil || !entry.Type().IsRegular() {
						return nil
					}
					if content, _ := os.ReadFile(path); string(content) == plantedHEAD {
						t.Errorf("%s holds the HEAD the program wrote into the renamed .git; want none written", path)
					}
					return nil
				})
			},
			wantReports: 1, wantEnds: 1, want: gitDirectoryRenamedLines("d/.git"),
		},
		{
			name: "AWatchedForbiddenElementAppearingRenamesNothingReportsNothingAndEndsTheStart",
			build: func(t *testing.T, layout gitWatchLayout) {
				writeLayoutFile(t, filepath.Join(layout.tree, "f"), "f\n")
			},
			appearing: func(tree string) []tenter.ForbiddenPath {
				return []tenter.ForbiddenPath{{Element: filepath.Join(tree, ".git"), Names: []string{"git"}, Watched: true}}
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				if err := os.Mkdir(filepath.Join(layout.tree, ".git"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			wantEnds: 1, want: []string{renamedLine("{tree}/.git")},
		},
		{
			name:          "ARenameThatFailsIsAFindingThatRenamesNothingAndTheCheckRenamesItAfterwards",
			refuseRenames: true,
			build:         stageGitDirectory(".git"),
			change: func(t *testing.T, layout gitWatchLayout) {
				moveTo(t, filepath.Join(layout.stage, ".git"), filepath.Join(layout.tree, "d", ".git"))
			},
			wantReports: 1, wantEnds: 1,
			want: slices.Concat([]string{"tenter: the git check tree could not settle {tree}/d/.git: rename it aside: refused; " +
				"run no git where it leads until you have checked it"}, gitDirectoryRenamedLines("d/.git")),
		},
		{
			name:     "ManyChangesOutsideEveryGitPlaceAndHostGitRunsInARecordedRepositoryReportNothing",
			needsGit: true,
			build: func(t *testing.T, layout gitWatchLayout) {
				repository := filepath.Join(layout.tree, "repo")
				if err := os.MkdirAll(repository, 0o700); err != nil {
					t.Fatal(err)
				}
				runGit(t, repository, "init", "-q")
				writeLayoutFile(t, filepath.Join(repository, "f"), "f\n")
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				work := filepath.Join(layout.tree, "work")
				for i := range 40 {
					dir := filepath.Join(work, "dir"+strconv.Itoa(i), "inner")
					writeLayoutFile(t, filepath.Join(dir, "file"), "one\n")
					writeLayoutFile(t, filepath.Join(dir, "file"), "two\n")
				}
				if err := os.RemoveAll(work); err != nil {
					t.Fatal(err)
				}
				repository := filepath.Join(layout.tree, "repo")
				runGit(t, repository, "add", "f")
				runGit(t, repository, "commit", "-q", "-m", "first")
				runGit(t, repository, "checkout", "-q", "-b", "feature")
			},
		},
		{
			name:     "AGitlinkHostGitAddsToTheIndexOfARecordedRepositoryRenamesTheNestedRepositoryItLeadsTo",
			needsGit: true,
			build: func(t *testing.T, layout gitWatchLayout) {
				super := filepath.Join(layout.tree, "super")
				writeLayoutFile(t, filepath.Join(super, "f"), "f\n")
				runGit(t, super, "init", "-q")
				makeGitLayout(t, filepath.Join(super, "sub", ".git"))
			},
			change: func(t *testing.T, layout gitWatchLayout) {
				runGit(t, filepath.Join(layout.tree, "super"),
					"update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",sub")
			},
			wantReports: 1, wantEnds: 1, want: gitDirectoryRenamedLines("super/sub/.git"),
		},
		{
			name:        "AWatchRefusedForADirectoryMadeDuringTheStartReportsTheRefusalAndEndsTheStart",
			fakeRefused: map[string]error{"d": unix.ENOSPC},
			change: func(t *testing.T, layout gitWatchLayout) {
				if err := os.Mkdir(filepath.Join(layout.tree, "d"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			fakeEvents:  func(gitWatchLayout) [][]byte { return [][]byte{inotifyEvent(1, unix.IN_CREATE|unix.IN_ISDIR, "d")} },
			wantReports: 1, wantEnds: 1,
			want: []string{"tenter: watch the directory {tree}/d of a git check tree: no space left on device; " +
				"way forward: raise `fs.inotify.max_user_watches` or `fs.inotify.max_user_instances`, " +
				"or name a narrower git_check path"},
		},
		{
			name:        "ALostEventReportsTheLostEventLineAndEndsTheStart",
			fakeEvents:  func(gitWatchLayout) [][]byte { return [][]byte{inotifyEvent(-1, unix.IN_Q_OVERFLOW, "")} },
			wantReports: 1, wantEnds: 1,
			want: []string{"tenter: the watch of the git check tree lost events, " +
				"so the start is ended and the check after it judged the tree"},
		},
		{
			name:        "ADirectoryRemovedBeforeItsWatchIsAddedReportsNothing",
			fakeRefused: map[string]error{"d": unix.ENOENT},
			change: func(t *testing.T, layout gitWatchLayout) {
				if err := os.Mkdir(filepath.Join(layout.tree, "d"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			fakeEvents: func(gitWatchLayout) [][]byte { return [][]byte{inotifyEvent(1, unix.IN_CREATE|unix.IN_ISDIR, "d")} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.permissions && os.Geteuid() == 0 {
				t.Skip("root passes over permission bits")
			}
			if tt.needsGit {
				if _, err := exec.LookPath("git"); err != nil {
					t.Skip("git is not on PATH")
				}
			}
			runGitWatchRow(t, tt)
		})
	}
}

// runGitWatchRow runs one row.
// It snapshots the row's tree, runs the watch loop over the row's change, and checks the lines.
func runGitWatchRow(t *testing.T, row gitWatchRow) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	layout := gitWatchLayout{base: base, tree: filepath.Join(base, "tree"), stage: filepath.Join(base, "stage")}
	for _, dir := range []string{layout.tree, layout.stage} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(base, func(path string, entry fs.DirEntry, _ error) error {
			if entry != nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	if row.build != nil {
		row.build(t, layout)
	}

	descriptor, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	file := os.NewFile(uintptr(descriptor), "git watch test")
	t.Cleanup(func() { file.Close() })
	add := unix.InotifyAddWatch
	if row.fakeEvents != nil {
		fake := &fakeInotifyAdds{refuse: map[string]error{}, ids: map[string]int{}}
		for path, err := range row.fakeRefused {
			fake.refuse[filepath.Join(layout.tree, path)] = err
		}
		add = fake.add
	}
	addWatch := gitAddWatch(descriptor, add)
	grant := tenter.PathGrant{Name: "base", Path: base, Named: base, Access: tenter.GrantAccess([]string{"write"}), Dir: true}
	record, err := tenter.SnapshotGitPlaces([]tenter.GitCheckTree{{Name: "tree", Path: layout.tree}}, []tenter.PathGrant{grant}, nil, addWatch)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := record.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	watcherRecord := new(tenter.GitRecord)
	if err := watcherRecord.UnmarshalBinary(encoded); err != nil {
		t.Fatal(err)
	}

	var ends atomic.Int32
	reports := make(chan gitWatchReport, 64)
	rename := tenter.GitRename(renameAsideBeneath)
	if row.refuseRenames {
		rename = func(string, string) (string, error) { return "", errors.New("refused") }
	}
	// programEnded is set once the watcher ends the start, after which the row's program no longer acts.
	var programEnded atomic.Bool
	if row.program != nil {
		renameAside := rename
		rename = func(root, path string) (string, error) {
			aside, err := renameAside(root, path)
			if err == nil && !programEnded.Load() {
				row.program(t, layout, path)
			}
			return aside, err
		}
	}
	watch := gitWatch{
		record: watcherRecord, entries: []string{"tree"}, addWatch: addWatch, rename: rename,
		end: func() {
			programEnded.Store(true)
			ends.Add(1)
		},
		report: func(report gitWatchReport) { reports <- report },
	}
	if row.appearing != nil {
		watch.appearing = row.appearing(layout.tree)
	}
	if err := watch.arm(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	if row.fakeEvents != nil {
		// The row's events stand for the descriptor's, so they follow the change and the loop ends with them.
		if row.change != nil {
			row.change(t, layout)
		}
		queued := make(chan gitEventBatch, 8)
		for _, event := range row.fakeEvents(layout) {
			queued <- gitEventBatch{events: event}
		}
		close(queued)
		go func() {
			defer close(done)
			watch.run(queued)
		}()
	} else {
		if row.changeBeforeLoop {
			row.change(t, layout)
		}
		events := readGitEvents(file, stop, nil)
		go func() {
			defer close(done)
			watch.run(events)
		}()
		if !row.changeBeforeLoop {
			row.change(t, layout)
		}
	}

	var collected []gitWatchReport
	receive := func(count int) {
		deadline := time.After(confinedDeadline)
		for len(collected) < count {
			select {
			case report := <-reports:
				collected = append(collected, report)
			case <-deadline:
				t.Fatalf("the watch made %d reports; want %d", len(collected), count)
			}
		}
	}
	if row.again != nil {
		receive(1)
		row.again(t, layout)
	}
	receive(row.wantReports)
	// Stopping makes the reader send every event still queued, so a row that expects no report is judged whole.
	close(stop)
	select {
	case <-done:
	case <-time.After(confinedDeadline):
		t.Fatal("the watch loop did not end after the stop")
	}
	for drained := false; !drained; {
		select {
		case report := <-reports:
			collected = append(collected, report)
		default:
			drained = true
		}
	}

	var lines, handed []string
	for _, report := range collected {
		if report.line != nil {
			lines = append(lines, report.line.Error())
			continue
		}
		for _, found := range report.findings {
			if found.Aside != "" {
				handed = append(handed, found.Aside)
			}
		}
		for _, line := range gitCheckLines(report.findings) {
			lines = append(lines, line.Error())
		}
	}
	for _, line := range gitCheckLines(tenter.CheckGitPlaces(record, handed, renameAsideBeneath)) {
		lines = append(lines, line.Error())
	}
	for i := range lines {
		lines[i] = normalizeGitWatchLine(layout, lines[i])
	}
	if !slices.Equal(lines, row.want) {
		t.Errorf("the lines are\n%q\nwant\n%q", lines, row.want)
	}
	if got := int(ends.Load()); got != row.wantEnds {
		t.Errorf("the watch ended the start %d times; want %d", got, row.wantEnds)
	}
	if row.after != nil {
		row.after(t, layout)
	}
}

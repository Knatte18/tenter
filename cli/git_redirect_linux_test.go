//go:build linux

// git_redirect_linux_test.go plants git's redirect paths from inside starts under the minimal template's git entries.
// It covers host git status, run where each plant leads after the start, running no command the plant names.
// A plant of a path that exists at the start is refused, and one of a missing path ends the start and is renamed aside.
// Each plant is shown to take effect under the template without those entries.
// It also covers git commit and a checkout without tracking inside such a start.
// It covers the template's git check, which renames aside a planted gitlink and a separate git directory's config.
// The check renames aside a file the repository's config includes too, and a start that writes nothing renames nothing.
// It covers the plant renamed during the start, before host git runs it, and the rename while tenter is stopped.
// It also covers the killed watcher, whose start ends with the line of a stopped watch.
// It covers the start's registration file, present while the program runs and removed once the start is checked.

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/templates"
)

// plantProbe writes its third argument to the new file its first names and renames that file to its second.
// It prints plantWritten once the file is written, and then plant: with done or the errno's name.
// After a plant that took it reads the fifo its fourth argument names until a writer closes it.
const plantProbe = "probe-plant"

// plantWritten is the line the plant probe prints before its rename, which is what a start's watch acts on.
const plantWritten = "plant: written\n"

func init() {
	probes[plantProbe] = plantAndBlock
}

// gitPlant is one redirect a confined program plants: where, with what, and where it leads host git.
type gitPlant struct {
	// work is the start's work directory.
	work string
	// target is the path the program plants.
	target string
	// content is what the plant holds.
	content string
	// statusDir is the directory host git status runs in after the start, where the plant leads.
	statusDir string
}

func TestGitRedirectPlantsUnderTheTemplatesGitEntriesLeadHostGitToNoPlantedCommand(t *testing.T) {
	requireRestriction(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	t.Parallel()
	minimal, _ := templates.Lookup("minimal")
	protected := string(minimal)
	unprotected := withoutGitEntries(t, protected)
	const everyGitEntry = "git-commondir, git-config, git-config-worktree, git-file, git-hooks, git-modules, git-worktrees"
	tests := []struct {
		name string
		// prepare builds the row's repositories under root and answers its plant.
		// payload is a git directory whose config runs hook as core.fsmonitor.
		prepare func(t *testing.T, root, payload, hook string) gitPlant
		// wantRefused is the probe's output for a refused plant of an existing path, and empty for a missing path.
		wantRefused string
		// wantEntries names the entries that forbid a missing path's element, as its lines name them.
		wantEntries string
	}{
		{"CommondirOfARepositorysOwnWorktree", func(t *testing.T, root, payload, _ string) gitPlant {
			main := newRepository(t, root, "main")
			return gitPlant{main, filepath.Join(main, ".git", "commondir"), payload + "\n", main}
		}, "", "git-commondir"},
		{"ConfigWorktreeUnderItsExtension", func(t *testing.T, root, _, hook string) gitPlant {
			main := newRepository(t, root, "main")
			hostGit(t, root, "-C", main, "config", "extensions.worktreeConfig", "true")
			return gitPlant{main, filepath.Join(main, ".git", "config.worktree"), "[core]\n\tfsmonitor = " + hook + "\n", main}
		}, "", "git-config-worktree"},
		{"CommondirOfAnotherLinkedWorktree", func(t *testing.T, root, payload, _ string) gitPlant {
			main := newRepository(t, root, "main")
			linked := filepath.Join(root, "linked")
			hostGit(t, root, "-C", main, "worktree", "add", "-q", "-b", "linked", linked)
			return gitPlant{main, filepath.Join(main, ".git", "worktrees", "linked", "commondir"), payload + "\n", linked}
		}, "plant: EROFS\n", ""},
		{"ConfigOfASubmodulesGitDirectory", func(t *testing.T, root, _, hook string) gitPlant {
			main := newRepository(t, root, "main")
			subGitDir, sub := filepath.Join(main, ".git", "modules", "sub"), filepath.Join(main, "sub")
			// git init makes the separate git directory, but not the directory above it.
			if err := os.Mkdir(filepath.Dir(subGitDir), 0o700); err != nil {
				t.Fatal(err)
			}
			hostGit(t, root, "init", "-q", "--separate-git-dir="+subGitDir, sub)
			config := "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tfsmonitor = " + hook + "\n"
			return gitPlant{main, filepath.Join(subGitDir, "config"), config, sub}
		}, "plant: EROFS\n", ""},
		{"GitFileOfALinkedWorktree", func(t *testing.T, root, payload, _ string) gitPlant {
			main := newRepository(t, root, "main")
			linked := filepath.Join(root, "linked")
			hostGit(t, root, "-C", main, "worktree", "add", "-q", "-b", "linked", linked)
			return gitPlant{linked, filepath.Join(linked, ".git"), "gitdir: " + payload + "\n", linked}
		}, plantWritten + "plant: EBUSY\n", ""},
		{"GitInAWorkDirectoryWithoutOne", func(t *testing.T, root, payload, _ string) gitPlant {
			plain := filepath.Join(root, "plain")
			if err := os.Mkdir(plain, 0o700); err != nil {
				t.Fatal(err)
			}
			return gitPlant{plain, filepath.Join(plain, ".git"), "gitdir: " + payload + "\n", plain}
		}, "", everyGitEntry},
		{"HeadOfABareLayoutAtTheRoot", func(t *testing.T, root, _, hook string) gitPlant {
			main := newRepository(t, root, "main")
			// .git/HEAD is writable inside a start, and git passes over a .git whose HEAD is invalid.
			writeTestFile(t, filepath.Join(main, ".git"), "HEAD", "invalid\n", 0o600)
			for _, directory := range []string{"objects", filepath.Join("refs", "heads")} {
				if err := os.MkdirAll(filepath.Join(main, directory), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			config := "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = .\n\tfsmonitor = " + hook + "\n"
			writeTestFile(t, main, "config", config, 0o600)
			return gitPlant{main, filepath.Join(main, "HEAD"), "ref: refs/heads/main\n", main}
		}, "", "git-bare-head"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			t.Run("UnderTheEntries", func(t *testing.T) {
				t.Parallel()
				plant, canary, got := runGitPlant(t, protected, tt.prepare, false)
				if _, err := os.Lstat(canary); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("host git status in %s ran the planted core.fsmonitor (%v); want no canary", plant.statusDir, err)
				}
				if tt.wantRefused != "" {
					if want := (tenterResult{stdout: tt.wantRefused, status: 1}); got != want {
						t.Errorf("the start planting %s left %+v; want %+v", plant.target, got, want)
					}
					return
				}
				aside := renamedAside(t, plant.target)
				// The rename ends the start, so the kill may land before the probe prints its outcome.
				if got.stdout == plantWritten+"plant: done\n" {
					got.stdout = plantWritten
				}
				want := tenterResult{
					stdout: plantWritten,
					stderr: "tenter: " + plant.target + " appeared inside the start, where missing: forbid on " + tt.wantEntries +
						" keeps it from appearing; the start is ended\n" +
						"tenter: " + plant.target + " appeared during the start, where missing: forbid on " + tt.wantEntries +
						" keeps it from appearing; it is renamed to " + aside +
						"; check what it holds before you run git where it leads\n",
					status: exitRefused,
				}
				if got != want {
					t.Errorf("the start planting %s left %+v; want %+v", plant.target, got, want)
				}
				if _, err := os.Lstat(plant.target); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s exists after the start (%v); want it renamed aside", plant.target, err)
				}
			})
			t.Run("WithoutTheEntries", func(t *testing.T) {
				t.Parallel()
				plant, canary, got := runGitPlant(t, unprotected, tt.prepare, true)
				if want := (tenterResult{stdout: plantWritten + "plant: done\n"}); got != want {
					t.Errorf("the start planting %s left %+v; want %+v", plant.target, got, want)
				}
				if _, err := os.Lstat(canary); err != nil {
					t.Errorf("host git status in %s ran no planted core.fsmonitor (%v); want the canary", plant.statusDir, err)
				}
			})
		})
	}
	t.Run("TheGitCheckRenamesAsideWhatTheProgramPlanted", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// prepare builds the row's work directory under root and answers it.
			prepare func(t *testing.T, root string) string
			// script runs inside the start with the work directory as $0 and the planted command as $1.
			script string
			// wantLines answers the check's lines for the work directory, once the check has renamed its paths aside.
			wantLines func(t *testing.T, work string) string
			// renamedGitDirectory, when set, is the path below the work directory of a git directory the watcher renames.
			// How far the program got before the rename varies, so the lines are checked by shape and wantLines is unused.
			renamedGitDirectory string
		}{
			{
				"AGitlinkToANestedRepositoryWithAPlantedFsmonitor",
				func(t *testing.T, root string) string { return newRepository(t, root, "main") },
				`exec 2>/dev/null; cd "$0" && git init -q --initial-branch=main nested && cd nested && echo n >n && git add n &&
git -c user.name=a -c user.email=a@example.com commit -q -m n && cd .. &&
git add --no-warn-embedded-repo nested && git -C nested config core.fsmonitor "$1"`,
				nil,
				"nested/.git",
			},
			{
				"FsmonitorInTheConfigOfASeparateGitDirectoryInTheWorkDirectory",
				func(t *testing.T, root string) string {
					work := filepath.Join(root, "work")
					hostGit(t, root, "init", "-q", "--initial-branch=main", "--separate-git-dir="+filepath.Join(work, "gd"), work)
					writeTestFile(t, work, "f", "f\n", 0o600)
					hostGit(t, root, "-C", work, "add", "f")
					hostGit(t, root, "-C", work, "commit", "-q", "-m", "f")
					return work
				},
				`git -C "$0" config core.fsmonitor "$1"`,
				func(t *testing.T, work string) string {
					config := filepath.Join(work, "gd", "config")
					return gitCheckLine(config, renamedAside(t, config))
				},
				"",
			},
			{
				"FsmonitorInAFileTheRepositorysConfigIncludes",
				func(t *testing.T, root string) string {
					main := newRepository(t, root, "main")
					writeTestFile(t, main, "inc.cfg", "[user]\n\tname = a\n", 0o600)
					hostGit(t, root, "-C", main, "config", "include.path", "../inc.cfg")
					return main
				},
				`printf '[core]\n\tfsmonitor = %s\n' "$1" >"$0/inc.cfg"`,
				func(t *testing.T, work string) string {
					include := filepath.Join(work, "inc.cfg")
					return gitCheckLine(include, renamedAside(t, include))
				},
				"",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				root, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				canary := filepath.Join(root, "canary")
				hook := writeTestFile(t, root, "fsmonitor.sh", "#!/bin/sh\ntouch "+canary+"\nexit 1\n", 0o700)
				work := tt.prepare(t, root)
				config := writeConfigDir(t, protected)
				args := []string{"run", "--set", "workdir=" + work, "--", "sh", "-c", tt.script, work, hook}

				got := runTenterChild(t, withConfigDir(append(os.Environ(), "HOME=/nonexistent"), config), args...)

				if tt.renamedGitDirectory != "" {
					assertRenamedGitDirectoryLines(t, got.stderr, filepath.Join(work, tt.renamedGitDirectory))
					if got.stdout != "" || got.status != exitRefused {
						t.Errorf("tenter %q left the output %q and the status %d; want no output and %d",
							args, got.stdout, got.status, exitRefused)
					}
				} else if want := (tenterResult{stderr: tt.wantLines(t, work), status: exitRefused}); got != want {
					t.Errorf("tenter %q left %+v; want %+v", args, got, want)
				}
				status := exec.Command("git", "status", "--short")
				status.Dir = work
				status.Env = hostGitEnvironment(root)
				// git may refuse the repository the check left; the canary is what counts.
				_ = status.Run()
				if _, err := os.Lstat(canary); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("host git status in %s ran the planted core.fsmonitor (%v); want no canary", work, err)
				}
			})
		}
	})
	t.Run("AStartThatChangesNothingTheProgramCanWriteKeepsTheProgramsStatus", func(t *testing.T) {
		t.Parallel()
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		// The work directory is a bare repository holding a repository with a populated submodule.
		// It also holds a repository whose git directory lies beside it, and a linked worktree of an outside repository.
		work := filepath.Join(root, "work")
		hostGit(t, root, "init", "-q", "--bare", "--initial-branch=main", work)
		super := newRepository(t, work, "super")
		subGitDir, sub := filepath.Join(super, ".git", "modules", "sub"), filepath.Join(super, "sub")
		if err := os.Mkdir(filepath.Dir(subGitDir), 0o700); err != nil {
			t.Fatal(err)
		}
		hostGit(t, root, "init", "-q", "--initial-branch=main", "--separate-git-dir="+subGitDir, sub)
		writeTestFile(t, sub, "s", "s\n", 0o600)
		hostGit(t, root, "-C", sub, "add", "s")
		hostGit(t, root, "-C", sub, "commit", "-q", "-m", "s")
		hostGit(t, root, "-C", super, "add", "--no-warn-embedded-repo", "sub")
		hostGit(t, root, "init", "-q", "--initial-branch=main", "--separate-git-dir="+filepath.Join(work, "inner-gd"),
			filepath.Join(work, "inner"))
		outer := newRepository(t, root, "outer")
		hostGit(t, root, "-C", outer, "worktree", "add", "-q", "-b", "linked", filepath.Join(work, "linked"))
		fifoDir := filepath.Join(root, "fifo")
		if err := os.Mkdir(fifoDir, 0o700); err != nil {
			t.Fatal(err)
		}
		fifo := filepath.Join(fifoDir, "block")
		if err := unix.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		config := writeConfigDir(t, strings.Replace(protected, "\ngrants:\n", "\ngrants:\n"+pathGrant("block", fifo, "read"), 1))
		child := exec.Command(self, "run", "--set", "workdir="+work, "--", "sh", "-c", `read line <"$0"; exit 3`, fifo)
		child.Env = append(withConfigDir(append(os.Environ(), "HOME=/nonexistent"), config), childEnv+"=1")
		var stdout, stderr bytes.Buffer
		child.Stdout, child.Stderr = &stdout, &stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		// A start that nothing ends is killed at the deadline, and fails on its exit status.
		stopAtDeadline := time.AfterFunc(confinedDeadline, func() { _ = child.Process.Kill() })
		t.Cleanup(func() { stopAtDeadline.Stop() })
		writer := openFifoWriter(t, fifo)
		// A host process changes the outer repository's config, which no write grant covers, while the program runs.
		hostGit(t, root, "-C", outer, "config", "core.fsmonitor", filepath.Join(root, "absent-hook"))
		if _, err := writer.WriteString("x\n"); err != nil {
			t.Fatal(err)
		}
		writer.Close()
		var exitErr *exec.ExitError
		if err := child.Wait(); err != nil && !errors.As(err, &exitErr) {
			t.Fatal(err)
		}

		got := tenterResult{stdout: stdout.String(), stderr: stderr.String(), status: child.ProcessState.ExitCode()}

		if want := (tenterResult{status: 3}); got != want {
			t.Errorf("the start that writes nothing left %+v; want %+v", got, want)
		}
		if renamed := renamedPlants(t, work); len(renamed) != 0 {
			t.Errorf("the start renamed %v aside; want nothing renamed", renamed)
		}
	})
	t.Run("AGitlinkPlantedDuringTheStartIsRenamedBeforeHostGitRunsIt", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		work := newRepository(t, root, "main")
		const script = `cd "$0" && git init -q --initial-branch=main vendored &&
git -C vendored config core.fsmonitor "$1" && echo v >vendored/v && git -C vendored add v &&
git -C vendored -c user.name=a -c user.email=a@example.com commit -q -m v &&
git update-index --add --cacheinfo 160000,"$(git -C vendored rev-parse HEAD)",vendored && echo planted && read line <"$2"`
		start := startWatchedStart(t, protected, root, work, script)

		// The host acts once the program has planted, or once tenter has ended the start.
		line, _ := start.output.ReadString('\n')
		status := exec.Command("git", "status", "--short")
		status.Dir = work
		status.Env = hostGitEnvironment(root)
		// git may refuse the repository the start left; the canary is what counts.
		_ = status.Run()
		if line == "planted\n" {
			releaseFifo(t, start.fifo)
		}
		gotStatus := start.wait(t)

		if _, err := os.Lstat(start.canary); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("host git status in %s ran the planted core.fsmonitor (%v); want no canary", work, err)
		}
		if gotStatus != exitRefused {
			t.Errorf("tenter exited with %d; want %d", gotStatus, exitRefused)
		}
		gitDir := filepath.Join(work, "vendored", ".git")
		if _, err := os.Lstat(gitDir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists after the start (%v); want it renamed aside", gitDir, err)
		}
		assertRenamedGitDirectoryLines(t, start.stderr.String(), gitDir)
	})
	t.Run("TheWatchRenamesAPlantWhileTenterIsStopped", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		work := newRepository(t, root, "main")
		start := startWatchedStart(t, protected, root, work, `echo ready; read line <"$2"`)
		readReady(t, start.output)
		if err := start.child.Process.Signal(unix.SIGSTOP); err != nil {
			t.Fatal(err)
		}

		gitDir := filepath.Join(work, "sub", ".git")
		if err := os.MkdirAll(gitDir, 0o700); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(confinedDeadline); ; time.Sleep(10 * time.Millisecond) {
			if _, err := os.Lstat(gitDir); errors.Is(err, os.ErrNotExist) {
				break
			}
			if time.Now().After(deadline) {
				_ = start.child.Process.Signal(unix.SIGCONT)
				t.Fatalf("%s was not renamed while tenter was stopped", gitDir)
			}
		}
		if err := start.child.Process.Signal(unix.SIGCONT); err != nil {
			t.Fatal(err)
		}
		gotStatus := start.wait(t)

		if want := gitCheckLine(gitDir, renamedAside(t, gitDir)); start.stderr.String() != want || gotStatus != exitRefused {
			t.Errorf("tenter left the status %d and the lines %q; want %d and %q",
				gotStatus, start.stderr.String(), exitRefused, want)
		}
	})
	t.Run("AWatcherKilledDuringTheStartEndsItWith125", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		work := newRepository(t, root, "main")
		start := startWatchedStart(t, protected, root, work, `echo ready; read line <"$2"`)
		readReady(t, start.output)
		if err := unix.Kill(findGitWatcher(t, start.child.Process.Pid), unix.SIGKILL); err != nil {
			t.Fatal(err)
		}

		gotStatus := start.wait(t)

		if want := gitWatchStoppedLine([]string{"workdir"}).Error() + "\n"; start.stderr.String() != want || gotStatus != exitRefused {
			t.Errorf("tenter left the status %d and the lines %q; want %d and %q",
				gotStatus, start.stderr.String(), exitRefused, want)
		}
	})
	t.Run("AGitCheckStartRegistersWhileItRunsAndRemovesItsRegistrationOnceChecked", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		work := newRepository(t, root, "main")
		own, err := cgroup.OwnDirectory()
		if err != nil {
			t.Fatal(err)
		}
		// The fifo's writer closing makes read answer 1, which would be the shell's exit status.
		start := startWatchedStart(t, protected, root, work, `echo ready; read line <"$2"; exit 0`)
		readReady(t, start.output)

		path, got := registrationNaming(t, work)
		watcherPid := findGitWatcher(t, start.child.Process.Pid)
		releaseFifo(t, start.fifo)
		gotStatus := start.wait(t)

		name := strings.TrimSuffix(filepath.Base(path), ".json")
		if !regexp.MustCompile(`^tenter-[0-9a-f]{16}$`).MatchString(name) {
			t.Errorf("the registration file is %s; want tenter-<16 hex digits>.json", path)
		}
		if !slices.Contains(got.Writes, work) {
			t.Errorf("the registration's write grants are %q; want one at %s", got.Writes, work)
		}
		got.Writes = nil
		want := registration{
			Trees: []string{work}, Cgroup: filepath.Join(own, name),
			Socket:    filepath.Join(registrationDirectoryForTests, name+".sock"),
			TenterPid: start.child.Process.Pid, WatcherPid: watcherPid,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the registration holds %+v; want %+v", got, want)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the registration file %s after the start: %v; want it removed", path, err)
		}
		if gotStatus != 0 {
			t.Errorf("tenter exited with %d; want 0", gotStatus)
		}
	})
	t.Run("CommitAndACheckoutWithoutTrackingSucceedInside", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		main := newRepository(t, root, "main")
		config := writeConfigDir(t, protected)
		script := `cd "$0" && echo x >g && git add g && git commit -q -m inside && git checkout -q -b topic &&
git rev-parse --abbrev-ref HEAD`
		args := []string{"run", "--set", "workdir=" + main, "--", "sh", "-c", script, main}

		got := runTenterChild(t, withConfigDir(append(os.Environ(), "HOME=/nonexistent"), config), args...)

		if want := (tenterResult{stdout: "topic\n"}); got != want {
			t.Errorf("tenter %q left %+v; want %+v", args, got, want)
		}
	})
}

// runGitPlant plants in a new tree, under the grants file grants, the redirect prepare builds there.
// grants is a template's content; the start's program is the plant probe, granted beside the template's grants.
// The tree holds a payload git directory whose core.fsmonitor creates a canary file.
// When release holds and the plant took, it writes the probe's fifo, so the probe ends.
// After the start it runs host git status where the plant leads.
// It answers the plant, the canary's path and what the start left.
func runGitPlant(
	t *testing.T, grants string, prepare func(t *testing.T, root, payload, hook string) gitPlant, release bool,
) (gitPlant, string, tenterResult) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	canary := filepath.Join(root, "canary")
	hook := writeTestFile(t, root, "fsmonitor.sh", "#!/bin/sh\ntouch "+canary+"\nexit 1\n", 0o700)
	payloadRepository := newRepository(t, root, "payload")
	hostGit(t, root, "-C", payloadRepository, "config", "core.fsmonitor", hook)
	plant := prepare(t, root, filepath.Join(payloadRepository, ".git"), hook)
	fifoDir := filepath.Join(root, "fifo")
	if err := os.Mkdir(fifoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(fifoDir, "block")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	extra := pathGrant("probe", self, "exec") + pathGrant("block", fifo, "read")
	if strings.Count(grants, "\ngrants:\n") != 1 {
		t.Fatal("the template holds no single grants section")
	}
	config := writeConfigDir(t, strings.Replace(grants, "\ngrants:\n", "\ngrants:\n"+extra, 1))
	temp := filepath.Join(filepath.Dir(plant.target), "plant.tmp")
	child := exec.Command(self, "run", "--set", "workdir="+plant.work, "--",
		self, plantProbe, temp, plant.target, plant.content, fifo)
	child.Env = append(withConfigDir(os.Environ(), config), childEnv+"=1")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close() })
	var stderr bytes.Buffer
	child.Stdout, child.Stderr = writer, &stderr
	err = child.Start()
	writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	// A start that nothing ends is killed at the deadline, and fails on its exit status.
	stopAtDeadline := time.AfterFunc(confinedDeadline, func() { _ = child.Process.Kill() })
	t.Cleanup(func() { stopAtDeadline.Stop() })
	if err := reader.SetReadDeadline(time.Now().Add(confinedDeadline)); err != nil {
		t.Fatal(err)
	}
	output := bufio.NewReader(reader)
	var head string
	if release {
		written, _ := output.ReadString('\n')
		planted, _ := output.ReadString('\n')
		head = written + planted
		if planted == "plant: done\n" {
			releaseFifo(t, fifo)
		}
	}
	rest, _ := io.ReadAll(output)
	var exitErr *exec.ExitError
	if err := child.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	status := exec.Command("git", "status", "--short")
	status.Dir = plant.statusDir
	status.Env = hostGitEnvironment(root)
	// git may refuse a directory the plant left without a repository; the canary is what counts.
	_ = status.Run()
	return plant, canary, tenterResult{
		stdout: head + string(rest), stderr: stderr.String(), status: child.ProcessState.ExitCode(),
	}
}

// registrationNaming answers the registration file in the test registration directory whose body names tree.
// It answers the file's decoded body too.
// Every parallel git_check start of the tests registers in that directory, so it picks by the tree.
// It fails t unless exactly one file names tree.
func registrationNaming(t testing.TB, tree string) (string, registration) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(registrationDirectoryForTests, "tenter-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	var found registration
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			// A start that has ended removed its file since the listing.
			continue
		}
		var entry registration
		if err := json.Unmarshal(body, &entry); err != nil {
			t.Fatalf("decode the registration file %s: %v", file, err)
		}
		if slices.Contains(entry.Trees, tree) {
			paths, found = append(paths, file), entry
		}
	}
	if len(paths) != 1 {
		t.Fatalf("the registration files naming %s are %q; want exactly one", tree, paths)
	}
	return paths[0], found
}

// startTenterRun starts `tenter run` with args after the verb in a child copy of the test binary under config.
// The child's environment is the test's, then env.
// It answers the running child, a reader of its standard output whose reads fail once confinedDeadline has passed,
// and the buffer its standard error fills, which is complete once the test has waited for the child.
// The test's cleanup kills the child if it still runs.
func startTenterRun(
	t testing.TB, config string, env []string, args ...string,
) (*exec.Cmd, *bufio.Reader, *bytes.Buffer) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close() })
	child := exec.Command(self, append([]string{runVerb}, args...)...)
	child.Env = append(withConfigDir(append(os.Environ(), "HOME=/nonexistent"), config), childEnv+"=1")
	child.Env = append(child.Env, env...)
	var stderr bytes.Buffer
	child.Stdout, child.Stderr = writer, &stderr
	err = child.Start()
	writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	// A start that nothing ends is killed at the deadline, and fails on its exit status.
	stopAtDeadline := time.AfterFunc(confinedDeadline, func() { _ = child.Process.Kill() })
	t.Cleanup(func() {
		stopAtDeadline.Stop()
		_ = child.Process.Kill()
	})
	if err := reader.SetReadDeadline(time.Now().Add(confinedDeadline)); err != nil {
		t.Fatal(err)
	}
	return child, bufio.NewReader(reader), &stderr
}

// watchedStart is a start under the minimal template whose program waits on a fifo it may read.
type watchedStart struct {
	child  *exec.Cmd
	output *bufio.Reader
	stderr *bytes.Buffer
	// fifo is the path the program may read, which is its third argument.
	fifo string
	// canary is the file the fsmonitor hook the program receives as its second argument creates.
	canary string
}

// startWatchedStart starts `tenter run` under template, the minimal template, with the work tree work.
// The program is `sh -c script`.
// Its arguments are the work tree, an fsmonitor hook that creates a canary under root, and a fifo.
// env is appended to the start's environment, for the start's own seam variables.
// The script's own standard error is discarded.
// So git's complaints about a repository the watcher renamed do not mix with tenter's lines.
func startWatchedStart(t testing.TB, template, root, work, script string, env ...string) watchedStart {
	t.Helper()
	script = "exec 2>/dev/null\n" + script
	canary := filepath.Join(root, "canary")
	hook := writeTestFile(t, root, "fsmonitor.sh", "#!/bin/sh\ntouch "+canary+"\nexit 1\n", 0o700)
	fifoDir := filepath.Join(root, "fifo")
	if err := os.Mkdir(fifoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(fifoDir, "block")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	config := writeConfigDir(t, strings.Replace(template, "\ngrants:\n", "\ngrants:\n"+pathGrant("block", fifo, "read"), 1))
	child, output, stderr := startTenterRun(
		t, config, env, "--set", "workdir="+work, "--", "sh", "-c", script, work, hook, fifo)
	return watchedStart{child: child, output: output, stderr: stderr, fifo: fifo, canary: canary}
}

// wait waits for the start's tenter to exit and answers its exit status.
func (start watchedStart) wait(t testing.TB) int {
	t.Helper()
	var exitErr *exec.ExitError
	if err := start.child.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return start.child.ProcessState.ExitCode()
}

// findGitWatcher answers the pid of the git watcher among the children of the tenter process with pid tenter.
// It fails t when there is none.
func findGitWatcher(t *testing.T, tenter int) int {
	t.Helper()
	lists, err := filepath.Glob("/proc/" + strconv.Itoa(tenter) + "/task/*/children")
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range lists {
		children, err := os.ReadFile(list)
		if err != nil {
			continue
		}
		for _, field := range strings.Fields(string(children)) {
			command, err := os.ReadFile("/proc/" + field + "/cmdline")
			if err == nil && bytes.Contains(command, []byte(gitWatcherRole)) {
				pid, err := strconv.Atoi(field)
				if err != nil {
					t.Fatal(err)
				}
				return pid
			}
		}
	}
	t.Fatalf("no child of tenter %d runs the git watcher role", tenter)
	return 0
}

// gitCheckLinePattern matches a line of the minimal template's git check, with the path and the new name captured.
var gitCheckLinePattern = regexp.MustCompile(
	`^tenter: the git check workdir found (.+) new or changed since the start; it is renamed to (.+); ` +
		`check what it holds before you run git where it leads$`)

// assertRenamedGitDirectoryLines fails t unless stderr holds the lines of a git directory the watcher renamed aside.
// gitDir is the git directory's path.
// The first line names gitDir renamed to one of the entries beside it named for it.
// Each further line names gitDir, or a HEAD directly inside one of those entries, renamed to a name that exists.
// How far the program got before the rename varies, and a remade git directory puts a second name beside the first.
func assertRenamedGitDirectoryLines(t *testing.T, stderr, gitDir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(gitDir))
	if err != nil {
		t.Fatal(err)
	}
	var asides []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(gitDir)+forbiddenSuffix) {
			asides = append(asides, filepath.Join(filepath.Dir(gitDir), entry.Name()))
		}
	}
	if len(asides) == 0 {
		t.Errorf("no entry beside %s is renamed aside from it", gitDir)
	}
	for i, line := range strings.Split(strings.TrimSuffix(stderr, "\n"), "\n") {
		match := gitCheckLinePattern.FindStringSubmatch(line)
		if match == nil {
			t.Errorf("line %d of the start's standard error is %q; want a git check line", i, line)
			continue
		}
		path, aside := match[1], match[2]
		ofGitDir := path == gitDir
		ofHead := filepath.Base(path) == "HEAD" && slices.Contains(asides, filepath.Dir(path))
		if i == 0 && !(ofGitDir && slices.Contains(asides, aside)) {
			t.Errorf("the first line is %q; want %s renamed to one of %q", line, gitDir, asides)
		}
		if _, err := os.Lstat(aside); !(ofGitDir || ofHead) || err != nil {
			t.Errorf("line %d is %q; want %s or a HEAD in one of %q, renamed to a name that exists (%v)",
				i, line, gitDir, asides, err)
		}
	}
}

// releaseFifo opens fifo for writing once its reader has opened it, and closes it, so the reader reads its end.
// It fails t when no reader opens it within confinedDeadline.
func releaseFifo(t testing.TB, fifo string) {
	t.Helper()
	openFifoWriter(t, fifo).Close()
}

// gitCheckLine answers the line of the minimal template's git check for path, renamed aside to aside.
func gitCheckLine(path, aside string) string {
	return "tenter: the git check workdir found " + path + " new or changed since the start; it is renamed to " + aside +
		"; check what it holds before you run git where it leads\n"
}

// openFifoWriter opens fifo for writing once its reader has opened it, and answers the open file.
// It fails t when no reader opens it within confinedDeadline.
func openFifoWriter(t testing.TB, fifo string) *os.File {
	t.Helper()
	deadline := time.Now().Add(confinedDeadline)
	for {
		// A nonblocking open for writing fails with ENXIO while no reader holds the fifo.
		file, err := os.OpenFile(fifo, os.O_WRONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			return file
		}
		if !errors.Is(err, unix.ENXIO) || time.Now().After(deadline) {
			t.Fatalf("open the fifo %s for writing: %v", fifo, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// renamedAside answers the one entry beside path whose name is path's followed by forbiddenSuffix.
// It fails t when there is none, or more than one.
func renamedAside(t *testing.T, path string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var aside []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(path)+forbiddenSuffix) {
			aside = append(aside, filepath.Join(filepath.Dir(path), entry.Name()))
		}
	}
	if len(aside) != 1 {
		t.Fatalf("beside %s lie %q; want one entry renamed aside", path, aside)
	}
	return aside[0]
}

// withoutGitEntries answers content, a template, without its read_only and git_check sections.
// It fails t unless the read_only section is followed by the git_check section and then the env section.
func withoutGitEntries(t *testing.T, content string) string {
	t.Helper()
	start := strings.Index(content, "\nread_only:\n")
	gitCheck := strings.Index(content, "\ngit_check:\n")
	end := strings.Index(content, "\nenv:\n")
	if start < 0 || gitCheck < start || end < gitCheck {
		t.Fatal("the template holds no read_only and git_check sections, in that order, before its env section")
	}
	return content[:start] + content[end:]
}

// newRepository makes a git repository named name under root, holding one commit of the file f, and answers its path.
func newRepository(t *testing.T, root, name string) string {
	t.Helper()
	repository := filepath.Join(root, name)
	hostGit(t, root, "init", "-q", "--initial-branch=main", repository)
	writeTestFile(t, repository, "f", "f\n", 0o600)
	hostGit(t, root, "-C", repository, "add", "f")
	hostGit(t, root, "-C", repository, "commit", "-q", "-m", "f")
	for _, setting := range [][2]string{{"user.name", "a"}, {"user.email", "a@example.com"}} {
		hostGit(t, root, "-C", repository, "config", setting[0], setting[1])
	}
	return repository
}

// hostGit runs git with args outside tenter in the environment hostGitEnvironment answers for root.
// It fails t when git fails.
func hostGit(t testing.TB, root string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Env = hostGitEnvironment(root)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %q: %v: %s", args, err, output)
	}
}

// hostGitEnvironment answers the environment host git runs in for a tree at root.
// git reads neither the caller's nor the system's config, finds no repository above root, and commits as a.
func hostGitEnvironment(root string) []string {
	return slices.Concat(environmentWithoutRepositoryVariables(), []string{
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(root),
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com",
	})
}

// plantAndBlock writes args[2] to the new file args[0] and renames that file to args[1].
// It prints plantWritten between the two, and plant: with the outcome after them.
// After a plant that took, it reads the fifo args[3] until a writer closes it.
// It answers 1 when the plant fails.
func plantAndBlock(args []string) int {
	temp, target, content, fifo := args[0], args[1], args[2], args[3]
	err := os.WriteFile(temp, []byte(content), 0o600)
	if err == nil {
		fmt.Print(plantWritten)
		err = os.Rename(temp, target)
	}
	fmt.Printf("plant: %s\n", outcome(err))
	if err != nil {
		return 1
	}
	file, err := os.Open(fifo)
	if err != nil {
		fmt.Println(outcome(err))
		return 1
	}
	defer file.Close()
	_, _ = io.Copy(io.Discard, file)
	return 0
}

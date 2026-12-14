//go:build linux

// traced_linux_amd64_test.go drives, under ptrace, what a host changes between two system calls of a start.
// No fifo holds a start there.
// The holds read x86-64 registers.

package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
)

// syscallSite names one system call of a start: the nth of number whose path argument is path.
// number is openat, newfstatat or openat2, each of which takes the path as its second argument.
type syscallSite struct {
	number uint64
	path   string
	nth    int
}

// syscallHold runs change at the entry of the first of sites the start reaches once the hold before it has run.
type syscallHold struct {
	sites  []syscallSite
	change func()
}

// traceePath answers the NUL-terminated string at address in the stopped thread tid, or "" when it cannot be read.
func traceePath(tid int, address uint64) string {
	var text []byte
	buffer := make([]byte, 8)
	for len(text) < unix.PathMax {
		if _, err := syscall.PtracePeekData(tid, uintptr(address)+uintptr(len(text)), buffer); err != nil {
			return ""
		}
		if i := bytes.IndexByte(buffer, 0); i >= 0 {
			return string(append(text, buffer[:i]...))
		}
		text = append(text, buffer...)
	}
	return ""
}

// runTraced runs tenter with args under env, tracing every thread and process of the start, and takes holds in turn.
// It answers what the run left and how many holds it reached.
// Its wait takes the end of any child of the test binary, so its caller runs beside no other test.
// It leaves the calling goroutine locked to its thread.
// The thread then ends with the test, and the kernel kills any process it still traces.
func runTraced(t *testing.T, env []string, holds []syscallHold, args ...string) (tenterResult, int) {
	t.Helper()
	runtime.LockOSThread()
	out := t.TempDir()
	stdout, err := os.Create(out + "/out")
	mustSucceed(t, err)
	defer stdout.Close()
	stderr, err := os.Create(out + "/err")
	mustSucceed(t, err)
	defer stderr.Close()
	command := exec.Command(testBinary(t), args...)
	command.Env = append(env[:len(env):len(env)], childEnv+"=1")
	command.Stdout, command.Stderr = stdout, stderr
	command.SysProcAttr = &syscall.SysProcAttr{Ptrace: true}
	mustSucceed(t, command.Start())
	defer func() { _ = command.Process.Release() }()
	leader := command.Process.Pid
	watchdog := time.AfterFunc(confinedDeadline, func() { _ = syscall.Kill(leader, syscall.SIGKILL) })
	defer watchdog.Stop()
	var status syscall.WaitStatus
	_, err = syscall.Wait4(leader, &status, 0, nil)
	mustSucceed(t, err)
	mustSucceed(t, syscall.PtraceSetOptions(leader, syscall.PTRACE_O_TRACECLONE|syscall.PTRACE_O_TRACEFORK|
		syscall.PTRACE_O_TRACEVFORK|syscall.PTRACE_O_TRACESYSGOOD|unix.PTRACE_O_EXITKILL))
	mustSucceed(t, syscall.PtraceSyscall(leader, 0))
	reached := 0
	seen := map[syscallSite]int{}
	for {
		tid, err := syscall.Wait4(-1, &status, syscall.WALL, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		mustSucceed(t, err)
		if status.Exited() || status.Signaled() {
			if tid == leader {
				break
			}
			continue
		}
		deliver := 0
		switch stopped := status.StopSignal(); stopped {
		case syscall.SIGTRAP | 0x80:
			var registers syscall.PtraceRegs
			// A stop at a system call's entry holds ENOSYS as the result.
			if syscall.PtraceGetRegs(tid, &registers) != nil || int64(registers.Rax) != -int64(syscall.ENOSYS) ||
				reached == len(holds) {
				break
			}
			for _, site := range holds[reached].sites {
				if registers.Orig_rax != site.number || traceePath(tid, registers.Rsi) != site.path {
					continue
				}
				if seen[site]++; seen[site] == site.nth {
					holds[reached].change()
					reached++
					clear(seen)
					break
				}
			}
		case syscall.SIGTRAP, syscall.SIGSTOP:
		default:
			deliver = int(stopped)
		}
		// A thread that has ended meanwhile takes no request.
		_ = syscall.PtraceSyscall(tid, deliver)
	}
	outText, err := os.ReadFile(out + "/out")
	mustSucceed(t, err)
	errText, err := os.ReadFile(out + "/err")
	mustSucceed(t, err)
	return tenterResult{stdout: string(outText), stderr: string(errText), status: status.ExitStatus()}, reached
}

// linkInPlaceOf answers a change that renames path aside and puts a link to target in its place.
func linkInPlaceOf(t *testing.T, path, target string) func() {
	return func() {
		mustSucceed(t, os.Rename(path, path+".orig"))
		mustSucceed(t, os.Symlink(target, path))
	}
}

// putBack answers a change that undoes linkInPlaceOf on path.
func putBack(t *testing.T, path string) func() {
	return func() {
		mustSucceed(t, os.Remove(path))
		mustSucceed(t, os.Rename(path+".orig", path))
	}
}

// directoryInPlaceOf answers a change that renames path aside and puts the directory decoy in its place.
func directoryInPlaceOf(t *testing.T, path, decoy string) func() {
	return func() {
		mustSucceed(t, os.Rename(path, path+".orig"))
		mustSucceed(t, os.Rename(decoy, path))
	}
}

// putDirectoryBack answers a change that undoes directoryInPlaceOf on path.
func putDirectoryBack(t *testing.T, path, decoy string) func() {
	return func() {
		mustSucceed(t, os.Rename(path, decoy))
		mustSucceed(t, os.Rename(path+".orig", path))
	}
}

// injectedWithoutLandlock is the line of a start whose report has the landlock layer injected as missing.
func injectedWithoutLandlock() string {
	return "tenter: not enforced: landlock (injected; once every process of this start has ended, remove " +
		approvalStoreForTests + " and approve each config directory again)\n"
}

// The traced tests run beside no other test, since runTraced's wait takes any child of the test binary.

func TestADirectorySwappedBetweenTheLookupsOfAnExceptGrantNeverGivesTheExceptedFile(t *testing.T) {
	requireRestriction(t)
	t.Run("WhileTheExceptedFilesAreRead", func(t *testing.T) {
		tree, outside := shortTempDir(t), shortTempDir(t)
		state := tree + "/p/state"
		makeDirectories(t, state, outside+"/state")
		secret := writeTestFile(t, state, "k", "secret\n", 0o600)
		mustSucceed(t, os.Link(secret, state+"/h"))
		writeTestFile(t, outside+"/state", "k", "outside\n", 0o600)
		config := operationsConfig(t, exceptGrant("g", state, "read, write", "k"), "")
		// Each hold names the open of the directory and a read of the excepted file, whichever the start reaches first.
		holds := []syscallHold{
			{[]syscallSite{{unix.SYS_OPENAT, state + "/", 1}, {unix.SYS_NEWFSTATAT, state + "/k", 1}},
				linkInPlaceOf(t, tree+"/p", outside)},
			{[]syscallSite{{unix.SYS_OPENAT, state + "/", 1}, {unix.SYS_NEWFSTATAT, "k", 1}}, putBack(t, tree+"/p")},
		}

		got, reached := runTraced(t, withConfigDir(os.Environ(), config), holds, "run", "--", testBinary(t),
			operationsProbe, "cat", state+"/h", "write", state+"/h", "chmod", state+"/h")

		want := tenterResult{stdout: "cat h: EACCES \"\"\nwrite h: EROFS\nchmod h: EROFS\n"}
		if got != want || reached != len(holds) {
			t.Errorf("the start left %+v after %d holds; want %+v after %d", got, reached, want, len(holds))
		}
		checkFileContent(t, secret, "secret\n")
	})
	t.Run("WhileTheDirectoryIsListed", func(t *testing.T) {
		tree, outside := shortTempDir(t), shortTempDir(t)
		state := tree + "/p/state"
		makeDirectories(t, state+"/x", outside+"/state/x")
		secret := writeTestFile(t, state+"/x", "secret", "secret\n", 0o600)
		mustSucceed(t, os.Link(secret, state+"/h"))
		mustSucceed(t, os.Link(secret, state+"/k"))
		writeTestFile(t, outside+"/state", "h", "outside\n", 0o600)
		config := operationsConfig(t, exceptGrant("g", state, "read, write", "x, k"), "")
		holds := []syscallHold{
			{[]syscallSite{{unix.SYS_OPENAT, state + "/", 1}}, linkInPlaceOf(t, tree+"/p", outside)},
			{[]syscallSite{{unix.SYS_NEWFSTATAT, state + "/h", 1}}, putBack(t, tree+"/p")},
		}

		got, reached := runTraced(t, withConfigDir(os.Environ(), config), holds, "run", "--", testBinary(t),
			operationsProbe, "cat", state+"/h", "write", state+"/h", "chmod", state+"/h")

		want := tenterResult{stdout: "cat h: EACCES \"\"\nwrite h: EROFS\nchmod h: EROFS\n"}
		if got != want || reached != len(holds) {
			t.Errorf("the start left %+v after %d holds; want %+v after %d", got, reached, want, len(holds))
		}
		checkFileContent(t, secret, "secret\n")
	})
	// Each step of the resolution meets a link above the excepted files, left in place or gone again at the next step.
	points := []string{"open", "exceptedK", "exceptedX", "listing", "childH", "childO", "after"}
	// A step reads a name in the directory's handle or by its whole path, and each point names both.
	sitesOf := func(point, state string) []syscallSite {
		read := func(name string) []syscallSite {
			return []syscallSite{{unix.SYS_NEWFSTATAT, name, 1}, {unix.SYS_NEWFSTATAT, state + "/" + name, 1}}
		}
		return map[string][]syscallSite{
			"open":      {{unix.SYS_OPENAT, state + "/", 1}},
			"exceptedK": read("k"),
			"exceptedX": read("x"),
			"listing":   {{unix.SYS_OPENAT, ".", 1}},
			"childH":    read("h"),
			"childO":    read("o"),
			"after":     {{unix.SYS_NEWFSTATAT, state + "/o", 1}},
		}[point]
	}
	for i, point := range points[:len(points)-1] {
		for _, target := range []string{"/g/p/state", "/g/p", "/g"} {
			for _, restore := range []bool{false, true} {
				for _, missing := range []string{"", approval.LayerLandlock} {
					name := point + strings.ReplaceAll(target, "/", "_")
					if restore {
						name += "/putBack"
					}
					if missing != "" {
						name += "/withoutLandlock"
					}
					t.Run(name, func(t *testing.T) {
						tree, outside := shortTempDir(t), shortTempDir(t)
						state := tree + "/g/p/state"
						makeDirectories(t, state+"/x", outside+"/g/p/state/x")
						secret := writeTestFile(t, state, "k", "secret\n", 0o600)
						secretInDirectory := writeTestFile(t, state+"/x", "secret", "secret\n", 0o600)
						mustSucceed(t, os.Link(secret, state+"/h"))
						writeTestFile(t, state, "o", "ordinary\n", 0o600)
						for _, name := range []string{"k", "h", "o", "x/secret"} {
							writeTestFile(t, outside+"/g/p/state", name, "decoy\n", 0o600)
						}
						env := withConfigDir(os.Environ(),
							operationsConfig(t, exceptGrant("g", state, "read, write", "k, x"), ""))
						if missing != "" {
							env = append(env, reportEnv+"="+missing)
						}
						holds := []syscallHold{{sitesOf(point, state), linkInPlaceOf(t, tree+target, outside+target)}}
						if restore {
							holds = append(holds, syscallHold{sitesOf(points[i+1], state), putBack(t, tree+target)})
						}

						got, reached := runTraced(t, env, holds, "run", "--", testBinary(t), operationsProbe,
							"cat", state+"/h", "write", state+"/h", "chmod", state+"/h",
							"cat", state+"/x/secret", "write", state+"/x/secret", "chmod", state+"/x/secret")

						if reached != len(holds) {
							t.Errorf("the start reached %d holds; want %d: %+v", reached, len(holds), got)
						}
						for _, path := range []string{secret, secretInDirectory} {
							// A link left in place hides the real files from their paths.
							if !restore {
								path = tree + target + ".orig" + strings.TrimPrefix(path, tree+target)
							}
							info, err := os.Stat(path)
							mustSucceed(t, err)
							checkFileContent(t, path, "secret\n")
							if info.Mode().Perm() != 0o600 {
								t.Errorf("an excepted file has the mode %v after %+v", info.Mode(), got)
							}
						}
						// Without Landlock the program reads every file its user does.
						if missing == "" && strings.Contains(got.stdout, `"secret`) {
							t.Errorf("an excepted file was read: %+v", got)
						}
					})
				}
			}
		}
	}
}

func TestAPatternsReadOnlyMatchStaysReadOnlyWhenItsDirectoryIsSwappedAroundTheExpansion(t *testing.T) {
	requireRestriction(t)
	for _, row := range []struct {
		name string
		// swap is "link" or "directory" for what takes the pattern's directory's place while it is expanded.
		swap    string
		missing string
		// unprotected is set for the control without the entry.
		unprotected bool
	}{
		{name: "NothingSwapped"},
		{name: "WithoutTheEntry", unprotected: true},
		{name: "ALinkPutBack", swap: "link"},
		{name: "ALinkPutBackUnderSkip", swap: "link", missing: "skip"},
		{name: "ADirectoryPutBack", swap: "directory"},
	} {
		t.Run(row.name, func(t *testing.T) {
			tree := shortTempDir(t)
			dir, outside := tree+"/g/p", tree+"/decoyp"
			makeDirectories(t, dir, outside)
			writeTestFile(t, dir, "a.conf", "host\n", 0o600)
			writeTestFile(t, outside, "a.conf", "decoy\n", 0o600)
			readOnly := readOnlyEntry("e", dir+"/*.conf", row.missing)
			want := tenterResult{stdout: "write a.conf: EROFS\n"}
			if row.unprotected {
				readOnly, want = "", tenterResult{stdout: "write a.conf: done\n"}
			}
			config := operationsConfig(t, pathGrant("g", tree+"/g", "read, write"), readOnly)
			change, back := func() {}, func() {}
			switch row.swap {
			case "link":
				change, back = linkInPlaceOf(t, dir, outside), putBack(t, dir)
			case "directory":
				change, back = directoryInPlaceOf(t, dir, outside), putDirectoryBack(t, dir, outside)
			}
			var holds []syscallHold
			if row.swap != "" {
				holds = []syscallHold{
					{[]syscallSite{{unix.SYS_OPENAT, dir + "/", 1}}, change},
					{[]syscallSite{{unix.SYS_NEWFSTATAT, dir, 1}}, back},
				}
			}

			got, reached := runTraced(t, withConfigDir(os.Environ(), config), holds,
				"run", "--", testBinary(t), operationsProbe, "write", dir+"/a.conf")

			if got != want || reached != len(holds) {
				t.Errorf("the start left %+v after %d holds; want %+v after %d", got, reached, want, len(holds))
			}
		})
	}
}

func TestADirectoryMadeAFifoWhileItIsReadStallsNoStart(t *testing.T) {
	requireRestriction(t)
	// TREE stands for the tree and STATE for its directory state, which holds o.
	for _, row := range []struct {
		name            string
		grant, readOnly string
		want            tenterResult
	}{
		{"AnExceptGrantsListing", exceptGrant("g", "STATE", "read, write", "k"), "", tenterResult{
			stderr: "tenter: the grant g sets except on STATE, which tenter cannot list: " +
				"open STATE/: not a directory\n",
			status: exitRefused,
		}},
		{"APatternGrantsExpansion", pathGrant("g", "STATE/*", "read"), "",
			tenterResult{stdout: "cat o: ENOTDIR \"\"\n"}},
		{"APatternReadOnlyPathsExpansion", pathGrant("g", "TREE", "read"), readOnlyEntry("e", "STATE/*", ""), tenterResult{
			stderr: "tenter: the read-only path e names STATE/*, which matches no existing path; " +
				"set missing: skip on the entry to start without it\n",
			status: exitRefused,
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			tree := shortTempDir(t)
			state := tree + "/state"
			makeDirectories(t, state)
			writeTestFile(t, state, "o", "ordinary\n", 0o600)
			replacer := strings.NewReplacer("STATE", state, "TREE", tree)
			config := operationsConfig(t, replacer.Replace(row.grant), replacer.Replace(row.readOnly))
			holds := []syscallHold{{
				[]syscallSite{{unix.SYS_OPENAT, state, 1}, {unix.SYS_OPENAT, state + "/", 1}},
				func() {
					mustSucceed(t, os.Rename(state, state+".orig"))
					mustSucceed(t, unix.Mkfifo(state, 0o600))
				},
			}}

			// A start that waits on the fifo is killed at runTraced's deadline.
			got, reached := runTraced(t, withConfigDir(os.Environ(), config), holds, "run", "--", testBinary(t),
				operationsProbe, "cat", state+"/o")

			want := row.want
			want.stderr = replacer.Replace(want.stderr)
			if got != want || reached != len(holds) {
				t.Errorf("the start left %+v after %d holds; want %+v after %d", got, reached, want, len(holds))
			}
		})
	}
}

func TestADirectorySwappedWhileTheMountsAreMadeLeavesNothingWritable(t *testing.T) {
	requireRestriction(t)
	for _, row := range []struct {
		name string
		// swapped is the directory under the tree that another takes the place of after the clones.
		// putBack is set where it returns before the child checks the watched directories.
		swapped string
		putBack bool
		// atOwnOpen swaps swapped at its own first open, the clone's, rather than at the second open of parent beneath it.
		atOwnOpen bool
		missing   string
		// standing is set for a config directory below the grant, approved as standing, which the program writes into.
		standing    bool
		unprotected bool
	}{
		{name: "NothingSwapped"},
		{name: "NothingSwappedOverAStandingConfig", standing: true},
		{name: "WithoutTheEntry", unprotected: true},
		{name: "TheGrantSwapped", swapped: "w/g"},
		// With no competing read-only entry over the file, a write that reaches the clone succeeds.
		// Only the clone's own identity check, not a masking read-only mount, can refuse this one.
		{name: "TheGrantSwappedAtItsOwnOpenBeforeItsClone", swapped: "w/g", atOwnOpen: true, unprotected: true},
		{name: "TheGrantSwappedWithoutLandlock", swapped: "w/g", missing: approval.LayerLandlock},
		{name: "TheGrantSwappedAndPutBack", swapped: "w/g", putBack: true},
		{name: "TheGrantSwappedAndPutBackWithoutLandlock", swapped: "w/g", putBack: true, missing: approval.LayerLandlock},
		{name: "ADirectoryAboveTheGrantSwappedAndPutBack", swapped: "w", putBack: true},
		{name: "ADirectoryAboveTheGrantSwappedAndPutBackWithoutLandlock", swapped: "w", putBack: true,
			missing: approval.LayerLandlock},
		{name: "TheGrantOverAStandingConfigSwappedAndPutBack", swapped: "w/g", putBack: true, standing: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			tree := shortTempDir(t)
			granted := tree + "/w/g"
			parent := granted + "/p"
			target, operation := parent+"/file", "write"
			if row.standing {
				target, operation = parent+"/_tenter/planted", "create"
			}
			swapped, decoy := tree+"/"+row.swapped, tree+"/decoy"
			makeDirectories(t, filepath.Dir(target))
			if !row.standing {
				writeTestFile(t, parent, "file", "host\n", 0o600)
			}
			if row.swapped != "" {
				copied := decoy + strings.TrimPrefix(filepath.Dir(target), swapped)
				makeDirectories(t, copied)
				if !row.standing {
					writeTestFile(t, copied, "file", "decoy\n", 0o600)
				}
			}
			grant := pathGrant("g", granted, "read, write")
			var config string
			var env []string
			if row.standing {
				config = parent + "/_tenter"
				store := shortTempDir(t) + "/approved"
				makeDirectories(t, store)
				writeTestFile(t, config, "grants.yaml", operationsBody(t, grant, ""), 0o600)
				approveConfigDir(t, store, config, "", everyLayerMissing())
				makeApprovalStanding(t, store, config)
				env = append(withConfigDir(os.Environ(), config), approvalStoreEnv+"="+store)
			} else {
				readOnly := readOnlyEntry("e", target, "")
				if row.unprotected {
					readOnly = ""
				}
				env = withConfigDir(os.Environ(), operationsConfig(t, grant, readOnly))
			}
			var want tenterResult
			if row.missing != "" {
				env = append(env, reportEnv+"="+row.missing)
				want.stderr = injectedWithoutLandlock()
			}
			// The second open of the mounted path's directory follows the clones: the first is the watch's.
			// The grant's own first open is the clone's own, before any mount is made.
			site := syscallSite{unix.SYS_OPENAT2, parent, 2}
			if row.atOwnOpen {
				site = syscallSite{unix.SYS_OPENAT2, granted, 1}
			}
			change, reached := func() {}, 1
			switch {
			case row.atOwnOpen:
				// cloneTreeAt's identity check catches the swap, so the clone is passed over.
				// The grant's tree then stays on the read-only root, so the write fails with EROFS.
				// An unchecked clone of the decoy would have let the write through instead.
				change = directoryInPlaceOf(t, swapped, decoy)
				want.stdout = operation + " " + filepath.Base(target) + ": EROFS\n"
			case row.swapped != "":
				change = directoryInPlaceOf(t, swapped, decoy)
				want.status = exitRefused
				want.stderr += "tenter: a process outside the start replaced the directory " + parent +
					" while the start was being prepared, so the program is not started; start again\n"
			case row.unprotected:
				want.stdout, reached = "write file: done\n", 0
			default:
				want.stdout = operation + " " + filepath.Base(target) + ": EROFS\n"
			}
			holds := []syscallHold{{[]syscallSite{site}, change}}
			if row.putBack {
				// The next open of the grant's directory is the child's check of the watched directories.
				holds = append(holds, syscallHold{[]syscallSite{{unix.SYS_OPENAT2, granted, 1}},
					putDirectoryBack(t, swapped, decoy)})
			}

			got, held := runTraced(t, env, holds, "run", "--", testBinary(t), operationsProbe, operation, target)

			if got != want || held != reached {
				t.Errorf("the start left %+v after %d holds; want %+v after %d", got, held, want, reached)
			}
		})
	}
}

func TestAReadOnlyFilesTypeChangedWhileAStartPreparesLeavesNoFileWritable(t *testing.T) {
	requireRestriction(t)
	type fixture struct {
		tree, parent, file, outside string
	}
	// asADirectory puts a directory where the file is, and asAFile puts the file back.
	asADirectory := func(t *testing.T, f fixture) {
		mustSucceed(t, os.Rename(f.file, f.file+".orig"))
		makeDirectories(t, f.file)
	}
	asAFile := func(t *testing.T, f fixture) {
		mustSucceed(t, os.Remove(f.file))
		mustSucceed(t, os.Rename(f.file+".orig", f.file))
	}
	withTheParentReplaced := func(t *testing.T, f fixture) {
		mustSucceed(t, os.Rename(f.parent, f.parent+".orig"))
		makeDirectories(t, f.file)
	}
	withTheParentBack := func(t *testing.T, f fixture) {
		mustSucceed(t, os.RemoveAll(f.parent))
		mustSucceed(t, os.Rename(f.parent+".orig", f.parent))
	}
	const skippedIsNowAFile = "tenter: the read-only path e FILE became a regular file after type: file skipped it, " +
		"so the program is not started; start again\n"
	type row struct {
		name string
		// pattern is set for an entry whose path is a pattern matching the file.
		pattern bool
		missing string
		// atTheTypeRead changes the tree at the open that reads the type, and beforeTheClones once resolution is over.
		atTheTypeRead, beforeTheClones func(t *testing.T, f fixture)
		want                           tenterResult
	}
	rows := []row{
		{name: "NothingChanged", want: tenterResult{stdout: "write file: EROFS\n"}},
		{name: "ADirectoryLeftInPlace", atTheTypeRead: asADirectory,
			want: tenterResult{stdout: "write file: EISDIR\n"}},
		{name: "TheSkippedPathRemoved", atTheTypeRead: asADirectory,
			beforeTheClones: func(t *testing.T, f fixture) { mustSucceed(t, os.Remove(f.file)) },
			want:            tenterResult{stdout: "write file: ENOENT\n"}},
		{name: "ALinkPutWhereTheSkippedPathWas", atTheTypeRead: asADirectory,
			beforeTheClones: func(t *testing.T, f fixture) {
				mustSucceed(t, os.Remove(f.file))
				mustSucceed(t, os.Symlink(f.outside, f.file))
			},
			want: tenterResult{stderr: "tenter: the read-only path e FILE changed while the start was being prepared: " +
				"too many levels of symbolic links; start again\n", status: exitRefused}},
	}
	for _, missing := range []string{"", "skip", "forbid"} {
		rows = append(rows,
			row{name: "TheFileADirectoryForTheRead" + missing, missing: missing, atTheTypeRead: asADirectory,
				beforeTheClones: asAFile, want: tenterResult{stderr: skippedIsNowAFile, status: exitRefused}},
			row{name: "TheParentReplacedForTheRead" + missing, missing: missing, atTheTypeRead: withTheParentReplaced,
				beforeTheClones: withTheParentBack, want: tenterResult{stderr: skippedIsNowAFile, status: exitRefused}})
	}
	rows = append(rows, row{name: "APatternsMatchADirectoryForTheRead", pattern: true, atTheTypeRead: asADirectory,
		beforeTheClones: asAFile, want: tenterResult{stderr: skippedIsNowAFile, status: exitRefused}})
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			tree := shortTempDir(t)
			f := fixture{tree: tree, parent: tree + "/g/p", file: tree + "/g/p/file"}
			makeDirectories(t, f.parent)
			writeTestFile(t, f.parent, "file", "host\n", 0o600)
			f.outside = writeTestFile(t, tree, "outside", "outside\n", 0o600)
			path := f.file
			if row.pattern {
				path = f.parent + "/fil*"
			}
			env := withConfigDir(os.Environ(), operationsConfig(t, pathGrant("g", tree+"/g", "read, write"),
				readOnlyEntry("e", path, row.missing)+"    type: file\n"))
			var holds []syscallHold
			if row.atTheTypeRead != nil {
				// The open is the type's read; the walk before it reads with newfstatat.
				holds = append(holds, syscallHold{[]syscallSite{{unix.SYS_OPENAT2, f.file, 1}},
					func() { row.atTheTypeRead(t, f) }})
			}
			if row.beforeTheClones != nil {
				// The grant's path is read again once resolution is over, before the clones.
				holds = append(holds, syscallHold{[]syscallSite{{unix.SYS_NEWFSTATAT, tree + "/g", 1}},
					func() { row.beforeTheClones(t, f) }})
			}

			got, reached := runTraced(t, env, holds, "run", "--", testBinary(t), operationsProbe, "write", f.file)

			want := row.want
			want.stderr = strings.ReplaceAll(want.stderr, "FILE", f.file)
			if got != want || reached != len(holds) {
				t.Errorf("the start left %+v after %d holds; want %+v after %d", got, reached, want, len(holds))
			}
			if want.stderr == strings.ReplaceAll(skippedIsNowAFile, "FILE", f.file) {
				// The way forward the line gives.
				again := runTenterChild(t, env, "run", "--", testBinary(t), operationsProbe, "write", f.file)
				if want := (tenterResult{stdout: "write file: EROFS\n"}); again != want {
					t.Errorf("the next start left %+v; want %+v", again, want)
				}
			}
		})
	}
	t.Run("ALinkAboveItWhileItsTypeIsRead", func(t *testing.T) {
		tree, outside := shortTempDir(t), shortTempDir(t)
		file := tree + "/g/p/file"
		makeDirectories(t, tree+"/g/p", outside+"/file")
		writeTestFile(t, tree+"/g/p", "file", "host\n", 0o600)
		config := operationsConfig(t, pathGrant("g", tree+"/g", "read, write"),
			readOnlyEntry("e", file, "")+"    type: file\n")
		// The link stands from the type's read, the walk's own read of the file being the first, to a later read.
		holds := []syscallHold{
			{[]syscallSite{{unix.SYS_OPENAT2, file, 1}, {unix.SYS_NEWFSTATAT, file, 2}},
				linkInPlaceOf(t, tree+"/g/p", outside)},
			{[]syscallSite{{unix.SYS_NEWFSTATAT, tree + "/g", 1}}, putBack(t, tree+"/g/p")},
		}

		got, reached := runTraced(t, withConfigDir(os.Environ(), config), holds,
			"run", "--", testBinary(t), operationsProbe, "write", file)

		want := tenterResult{
			stderr: "tenter: the read-only path e " + file + " changed while it was resolved: " +
				"too many levels of symbolic links; start again\n",
			status: exitRefused,
		}
		// The refusal ends the start before the second hold.
		if got != want || reached != 1 {
			t.Errorf("the start left %+v after %d holds; want %+v after 1", got, reached, want)
		}
	})
}

func TestARefusalAfterTheReadOnlyPathsResolvedRenamesAForbiddenNameAside(t *testing.T) {
	requireRestriction(t)
	type fixture struct {
		tree, config           string
		grants, readOnly, body string
		env, program           []string
		// atTheHold runs as the forbidden name is made, and afterTheConfigMade once the config directory is written.
		atTheHold, afterTheConfigMade func()
	}
	gitTrees := func(path string) string { return "git_check:\n  work:\n    path: " + path + "\n" }
	ownStore := func(t *testing.T, f *fixture, store string) {
		makeDirectories(t, store)
		f.env = append(f.env, approvalStoreEnv+"="+store)
	}
	approvedStore := func(t *testing.T, f *fixture) string {
		store := shortTempDir(t) + "/approved"
		ownStore(t, f, store)
		approveConfigDir(t, store, f.config, "", everyLayerMissing())
		return store
	}
	proxyBody := func(t *testing.T, f *fixture, events, route string) string {
		return systemGrants + pathGrant("probe", testBinary(t), "exec") + f.grants +
			proxyPolicySections("deny", events, "PATH", "GOCOVERDIR") + route + "read_only:\n" + f.readOnly
	}
	for _, row := range []struct {
		name  string
		setup func(t *testing.T, f *fixture)
		// refusal is a part of the line of the refusal the row is to reach.
		refusal string
		status  int
	}{
		{"TheEventsFileUnderAWriteGrant", func(t *testing.T, f *fixture) {
			f.body = proxyBody(t, f, f.tree+"/work/events.jsonl", "")
		}, "events.jsonl", exitRefused},
		{"AGitCheckTreeMissing", func(t *testing.T, f *fixture) {
			f.body = operationsBody(t, f.grants, f.readOnly) + gitTrees(f.tree+"/absent")
		}, "/absent", exitRefused},
		{"ACgroupGrant", func(t *testing.T, f *fixture) {
			makeDirectories(t, f.tree+"/repo")
			f.body = operationsBody(t, f.grants+pathGrant("cg", "/sys/fs/cgroup", "read, write"), f.readOnly) +
				gitTrees(f.tree+"/repo")
		}, "/sys/fs/cgroup", exitRefused},
		{"ARegistrationDirectoryOfAnotherMode", func(t *testing.T, f *fixture) {
			makeDirectories(t, f.tree+"/repo", f.tree+"/registrations")
			mustSucceed(t, os.Chmod(f.tree+"/registrations", 0o755))
			f.env = append(f.env, registrationDirectoryEnv+"="+f.tree+"/registrations")
			f.body = operationsBody(t, f.grants, f.readOnly) + gitTrees(f.tree+"/repo")
		}, "registrations", exitRefused},
		{"AGrantOverTheApprovalStore", func(t *testing.T, f *fixture) {
			f.afterTheConfigMade = func() {
				ownStore(t, f, f.tree+"/work/approved")
				approveConfigDir(t, f.tree+"/work/approved", f.config, "", everyLayerMissing())
			}
		}, "approval store", exitRefused},
		{"AStandingEntryThatCannotBeRead", func(t *testing.T, f *fixture) {
			f.afterTheConfigMade = func() {
				store := approvedStore(t, f)
				other := shortTempDir(t)
				writeTestFile(t, other, "x", "x", 0o600)
				approveConfigDir(t, store, other, "", everyLayerMissing())
				mustSucceed(t, filepath.WalkDir(store, func(path string, entry fs.DirEntry, err error) error {
					if err != nil || !entry.Type().IsRegular() {
						return err
					}
					content, err := os.ReadFile(path)
					if err != nil || !bytes.Contains(content, []byte(other)) {
						return err
					}
					return os.WriteFile(path, []byte("{not json"), 0o600)
				}))
			}
		}, "approv", exitRefused},
		{"AStandingDirectoryUnderAWriteGrant", func(t *testing.T, f *fixture) {
			f.afterTheConfigMade = func() {
				store := approvedStore(t, f)
				standing := f.tree + "/work/standing"
				makeDirectories(t, standing)
				writeTestFile(t, standing, "grants.yaml", "x", 0o600)
				approveConfigDir(t, store, standing, "", everyLayerMissing())
				makeApprovalStanding(t, store, standing)
			}
		}, "/work/standing", exitRefused},
		{"AGrantOnAPseudoTerminal", func(t *testing.T, f *fixture) {
			f.body = operationsBody(t, f.grants+pathGrant("pts", "/dev/pts/0", "read"), f.readOnly)
		}, "/dev/pts/0", exitRefused},
		{"AnEmptyCredential", func(t *testing.T, f *fixture) {
			credential := writeTestFile(t, f.tree, "credential", "", 0o600)
			f.body = proxyBody(t, f, f.tree+"/events.jsonl",
				"    trusted:\n      held:\n        upstream: example.invalid\n        allow: [\"GET /x\"]\n"+
					"        credential: {header: Authorization, file: "+credential+"}\n")
		}, "credential", exitRefused},
		{"AGrantOnAProcessEntryOfAPrivateProc", func(t *testing.T, f *fixture) {
			f.body = operationsBody(t, f.grants+pathGrant("self", "/proc/self/status", "read"), f.readOnly)
		}, "private /proc", exitRefused},
		{"AStandingChangeThatCannotBeLogged", func(t *testing.T, f *fixture) {
			f.afterTheConfigMade = func() {
				store := approvedStore(t, f)
				makeApprovalStanding(t, store, f.config)
				writeTestFile(t, f.config, "note", "changed", 0o600)
				makeDirectories(t, filepath.Dir(store)+"/standing-changes.jsonl")
			}
		}, "standing-changes.jsonl", exitRefused},
		{"AProgramNotFound", func(_ *testing.T, f *fixture) {
			f.program = []string{"/nonexistent-program"}
		}, "/nonexistent-program", 127},
		{"AGrantedPathGoneBeforeTheClones", func(t *testing.T, f *fixture) {
			makeDirectories(t, f.tree+"/victim")
			f.grants += pathGrant("victim", f.tree+"/victim", "read, write")
			f.atTheHold = func() { mustSucceed(t, os.Remove(f.tree+"/victim")) }
		}, "find the type of", exitRefused},
		{"AGitSnapshot", func(t *testing.T, f *fixture) {
			repository := f.tree + "/repo/r"
			makeCommittedRepository(t, repository)
			runGit(t, repository, "update-index", "--split-index")
			f.body = operationsBody(t, f.grants, f.readOnly) + gitTrees(f.tree+"/repo")
		}, "split-index extension", exitRefused},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := &fixture{tree: shortTempDir(t)}
			makeDirectories(t, f.tree+"/work", f.tree+"/o")
			element := f.tree + "/o/no"
			f.grants = pathGrant("work", f.tree+"/work", "read, write") + pathGrant("o", f.tree+"/o", "read, write")
			f.readOnly = readOnlyEntry("ab", element, "forbid")
			f.env = os.Environ()
			f.program = []string{testBinary(t), operationsProbe, "ready"}
			row.setup(t, f)
			if f.body == "" {
				f.body = operationsBody(t, f.grants, f.readOnly)
			}
			f.config = writeConfigDir(t, f.body)
			if f.afterTheConfigMade != nil {
				f.afterTheConfigMade()
			}
			// The config directory's own entry resolves after the forbidding one, so the name is made within the plan.
			holds := []syscallHold{
				{[]syscallSite{{unix.SYS_NEWFSTATAT, element, 1}}, func() {}},
				{[]syscallSite{{unix.SYS_NEWFSTATAT, f.config, 1}}, func() {
					writeTestFile(t, f.tree+"/o", "no", "planted\n", 0o600)
					if f.atTheHold != nil {
						f.atTheHold()
					}
				}},
			}

			got, reached := runTraced(t, withConfigDir(f.env, f.config), holds,
				append([]string{"run", "--"}, f.program...)...)

			renamed := "tenter: " + element + " appeared during the start, where missing: forbid on ab keeps it from " +
				"appearing; it is renamed to " + renamedAside(t, element) + "; check what it holds before you run git " +
				"where it leads\n"
			if got.status != row.status || got.stdout != "" || reached != len(holds) ||
				!strings.Contains(got.stderr, renamed) ||
				!strings.Contains(strings.Replace(got.stderr, renamed, "", 1), row.refusal) {
				t.Errorf("the start left %+v after %d holds; want the status %d, the line %q and a refusal holding %q",
					got, reached, row.status, renamed, row.refusal)
			}
		})
	}
}

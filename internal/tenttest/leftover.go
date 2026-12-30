// leftover.go ends the tents, camp daemons and door processes that a test run leaves, even when the run is killed.
// A process of its own does that, in a session of its own, so that what ends the run does not end it too.

package tenttest

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// enderWord is the first argument that makes a test binary end what a test run leaves.
const enderWord = "end-leftovers"

// machines is where the folder Machine of each project is told, one on each line. It is nil outside a test run.
var machines *os.File

// runTests runs the tests, and returns their exit code when no tent, camp daemon or door process of theirs is left.
func runTests(m *testing.M) int {
	own, err := os.Executable()
	if err != nil {
		panic(err)
	}
	told, tell, err := os.Pipe()
	if err != nil {
		panic(err)
	}
	ender := exec.Command(own, enderWord)
	ender.Dir = "/"
	ender.Env = []string{}
	ender.Stdin = told
	ender.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := ender.Start(); err != nil {
		panic(err)
	}
	told.Close()
	machines = tell
	code := m.Run()
	tell.Close()
	if err := ender.Wait(); err != nil {
		panic(err)
	}
	return code
}

// endLeftovers waits until the test run that tells the folders Machine in told has ended.
// It then kills every tenter, tent maker, camp daemon, door process and proxy that works for one of them.
// It returns when none is left.
func endLeftovers(told io.Reader) {
	const pause = 10 * time.Millisecond
	var folders []string
	for lines := bufio.NewScanner(told); lines.Scan(); {
		folders = append(folders, lines.Text())
	}
	// One that is killed can have started another just before.
	for killWorkers(folders) {
		time.Sleep(pause)
	}
}

// killWorkers kills every process that works for one of folders, and reports whether there was one.
func killWorkers(folders []string) (wasAny bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		panic(err)
	}
	for _, entry := range entries {
		number, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// The process is held before it is looked at, so another one that gets its number is never hit.
		held, err := unix.PidfdOpen(number, 0)
		if err != nil {
			continue
		}
		content, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err == nil && slices.Contains(folders, workplace(strings.Split(strings.TrimSuffix(string(content), "\x00"), "\x00"))) {
			wasAny = true
			// This fails only when the process has ended.
			_ = unix.PidfdSendSignal(held, unix.SIGKILL, nil, 0)
		}
		unix.Close(held)
	}
	return wasAny
}

// workplace returns the folder Machine that a process with the arguments given works for.
// Such a process does a command of tenter, makes a tent, or is a camp daemon, a door process or a proxy.
// It returns nothing for any other process, also for one that renews a login, which ends by itself in time.
func workplace(arguments []string) string {
	// The proxy has as many arguments as its daemon, and the camp's folder in the same place.
	const ofDaemon, ofRustProgram = 4, 3
	if len(arguments) == ofRustProgram && arguments[1] == "make" {
		// The path of the list follows, which lies in the runtime folder.
		machine, _, _ := strings.Cut(arguments[2], "/run/tenter/")
		return machine
	}
	if len(arguments) >= ofDaemon && arguments[1] == machineWord {
		return arguments[3]
	}
	if len(arguments) == ofDaemon {
		machine, _ := machineOf(arguments)
		return machine
	}
	return ""
}

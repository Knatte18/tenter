// Package shim is the git shim, which an agent gets when it starts git in a tent.
// It becomes the real git for a command that only asks.
// An add or a commit it sends to the git guard when the git folder is locked, and otherwise becomes the real git too.
// Any other command it starts and waits for.
// When such a one fails and the git folder is locked, it says so and what to do instead.
// It protects nothing: the lock and the guard do.
package shim

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/inside"
	"github.com/Knatte18/tenter/internal/tent"
)

// exitNotStarted is the exit code when the real git cannot be started. Git itself ends with it when it gives up.
const exitNotStarted = 128

// RunWhenAsked acts as git when this process was started as git in a tent, and never returns then.
// arguments are all those of this process, with the name it was started by first.
func RunWhenAsked(arguments []string) {
	if len(arguments) == 0 || !isStartedAsGit(arguments[0]) {
		return
	}
	if _, err := os.Lstat(tent.RealGit); err != nil {
		return
	}
	os.Exit(run(arguments))
}

// isStartedAsGit reports whether name, or the file that this process runs from, is called git or as one of its commands.
func isStartedAsGit(name string) bool {
	// Whoever starts a program chooses the name it is given, so the file counts too.
	file, _ := os.Readlink("/proc/self/exe")
	for _, path := range []string{name, file} {
		if base := filepath.Base(path); base == "git" || strings.HasPrefix(base, commandPrefix) {
			return true
		}
	}
	return false
}

// run does what git was asked for, and returns the exit code when this process has not become the real git.
func run(arguments []string) int {
	asked := readCommand(arguments)
	isPlain := asked.isForCommit() && (asked.asksForHelp() || !asked.isLocked())
	if asked.namesFolders || asked.onlyAsks() || isPlain {
		return notStarted(syscall.Exec(tent.RealGit, arguments, os.Environ()))
	}
	if asked.isForCommit() {
		return asked.sendToGuard()
	}
	status, err := runGit(arguments)
	if err != nil {
		return notStarted(err)
	}
	if status.Signaled() {
		endBySignal(status.Signal())
	} else if asked.hasFailed(status.ExitStatus()) && asked.isLocked() {
		fmt.Fprintln(os.Stderr, asked.advice())
	}
	return inside.ExitCode(status)
}

// notStarted says why the real git cannot be started, and returns the exit code for that.
func notStarted(err error) int {
	fmt.Fprintf(os.Stderr, "tenter: error: the real git cannot be started: %v\n", err)
	return exitNotStarted
}

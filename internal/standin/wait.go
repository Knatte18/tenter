// wait.go runs the real git beside this process, so that signals reach both.

package standin

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/tent"
)

// runGit runs the real git with arguments, which begin with its name, and returns how it ended.
// It has the input, output and errors of this process.
func runGit(arguments []string) (syscall.WaitStatus, error) {
	const mostWaiting = 8
	signals := make(chan os.Signal, mostWaiting)
	for _, one := range []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP} {
		// What this process was started to ignore, git shall ignore too.
		// Only HUP and INT can show that, since the Go runtime replaces an ignore of the others as it starts.
		if !signal.Ignored(one) {
			signal.Notify(signals, one)
		}
	}
	// Git stays in the process group of this process, so Ctrl-Z stops both and fg continues both.
	git := &exec.Cmd{Path: tent.RealGit, Args: arguments, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	if err := git.Start(); err != nil {
		return 0, err
	}
	ended := make(chan struct{})
	go passSignals(signals, git.Process, ended)
	// How git ended stands in its state, whatever the error says.
	_ = git.Wait()
	close(ended)
	return git.ProcessState.Sys().(syscall.WaitStatus), nil
}

// passSignals sends each of signals on to git until ended is closed, but for those that a terminal sends git too.
func passSignals(signals <-chan os.Signal, git *os.Process, ended <-chan struct{}) {
	for {
		select {
		case got := <-signals:
			// Some programs that git starts take a second Ctrl-C as something else than the first.
			if (got == syscall.SIGINT || got == syscall.SIGQUIT) && hasTerminal() {
				continue
			}
			// This fails only when git has ended.
			_ = git.Signal(got)
		case <-ended:
			return
		}
	}
}

// hasTerminal reports whether this process has a terminal whose keys can signal it.
func hasTerminal() bool {
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	terminal.Close()
	return true
}

// endBySignal ends this process by the signal that ended git, so that a shell sees what it would without tenter.
// It returns when the signal is one that would not end this process in the same way.
func endBySignal(ended syscall.Signal) {
	const longest = time.Second
	switch ended {
	case syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGKILL:
		signal.Reset(ended)
		if err := syscall.Kill(os.Getpid(), ended); err == nil {
			// The signal may reach another thread a moment later.
			time.Sleep(longest)
		}
	}
}

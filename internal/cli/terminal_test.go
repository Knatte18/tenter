// terminal_test.go runs tents from a real shell in a terminal, and signals tenter run.

package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// plainBash is a shell with job control that leaves the terminal's settings alone.
const plainBash = "bash --norc --noprofile --noediting -i"

func TestRunFromATerminal(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]\nnetwork: ['open.test:80']\npacks: [git]")
	routeToServer(t, project, "open.test", "23.1.2.3")
	project.Write(t, "editor.sh", `#!/bin/sh
		trap 'echo interrupted $((1+1)); exit 0' INT
		trap 'echo continued $((1+1))' CONT
		# Git ignores INT only after it has started the editor, and a Ctrl-C before that ends git.
		until grep -q '^SigIgn:.*[2367abef]$' /proc/$PPID/status; do sleep 0.01; done
		echo ready $((1+1))
		while :; do sleep 0.01; done`)
	if err := os.Chmod(filepath.Join(project.Folder, "editor.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	project.Write(t, "in-tent.sh", `
		trap 'stty size' WINCH
		trap 'echo interrupted $((1+1))' INT
		test -t 0 && test -t 1 && test ! -t 2 || echo wrong streams
		stty size
		# Nothing is ever written to this pipe, so a read from it only waits, and starts no program.
		exec 3<> <(:)
		while :; do
			# A signal right before a read is seen only when the read ends, so a line is read only when it waits.
			# A time limit on reading the line can run out after its end is taken, which loses that end.
			read -t 0 || { read -r -t 0.1 -u 3; continue; }
			read -r line || continue
			test "$line" != end || break
			echo "<$line>"
			test "$line" != fetch || `+strings.Join(tenttest.Attack(t, "fetch", "http://open.test/"), " ")+`
		done
		echo problem >&2
		exit 3`)
	project.Write(t, "ask.sh", `echo ready $((1+1)); read -r line; echo "<$line>"`)
	// Only a stop of the whole process group reaches the shell that runs this.
	project.Write(t, "outside.sh", "$TENTER bash in-tent.sh 2> errors.txt; echo code $?")

	startShell := func() (*tenttest.Terminal, *exec.Cmd) {
		terminal := tenttest.NewTerminal(t, 40, 100)
		command := project.Command("run")
		shell := exec.Command("sh", "-c", "exec "+plainBash)
		shell.Dir = command.Dir
		shell.Env = append(command.Env, "TENTER="+strings.Join(command.Args, " "))
		terminal.Start(t, shell)
		terminal.Type(t, "echo shell $((1+1))\r")
		terminal.WaitFor(t, "shell 2")
		return terminal, shell
	}
	terminal, _ := startShell()
	before := terminal.Settings(t)

	terminal.Type(t, "sh outside.sh\r")
	terminal.WaitFor(t, "40 100")
	terminal.SetSize(t, 50, 120)
	terminal.WaitFor(t, "50 120")
	terminal.Type(t, "\x03")
	terminal.WaitFor(t, "interrupted 2")
	terminal.Type(t, "fetch\r")
	terminal.WaitFor(t, `200 "served"`)
	// The shell sees only the script stop, and can continue both before tenter run itself has stopped.
	for round := range 30 {
		terminal.Type(t, "\x1a")
		terminal.WaitFor(t, "Stopped")
		// The terminal shows what is typed at once, so "fg" typed before the prompt would not stand next to the job's name.
		terminal.WaitFor(t, "$ ")
		terminal.Type(t, "fg\r")
		terminal.WaitFor(t, "fg\r\nsh outside.sh")
		terminal.Type(t, fmt.Sprintf("typed%d\r", round))
		terminal.WaitFor(t, fmt.Sprintf("<typed%d>", round))
	}
	terminal.Type(t, "end\r")
	terminal.WaitFor(t, "code 3")
	if after := terminal.Settings(t); after != before {
		t.Errorf("the terminal has the settings %v after the tent; want %v", after, before)
	}
	if content, err := os.ReadFile(filepath.Join(project.Folder, "errors.txt")); err != nil || string(content) != "problem\n" {
		t.Errorf("errors that go to a file are %q, %v; want problem", content, err)
	}

	terminal.Type(t, "$TENTER sh ask.sh | cat\r")
	terminal.WaitFor(t, "ready 2")
	terminal.Type(t, "\x1a")
	terminal.WaitFor(t, "Stopped")
	terminal.WaitFor(t, "$ ")
	terminal.Type(t, "fg\r")
	terminal.WaitFor(t, "fg\r\n$TENTER sh ask.sh")
	terminal.Type(t, "typed\r")
	terminal.WaitFor(t, "<typed>")
	// Until the shell asks for more, tenter run reads what is typed.
	terminal.WaitFor(t, "$ ")

	// A process in the background that read the terminal would be stopped.
	terminal.Type(t, "$TENTER sh -c 'sleep 0.1; exit 4' & wait $!; echo code $?\r")
	terminal.WaitFor(t, "code 4")
	terminal.Type(t, "$TENTER sh -c 'sleep 0.1; exit 5' > /dev/null & wait $!; echo code $?\r")
	terminal.WaitFor(t, "code 5")

	terminal.Type(t, "$TENTER "+plainBash+"; echo code $?\r")
	// Git itself goes on after Ctrl-C while an editor runs, so its exit code shows that what waits for it does too.
	// With a space in the editor's name, git would start a shell around it, which Ctrl-C ends.
	terminal.Type(t, "GIT_EDITOR=./editor.sh git config --file /tmp/settings --edit\r")
	terminal.WaitFor(t, "ready 2")
	terminal.Type(t, "\x1a")
	terminal.WaitFor(t, "Stopped")
	terminal.WaitFor(t, "$ ")
	terminal.Type(t, "fg\r")
	// The shell prints the job before it gives it the terminal, so Ctrl-C waits until the editor goes on.
	terminal.WaitFor(t, "continued 2")
	terminal.Type(t, "\x03")
	terminal.WaitFor(t, "interrupted 2")
	terminal.WaitFor(t, "$ ")
	terminal.Type(t, "echo git $?\r")
	terminal.WaitFor(t, "git 0")
	terminal.Type(t, "sh -c 'echo running $((1+1)); exec sleep 1000'\r")
	terminal.WaitFor(t, "running 2")
	terminal.Type(t, "\x1a")
	terminal.WaitFor(t, "Stopped")
	terminal.Type(t, "test -e /etc/tenter && echo still in the tent $((1+1))\r")
	terminal.WaitFor(t, "still in the tent 2")
	// The first exit of a shell with a stopped job only warns.
	terminal.Type(t, "exit 6\rexit 6\r")
	terminal.WaitFor(t, "code 6")

	// The pause after the hangup is long enough for a tent that dies of it to take the program along.
	project.Write(t, "hangup.sh", `
		trap 'hungup=1' HUP
		echo ready $((1+1))
		until test "$hungup"; do sleep 0.01; done
		sleep 0.5
		echo > saved`)
	terminal.Type(t, "$TENTER sh hangup.sh\r")
	terminal.WaitFor(t, "ready 2")
	terminal.HangUp(t)
	waitForFile(t, filepath.Join(project.Folder, "saved"))

	terminal, shell := startShell()
	// The hangup reaches a process that is stopped while the program itself runs.
	project.Write(t, "waiting.sh", `
		trap : HUP
		sh -c 'kill -STOP $$' &
		# The hangup would end a program that looks, so the shell itself does.
		isStopped() { state=; read -r state < /proc/$!/stat; case $state in *') T '*) ;; *) false ;; esac; }
		until isStopped; do sleep 0.01; done
		echo ready $((1+1))
		while isStopped; do sleep 0.01; done
		echo > acted`)
	terminal.Type(t, "$TENTER sh waiting.sh\r")
	terminal.WaitFor(t, "ready 2")
	// A shell that is killed leaves only the kernel to send the hangup.
	if err := shell.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, filepath.Join(project.Folder, "acted"))

	// The shell ends while tenter run is about to stop, which goes wrong only at some of these moments.
	// Many that stop at once make each of them slower to stop, and so the moment longer.
	for round := range 5 {
		var terminals [12]*tenttest.Terminal
		var shells [len(terminals)]*exec.Cmd
		for i := range terminals {
			terminals[i], shells[i] = startShell()
			terminals[i].Type(t, "$TENTER sh -c 'echo ready $((1+1)); exec cat'\r")
		}
		for _, terminal := range terminals {
			terminal.WaitFor(t, "ready 2")
		}
		for _, terminal := range terminals {
			terminal.Type(t, "\x1a")
		}
		time.Sleep(time.Duration(round) * 500 * time.Microsecond)
		for _, shell := range shells {
			if err := shell.Process.Kill(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		left, err := filepath.Glob(filepath.Join(project.CampFolder(t), "tents", "*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(left) == 0 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("%d tents are left after their shells were killed", len(left))
		}
	}
}

// waitForFile waits until there is a file at path.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("a program did not go on until it made its file: %v", err)
		}
	}
}

func TestSignalsAndLimitsReachTheProgram(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	caught := project.Command("run", "sh", "-c", `trap 'code=9' TERM; echo ready; until test "$code"; do sleep 0.01; done; exit $code`)
	tenttest.StartReady(t, caught)
	if err := caught.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := caught.Wait(); caught.ProcessState.ExitCode() != 9 {
		t.Errorf("a program that lives through TERM gave %v; want its own exit status 9", err)
	}

	// The program stops only after CONT has come, so tenter run has not stopped by then either.
	continued := project.Command("run", "sh", "-c", `
		trap 'asked=1' TSTP
		trap 'continued=1' CONT
		echo ready
		# TSTP would stop a program that waits, so the shell itself does.
		until test "$asked"; do :; done
		echo > asked
		until test "$continued"; do sleep 0.01; done
		kill -STOP $$
		exit 7`)
	// The kernel stops a process group only when a member has a parent in another group of the same session.
	continued.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	tenttest.StartReady(t, continued)
	if err := continued.Process.Signal(syscall.SIGTSTP); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, filepath.Join(project.Folder, "asked"))
	if err := continued.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	hung := time.AfterFunc(20*time.Second, func() { _ = continued.Process.Kill() })
	if err := continued.Wait(); continued.ProcessState.ExitCode() != 7 {
		t.Errorf("tenter run that was continued before it had stopped gave %v; want the program's exit status 7", err)
	}
	hung.Stop()

	const memory = "8000000"
	command := project.Command("run", "sh", "-c", "ulimit -v")
	limited := exec.Command("sh", append([]string{"-c", "ulimit -v " + memory + ` && exec "$0" "$@"`}, command.Args...)...)
	limited.Dir, limited.Env = command.Dir, command.Env
	if got := tenttest.Run(t, limited); got.Output != memory+"\n" {
		t.Errorf("the limit on memory in the tent is %q; want %s\n%s", got.Output, memory, got.Errors)
	}

	programs, begun := filepath.Join(project.Machine, "bin"), filepath.Join(project.Machine, "begun")
	if err := os.Mkdir(programs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(begun, 0o600); err != nil {
		t.Fatal(err)
	}
	neverReady := "#!/bin/sh\necho > " + begun + "\nexec sleep 1000\n"
	if err := os.WriteFile(filepath.Join(programs, "bwrap"), []byte(neverReady), 0o755); err != nil {
		t.Fatal(err)
	}
	project.Variables = []string{"PATH=" + programs + ":" + tenttest.SearchPath()}
	early := project.Command("run", "true")
	var said strings.Builder
	early.Stderr = &said
	if err := early.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(begun); err != nil {
		t.Fatal(err)
	}
	if err := early.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := early.Wait(); early.ProcessState.ExitCode() != 125 || !strings.Contains(said.String(), "a signal came first") {
		t.Errorf("TERM before the start gave %v and %q; want exit status 125 and the signal named", err, said.String())
	}
}

func TestSignalWhileTheListIsMadeRefusesTheStart(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "")
	// No tenter run reads the policy while the test holds this lock.
	held, err := os.Open(filepath.Join(project.Folder, ".tenter"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for signal, name := range map[syscall.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGINT: "SIGINT"} {
		run := project.Command("run", "true")
		var said strings.Builder
		run.Stderr = &said
		if err := run.Start(); err != nil {
			t.Fatal(err)
		}
		waitForBlockedProcess(t, run.Process.Pid)
		if err := run.Process.Signal(signal); err != nil {
			t.Fatal(err)
		}
		_ = run.Wait()
		want := "tenter: error: the program was not started, since a signal came first: " + name + "\n"
		if run.ProcessState.ExitCode() != 125 || said.String() != want {
			t.Errorf("tenter run ended with %v and said %q; want 125 and %q", run.ProcessState, said.String(), want)
		}
	}

	terminal := tenttest.NewTerminal(t, 40, 100)
	command := project.Command("run", "true")
	shell := exec.Command("sh", "-c", "exec "+plainBash)
	shell.Dir, shell.Env = command.Dir, append(command.Env, "TENTER="+strings.Join(command.Args, " "))
	terminal.Start(t, shell)
	project.Write(t, "start.sh", "echo $$ > number.new; mv number.new number; exec $TENTER")
	terminal.Type(t, "sh start.sh\r")
	written := filepath.Join(project.Folder, "number")
	waitForFile(t, written)
	number, err := strconv.Atoi(strings.TrimSpace(readFile(t, written)))
	if err != nil {
		t.Fatal(err)
	}
	waitForBlockedProcess(t, number)
	terminal.Type(t, "\x1a")
	terminal.WaitFor(t, "Stopped")
	terminal.WaitFor(t, "$ ")
	terminal.Type(t, "fg\r")
	// A process that is stopped waits for no lock, so this returns once it goes on.
	waitForBlockedProcess(t, number)
	terminal.Type(t, "\x03")
	terminal.WaitFor(t, "a signal came first: SIGINT")
	terminal.WaitFor(t, "$ ")
	terminal.Type(t, "echo code $?\r")
	terminal.WaitFor(t, "code 125")
}

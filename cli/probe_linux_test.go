//go:build linux

// probe_linux_test.go checks what the confinement and namespaces probes answer, outside and inside a restriction.
// It also checks what the approval check that runs them answers, outside and inside a start.

package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/tenter"
)

// confinedProbe is the probe that prints what tenter.Confined answers in the process it runs as.
const confinedProbe = "probe-confined"

// approveWithoutProcessesProbe is the probe that runs approve where it can start no confinement probe.
const approveWithoutProcessesProbe = "probe-approve-without-processes"

// checkApprovalProbe is the probe that prints what tenter.CheckApproval answers for the work directory it is given.
const checkApprovalProbe = "probe-check-approval"

// heldNamespacesProbe is the probe that reads the fifo it is given, then prints what the namespaces probe answers.
const heldNamespacesProbe = "probe-held-namespaces"

func init() {
	probes[confinedProbe] = printConfined
	probes[approveWithoutProcessesProbe] = approveWithoutProcesses
	probes[checkApprovalProbe] = printCheckApproval
	probes[heldNamespacesProbe] = printNamespacesAfterHold
}

// printNamespacesAfterHold reads the fifo args names until its writer closes it.
// It then prints the two errors approval.ProbeNamespaces answers.
func printNamespacesAfterHold(args []string) int {
	_, _ = os.ReadFile(args[0])
	fmt.Println(approval.ProbeNamespaces(nil))
	return 0
}

// printCheckApproval prints what tenter.CheckApproval answers for the work directory args names, from the binary's root.
func printCheckApproval(args []string) int {
	fmt.Println(tenter.CheckApproval(nil, args[0]))
	return 0
}

// approveWithoutProcesses forbids every new process and then runs approve, answering its exit status.
func approveWithoutProcesses([]string) int {
	if err := forbidNewProcesses(); err != nil {
		fmt.Fprintf(os.Stderr, "forbid new processes: %v\n", err)
		return 1
	}
	return runApprove(legacyTIOCSTIPath, approveOrdinary, realConfinement, mountPoint{name: "tenter", stderr: os.Stderr})
}

// printConfined sets the process up as args' first word names, then prints what the confinement probe answers.
// The words after the first are the probe's command path.
func printConfined(args []string) int {
	var err error
	switch args[0] {
	case "plain":
	case "stack-einval":
		err = answerProbeCallWithEINVAL()
	case "gotraceback-none":
		err = os.Setenv("GOTRACEBACK", "none")
	case "nproc":
		err = forbidNewProcesses()
	default:
		err = errors.New("unknown setup")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "set up %s: %v\n", args[0], err)
		return 1
	}
	fmt.Println(confinedAnswer(tenter.Confined(args[1:])))
	return 0
}

// confinedAnswer answers the word for what the confinement probe answered.
func confinedAnswer(confined bool, err error) string {
	if err != nil {
		return "error"
	}
	return fmt.Sprint(confined)
}

// answerProbeCallWithEINVAL stacks a seccomp filter on every thread that answers the probe's prctl with EINVAL.
// It allows every other call.
func answerProbeCallWithEINVAL() error {
	// The offsets of the system call number and of the first argument's low word in seccomp_data.
	const numberOffset, firstArgumentOffset = 0, 16
	load := func(offset uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
	}
	// skipUnless skips the next skipped instructions unless the loaded word is value.
	skipUnless := func(value uint32, skipped uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: value, Jf: skipped}
	}
	answer := func(action uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: action}
	}
	filter := []unix.SockFilter{
		load(numberOffset),
		skipUnless(unix.SYS_PRCTL, 3),
		load(firstArgumentOffset),
		skipUnless(landlock.ProbeOption, 1),
		answer(unix.SECCOMP_RET_ERRNO | uint32(unix.EINVAL)),
		answer(unix.SECCOMP_RET_ALLOW),
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC,
		uintptr(unsafe.Pointer(&program))); errno != 0 {
		return errno
	}
	return nil
}

// forbidNewProcesses sets the soft RLIMIT_NPROC to 0, so every later start of a process or thread fails.
func forbidNewProcesses() error {
	// The runtime must need no new thread after the limit, so it first gets a parked thread per processor.
	var sleeping sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		sleeping.Go(func() {
			_ = unix.Nanosleep(&unix.Timespec{Nsec: 50_000_000}, nil)
		})
	}
	sleeping.Wait()
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &limit); err != nil {
		return err
	}
	limit.Cur = 0
	return unix.Setrlimit(unix.RLIMIT_NPROC, &limit)
}

func TestConfinedAnswersFromTheProbeChildsEnd(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := writeConfigDir(t, probeGrants(self, tenter.LocalTCPDeny))
	inProcess := func(commandPath ...string) func(*testing.T) any {
		return func(*testing.T) any { return confinedAnswer(tenter.Confined(commandPath)) }
	}
	checkApproval := func(commandPath ...string) func(*testing.T) any {
		return func(t *testing.T) any {
			if os.Getenv(configdir.Variable) != "" {
				t.Skip(configdir.Variable + " is set, which names the config directory in place of the test's")
			}
			workDir, configDir := newWorkDir(t)
			approveWorkDir(t, configDir, true)
			return fmt.Sprint(tenter.CheckApproval(commandPath, workDir))
		}
	}
	underTenter := func(command ...string) func(*testing.T) any {
		return func(t *testing.T) any {
			args := append([]string{"run", "--"}, command...)
			return runTenterChild(t, withConfigDir(os.Environ(), config), args...)
		}
	}
	confined := tenterResult{stdout: "true\n"}
	const cannotTell = "tenter: cannot tell whether approve runs confined: "
	tests := []struct {
		name string
		got  func(*testing.T) any
		want any
	}{
		{"TestProcessIsUnconfined", inProcess(), "false"},
		{"MountedPathReachesTheRole", inProcess("tenter"), "false"},
		{"PathReachingNoRoleAnswersAnError", inProcess("elsewhere"), "error"},
		{"PathAnsweringSuccessWithoutTheLineAnswersAnError", inProcess(quietCommand), "error"},
		{"ConfinedProgramIsConfined", underTenter(self, confinedProbe, "plain"), confined},
		{"StackedEINVALFilterStaysConfined", underTenter(self, confinedProbe, "stack-einval"), confined},
		{"GOTRACEBACKNoneStaysConfined", underTenter(self, confinedProbe, "gotraceback-none"), confined},
		{
			"ProcessTheProgramStartsIsConfined",
			// The exit keeps the shell from replacing itself with the probe.
			underTenter("sh", "-c", `"$0" "$1" plain; exit $?`, self, confinedProbe),
			confined,
		},
		{
			"ApproveInsideAConfinedProgramRefuses",
			// The grants keep no childEnv, so env sets it for the copy to run the command.
			underTenter("env", childEnv+"=1", self, approveVerb),
			tenterResult{
				stderr: "tenter: approve runs inside a tenter confinement; run tenter approve from a terminal outside tenter\n",
				status: 125,
			},
		},
		{
			"StandingApproveInsideAConfinedProgramRefuses",
			underTenter("env", childEnv+"=1", self, approveVerb, "--standing"),
			tenterResult{
				stderr: "tenter: approve runs inside a tenter confinement; run tenter approve from a terminal outside tenter\n",
				status: 125,
			},
		},
		{
			"NPROCLimitAnswersAnError",
			func(t *testing.T) any { return runTenterChild(t, os.Environ(), confinedProbe, "nproc") },
			tenterResult{stdout: "error\n"},
		},
		{
			"ApproveThatCannotTellRefuses",
			// The session of its own keeps an approve that goes on from asking on the caller's terminal.
			func(t *testing.T) any {
				got := runTenterInNewSession(t, os.Environ(), approveWithoutProcessesProbe)
				// The rest of the line is the system's wording of the failed start.
				if strings.HasPrefix(got.stderr, cannotTell) {
					got.stderr = cannotTell
				}
				return got
			},
			tenterResult{stderr: cannotTell, status: 125},
		},
		{
			"NamespacesProbeMakesItsNamespacesAndAPrivateProc",
			func(*testing.T) any { return fmt.Sprint(approval.ProbeNamespaces(nil)) },
			"<nil> <nil>",
		},
		{"CheckApprovalStandalone", checkApproval(), "<nil>"},
		{"CheckApprovalMounted", checkApproval("tenter"), "<nil>"},
		{
			"CheckApprovalInsideAStartCountsTheOuterStartsLayers",
			// The approval had namespaces, which the check's own probe inside the start cannot make.
			func(t *testing.T) any {
				workDir, configDir := newWorkDir(t)
				approveWorkDir(t, configDir, true)
				outer := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
					pathGrant("proc", "/proc", "read")+pathGrant("work", workDir, "read")+
					pathGrant("store", approvalStoreForTests, "read")+
					policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR", approvalStoreEnv))
				return runTenterChild(t, withConfigDir(os.Environ(), outer), "run", "--", self, checkApprovalProbe, workDir)
			},
			tenterResult{stdout: "<nil>\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.got(t); got != tt.want {
				t.Errorf("the probe answered %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestNamespacesProbePassesAfterTheRunningBinaryIsReplaced(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	config := writeConfigDir(t, systemGrants+policySections(tenter.LocalTCPDeny, "PATH"))
	// The approval holds the namespaces layer enforced, so a start whose probe cannot make them refuses.
	approveConfigDir(t, approvalStoreForTests, config, "",
		injectedReport(approval.LayerLandlock+","+approval.LayerProc+","+approval.LayerTerminal))
	tests := []struct {
		name string
		// env and args answer the child's environment and arguments, given the fifo it holds at before its probe.
		env  func(fifo string) []string
		args func(fifo string) []string
		want tenterResult
	}{
		{
			name: "ProbeMakesItsNamespacesAndAPrivateProc",
			env:  func(string) []string { return os.Environ() },
			args: func(fifo string) []string { return []string{heldNamespacesProbe, fifo} },
			want: tenterResult{stdout: "<nil> <nil>\n"},
		},
		{
			name: "StartWithTheNamespacesLayerEnforcedRunsItsProgram",
			env: func(fifo string) []string {
				return append(withConfigDir(os.Environ(), config), reportHoldEnv+"="+fifo)
			},
			args: func(string) []string { return []string{"run", "--", "sh", "-c", "echo started"} },
			want: tenterResult{stdout: "started\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fifo := newFifo(t)
			// A hard link of the test binary shares its inode, which no other test's fork holds open for writing.
			// Another test's fork can hold a fresh copy open for writing.
			dir, err := os.MkdirTemp(filepath.Dir(testBinary(t)), "replaced-binary-")
			mustSucceed(t, err)
			t.Cleanup(func() { os.RemoveAll(dir) })
			binary := filepath.Join(dir, "tenter")
			mustSucceed(t, os.Link(testBinary(t), binary))
			replace := func() {
				mustSucceed(t, os.Rename(writeTestFile(t, dir, "tenter.new", "replaced\n", 0o700), binary))
			}

			got := runHeldBinary(t, binary, tt.env(fifo), []startHold{{fifo, replace}}, tt.args(fifo)...)

			if got != tt.want {
				t.Errorf("the child run after a rename over its file left %+v; want %+v", got, tt.want)
			}
		})
	}
}

//go:build linux && (amd64 || arm64)

// restrict_linux_test.go covers the restriction in a child process, which it leaves restricted.
// It covers the filter's refusal of io_uring_setup, which a Filter asks for.
// It covers a Listed rule whose path is gone or a link granting nothing.

package landlock_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/internal/landlocktest"
)

// writeInheritedChild names the child body that restricts itself and writes through the descriptor it inherited.
const writeInheritedChild = "write-inherited"

// inheritedFD is the descriptor the child inherits, the first above standard error.
const inheritedFD = 3

// probeCallChild names the child body that restricts itself as probeRestrictionEnv says and makes the probe call.
const probeCallChild = "probe-call"

// probeRestrictionEnv names how the probe-call child restricts itself: `none`, `restrict` or `without-landlock`.
const probeRestrictionEnv = "TENTER_PROBE_RESTRICTION"

// ioURingSetupChild names the child body that installs the filter as refuseIOURingEnv says and calls io_uring_setup.
const ioURingSetupChild = "io-uring-setup"

// refuseIOURingEnv names whether the io-uring-setup child's filter refuses io_uring_setup: `refuse` or `allow`.
const refuseIOURingEnv = "TENTER_REFUSE_IO_URING"

// listedRulesChild names the child body that restricts itself by Listed rules over the directory listedDirEnv names.
const listedRulesChild = "listed-rules"

// listedDirEnv names the directory holding the listed-rules child's target and its link to it.
const listedDirEnv = "TENTER_LISTED_DIR"

func init() {
	childBodies[listedRulesChild] = readUnderListedRules
	childBodies[writeInheritedChild] = writeThroughInheritedDescriptor
	childBodies[probeCallChild] = callProbeOption
	childBodies[ioURingSetupChild] = callIOURingSetupUnderTheFilter
}

// callIOURingSetupUnderTheFilter installs the filter alone, refusing io_uring_setup as refuseIOURingEnv says.
// It then prints the name of the errno io_uring_setup answers.
func callIOURingSetupUnderTheFilter() int {
	filter := landlock.Filter{RefuseIOURingSetup: os.Getenv(refuseIOURingEnv) == "refuse"}
	if err := landlock.RestrictWithoutLandlock(filter); err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println(ioURingSetupErrno())
	return 0
}

// ioURingSetupErrno calls io_uring_setup without its parameters, which sets up no ring, and answers the errno's name.
func ioURingSetupErrno() string {
	_, _, errno := unix.Syscall(unix.SYS_IO_URING_SETUP, 1, 0, 0)
	return unix.ErrnoName(errno)
}

func TestTheFilterRefusesIOURingSetupWithENOSYSOnlyWhenAskedTo(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		filter string
		want   string
	}{
		{filter: "refuse", want: "ENOSYS\n"},
		// Without the refusal the kernel answers the call itself, as it answers this process.
		{filter: "allow", want: ioURingSetupErrno() + "\n"},
	}
	for _, row := range rows {
		t.Run(row.filter, func(t *testing.T) {
			t.Parallel()
			child := exec.Command(self)
			child.Env = append(os.Environ(), childEnv+"="+ioURingSetupChild, refuseIOURingEnv+"="+row.filter)
			output, err := child.Output()
			if err != nil {
				t.Fatalf("the child: %v: %s", err, output)
			}
			if string(output) != row.want {
				t.Errorf("io_uring_setup under the filter answered %q; want %q", output, row.want)
			}
		})
	}
}

// callProbeOption restricts the process as probeRestrictionEnv names and calls prctl with the probe's option.
// It prints `ok` or the name of the errno the call got.
func callProbeOption() int {
	// The kill the call can end in would otherwise dump core.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		fmt.Println(err)
		return 1
	}
	var err error
	switch os.Getenv(probeRestrictionEnv) {
	case "restrict":
		err = landlock.Restrict(nil, landlock.TCPUnfenced, landlock.Filter{})
	case "without-landlock":
		err = landlock.RestrictWithoutLandlock(landlock.Filter{})
	}
	if err != nil {
		fmt.Println(err)
		return 1
	}
	err = unix.Prctl(landlock.ProbeOption, 0, 0, 0, 0)
	var errno syscall.Errno
	switch {
	case err == nil:
		fmt.Println("ok")
	case errors.As(err, &errno):
		fmt.Println(unix.ErrnoName(errno))
	default:
		fmt.Println(err)
	}
	return 0
}

func TestProbeCallKillsARestrictedProcessAndAnswersEINVALOutside(t *testing.T) {
	landlocktest.Require(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		restriction string
		// signal ends the child, or is -1 for a child that exits 0.
		signal syscall.Signal
		output string
	}{
		{restriction: "none", signal: -1, output: "EINVAL\n"},
		{restriction: "restrict", signal: syscall.SIGSYS},
		{restriction: "without-landlock", signal: syscall.SIGSYS},
	}
	for _, row := range rows {
		t.Run(row.restriction, func(t *testing.T) {
			t.Parallel()
			child := exec.Command(self)
			child.Env = append(os.Environ(), childEnv+"="+probeCallChild, probeRestrictionEnv+"="+row.restriction)
			output, err := child.Output()
			if child.ProcessState == nil {
				t.Fatalf("start the child: %v", err)
			}
			status := child.ProcessState.Sys().(syscall.WaitStatus)
			if got := status.Signal(); got != row.signal {
				t.Errorf("the child ended by signal %d; want %d (%v)", got, row.signal, err)
			}
			if row.signal == -1 && status.ExitStatus() != 0 {
				t.Errorf("the child exited %d; want 0", status.ExitStatus())
			}
			if string(output) != row.output {
				t.Errorf("the child printed %q; want %q", output, row.output)
			}
		})
	}
}

// readUnderListedRules restricts the process by a Listed read rule on a missing path and one on a link to a file.
// It then reads that file and prints `ok` or the name of the errno the read got.
func readUnderListedRules() int {
	dir := os.Getenv(listedDirEnv)
	rules := []landlock.Rule{
		{Path: filepath.Join(dir, "gone"), Access: landlock.AccessReadFile, Listed: true},
		{Path: filepath.Join(dir, "link"), Access: landlock.AccessReadFile, Listed: true},
	}
	if err := landlock.Restrict(rules, landlock.TCPUnfenced, landlock.Filter{}); err != nil {
		fmt.Println(err)
		return 1
	}
	_, err := os.ReadFile(filepath.Join(dir, "target"))
	var errno syscall.Errno
	switch {
	case err == nil:
		fmt.Println("ok")
	case errors.As(err, &errno):
		fmt.Println(unix.ErrnoName(errno))
	default:
		fmt.Println(err)
	}
	return 0
}

func TestAListedRuleGrantsNothingOnceItsPathIsGoneOrALink(t *testing.T) {
	landlocktest.Require(t)
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "target"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self)
	child.Env = append(os.Environ(), childEnv+"="+listedRulesChild, listedDirEnv+"="+dir)
	output, err := child.Output()
	if err != nil {
		t.Fatalf("the child: %v: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "EACCES" {
		t.Errorf("a read of a link's target under a Listed rule on the link answered %q; want EACCES", got)
	}
}

// writeThroughInheritedDescriptor restricts the process with no rule granted and writes through inheritedFD.
// It prints `ok` or the name of the errno the write got.
func writeThroughInheritedDescriptor() int {
	if err := landlock.Restrict(nil, landlock.TCPUnfenced, landlock.Filter{}); err != nil {
		fmt.Println(err)
		return 1
	}
	_, err := unix.Write(inheritedFD, []byte("written under the restriction"))
	var errno syscall.Errno
	switch {
	case err == nil:
		fmt.Println("ok")
	case errors.As(err, &errno):
		fmt.Println(unix.ErrnoName(errno))
	default:
		fmt.Println(err)
	}
	return 0
}

func TestRestrictLeavesNoInheritedDescriptorWritable(t *testing.T) {
	landlocktest.Require(t)
	t.Parallel()
	held, err := os.OpenFile(filepath.Join(t.TempDir(), "held"), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self)
	child.Env = append(os.Environ(), childEnv+"="+writeInheritedChild)
	// The descriptor is opened before the restriction and handed on without close-on-exec, as a starting shell's would be.
	child.ExtraFiles = []*os.File{held}
	output, err := child.Output()
	if err != nil {
		t.Fatalf("the child: %v: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "EBADF" {
		t.Errorf("a write through the inherited descriptor after Restrict answered %q; want EBADF", got)
	}
}

//go:build linux && (amd64 || arm64)

// restrict_linux_test.go covers the restriction in a child process, which it leaves restricted.
// It covers the filter's refusal of io_uring_setup, which a Filter asks for.
// It covers a Listed or NoLinks rule whose path names another entry by the time it is restricted.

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

// replacedRuleChild names the child body that restricts itself by one rule, the one replacedRuleEnv names.
const replacedRuleChild = "replaced-rule"

// replacedDirEnv names the directory the replaced-rule child's rule and read lie in.
const replacedDirEnv = "TENTER_REPLACED_DIR"

// replacedRuleEnv names the row whose rule the replaced-rule child restricts itself by.
const replacedRuleEnv = "TENTER_REPLACED_RULE"

func init() {
	childBodies[replacedRuleChild] = readUnderOneRule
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

// ruleRow is one rule over a path that names something else than the rule was made for.
type ruleRow struct {
	name string
	// rule is the rule, its Path relative to the fixture directory.
	rule landlock.Rule
	// read is the file, relative to the fixture directory, the child reads under the rule.
	read string
	// want is what the child prints: ok, the errno of the read or the refusal of the restriction.
	// DIR in it stands for the fixture directory.
	want string
}

// ruleRows lists the rows over a fixture directory.
// It holds the file target, the link link to it, the directory sub with the file inner and the link sub-link to sub.
func ruleRows() []ruleRow {
	read := landlock.AccessReadFile
	const refused = "tenter: the path of a Landlock rule DIR/target is no longer the kind of entry it was " +
		"when the start resolved it; start again"
	return []ruleRow{
		{"AListedRuleOnAMissingPath", landlock.Rule{Path: "gone", Access: read, Listed: true}, "target", "EACCES"},
		{"AListedRuleOnALink", landlock.Rule{Path: "link", Access: read, Listed: true}, "target", "EACCES"},
		{"AListedRuleWhoseParentIsALink",
			landlock.Rule{Path: "sub-link/inner", Access: read, Listed: true}, "sub/inner", "EACCES"},
		{"AListedRuleOnAFileNowADirectory",
			landlock.Rule{Path: "sub", Access: read, Listed: true}, "sub/inner", "EACCES"},
		{"AListedRuleOnAnotherFile",
			landlock.Rule{Path: "target", Access: read, Listed: true, Identity: landlock.FileIdentity{Device: 1, Inode: 1}},
			"target", "EACCES"},
		{"ANoLinksRuleWhoseParentIsALink", landlock.Rule{Path: "sub-link/inner", Access: read, NoLinks: true}, "sub/inner",
			"tenter: open the path of a Landlock rule DIR/sub-link/inner: too many levels of symbolic links"},
		{"ANoLinksRuleOfTheOtherKind",
			landlock.Rule{Path: "target", Access: read, Dir: true, NoLinks: true}, "target", refused},
		{"ARuleThatFollowsLinks", landlock.Rule{Path: "link", Access: read}, "target", "ok"},
	}
}

// readUnderOneRule restricts the process by the rule of the row replacedRuleEnv names and reads the row's file.
// It prints `ok`, the name of the errno the read got, or the restriction's refusal.
func readUnderOneRule() int {
	dir := os.Getenv(replacedDirEnv)
	for _, row := range ruleRows() {
		if row.name != os.Getenv(replacedRuleEnv) {
			continue
		}
		rule := row.rule
		rule.Path = filepath.Join(dir, rule.Path)
		if err := landlock.Restrict([]landlock.Rule{rule}, landlock.TCPUnfenced, landlock.Filter{}); err != nil {
			fmt.Println(err)
			return 0
		}
		_, err := os.ReadFile(filepath.Join(dir, row.read))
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
	return 1
}

func TestARuleGrantsNothingBeyondTheEntryItWasMadeFor(t *testing.T) {
	landlocktest.Require(t)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"target", "sub/inner"} {
		if err := os.WriteFile(filepath.Join(dir, file), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"link": "target", "sub-link": "sub"} {
		if err := os.Symlink(filepath.Join(dir, target), filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range ruleRows() {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			child := exec.Command(self)
			child.Env = append(os.Environ(), childEnv+"="+replacedRuleChild, replacedDirEnv+"="+dir,
				replacedRuleEnv+"="+row.name)
			output, err := child.Output()
			if err != nil {
				t.Fatalf("the child: %v: %s", err, output)
			}
			want := strings.ReplaceAll(row.want, "DIR", dir)
			if got := strings.TrimSpace(string(output)); got != want {
				t.Errorf("the read under the rule answered %q; want %q", got, want)
			}
		})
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

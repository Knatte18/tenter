//go:build linux

// devpts_linux_test.go covers how a start treats the pseudo-terminals under /dev/pts.
// It covers the private devpts instance of a start with namespaces whose grants reach /dev/pts.
// It covers the program's own terminal under that instance.
// It covers the refusal of such a grant without namespaces, and the refusal of a grant on one entry under /dev/pts.

package cli

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/tenter"
)

// devptsProbe runs the pseudo-terminal operation its first argument names, with the path after it.
const devptsProbe = "probe-devpts"

// The operations devptsProbe runs.
const (
	// devptsOpenOperation opens its path for reading and writing as no controlling terminal.
	// It prints done or the errno's name.
	devptsOpenOperation = "open"
	// devptsPairOperation opens a new pseudo-terminal through /dev/ptmx and its secondary side under /dev/pts.
	// It writes a line on the primary side and prints the line the secondary side reads, or the errno's name.
	devptsPairOperation = "pair"
	// devptsMountsOperation prints the devices of the devpts mounts /proc/self/mountinfo lists.
	devptsMountsOperation = "mounts"
)

func init() {
	probes[devptsProbe] = runDevptsOperation
}

// terminalGrants are the lines of a grants file that grant read, write and ioctl on /dev/pts and /dev/ptmx.
var terminalGrants = pathGrant("pts", "/dev/pts", "read, write, ioctl") +
	pathGrant("ptmx", "/dev/ptmx", "read, write, ioctl")

// devptsGrants answers a grants file that runs the test binary self as a probe and lets it read /proc.
// It adds the grant lines extra, keeps PATH and GOCOVERDIR and sets network.local_tcp to deny.
func devptsGrants(self, extra string) string {
	return systemGrants + pathGrant("probe", self, "exec") + pathGrant("proc", "/proc", "read") + extra +
		policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR")
}

func TestStartWithNamespacesShowsAPrivateDevptsInstanceWhereAGrantReachesDevpts(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A pseudo-terminal of the host's instance, which the test holds open while every row runs.
	_, secondary := openPseudoTerminal(t)
	t.Cleanup(func() { secondary.Close() })
	mountinfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	hostDevices := devptsDevices(mountinfo)
	tests := []struct {
		name string
		// extra holds the grant lines the row adds to the probe's grants.
		extra string
		args  []string
		want  tenterResult
	}{
		{"HostPseudoTerminalIsNotFoundUnderDevpts", terminalGrants,
			[]string{devptsOpenOperation, secondary.Name()}, tenterResult{stdout: "ENOENT\n"}},
		{"NewPseudoTerminalCarriesALineFromItsPrimaryToItsSecondarySide", terminalGrants,
			[]string{devptsPairOperation}, tenterResult{stdout: "pair \"ping\"\n"}},
		{"StartWhoseGrantsReachNoDevptsListsTheHostsInstancesAlone", "",
			[]string{devptsMountsOperation}, tenterResult{stdout: hostDevices + "\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config := writeConfigDir(t, devptsGrants(self, tt.extra))
			args := append([]string{"run", "--", self, devptsProbe}, tt.args...)

			got := runTenterChild(t, withConfigDir(os.Environ(), config), args...)

			if got != tt.want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, tt.want)
			}
		})
	}
}

func TestProgramKeepsItsOwnTerminalUnderAPrivateDevptsInstance(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := writeConfigDir(t, devptsGrants(self, terminalGrants+pathGrant("tty", "/dev/tty", "read, write, ioctl")))
	args := []string{"run", "--", "sh", "-c", "echo stdout ok; echo tty ok >> /dev/tty"}

	got, status := runTenterOnTerminal(t, withConfigDir(os.Environ(), config), "tty ok", "", args...)

	if want := "stdout ok\ntty ok\n"; got != want || status != 0 {
		t.Errorf("tenter %q on a terminal printed %q and exited %d; want %q and 0", args, got, status, want)
	}
}

func TestStartRefusesAGrantOnDevptsItCannotNarrow(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	const namespacesNotEnforced = "tenter: not enforced: namespaces (injected)\n"
	const entryRefusal = "tenter: the grant pts-entry names /dev/pts/99999, one entry under /dev/pts, " +
		"which names a pseudo-terminal by a number the host reuses; way forward: drop the grant\n"
	reachRefusal := func(name string) string {
		return "tenter: the grant " + name + " reaches /dev/pts, and a start without namespaces shows no private devpts " +
			"instance there, so the program could open every pseudo-terminal of the user; " +
			"way forward: drop the grant, or allow unprivileged user namespaces\n"
	}
	withoutNamespaces := []string{reportEnv + "=" + approval.LayerNamespaces}
	nested := []string{reportEnv + "=" + approval.LayerNamespaces + "," + approval.LayerProc, nestedEnv + "=1"}
	// No pseudo-terminal holds the number, so the entry does not exist.
	unheldEntry := pathGrant("pts-entry", "/dev/pts/99999", "read, write")
	tests := []struct {
		name string
		// extra holds the grant lines the row adds to the probe's grants.
		extra string
		// env holds the entries the row adds to the test's environment, which choose the start's layout.
		env  []string
		want tenterResult
	}{
		{"WithoutNamespacesReadOnDevptsIsRefused", pathGrant("pts", "/dev/pts", "read"), withoutNamespaces,
			tenterResult{stderr: namespacesNotEnforced + reachRefusal("pts"), status: exitRefused}},
		{"WithoutNamespacesExecOnDevIsRefused", pathGrant("dev", "/dev", "exec"), withoutNamespaces,
			tenterResult{stderr: namespacesNotEnforced + reachRefusal("dev"), status: exitRefused}},
		{"WithoutNamespacesPtmxTtyAndNullStart",
			pathGrant("ptmx", "/dev/ptmx", "read, write, ioctl") + pathGrant("tty", "/dev/tty", "read, write, ioctl"),
			withoutNamespaces, tenterResult{stderr: namespacesNotEnforced}},
		{"WithNamespacesAnUnheldEntryIsRefused", unheldEntry, nil,
			tenterResult{stderr: entryRefusal, status: exitRefused}},
		{"WithoutNamespacesAnUnheldEntryIsRefused", unheldEntry, withoutNamespaces,
			tenterResult{stderr: namespacesNotEnforced + entryRefusal, status: exitRefused}},
		{"NestedAnUnheldEntryIsRefused", unheldEntry, nested,
			tenterResult{stderr: nestedLine + "\n" + entryRefusal, status: exitRefused}},
		{"NestedGrantOnDevptsStarts", pathGrant("pts", "/dev/pts", "read, write, ioctl"), nested,
			tenterResult{stderr: nestedLine + "\n"}},
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config := writeConfigDir(t, devptsGrants(self, tt.extra))
			env := withConfigDir(append(os.Environ(), tt.env...), config)

			got := runTenterChild(t, env, "run", "--", "sh", "-c", "true")

			if got != tt.want {
				t.Errorf("tenter run left %+v; want %+v", got, tt.want)
			}
		})
	}
}

// runDevptsOperation runs the operation args[0] names, with the path args[1] where it takes one.
func runDevptsOperation(args []string) int {
	switch args[0] {
	case devptsOpenOperation:
		fmt.Println(outcome(openAndClose(args[1], os.O_RDWR|syscall.O_NOCTTY)))
	case devptsPairOperation:
		line, err := carryLineOverNewPseudoTerminal()
		if err != nil {
			fmt.Println(outcome(err))
			return 0
		}
		fmt.Printf("pair %q\n", line)
	case devptsMountsOperation:
		mountinfo, err := os.ReadFile("/proc/self/mountinfo")
		if err != nil {
			fmt.Println(err)
			return 1
		}
		fmt.Println(devptsDevices(mountinfo))
	default:
		fmt.Println("unknown operation", args[0])
		return 1
	}
	return 0
}

// carryLineOverNewPseudoTerminal opens a new pseudo-terminal through /dev/ptmx and its secondary side under /dev/pts.
// It writes a line on the primary side and answers the line the secondary side reads, without its newline.
func carryLineOverNewPseudoTerminal() (string, error) {
	primary, secondary, err := newPseudoTerminal()
	if err != nil {
		return "", err
	}
	defer primary.Close()
	defer secondary.Close()
	if _, err := primary.WriteString("ping\n"); err != nil {
		return "", err
	}
	if err := secondary.SetReadDeadline(time.Now().Add(confinedDeadline)); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(secondary).ReadString('\n')
	return strings.TrimSuffix(line, "\n"), err
}

// devptsDevices answers the devices of the devpts mounts mountinfo lists, each once, sorted and joined by spaces.
// mountinfo is the content of a /proc mountinfo file.
func devptsDevices(mountinfo []byte) string {
	var devices []string
	for _, line := range strings.Split(string(mountinfo), "\n") {
		fields, filesystem, found := strings.Cut(line, " - ")
		if !found || !strings.HasPrefix(filesystem, "devpts ") {
			continue
		}
		if mount := strings.Fields(fields); len(mount) > 2 {
			devices = append(devices, mount[2])
		}
	}
	slices.Sort(devices)
	return strings.Join(slices.Compact(devices), " ")
}

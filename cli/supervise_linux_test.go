//go:build linux

// supervise_linux_test.go covers the start's refusals that need no namespace:
// a namespace start the kernel refuses, and a namespace holding more than lo.

package cli

import (
	"bytes"
	"os/exec"
	"syscall"
	"testing"
)

func TestRefusedNamespaceStartExits125WithOneLine(t *testing.T) {
	t.Parallel()
	refused := confinement{startChild: func(*exec.Cmd) error { return syscall.EPERM }}
	var stderr bytes.Buffer
	command := Command()
	command.SetErr(&stderr)
	spec := childSpec{Program: "/bin/true", Args: []string{"true"}}
	status, err := superviseChild(spec, nil, refused, newMountPoint(command, command))
	const want = "tenter: start the confined child in new user, network and PID namespaces: operation not permitted; " +
		"the kernel or a security module refuses the program's namespaces; " +
		"way forward: allow unprivileged user namespaces through `kernel.unprivileged_userns_clone`, " +
		"`user.max_user_namespaces` and `kernel.apparmor_restrict_unprivileged_userns`"
	if status != exitRefused || err == nil || oneLine(err) != want {
		t.Errorf("superviseChild() with a refused start = %d, %v; want %d and %q", status, err, exitRefused, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("superviseChild() with a refused start printed %q; want the refusal left to its caller", stderr.String())
	}
}

func TestCheckOnlyLoopbackRefusesANamespaceHoldingMore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		names   []string
		wantErr string
	}{
		{"LoAlonePasses", []string{"lo"}, ""},
		{"AnotherInterfaceIsRefused", []string{"lo", "eth0"},
			`tenter: the program's network namespace holds the interfaces ["lo" "eth0"], where a new one holds lo alone`},
		{"NoInterfaceIsRefused", nil,
			`tenter: the program's network namespace holds the interfaces [], where a new one holds lo alone`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := checkOnlyLoopback(tt.names)
			if got := errorText(err); got != tt.wantErr {
				t.Errorf("checkOnlyLoopback(%q) = %q; want %q", tt.names, got, tt.wantErr)
			}
		})
	}
}

// errorText answers the text of err, or empty for no error.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

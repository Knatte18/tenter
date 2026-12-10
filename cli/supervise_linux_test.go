//go:build linux

// supervise_linux_test.go covers the start's refusals and endings that need no namespace:
// a namespace start the kernel refuses, a namespace holding more than lo, and the watch events that end a start.

package cli

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

func TestRefusedNamespaceStartExits125WithOneLine(t *testing.T) {
	t.Parallel()
	refused := confinement{startChild: func(*exec.Cmd) error { return syscall.EPERM }}
	var stderr bytes.Buffer
	command := Command()
	command.SetErr(&stderr)
	spec := childSpec{Program: "/bin/true", Args: []string{"true"}}
	status, err := superviseChild(spec, tenter.ReadOnlyPlan{}, nil, refused, newMountPoint(command, command))
	const want = "tenter: start the confined child in new user, mount, network and PID namespaces: operation not permitted; " +
		"the kernel or a security module refuses the program's namespaces; " +
		"way forward: allow unprivileged user namespaces through `kernel.unprivileged_userns_clone`, " +
		"`user.max_user_namespaces` and `kernel.apparmor_restrict_unprivileged_userns`, " +
		"and mount namespaces through `user.max_mnt_namespaces`"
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

func TestWatchEventsEndTheStartForAWatchedNameOrALostEvent(t *testing.T) {
	t.Parallel()
	watch := &replaceWatch{
		watched: map[int32]map[string]string{1: {"config": "/r/config"}},
		paths:   []string{"/r", "/r/config"},
	}
	// event answers the bytes of one inotify event, a name padded with NULs to 16 bytes.
	event := func(watchDescriptor int32, mask uint32, name string) []byte {
		length := 0
		if name != "" {
			length = 16
		}
		encoded := make([]byte, unix.SizeofInotifyEvent+length)
		binary.NativeEndian.PutUint32(encoded[0:4], uint32(watchDescriptor))
		binary.NativeEndian.PutUint32(encoded[4:8], mask)
		binary.NativeEndian.PutUint32(encoded[12:16], uint32(length))
		copy(encoded[unix.SizeofInotifyEvent:], name)
		return encoded
	}
	tests := []struct {
		name    string
		events  []byte
		wantErr string
	}{
		{"AnUnwatchedNameEndsNothing", event(1, unix.IN_CREATE, "other"), ""},
		{"AWatchedNameEndsTheStart", event(1, unix.IN_MOVED_TO, "config"),
			"tenter: a process outside the start replaced, removed or renamed /r/config, " +
				"a read-only path or pin, so its mount no longer holds; the start is ended; " +
				"check the entry at /r/config, which the program may have written"},
		{"ALostEventEndsTheStart", event(-1, unix.IN_Q_OVERFLOW, ""),
			"tenter: the watch on the read-only paths and pins lost events, " +
				"so a process outside the start may have replaced one; the start is ended; check each of /r, /r/config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := errorText(watch.replacedIn(tt.events)); got != tt.wantErr {
				t.Errorf("replacedIn() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

func TestLastReplacementAnswersAReplaceMadeBeforeIt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		remove bool
		// wantErr is the line, with {path} standing for the watched path; empty for no replace.
		wantErr string
	}{
		{"ARemovedPathIsAnswered", true,
			"tenter: a process outside the start replaced, removed or renamed {path}, " +
				"a read-only path or pin, so its mount no longer holds; the start is ended; " +
				"check the entry at {path}, which the program may have written"},
		{"AnUntouchedPathAnswersNothing", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config")
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			watch, err := watchReadOnlyPaths(tenter.ReadOnlyPlan{Pins: []string{path}})
			if err != nil {
				t.Fatal(err)
			}
			defer watch.close()
			if tt.remove {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			want := strings.ReplaceAll(tt.wantErr, "{path}", path)
			if got := errorText(watch.lastReplacement()); got != want {
				t.Errorf("lastReplacement() = %q; want %q", got, want)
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

//go:build linux

// unixlistener_linux_test.go covers the bind of the unix listener: its file's mode, and what it finds at its path.

package proxy_test

import (
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/proxy"
)

func TestListenUnixReplacesAStaleSocketAlone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// prepare puts what the row needs at path before the listen.
		prepare func(t *testing.T, path string)
		// wantErr is the listen's refusal, with {path} standing for the socket's path; empty for a listen that binds.
		wantErr string
	}{
		{"MissingPathIsBound", func(*testing.T, string) {}, ""},
		{"StaleSocketFileIsReplaced", leaveStaleSocket, ""},
		{"ServedSocketIsRefused", serveSocket, "the socket {path} accepts connections, so another process serves it"},
		{"RegularFileIsRefused", writeRegularFile, "{path} is no socket, so the proxy does not replace it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(shortTempDir(t), "proxy.sock")
			tt.prepare(t, path)

			listener, err := proxy.ListenUnix(path)

			if tt.wantErr != "" {
				if want := strings.ReplaceAll(tt.wantErr, "{path}", path); err == nil || err.Error() != want {
					t.Fatalf("ListenUnix() error = %v; want %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("ListenUnix() error = %v; want nil", err)
			}
			defer listener.Close()
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if want := fs.ModeSocket | 0o700; info.Mode() != want {
				t.Errorf("the socket file has the mode %v; want %v", info.Mode(), want)
			}
			connection, err := net.Dial("unix", path)
			if err != nil {
				t.Fatalf("connect to the listener: %v", err)
			}
			connection.Close()
		})
	}
}

// shortTempDir answers a new directory the test's cleanup removes.
// A unix socket's path holds at most 107 bytes, more than a test's own temp directory leaves room for.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tenter")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// leaveStaleSocket leaves a socket file of mode 0755 at path that no process serves, as a killed start leaves one.
func leaveStaleSocket(t *testing.T, path string) {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// serveSocket serves a unix socket at path for the rest of t.
func serveSocket(t *testing.T, path string) {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
}

// writeRegularFile writes an empty regular file at path.
func writeRegularFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

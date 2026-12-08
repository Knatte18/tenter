//go:build linux && (amd64 || arm64)

// restrict_linux_test.go covers the restriction in a child process, which it leaves restricted.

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

func init() {
	childBodies[writeInheritedChild] = writeThroughInheritedDescriptor
}

// writeThroughInheritedDescriptor restricts the process with no rule granted and writes through inheritedFD.
// It prints `ok` or the name of the errno the write got.
func writeThroughInheritedDescriptor() int {
	if err := landlock.Restrict(nil, landlock.TCPUnfenced); err != nil {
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

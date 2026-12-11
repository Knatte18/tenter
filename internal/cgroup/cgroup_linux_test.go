//go:build linux

// cgroup_linux_test.go proves on the machine running the tests what a git_check start needs of it:
// a cgroup made below the process's own, a child started into it through clone3, and its kill and removal.

package cgroup_test

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/cgroup"
)

func TestAChildStartedIntoACgroupBelowTheOwnOneDiesByItsKillAndTheCgroupIsRemoved(t *testing.T) {
	t.Parallel()
	// Every failure up to the child's start means the machine refuses every git_check start, so none skips.
	own, err := cgroup.OwnDirectory()
	if err != nil {
		t.Fatalf("find the test process's own cgroup, which a git_check start needs: %v", err)
	}
	suffix := make([]byte, 8)
	_, _ = rand.Read(suffix)
	dir := filepath.Join(own, "tenter-test-"+hex.EncodeToString(suffix))
	file, err := cgroup.Create(dir)
	if err != nil {
		t.Fatalf("create a cgroup below the own cgroup %s, which a git_check start needs writable: %v", own, err)
	}
	defer file.Close()
	t.Cleanup(func() { _ = cgroup.Remove(dir) })
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatalf("create a cgroup below %s: %v", dir, err)
	}
	child := exec.Command("sleep", "60")
	child.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(file.Fd())}
	if err := child.Start(); err != nil {
		t.Fatalf("start a child into the cgroup %s through clone3, which a git_check start needs allowed: %v", dir, err)
	}
	membership, err := os.ReadFile("/proc/" + strconv.Itoa(child.Process.Pid) + "/cgroup")
	if err != nil {
		_ = child.Process.Kill()
		t.Fatal(err)
	}
	if want := strings.TrimPrefix(dir, own); !strings.HasSuffix(strings.TrimSpace(string(membership)), want) {
		t.Errorf("the child's cgroup is %q; want one ending %s", membership, want)
	}

	killErr := cgroup.Kill(dir)

	waitErr := child.Wait()
	if killErr != nil {
		t.Errorf("Kill() = %v; want the cgroup emptied", killErr)
	}
	var exit *exec.ExitError
	if !errors.As(waitErr, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Errorf("the child ended with %v; want SIGKILL", waitErr)
	}
	if err := cgroup.Remove(dir); err != nil {
		t.Errorf("Remove() = %v; want the cgroup and the one below it removed", err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the cgroup directory after Remove: %v; want it gone", err)
	}
}

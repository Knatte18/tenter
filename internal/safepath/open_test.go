// open_test.go tests that a link put into a path after it was looked up is not followed.

package safepath_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/safepath"
)

func TestNoLinkInAPathIsFollowed(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "target")
	if err := safepath.MakeFolder(filepath.Join(target, "inner")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}

	opened, err := safepath.OpenToRead(filepath.Join(target, "inner"))
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	want, err := os.Stat(filepath.Join(target, "inner"))
	if err != nil {
		t.Fatal(err)
	}
	if info, err := opened.Stat(); err != nil || !os.SameFile(info, want) {
		t.Errorf("OpenToRead opened %v, %v; want %v", info, err, want)
	}
	for _, path := range []string{"link", "link/inner"} {
		if _, err := safepath.OpenToRead(filepath.Join(base, path)); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("OpenToRead(%s): error = %v; want ELOOP", path, err)
		}
	}
	if err := safepath.MakeFolder(filepath.Join(base, "link", "new")); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("MakeFolder through a link: error = %v; want ENOTDIR", err)
	}
	if _, err := os.Lstat(filepath.Join(target, "new")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("MakeFolder left something behind the link: %v", err)
	}
}

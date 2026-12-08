// openbeneath_linux_test.go covers the symlink-free opens over a temp directory.

package beneath_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/beneath"
)

// beneathFixture is a root holding the file dir/file, with links out of it to a file outside it.
type beneathFixture struct {
	// root is the directory the opens resolve beneath.
	root string
	// outsideFile is a file outside root that every link leads to.
	outsideFile string
}

// newBeneathFixture builds a root holding dir/file and a fifo, with the links leaf-link and dir-link to outside it.
func newBeneathFixture(t *testing.T) beneathFixture {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "dir"), outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	outsideFile := filepath.Join(outside, "secret")
	writeContent(t, outsideFile, "outside")
	writeContent(t, filepath.Join(root, "dir", "file"), "inside")
	makeSymlink(t, outsideFile, filepath.Join(root, "leaf-link"))
	makeSymlink(t, outside, filepath.Join(root, "dir-link"))
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	return beneathFixture{root: root, outsideFile: outsideFile}
}

func TestOpenBeneathOpensOnlyBeneathRootWithoutLinks(t *testing.T) {
	t.Parallel()
	fixture := newBeneathFixture(t)

	t.Run("RegularFileOpens", func(t *testing.T) {
		t.Parallel()
		file, err := beneath.OpenBeneath(fixture.root, "dir/file", os.O_RDONLY, 0)
		if err != nil {
			t.Fatalf("OpenBeneath(dir/file) error = %v; want nil", err)
		}
		defer file.Close()
		if got := readAll(t, file); got != "inside" {
			t.Errorf("OpenBeneath(dir/file) read %q; want %q", got, "inside")
		}
	})

	for _, rel := range []string{"leaf-link", "dir-link/secret", "../outside/secret"} {
		t.Run("Refuses_"+rel, func(t *testing.T) {
			t.Parallel()
			file, err := beneath.OpenBeneath(fixture.root, rel, os.O_RDWR, 0)
			if err == nil {
				file.Close()
				t.Fatalf("OpenBeneath(%q) error = nil; want a refusal", rel)
			}
			if got := readContent(t, fixture.outsideFile); got != "outside" {
				t.Errorf("the outside file holds %q after OpenBeneath(%q); want it unchanged", got, rel)
			}
		})
	}
}

func TestOpenRegularBeneathOpensOnlyARegularFileBeneathRoot(t *testing.T) {
	t.Parallel()
	fixture := newBeneathFixture(t)

	t.Run("RegularFileOpens", func(t *testing.T) {
		t.Parallel()
		file, err := beneath.OpenRegularBeneath(fixture.root, filepath.Join(fixture.root, "dir", "file"))
		if err != nil {
			t.Fatalf("OpenRegularBeneath(dir/file) error = %v; want nil", err)
		}
		defer file.Close()
		if got := readAll(t, file); got != "inside" {
			t.Errorf("OpenRegularBeneath(dir/file) read %q; want %q", got, "inside")
		}
	})

	t.Run("AbsentFileIsNotExist", func(t *testing.T) {
		t.Parallel()
		_, err := beneath.OpenRegularBeneath(fixture.root, filepath.Join(fixture.root, "absent"))
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("OpenRegularBeneath(absent) error = %v; want one matching fs.ErrNotExist", err)
		}
	})

	for _, rel := range []string{"leaf-link", "dir-link/secret", "fifo", "dir"} {
		t.Run("Refuses_"+rel, func(t *testing.T) {
			t.Parallel()
			file, err := beneath.OpenRegularBeneath(fixture.root, filepath.Join(fixture.root, rel))
			if err == nil {
				file.Close()
				t.Fatalf("OpenRegularBeneath(%q) error = nil; want a refusal", rel)
			}
		})
	}
}

// writeContent writes content to the file at path.
func writeContent(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readContent answers the content of the file at path.
func readContent(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// readAll answers everything left to read from file.
func readAll(t *testing.T, file *os.File) string {
	t.Helper()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// makeSymlink creates link as a symbolic link to target.
func makeSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

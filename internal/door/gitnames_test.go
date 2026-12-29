// gitnames_test.go tests which .git a tent can see in a folder, also one that was made after its list.

package door

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/place"
)

func TestGitFoldersMadeLaterAreSeen(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	makeFolders := func(folders ...string) {
		t.Helper()
		for _, folder := range folders {
			if err := os.MkdirAll(filepath.Join(base, folder), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	makeFolders("project/main/.git", "project/.vscode", "project/library", "project/shut", "project/hidden",
		"cache/package", "cache/mine", "project/shut/cache/.vscode")
	list := place.List{}
	for _, one := range []struct {
		path string
		kind place.Kind
	}{
		{"cache", place.Write},
		{"project", place.Write},
		{"project/.vscode", place.Write},
		{"project/library", place.Read},
		{"project/shut", place.ClosedFolder},
		{"project/shut/cache", place.Write},
	} {
		list.Places = append(list.Places, place.Place{Path: filepath.Join(base, one.path), Kind: one.kind})
	}

	makeFolders("project/new/.git/deep/.git", "project/library/.git", "project/shut/.git",
		"cache/package/.git", "project/shut/cache/deep/.git")
	hidden := filepath.Join(base, "project", "hidden")
	if err := os.Chmod(hidden, 0); err != nil {
		t.Fatal(err)
	}
	// The folder's removal at the end needs the right again.
	t.Cleanup(func() { _ = os.Chmod(hidden, 0o755) })
	got := gitNames(list, filepath.Join(base, "project"))
	for i := range got {
		got[i] = strings.TrimPrefix(got[i], base+"/")
	}
	slices.Sort(got)
	want := []string{"project/library/.git", "project/main/.git", "project/new/.git", "project/shut/cache/deep/.git"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("gitNames =\n%q; want\n%q", got, want)
	}
}

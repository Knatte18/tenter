// packs_test.go tests the list of checksums, and how copies of packs are made, replaced and kept.

package packs_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Knatte18/tenter/internal/packs"
)

// sumOf returns the checksum of a pack with the content given, and with folder as its files beside, sorted by path.
func sumOf(content string, folder ...[2]string) string {
	for _, file := range folder {
		content += fmt.Sprintf("\x00%s\x00%x", file[0], sha256.Sum256([]byte(file[1])))
	}
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func TestEachShippedPackHasItsChecksumLast(t *testing.T) {
	t.Parallel()
	shipped := packs.Shipped()
	files, err := filepath.Glob("shipped/*.yaml")
	if err != nil || len(files) == 0 || len(files) != len(shipped.Checksums) {
		t.Fatalf("shipped packs = %v, %v; want one for each of %d lists", files, err, len(shipped.Checksums))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".yaml")
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var beside [][2]string
		err = filepath.WalkDir(filepath.Join("shipped", name), func(path string, entry fs.DirEntry, err error) error {
			if os.IsNotExist(err) || err == nil && entry.IsDir() {
				return nil
			} else if err != nil {
				return err
			}
			content, err := os.ReadFile(path)
			beside = append(beside, [2]string{strings.TrimPrefix(path, "shipped/"), string(content)})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		want := sumOf(string(content), beside...)
		if known := shipped.Checksums[name]; len(known) == 0 || known[len(known)-1] != want {
			t.Errorf("%s: the last checksum of %v is not %s; add it last", file, known, want)
		}
	}
}

// newCollection returns packs with earlier versions: plain has only a file now, and both has a folder too.
func newCollection() packs.Collection {
	return packs.Collection{
		Files: fstest.MapFS{
			"plain.yaml":     {Data: []byte("plain 3")},
			"both.yaml":      {Data: []byte("both 2")},
			"both/deep/file": {Data: []byte("file 2")},
		},
		Checksums: map[string][]string{
			"plain": {sumOf("plain 1"), sumOf("plain 2", [2]string{"plain/old", "old"}), sumOf("plain 3")},
			"both": {
				sumOf("both 1", [2]string{"both/file", "file 1"}),
				sumOf("both 2", [2]string{"both/deep/file", "file 2"}),
			},
		},
	}
}

// tree is what a folder holds: the content of each file by its path, and the target of each link after "-> ".
type tree map[string]string

// write makes the files and links in folder.
func (files tree) write(t *testing.T, folder string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		if target, isLink := strings.CutPrefix(content, "-> "); isLink {
			err = os.Symlink(target, path)
		} else {
			err = os.WriteFile(path, []byte(content), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// readTree returns what lies in folder. A folder with nothing in it is a name that ends in a slash.
func readTree(t *testing.T, folder string) tree {
	t.Helper()
	found := tree{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == folder {
			return err
		}
		name := strings.TrimPrefix(path, folder+"/")
		if entry.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			found[name] = "-> " + target
			return err
		}
		if entry.IsDir() {
			inner, err := os.ReadDir(path)
			if len(inner) == 0 {
				found[name+"/"] = ""
			}
			return err
		}
		content, err := os.ReadFile(path)
		found[name] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestUpdateReplacesOldCopiesAndKeepsChangedOnes(t *testing.T) {
	t.Parallel()
	newest := tree{"packs/plain.yaml": "plain 3", "packs/both.yaml": "both 2", "packs/both/deep/file": "file 2"}
	tests := []struct {
		name   string
		before tree
		want   packs.Updated
		// after leaves out the packs that are the newest.
		after tree
	}{
		{name: "missing", want: packs.Updated{Copied: []string{"plain", "both"}}},
		{name: "newest", before: newest},
		{
			name:   "older",
			before: tree{"packs/plain.yaml": "plain 1", "packs/both.yaml": "both 1", "packs/both/file": "file 1"},
			want:   packs.Updated{Replaced: []string{"plain", "both"}},
		},
		{
			name:   "older with a folder that the newest lacks",
			before: tree{"packs/plain.yaml": "plain 2", "packs/plain/old": "old"},
			want:   packs.Updated{Copied: []string{"both"}, Replaced: []string{"plain"}},
		},
		{
			name: "changed file and changed folder",
			before: tree{"packs/plain.yaml": "mine", "packs/both.yaml": "both 1", "packs/both/file": "mine",
				"packs/both/odd\xff": "mine"},
			want: packs.Updated{Kept: []string{"plain", "both"}},
			after: tree{
				"packs/plain.yaml": "mine", "packs/both.yaml": "both 1", "packs/both/file": "mine", "packs/both/odd\xff": "mine",
				"records/packs/plain.yaml": "plain 3", "records/packs/both.yaml": "both 2", "records/packs/both/deep/file": "file 2",
			},
		},
		{
			name: "folder beside a pack without one, and a link",
			before: tree{"packs/plain.yaml": "plain 3", "packs/plain/extra": "mine", "packs/both.yaml": "-> ../outside",
				"outside": "both 1", "records/packs/plain.yaml": "-> ../../outside", "records/ready": "-> ../elsewhere",
				"elsewhere/file": "mine"},
			want: packs.Updated{Kept: []string{"plain", "both"}},
			after: tree{"packs/plain.yaml": "plain 3", "packs/plain/extra": "mine", "packs/both.yaml": "-> ../outside",
				"outside": "both 1", "records/ready": "-> ../elsewhere", "elsewhere/file": "mine",
				"records/packs/plain.yaml": "plain 3", "records/packs/both.yaml": "both 2", "records/packs/both/deep/file": "file 2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := t.TempDir()
			folders := packs.Folders{Packs: filepath.Join(project, "packs"), Records: filepath.Join(project, "records")}
			if err := os.Mkdir(folders.Records, 0o755); err != nil {
				t.Fatal(err)
			}
			tt.before.write(t, project)
			got, err := newCollection().Update([]string{"plain", "both"}, folders)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Update = %+v; want %+v", got, tt.want)
			}
			want := tt.after
			if want == nil {
				want = newest
			}
			after := readTree(t, project)
			delete(after, "records/")
			if !reflect.DeepEqual(after, want) {
				t.Errorf("the project holds\n%q; want\n%q", after, want)
			}
		})
	}
}

func TestMoveThatWasCutOffIsFinished(t *testing.T) {
	t.Parallel()
	whole := tree{"packs/both.yaml": "both 2", "packs/both/deep/file": "file 2"}
	tests := []struct {
		name          string
		before, after tree
		// reason is part of the error, and empty when the move is finished.
		reason string
	}{
		{
			name: "before the first move",
			before: tree{"packs/both.yaml": "both 1", "packs/both/file": "file 1",
				"records/move/both.yaml": "both 2", "records/move/both/deep/file": "file 2"},
			after: whole,
		},
		{
			name:   "between the two moves",
			before: tree{"packs/both.yaml": "both 1", "packs/both/deep/file": "file 2", "records/move/both.yaml": "both 2"},
			after:  whole,
		},
		{
			name:   "pack that was never shipped",
			before: tree{"packs/both.yaml": "both 1", "packs/both/file": "file 1", "records/move/both.yaml": "write: [~]"},
			after:  tree{"packs/both.yaml": "both 1", "packs/both/file": "file 1", "records/move/both.yaml": "write: [~]"},
			reason: "does not know",
		},
		{
			name:   "link in place of the folder for packs",
			before: tree{"packs": "-> elsewhere", "elsewhere/file": "mine", "records/move/plain.yaml": "plain 3"},
			after:  tree{"packs": "-> elsewhere", "elsewhere/file": "mine", "records/move/plain.yaml": "plain 3"},
			reason: "must be a folder",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := t.TempDir()
			tt.before.write(t, project)
			folders := packs.Folders{Packs: filepath.Join(project, "packs"), Records: filepath.Join(project, "records")}
			err := newCollection().FinishMove(folders)
			if (err == nil) != (tt.reason == "") || err != nil && !strings.Contains(err.Error(), tt.reason) {
				t.Errorf("FinishMove: error = %v; want %q", err, tt.reason)
			}
			hasMove, err := packs.HasMove(folders.Records)
			if err != nil || hasMove != (tt.reason != "") {
				t.Errorf("HasMove = %v, %v after the move", hasMove, err)
			}
			after := readTree(t, project)
			delete(after, "records/")
			if !reflect.DeepEqual(after, tt.after) {
				t.Errorf("the project holds\n%q; want\n%q", after, tt.after)
			}
		})
	}
}

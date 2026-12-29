// packs_test.go tests the list of checksums.

package packs_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
			t.Errorf("%s: the last checksum of %v is not %s; add it last in checksums.txt", file, known, want)
		}
		if isUnchanged, err := shipped.IsUnchanged(name, "shipped"); err != nil || !isUnchanged {
			t.Errorf("IsUnchanged(%q, shipped) = %t, %v; want true", name, isUnchanged, err)
		}
	}
}

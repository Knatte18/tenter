// packs_test.go tests the list of checksums and the copying of missing packs.

package packs_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/packs"
)

func TestEachShippedPackHasItsChecksumLast(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("shipped/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("shipped packs = %v, %v; want some", files, err)
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		want := hex.EncodeToString(sum[:])
		known := packs.Checksums(strings.TrimSuffix(filepath.Base(file), ".yaml"))
		if len(known) == 0 || known[len(known)-1] != want {
			t.Errorf("%s: the last checksum of %v is not %s; add it last", file, known, want)
		}
	}
}

func TestOnlyMissingPacksAreCopied(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	packsFolder, readyFolder := filepath.Join(project, "packs"), filepath.Join(project, "ready")
	if err := os.Mkdir(packsFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	changed := filepath.Join(packsFolder, "go.yaml")
	if err := os.WriteFile(changed, []byte("commands: [go]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(project, "outside")
	if err := os.WriteFile(outside, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(readyFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(readyFolder, "default.yaml")); err != nil {
		t.Fatal(err)
	}

	copied, err := packs.CopyMissing([]string{"default", "go"}, packsFolder, readyFolder)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"default"}; !reflect.DeepEqual(copied, want) {
		t.Errorf("copied = %v; want %v", copied, want)
	}
	if content, err := os.ReadFile(changed); err != nil || string(content) != "commands: [go]\n" {
		t.Errorf("the changed pack holds %q, %v; want it as it was", content, err)
	}
	shipped, err := os.ReadFile("shipped/default.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(packsFolder, "default.yaml")); err != nil || string(content) != string(shipped) {
		t.Errorf("the copied pack differs from the shipped one, error %v", err)
	}
	if info, err := os.Lstat(filepath.Join(packsFolder, "default.yaml")); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the copied pack is no ordinary file: %v, %v", info, err)
	}
	if content, err := os.ReadFile(outside); err != nil || string(content) != "mine" {
		t.Errorf("the file behind the link holds %q, %v; want it as it was", content, err)
	}

	elsewhere, link := t.TempDir(), filepath.Join(project, "link")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	for _, folders := range [][2]string{{link, readyFolder}, {filepath.Join(project, "more"), link}} {
		if _, err := packs.CopyMissing([]string{"git"}, folders[0], folders[1]); err == nil {
			t.Errorf("CopyMissing took a link among %v", folders)
		}
		if written, err := os.ReadDir(elsewhere); err != nil || len(written) > 0 {
			t.Errorf("CopyMissing wrote %v through a link, error %v", written, err)
		}
	}
}

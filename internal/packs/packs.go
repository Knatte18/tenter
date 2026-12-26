// Package packs holds the packs that are shipped with tenter, and copies them into a project.
package packs

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed shipped/*.yaml
var shipped embed.FS

// checksums holds the SHA-256 of every version of each pack ever shipped, oldest first.
// No released version is ever taken out, since its checksum shows that nobody has changed a copy of it.
var checksums = map[string][]string{
	"default": {"8da7ccd420ac2b5963a6b05abc0195992c2a6fd8ea5d682cbf080398b53db552"},
	"dotnet":  {"ffa57c4e05718cfd6cd7be25128949c05adf6220c21651d7a53630f0fce5829e"},
	"git":     {"ec2feabd869e5ec38ea22e3cd3bd13c69bbb7d478f335f3ea591f79a02625577"},
	"go":      {"15c715f32a6bbc59c821f54aafcfb8fa8a6cfccfd1fb8c0ad46f25eb4f8bdab1"},
}

// FileName returns the name of the file that holds the pack name.
func FileName(name string) string {
	return name + ".yaml"
}

// IsShipped reports whether a pack of that name is shipped with tenter.
func IsShipped(name string) bool {
	_, known := checksums[name]
	return known
}

// Shipped returns the content of the pack as this version of tenter ships it.
// The name must be that of a shipped pack.
func Shipped(name string) ([]byte, error) {
	return shipped.ReadFile("shipped/" + FileName(name))
}

// Checksums returns the SHA-256, in hexadecimal, of every version of the pack ever shipped, oldest first.
func Checksums(name string) []string {
	return checksums[name]
}

// CopyMissing copies each of the shipped packs in names that packsFolder lacks into it, and returns the names it copied.
// Every name must be that of a shipped pack.
// A pack that is there stays as it is, whatever it holds.
// The caller must be the only one that writes in readyFolder, which must lie on the same disk as packsFolder.
// Each of the two folders is made when it is missing.
// The folder around each must exist, and neither may be a link or a file.
// A reader of packsFolder never finds a part of a pack.
func CopyMissing(names []string, packsFolder, readyFolder string) ([]string, error) {
	var copied []string
	for _, name := range names {
		target := filepath.Join(packsFolder, FileName(name))
		if _, err := os.Lstat(target); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return copied, err
		}
		if err := copyPack(name, target, readyFolder); err != nil {
			return copied, fmt.Errorf("copy the pack %s: %w", name, err)
		}
		copied = append(copied, name)
	}
	return copied, nil
}

// copyPack makes the pack ready in readyFolder and moves it to target.
func copyPack(name, target, readyFolder string) error {
	content, err := Shipped(name)
	if err != nil {
		return err
	}
	for _, folder := range []string{filepath.Dir(target), readyFolder} {
		if err := makeFolder(folder); err != nil {
			return err
		}
	}
	ready := filepath.Join(readyFolder, FileName(name))
	if err := writeNewFile(ready, content); err != nil {
		return err
	}
	return os.Rename(ready, target)
}

// makeFolder makes folder when it is missing, and refuses a link or a file in its place.
func makeFolder(folder string) error {
	if err := os.Mkdir(folder, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(folder)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be a folder, and not a link or a file: remove it", folder)
	}
	return nil
}

// writeNewFile puts content in a new file, in place of whatever has its name, and never writes through a link.
func writeNewFile(path string, content []byte) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Close())
}

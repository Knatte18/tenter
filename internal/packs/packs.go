// Package packs holds the packs that are shipped with tenter.
// It tells which copies in a project are as some version shipped them, and whether the copying of one was cut off.
// A pack is a file, and often a folder of the same name beside it. The two count as one.
package packs

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed shipped
var shippedFiles embed.FS

// shippedChecksums has a line for every version of each pack ever shipped, oldest first: its name and its checksum.
// No released version is ever taken out, since its checksum shows that nobody has changed a copy of it.
//
//go:embed checksums.txt
var shippedChecksums string

// Collection is the packs that one version of tenter ships.
type Collection struct {
	// Files holds the file and the folder of each pack at its top.
	Files fs.FS
	// Checksums holds the checksum of every version of each pack ever shipped, oldest first.
	// The last one is that of the pack in Files.
	Checksums map[string][]string
}

// Shipped returns the packs that this version of tenter ships.
func Shipped() Collection {
	files, err := fs.Sub(shippedFiles, "shipped")
	if err != nil {
		panic(err)
	}
	checksums := map[string][]string{}
	for line := range strings.Lines(shippedChecksums) {
		name, sum, _ := strings.Cut(strings.TrimSpace(line), " ")
		checksums[name] = append(checksums[name], sum)
	}
	return Collection{Files: files, Checksums: checksums}
}

// FileName returns the name of the file that holds the pack name.
func FileName(name string) string {
	return name + ".yaml"
}

// OwnCopies returns the folder in recordsFolder that holds the shipped version of each pack that was kept.
func OwnCopies(recordsFolder string) string {
	return filepath.Join(recordsFolder, "packs")
}

// HasMove reports whether a pack in recordsFolder was cut off on its way into place.
func HasMove(recordsFolder string) (bool, error) {
	_, err := os.Lstat(filepath.Join(recordsFolder, "move"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Has reports whether a pack of that name is shipped.
func (shipped Collection) Has(name string) bool {
	_, known := shipped.Checksums[name]
	return known
}

// File returns the content of the pack's file. The name must be that of a shipped pack.
func (shipped Collection) File(name string) ([]byte, error) {
	return fs.ReadFile(shipped.Files, FileName(name))
}

// Folder returns the files in the folder beside the pack's file. The name must be that of a shipped pack.
func (shipped Collection) Folder(name string) fs.FS {
	folder, err := fs.Sub(shipped.Files, name)
	if err != nil {
		panic(err)
	}
	return folder
}

// IsUnchanged reports whether the copy of a pack in packsFolder is one that was shipped at some time.
func (shipped Collection) IsUnchanged(name, packsFolder string) (bool, error) {
	sum, err := checksum(os.DirFS(packsFolder), name)
	return err == nil && slices.Contains(shipped.Checksums[name], sum), err
}

// checksum returns the checksum, in hexadecimal, of the pack whose file and folder lie in copies.
// That of a pack without a folder is the SHA-256 of its file.
// It is empty for a pack that holds anything but ordinary files with names in valid UTF-8, which no shipped pack does.
func checksum(copies fs.FS, name string) (string, error) {
	info, err := fs.Lstat(copies, FileName(name))
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	content, err := fs.ReadFile(copies, FileName(name))
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	sum.Write(content)
	err = walkFolder(copies, name, func(file string, content []byte) error {
		// Neither YAML nor a name can hold a zero byte, so no two packs give the same bytes.
		_, err := fmt.Fprintf(sum, "\x00%s\x00%x", file, sha256.Sum256(content))
		return err
	})
	if errors.Is(err, errOddFile) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// errOddFile means that the folder of a pack holds something that no shipped pack does:
// neither a folder nor an ordinary file, or a name that is not valid UTF-8.
var errOddFile = errors.New("not an ordinary file")

// walkFolder calls use for each file in the folder of a pack, in the order of their paths.
// A pack without a folder has no files.
func walkFolder(folders fs.FS, name string, use func(file string, content []byte) error) error {
	top, err := fs.Lstat(folders, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if !top.IsDir() {
		return errOddFile
	}
	return fs.WalkDir(folders, name, func(file string, entry fs.DirEntry, err error) error {
		// A folder on disk cannot be read by a name that is not valid UTF-8, which no shipped pack has.
		if !fs.ValidPath(file) {
			return errOddFile
		}
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return errOddFile
		}
		content, err := fs.ReadFile(folders, file)
		if err != nil {
			return err
		}
		return use(file, content)
	})
}

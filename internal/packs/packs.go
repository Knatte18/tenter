// Package packs holds the packs that are shipped with tenter, and copies them into a project.
// It brings a copy that nobody has changed up to date, and keeps any other.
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
)

//go:embed shipped
var shippedFiles embed.FS

// shippedChecksums holds the checksum of every version of each pack ever shipped, oldest first.
// No released version is ever taken out, since its checksum shows that nobody has changed a copy of it.
var shippedChecksums = map[string][]string{
	"claude": {
		"99d18142f16288b8f9d6c790a0bdeab3360896ed506d79d2b4ec7c995937a15c",
		"635114f8f0340bfba894ab74befa3c7f2d17d5d23d9390c0cc3b860740939d8b",
		"e0fff2118dc2150ed622b3f2ce6236bf2035d775ea2851904687b712c21cd0f5",
	},
	"default": {
		"8da7ccd420ac2b5963a6b05abc0195992c2a6fd8ea5d682cbf080398b53db552",
		"f28a2081d4cfa28b81f2d209c044a1255544b1f00bd07f26e259782de30d86c9",
		"4fe426d1888085c8204c0db15502a9767a0ebd4aed68465727bd22d98bf7c3e8",
	},
	"dotnet": {"ffa57c4e05718cfd6cd7be25128949c05adf6220c21651d7a53630f0fce5829e"},
	"git":    {"ec2feabd869e5ec38ea22e3cd3bd13c69bbb7d478f335f3ea591f79a02625577"},
	"go":     {"15c715f32a6bbc59c821f54aafcfb8fa8a6cfccfd1fb8c0ad46f25eb4f8bdab1"},
}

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
	return Collection{Files: files, Checksums: shippedChecksums}
}

// Folders says where the packs of a project lie. Both must lie on the same disk.
type Folders struct {
	// Packs holds the copies that are in use. It is made when it is missing, and the folder around it must exist.
	Packs string
	// Records is where tenter keeps what it writes for itself. It must exist, and be no link.
	Records string
}

// Updated says what an update did with each pack. A pack that was up to date is in none of the lists.
type Updated struct {
	Copied   []string
	Replaced []string
	// Kept holds the packs whose copy is none that was ever shipped.
	Kept []string
}

// FileName returns the name of the file that holds the pack name.
func FileName(name string) string {
	return name + ".yaml"
}

// OwnCopies returns the folder in recordsFolder that holds the shipped version of each pack that was kept.
func OwnCopies(recordsFolder string) string {
	return filepath.Join(recordsFolder, "packs")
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
	copies := os.DirFS(packsFolder)
	sum, err := checksum(copies, copies, name)
	return err == nil && slices.Contains(shipped.Checksums[name], sum), err
}

// CopyMissing copies each of the shipped packs in names that is missing, and returns the names it copied.
// Every name must be that of a shipped pack, and no move may be cut off.
// A pack that is there stays as it is, whatever it holds.
// The caller must be the only one that uses the folders.
func (shipped Collection) CopyMissing(names []string, folders Folders) ([]string, error) {
	var copied []string
	for _, name := range names {
		isThere, err := isCopied(name, folders.Packs)
		if err != nil {
			return copied, err
		}
		if isThere {
			continue
		}
		if err := shipped.place(name, folders); err != nil {
			return copied, fmt.Errorf("copy the pack %s: %w", name, err)
		}
		copied = append(copied, name)
	}
	return copied, nil
}

// Update copies the shipped packs in names that are missing, and replaces each copy of an earlier version.
// Any other copy is kept, and the shipped version is put in the folder for own copies.
// Every name must be that of a shipped pack, and no move may be cut off.
// The caller must be the only one that uses the folders.
func (shipped Collection) Update(names []string, folders Folders) (Updated, error) {
	var done Updated
	var err error
	if done.Copied, err = shipped.CopyMissing(names, folders); err != nil {
		return done, err
	}
	copies := os.DirFS(folders.Packs)
	for _, name := range names {
		sum, err := checksum(copies, copies, name)
		if err != nil {
			return done, err
		}
		known := shipped.Checksums[name]
		switch at := slices.Index(known, sum); {
		case at < 0:
			own := OwnCopies(folders.Records)
			if err := makeFolder(own); err != nil {
				return done, err
			}
			if err := shipped.write(name, own); err != nil {
				return done, err
			}
			done.Kept = append(done.Kept, name)
		case at < len(known)-1:
			if err := shipped.place(name, folders); err != nil {
				return done, fmt.Errorf("replace the pack %s: %w", name, err)
			}
			done.Replaced = append(done.Replaced, name)
		}
	}
	return done, nil
}

// isCopied reports whether packsFolder holds a copy of the pack.
// A folder without its file is an error, since a new copy would take the place of what the user has there.
func isCopied(name, packsFolder string) (bool, error) {
	file, folder := filepath.Join(packsFolder, FileName(name)), filepath.Join(packsFolder, name)
	if _, err := os.Lstat(file); err == nil {
		return true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if _, err := os.Lstat(folder); err == nil {
		return false, fmt.Errorf("%s is there without its %s: put the file back, or remove the folder", folder, FileName(name))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return false, nil
}

// write puts the shipped pack in folder, in place of whatever has its names there, and never writes through a link.
func (shipped Collection) write(name, folder string) error {
	content, err := shipped.File(name)
	if err != nil {
		return err
	}
	if err := writeNewFile(filepath.Join(folder, FileName(name)), content); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(folder, name)); err != nil {
		return err
	}
	return walkFolder(shipped.Files, name, func(file string, content []byte) error {
		target := filepath.Join(folder, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return writeNewFile(target, content)
	})
}

// checksum returns the checksum, in hexadecimal, of the pack whose file lies in files and whose folder lies in folders.
// That of a pack without a folder is the SHA-256 of its file.
// It is empty for a pack that holds anything but ordinary files with names in valid UTF-8, which no shipped pack does.
func checksum(files, folders fs.FS, name string) (string, error) {
	info, err := fs.Lstat(files, FileName(name))
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	content, err := fs.ReadFile(files, FileName(name))
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	sum.Write(content)
	err = walkFolder(folders, name, func(file string, content []byte) error {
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
	return errors.Join(err, file.Sync(), file.Close())
}

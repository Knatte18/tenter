// store.go reads and writes the entries of an approval store and computes the content hash.

package approval

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/grants"
)

// StoreForTests, when not empty, is the approval store's directory in place of the one under the user's home.
// Only test code sets it.
var StoreForTests string

// StorePath answers the approval store's directory: StoreForTests when set.
// Otherwise it is the one under the home directory the password database gives the user.
func StorePath() (string, error) {
	if StoreForTests != "" {
		return StoreForTests, nil
	}
	return grants.ApprovalStorePath()
}

// The names of an entry's parts.
const (
	entryName = "entry.json"
	filesName = "files"
)

// Entry is the approval of one config directory.
type Entry struct {
	// Dir is the config directory's resolved absolute path.
	Dir string `json:"dir"`
	// Files maps the name of each file of the directory to its content.
	Files  map[string][]byte `json:"-"`
	Hash   string            `json:"hash"`
	Report Report            `json:"report"`
	// Commit is empty for a directory outside a git work tree.
	Commit string    `json:"commit"`
	Time   time.Time `json:"time"`
	// Standing marks an approval that lets a start pass a later change of the directory's files.
	Standing bool `json:"standing"`
}

// Hash answers the content hash of a config directory's files, which changes with any name or byte of any file.
// It is the hex SHA-256 over the files in byte order of name.
// Each file enters as its name, a NUL byte, its length as 8 big-endian bytes and its content.
func Hash(files map[string][]byte) string {
	digest := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		digest.Write([]byte(name))
		digest.Write([]byte{0})
		digest.Write(binary.BigEndian.AppendUint64(nil, uint64(len(files[name]))))
		digest.Write(files[name])
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// EntryPath answers the directory in which store holds the approval of the config directory dir.
func EntryPath(store, dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(store, hex.EncodeToString(sum[:]))
}

// Write stores entry as the approval of entry.Dir, replacing an earlier one whole.
// It creates the store and its parents where missing.
// Writers of one store take turns; it fails when another holds the store's lock for too long.
func Write(store string, entry Entry) error {
	lock, err := lockForWriting(store)
	if err != nil {
		return err
	}
	// Closing the file releases the lock.
	defer lock.Close()
	return writeLocked(store, entry)
}

// lockForWriting answers the held writers' lock of store, which closing releases.
// It creates the store and its parents where missing.
func lockForWriting(store string) (*os.File, error) {
	if err := os.MkdirAll(store, 0o700); err != nil {
		return nil, err
	}
	// Changed modes would keep the store from being locked, and its entries from being moved or removed.
	if err := restoreMode(store, 0o700); err != nil {
		return nil, err
	}
	if err := restoreMode(grants.ApprovalLockPath(store), 0o600); err != nil {
		return nil, err
	}
	return lockStore(store)
}

// writeLocked stores entry as the approval of entry.Dir; the caller holds the store's writers' lock.
func writeLocked(store string, entry Entry) error {
	// The entry is built beside the store, so no reader of the store sees it unfinished.
	parent := filepath.Dir(store)
	prefix := filepath.Base(grants.ApprovalStagingPrefix(store))
	if err := removeLeftovers(parent, prefix); err != nil {
		return err
	}
	built, err := os.MkdirTemp(parent, prefix+"*")
	if err != nil {
		return err
	}
	// After an exchange this name holds the replaced entry.
	// A failed removal leaves a leftover the next write removes.
	defer os.RemoveAll(built)
	if err := writeEntryDirectory(built, entry); err != nil {
		return err
	}

	target := EntryPath(store, entry.Dir)
	if err := restoreEntryModes(target); err != nil {
		return err
	}
	err = os.Rename(built, target)
	if errors.Is(err, fs.ErrExist) {
		return exchange(built, target)
	}
	return err
}

// removeLeftovers removes what interrupted writes left; the caller holds the lock, so no live write owns one.
func removeLeftovers(parent, prefix string) error {
	siblings, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	for _, sibling := range siblings {
		if sibling.IsDir() && strings.HasPrefix(sibling.Name(), prefix) {
			leftover := filepath.Join(parent, sibling.Name())
			if err := restoreEntryModes(leftover); err != nil {
				return err
			}
			if err := os.RemoveAll(leftover); err != nil {
				return err
			}
		}
	}
	return nil
}

// restoreEntryModes lets the entry directory at directory be moved and emptied, whatever its modes were changed to.
func restoreEntryModes(directory string) error {
	if err := restoreMode(directory, 0o700); err != nil {
		return err
	}
	return restoreMode(filepath.Join(directory, filesName), 0o700)
}

// restoreMode gives the file at name the mode mode, and does nothing where there is no file.
func restoreMode(name string, mode fs.FileMode) error {
	if err := os.Chmod(name, mode); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func writeEntryDirectory(directory string, entry Entry) error {
	encoded, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, entryName), encoded, 0o600); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(directory, filesName), 0o700); err != nil {
		return err
	}
	for name, content := range entry.Files {
		if err := os.WriteFile(filepath.Join(directory, filesName, name), content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Read answers the approval of the config directory dir.
// The error matches fs.ErrNotExist when the store holds none.
// For an entry that cannot be read or decoded, the error names that entry.
func Read(store, dir string) (Entry, error) {
	target := EntryPath(store, dir)
	entry, err := loadEntry(target)
	if err != nil {
		return Entry{}, fmt.Errorf("read the approval entry %s: %w", target, err)
	}
	return entry, nil
}

// loadEntry reads the entry directory at target; its error matches fs.ErrNotExist only when there is none.
// It matches fs.ErrPermission only when opening the entry directory is refused for permission.
// A Landlock domain refuses that open, and so do the modes of the entry or a directory above it.
func loadEntry(target string) (Entry, error) {
	for {
		// The trailing separator fails the open on anything but a directory, where an open of a fifo waits for a writer.
		root, err := os.OpenRoot(target + string(filepath.Separator))
		if err != nil {
			return Entry{}, err
		}
		// A directory that opens but cannot be searched fails here, and no retry would read it.
		opened, err := root.Stat(".")
		if err != nil {
			root.Close()
			return Entry{}, errors.New(err.Error())
		}
		entry, err := decodeEntry(root)
		// A writer removes an entry only after another has taken its path,
		// so a read is whole when the path still names the directory it read from.
		replaced := !isAt(opened, target)
		root.Close()
		if replaced {
			continue
		}
		if err != nil {
			// The chain is cut: a missing part of an entry must not pass for a missing entry.
			return Entry{}, errors.New(err.Error())
		}
		return entry, nil
	}
}

// isAt reports whether target names the directory opened describes.
func isAt(opened fs.FileInfo, target string) bool {
	current, err := os.Stat(target)
	return err == nil && os.SameFile(opened, current)
}

func decodeEntry(root *os.Root) (Entry, error) {
	encoded, err := root.ReadFile(entryName)
	if err != nil {
		return Entry{}, err
	}
	var entry Entry
	if err := json.Unmarshal(encoded, &entry); err != nil {
		return Entry{}, fmt.Errorf("%s: %w", entryName, err)
	}
	listed, err := fs.ReadDir(root.FS(), filesName)
	if err != nil {
		return Entry{}, err
	}
	entry.Files = make(map[string][]byte, len(listed))
	for _, file := range listed {
		content, err := root.ReadFile(path.Join(filesName, file.Name()))
		if err != nil {
			return Entry{}, err
		}
		entry.Files[file.Name()] = content
	}
	return entry, nil
}

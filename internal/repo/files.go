// files.go reads the small files of a git folder, which can hold anything and can be of any type.

package repo

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// maxSize is the most bytes that are read of one file.
const maxSize = 1 << 20

// packedRefs is the name of the file with the branches and tags, which grows with their number.
const packedRefs = "packed-refs"

// CheckFiles refuses a checkout where git could wait for ever, or read without end, to learn its settings and branch.
// Each file it reads for that must be an ordinary one of a bounded size, but may be missing.
// A file can still be replaced afterwards.
func (checkout Checkout) CheckFiles() error {
	for _, folder := range slices.Compact([]string{checkout.GitFolder, checkout.CommonFolder}) {
		for _, name := range []string{"HEAD", "config", "commondir", "config.worktree", packedRefs} {
			path := filepath.Join(folder, name)
			info, err := os.Lstat(path)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return err
			case !info.Mode().IsRegular():
				return fmt.Errorf("%s must be an ordinary file", path)
			case name != packedRefs && info.Size() > maxSize:
				return fmt.Errorf("%s holds more than %d bytes", path, maxSize)
			}
		}
	}
	return nil
}

// readSmallFile returns the content of an ordinary file, and false for anything else and for one that is too large.
func readSmallFile(path string) (string, bool) {
	// An agent can leave a pipe under the name, and opening one would otherwise wait for a writer.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	content, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	return string(content), err == nil && len(content) <= maxSize
}

// isFile reports whether path is an ordinary file.
func isFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// isFolder reports whether path is a folder.
func isFolder(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// exists reports whether anything lies at path, or may do so.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return !os.IsNotExist(err)
}

// foldersIn returns the paths of the folders that lie in folder.
func foldersIn(folder string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var folders []string
	for _, entry := range entries {
		if entry.Type()&fs.ModeType == fs.ModeDir {
			folders = append(folders, filepath.Join(folder, entry.Name()))
		}
	}
	return folders
}

// coreWorktree returns the last value of core.worktree in the content of a git config, and false when it is not set.
func coreWorktree(content string) (string, bool) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\\\n", "")
	value, isSet, inCore := "", false, false
	for line := range strings.Lines(content) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section, rest, _ := strings.Cut(line[1:], "]")
			inCore = strings.EqualFold(section, "core")
			line = strings.TrimSpace(rest)
		}
		key, text, hasValue := strings.Cut(line, "=")
		if inCore && hasValue && strings.EqualFold(strings.TrimSpace(key), "worktree") {
			value, isSet = configValue(text), true
		}
	}
	return value, isSet
}

// configValue returns the value that text stands for in a git config, without quotes and comments.
func configValue(text string) string {
	var value strings.Builder
	inQuotes := false
	// kept is the length of the value without the spaces that end it outside quotes.
	kept := 0
	text = strings.TrimSpace(text)
	for i := 0; i < len(text); i++ {
		character := text[i]
		switch {
		case character == '"':
			inQuotes = !inQuotes
			continue
		case !inQuotes && (character == '#' || character == ';'):
			return value.String()[:kept]
		case character == '\\' && i+1 < len(text):
			i++
			character = text[i]
			if at := strings.IndexByte("ntb", character); at >= 0 {
				character = "\n\t\b"[at]
			}
		}
		value.WriteByte(character)
		if inQuotes || character != ' ' && character != '\t' {
			kept = value.Len()
		}
	}
	return value.String()[:kept]
}

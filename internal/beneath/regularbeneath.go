// regularbeneath.go opens a regular file under a root for reading, following no symbolic link.

package beneath

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// OpenRegularBeneath opens the regular file at path, which lies under root, for reading.
// A symbolic link at root, at path or between them fails the open, and so does a file that is not regular.
// An absent file is an error matching fs.ErrNotExist.
// It fails everywhere but Linux.
func OpenRegularBeneath(root, path string) (*os.File, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return nil, fmt.Errorf("tenter: name %s under %s: %w", path, root, err)
	}
	// A pipe planted at the path would otherwise hold the open until a writer comes.
	file, err := OpenBeneath(root, rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("tenter: stat %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("tenter: %s is no regular file; way forward: remove it", path)
	}
	return file, nil
}

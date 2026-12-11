// identity.go reads what a path is recorded and compared by, and tells which paths a start can write.

package gitcheck

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/Knatte18/tenter/internal/grants"
)

// maxHashedSize is 16 MiB.
// It bounds the regular files whose content identifies them, a larger one being identified by its metadata,
// and the config files that are parsed.
const maxHashedSize = 16 << 20

// errNotRegular is the failure of reading a file that is no regular file.
var errNotRegular = errors.New("is no regular file")

// pathKind is the kind of identity a path has.
type pathKind int

const (
	// kindMissing is the identity of a path that does not exist.
	kindMissing pathKind = iota
	// kindRegular is a regular file identified by its content.
	kindRegular
	// kindLargeRegular is a regular file above maxHashedSize, identified by its metadata.
	kindLargeRegular
	// kindDirectory is a directory, identified by its device and inode.
	kindDirectory
	// kindLink is a symbolic link, identified by its target and what it resolves to.
	kindLink
	// kindOther is any other type, identified by its type alone.
	kindOther
)

// identity is what a path is recorded and compared by: two reads of an unchanged path answer equal identities.
type identity struct {
	kind pathKind
	// hash is the SHA-256 of a regular file's content.
	hash [sha256.Size]byte
	// device and inode identify a directory and a large regular file.
	device, inode uint64
	// size and changed are a large regular file's size and its change time in nanoseconds.
	size, changed int64
	// mode holds the type bits of a path of another type.
	mode fs.FileMode
	// target is a link's target.
	target string
	// resolved names the path a link resolves to with that path's identity, where the start can write that path.
	resolved string
}

// judge reads identities and tells which paths a start can write.
type judge struct {
	// resolved are the start's resolved grants.
	resolved []grants.PathGrant
	// mounts are the start's read-only mounts.
	mounts []grants.ReadOnlyMount
}

// canWrite reports whether the start can write path, judging a link that is path's last name by its directory.
func (j judge) canWrite(path string) (bool, error) {
	return grants.StartCanWrite(path, j.resolved, j.mounts)
}

// writeGrantAtOrBelow reports whether a write grant's path is path, a path with every link resolved, or lies beneath it.
func (j judge) writeGrantAtOrBelow(path string) bool {
	return slices.ContainsFunc(j.resolved, func(grant grants.PathGrant) bool {
		return grant.Writes() && liesAtOrBeneath(grant.Path, path)
	})
}

// identityOf answers path's identity, following no link at path itself.
// A regular file is read with O_NOFOLLOW and O_NONBLOCK and its type checked again on the open file,
// so a file replaced by a link or a fifo since the lstat is never followed or blocked on.
func (j judge) identityOf(path string) (identity, error) {
	info, err := os.Lstat(path)
	if isMissing(err) {
		return identity{kind: kindMissing}, nil
	}
	if err != nil {
		return identity{}, err
	}
	switch {
	case info.Mode().IsRegular():
		return regularIdentity(path)
	case info.Mode()&fs.ModeSymlink != 0:
		return j.linkIdentity(path)
	}
	return metadataIdentity(info), nil
}

// regularIdentity answers the identity of path, a regular file at the lstat before.
func regularIdentity(path string) (identity, error) {
	file, err := openNoFollow(path)
	if isMissing(err) {
		return identity{kind: kindMissing}, nil
	}
	if err != nil {
		return identity{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return identity{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxHashedSize {
		return metadataIdentity(info), nil
	}
	hash := sha256.New()
	copied, err := io.Copy(hash, io.LimitReader(file, maxHashedSize+1))
	if err != nil {
		return identity{}, err
	}
	// The file grew past the bound since the stat.
	if copied > maxHashedSize {
		return metadataIdentity(info), nil
	}
	return identity{kind: kindRegular, hash: [sha256.Size]byte(hash.Sum(nil))}, nil
}

// linkIdentity answers the identity of path, a symbolic link: its target and the path it resolves to.
// Where the start can write that path, its identity is part of the link's too.
// A link that resolves to nothing, dangling or looping, is identified by its target alone.
func (j judge) linkIdentity(path string) (identity, error) {
	target, err := os.Readlink(path)
	if err != nil {
		return identity{}, err
	}
	found := identity{kind: kindLink, target: target}
	resolvedPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return found, nil
	}
	writable, err := j.canWrite(resolvedPath)
	if err != nil || !writable {
		return found, err
	}
	resolvedIdentity, err := j.identityOf(resolvedPath)
	if err != nil {
		return identity{}, err
	}
	found.resolved = fmt.Sprintf("%s %+v", resolvedPath, resolvedIdentity)
	return found, nil
}

// metadataIdentity answers the identity info gives without reading content:
// a directory's device and inode, a regular file's device, inode, size and change time, and another type's type.
func metadataIdentity(info fs.FileInfo) identity {
	device, inode, changed := fileNumbers(info)
	switch {
	case info.IsDir():
		return identity{kind: kindDirectory, device: device, inode: inode}
	case info.Mode().IsRegular():
		return identity{kind: kindLargeRegular, device: device, inode: inode, size: info.Size(), changed: changed}
	case info.Mode()&fs.ModeSymlink != 0:
		return identity{kind: kindLink}
	}
	return identity{kind: kindOther, mode: info.Mode().Type()}
}

// readSmallRegular answers the content of the regular file at path, read as identityOf reads.
// The content is cut one byte past maxHashedSize, so a longer answer than maxHashedSize tells of a larger file.
// A path that is no regular file fails with errNotRegular.
func readSmallRegular(path string) ([]byte, error) {
	file, err := openNoFollow(path)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, errNotRegular
		}
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return io.ReadAll(io.LimitReader(file, maxHashedSize+1))
}

// readThroughLink answers the content of the regular file path names, following a link at path, as readSmallRegular does.
// A link that resolves to nothing, dangling or looping, fails with errNotRegular.
func readThroughLink(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return nil, errNotRegular
		}
	}
	return readSmallRegular(path)
}

// isMissing reports whether err says a path does not exist, as for a name below a name that is no directory.
func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

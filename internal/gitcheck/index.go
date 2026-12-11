// index.go reads a git index for its gitlink entries, the entries that make host git enter a nested repository.
// It parses index versions 2, 3 and 4 as gitformat-index(5) lays them out, up to 256 MiB.

package gitcheck

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
	"syscall"
)

// maxIndexSize is 256 MiB, the largest index the git check reads.
const maxIndexSize = 256 << 20

// indexName is the name of a git directory's index.
const indexName = "index"

// gitlinkMode is the type bits of a gitlink entry's mode, object type 1110.
const gitlinkMode = 0o160000

// indexTypeMask selects the object type of an index entry's mode.
const indexTypeMask = 0o170000

// indexExtendedFlag marks an index entry that holds a second 16-bit flags field, which versions 3 and 4 allow.
const indexExtendedFlag = 0x4000

// The failures of an index the git check reads, each worded to follow "which".
var (
	errSplitIndex    = errors.New("holds the split-index extension link")
	errSparseIndex   = errors.New("holds the sparse-index extension sdir")
	errIndexTooLarge = errors.New("is larger than 256 MiB")
	errIndexTrailer  = errors.New("fails its checksum")
	errIndexEnds     = errors.New("ends inside an entry or extension")
)

// indexVersionError is the failure of an index of a version the git check does not read.
type indexVersionError uint32

func (version indexVersionError) Error() string {
	return fmt.Sprintf("is of version %d, and tenter reads versions 2, 3 and 4", uint32(version))
}

// indexHashes are the hash functions an index's object names and checksum may use: SHA-1, then SHA-256.
var indexHashes = []func() hash.Hash{sha1.New, sha256.New}

// readIndexGitlinks answers the paths of the gitlink entries, mode 160000, of the index at path.
// A missing index answers none, since git reads it as empty.
// It reads the file without following a link at path.
// It fails at an index holding the split-index or sparse-index extension, and at one of a version other than 2, 3 or 4.
// It also fails at one larger than 256 MiB and one it cannot read or parse; each failure is worded to follow "which".
func readIndexGitlinks(path string) ([]string, error) {
	file, err := openNoFollow(path)
	if isMissing(err) {
		return nil, nil
	}
	if errors.Is(err, syscall.ELOOP) {
		return nil, errNotRegular
	}
	if err != nil {
		return nil, fmt.Errorf("cannot be opened: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("cannot be read: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if info.Size() > maxIndexSize {
		return nil, errIndexTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, maxIndexSize+1))
	if err != nil {
		return nil, fmt.Errorf("cannot be read: %w", err)
	}
	if len(data) > maxIndexSize {
		return nil, errIndexTooLarge
	}
	return parseIndexGitlinks(data)
}

// parseIndexGitlinks answers the paths of the gitlink entries of data, an index's bytes, as readIndexGitlinks does.
// The object names are SHA-1 or SHA-256 ones, the first whose layout parses whole and whose checksum holds.
// A checksum of zeros, which git writes under index.skipHash, is not checked.
func parseIndexGitlinks(data []byte) ([]string, error) {
	if len(data) < 12 || string(data[:4]) != "DIRC" {
		return nil, errors.New("opens with no index signature")
	}
	version := binary.BigEndian.Uint32(data[4:8])
	if version < 2 || version > 4 {
		return nil, indexVersionError(version)
	}
	var first error
	for _, newHash := range indexHashes {
		gitlinks, err := parseIndexEntries(data, version, newHash)
		if err == nil || errors.Is(err, errSplitIndex) || errors.Is(err, errSparseIndex) {
			return gitlinks, err
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// parseIndexEntries parses data, an index of version, with object names and a checksum of newHash's size.
// It answers the paths of its gitlink entries.
func parseIndexEntries(data []byte, version uint32, newHash func() hash.Hash) ([]string, error) {
	sum := newHash()
	hashSize := sum.Size()
	if len(data) < 12+hashSize {
		return nil, errIndexEnds
	}
	body, trailer := data[:len(data)-hashSize], data[len(data)-hashSize:]
	if !bytes.Equal(trailer, make([]byte, hashSize)) {
		sum.Write(body)
		if !bytes.Equal(sum.Sum(nil), trailer) {
			return nil, errIndexTrailer
		}
	}
	count := binary.BigEndian.Uint32(body[8:12])
	// fixed is an entry's length up to its path: its stat data, mode and sizes, its object name and its flags.
	fixed := 40 + hashSize + 2
	offset := 12
	var gitlinks []string
	var previous []byte
	for range count {
		if offset+fixed > len(body) {
			return nil, errIndexEnds
		}
		mode := binary.BigEndian.Uint32(body[offset+24 : offset+28])
		flags := binary.BigEndian.Uint16(body[offset+40+hashSize : offset+fixed])
		position := offset + fixed
		if flags&indexExtendedFlag != 0 {
			if version < 3 {
				return nil, errors.New("sets an entry's extended flag in version 2")
			}
			position += 2
		}
		if position > len(body) {
			return nil, errIndexEnds
		}
		var name []byte
		if version == 4 {
			// A version 4 path drops a number of bytes from the end of the previous path and appends its own.
			strip, length := decodeIndexVarint(body[position:])
			if length == 0 || strip > uint64(len(previous)) {
				return nil, errors.New("holds an entry whose path cannot be decoded")
			}
			position += length
			end := bytes.IndexByte(body[position:], 0)
			if end < 0 {
				return nil, errIndexEnds
			}
			kept := len(previous) - int(strip)
			name = append(append(make([]byte, 0, kept+end), previous[:kept]...), body[position:position+end]...)
			position += end + 1
		} else {
			end := bytes.IndexByte(body[position:], 0)
			if end < 0 {
				return nil, errIndexEnds
			}
			name = body[position : position+end]
			// The path is padded with 1 to 8 NULs, so the entry's length from its start is a multiple of 8.
			position = offset + (position-offset+end+8)&^7
			if position > len(body) {
				return nil, errIndexEnds
			}
		}
		if mode&indexTypeMask == gitlinkMode {
			gitlinks = append(gitlinks, string(name))
		}
		previous = name
		offset = position
	}
	for offset < len(body) {
		if offset+8 > len(body) {
			return nil, errIndexEnds
		}
		signature := string(body[offset : offset+4])
		size := uint64(binary.BigEndian.Uint32(body[offset+4 : offset+8]))
		offset += 8
		if uint64(offset)+size > uint64(len(body)) {
			return nil, errIndexEnds
		}
		switch {
		case signature == "link":
			return nil, errSplitIndex
		case signature == "sdir":
			return nil, errSparseIndex
		// An extension whose signature opens with an upper-case letter is optional; git refuses any other it does not know.
		case signature[0] < 'A' || signature[0] > 'Z':
			return nil, fmt.Errorf("holds the extension %q, which git requires a reader to understand", signature)
		}
		offset += int(size)
	}
	return gitlinks, nil
}

// decodeIndexVarint decodes the variable-length integer git writes at the start of buffer.
// It answers the integer and the bytes it took, which are 0 for one that runs past buffer or past 64 bits.
func decodeIndexVarint(buffer []byte) (uint64, int) {
	if len(buffer) == 0 {
		return 0, 0
	}
	value := uint64(buffer[0] & 0x7f)
	for taken := 1; ; taken++ {
		if buffer[taken-1]&0x80 == 0 {
			return value, taken
		}
		if taken == len(buffer) || value >= 1<<56 {
			return 0, 0
		}
		value = (value+1)<<7 | uint64(buffer[taken]&0x7f)
	}
}

// indexWayForward answers the way past an index the snapshot refuses for err, a failure of readIndexGitlinks.
func indexWayForward(err error) string {
	var version indexVersionError
	switch {
	case errors.Is(err, errSplitIndex):
		return "run `git update-index --no-split-index` in its repository, or name a narrower git_check path"
	case errors.Is(err, errSparseIndex):
		return "run `git sparse-checkout reapply --no-sparse-index` in its repository, which keeps the sparse patterns, " +
			"or name a narrower git_check path"
	case errors.Is(err, errIndexTooLarge):
		return "name a narrower git_check path"
	case errors.As(err, &version):
		return "run `git update-index --index-version 4` in its repository, or name a narrower git_check path"
	}
	return "check it with `git status` in its repository, or name a narrower git_check path"
}

// gitlinkPathGitTakes reports whether git takes path, an index entry's path, for a path below the work tree.
// git refuses an empty or absolute path, and one with an empty, `.`, `..` or `.git` element.
func gitlinkPathGitTakes(path string) bool {
	for _, element := range strings.Split(path, "/") {
		if element == "" || element == "." || element == ".." || strings.EqualFold(element, dotGit) {
			return false
		}
	}
	return true
}

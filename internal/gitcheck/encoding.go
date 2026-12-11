// encoding.go encodes a Record to bytes and back, so a process that did not take the snapshot can check against it.

package gitcheck

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"io/fs"

	"github.com/Knatte18/tenter/internal/grants"
)

// recordWire is the encoding of a Record, through types whose fields are exported.
type recordWire struct {
	Resolved    []grants.PathGrant
	Mounts      []grants.ReadOnlyMount
	Trees       []grants.GitCheckTree
	Home        string
	Places      map[string]recordedWire
	GitDirs     []gitDirectoryWire
	Redirects   map[string]recordedWire
	Directories map[string]identityWire
	Unreadable  map[string]unreadableStateWire
	Watches     map[int32][]watchRole
}

// recordedWire is the encoding of a recorded.
type recordedWire struct {
	Entry    string
	Identity identityWire
}

// identityWire is the encoding of an identity.
type identityWire struct {
	Kind          int
	Hash          [sha256.Size]byte
	Device, Inode uint64
	Size, Changed int64
	Mode          uint32
	Target        string
	Resolved      string
}

// gitDirectoryWire is the encoding of a gitDirectory.
type gitDirectoryWire struct {
	Entry           string
	Path            string
	Bases           []string
	HookDirectories []string
	Recorded        []string
}

// unreadableStateWire is the encoding of an unreadableState.
type unreadableStateWire struct {
	Device, Inode uint64
	Mode          uint32
	Changed       int64
}

// MarshalBinary encodes the whole record: what Check compares with, and the table of its watches.
func (record *Record) MarshalBinary() ([]byte, error) {
	wire := recordWire{
		Resolved: record.judge.resolved, Mounts: record.judge.mounts, Trees: record.trees, Home: record.homes.home,
		Places: mapValues(record.places, recordedToWire), Redirects: mapValues(record.redirects, recordedToWire),
		Directories: mapValues(record.directories, identityToWire),
		Unreadable:  mapValues(record.unreadable, unreadableStateToWire), Watches: record.watches,
	}
	for _, gitDir := range record.gitDirs {
		wire.GitDirs = append(wire.GitDirs, gitDirectoryWire{
			Entry: gitDir.entry, Path: gitDir.path, Bases: gitDir.bases, HookDirectories: gitDir.hookDirectories,
			Recorded: gitDir.recorded,
		})
	}
	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(wire); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// UnmarshalBinary replaces the record with the one data encodes.
// The home directories of other users are looked up in the user database of the process that decodes.
func (record *Record) UnmarshalBinary(data []byte) error {
	var wire recordWire
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&wire); err != nil {
		return err
	}
	homes := hostHomeDirectories()
	homes.home = wire.Home
	decoded := Record{
		judge: judge{resolved: wire.Resolved, mounts: wire.Mounts}, trees: wire.Trees, homes: homes,
		places: mapValues(wire.Places, recordedFromWire), redirects: mapValues(wire.Redirects, recordedFromWire),
		directories: mapValues(wire.Directories, identityFromWire),
		unreadable:  mapValues(wire.Unreadable, unreadableStateFromWire), watches: wire.Watches,
	}
	if decoded.watches == nil {
		decoded.watches = map[int32][]watchRole{}
	}
	for _, gitDir := range wire.GitDirs {
		decoded.gitDirs = append(decoded.gitDirs, gitDirectory{
			entry: gitDir.Entry, path: gitDir.Path, bases: gitDir.Bases, hookDirectories: gitDir.HookDirectories,
			recorded: gitDir.Recorded,
		})
	}
	*record = decoded
	return nil
}

// mapValues answers a map with the keys of from and each value converted through convert; a nil map answers an empty one.
func mapValues[K comparable, V, W any](from map[K]V, convert func(V) W) map[K]W {
	to := make(map[K]W, len(from))
	for key, value := range from {
		to[key] = convert(value)
	}
	return to
}

func recordedToWire(value recorded) recordedWire {
	return recordedWire{Entry: value.entry, Identity: identityToWire(value.identity)}
}

func recordedFromWire(value recordedWire) recorded {
	return recorded{entry: value.Entry, identity: identityFromWire(value.Identity)}
}

func identityToWire(value identity) identityWire {
	return identityWire{
		Kind: int(value.kind), Hash: value.hash, Device: value.device, Inode: value.inode, Size: value.size,
		Changed: value.changed, Mode: uint32(value.mode), Target: value.target, Resolved: value.resolved,
	}
}

func identityFromWire(value identityWire) identity {
	return identity{
		kind: pathKind(value.Kind), hash: value.Hash, device: value.Device, inode: value.Inode, size: value.Size,
		changed: value.Changed, mode: fs.FileMode(value.Mode), target: value.Target, resolved: value.Resolved,
	}
}

func unreadableStateToWire(value unreadableState) unreadableStateWire {
	return unreadableStateWire{Device: value.device, Inode: value.inode, Mode: uint32(value.mode), Changed: value.changed}
}

func unreadableStateFromWire(value unreadableStateWire) unreadableState {
	return unreadableState{device: value.Device, inode: value.Inode, mode: fs.FileMode(value.Mode), changed: value.Changed}
}

// covers.go covers the sockets outside that no line opens, and lets no socket that goes away meanwhile stop the start.

package tent

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/sockets"
)

// errSocketGone means that the tent was not made, and that a socket it was to cover is gone.
// A new try leaves that one out.
var errSocketGone = errors.New("a socket went away while the tent was made")

// cover is a socket outside that the tent must not show.
type cover struct {
	path string
	// held is the open socket. While it is open, no new file can get the socket's number.
	held  *os.File
	known facts
}

// planCovers returns the arguments that cover the sockets that list shows and does not open, and the paths of those.
// It adds the covers to checked.
func planCovers(list place.List, checked *checks) (planned []argument, paths []string, err error) {
	paths, err = sockets.Covered(list)
	if err != nil {
		return nil, nil, err
	}
	// Git passes over a device as it does over a socket, but takes an empty file for one of the project's.
	nothing := lookedUp(os.DevNull)
	for _, path := range paths {
		held, err := openPlace(path)
		if isGone(err) {
			continue
		} else if err != nil {
			return nil, nil, err
		}
		known, err := readFacts(held)
		if err != nil {
			held.Close()
			return nil, nil, err
		}
		checked.covers = append(checked.covers, cover{path: path, held: held, known: known})
		planned = append(planned, mount("--ro-bind-fd", nothing, path)...)
	}
	return planned, paths, nil
}

// runCovers returns a MisplacedError for the first socket that is still shown when root is the top folder.
// A new socket in its place is no fault, since the kernel removes a cover together with the file under it.
func (all *checks) runCovers(root *os.File) error {
	for _, one := range all.covers {
		seen, err := factsIn(root, one.path)
		if isGone(err) {
			continue
		}
		if err != nil || seen.isSameFile(one.known) {
			return &MisplacedError{Path: one.path, Err: err}
		}
	}
	return nil
}

// hasLostSocket reports whether a socket to cover no longer lies outside where it did.
func (all *checks) hasLostSocket() bool {
	for _, one := range all.covers {
		if !one.isThere() {
			return true
		}
	}
	return false
}

// isThere reports whether the socket still lies at its path outside.
func (one cover) isThere() bool {
	file, err := openPlace(one.path)
	if err != nil {
		return false
	}
	defer file.Close()
	now, err := readFacts(file)
	return err == nil && now.isSameFile(one.known)
}

// release closes the hold on the sockets. It may be called several times.
func (all *checks) release() {
	for _, one := range all.covers {
		one.held.Close()
	}
}

// isGone reports whether err means that nothing lies at a path any more.
func isGone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

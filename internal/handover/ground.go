// ground.go works out what each tent has of its own, whatever the finished list opens:
// its home folder, the links of the system, and the small files that tenter writes in it.

package handover

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// ground is what a tent has of its own.
type ground struct {
	// Home is the looked-up path of the home folder, which is an empty folder in the tent's memory.
	Home string
	// Links holds the links of the system and those on the way to the home folder, each of the kind Link.
	// None lies in a place that the list opens or closes, or is in the list itself.
	// No two have the same path.
	Links []place.Place
	Files []File
}

// ground returns what the tent has of its own, as the links outside are now.
func (input Input) ground() (ground, error) {
	home, err := safepath.LookUp(input.User.Home)
	if err != nil {
		return ground{}, fmt.Errorf("the home folder cannot be used: %w", err)
	}
	links, err := systemLinks(input.SystemLinks)
	if err != nil {
		return ground{}, err
	}
	found := ground{Home: home.Path, Files: input.systemFiles()}
	for _, link := range append(home.Links, links...) {
		_, isDecided := input.List.Decide(link.Path)
		isAdded := slices.ContainsFunc(found.Links, func(one place.Place) bool { return one.Path == link.Path })
		if !isDecided && !isAdded {
			found.Links = append(found.Links, place.Place{Path: link.Path, Kind: place.Link, Target: link.Target})
		}
	}
	return found, nil
}

// systemLinks returns those of paths that are links outside.
func systemLinks(paths []string) ([]safepath.Link, error) {
	var links []safepath.Link
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) || err == nil && info.Mode()&os.ModeSymlink == 0 {
			continue
		} else if err != nil {
			return nil, err
		}
		target, err := os.Readlink(path)
		if err != nil {
			return nil, err
		}
		links = append(links, safepath.Link{Path: path, Target: target})
	}
	return links, nil
}

// systemFiles returns the files that tenter writes in the tent.
func (input Input) systemFiles() []File {
	user := input.User
	files := []File{
		{"/etc/passwd", fmt.Appendf(nil, "%s:x:%d:%d::%s:/bin/sh\n", user.Name, user.Number, user.Group, user.Home)},
		{"/etc/group", fmt.Appendf(nil, "%s:x:%d:\n", user.Name, user.Group)},
		{"/etc/hosts", []byte("127.0.0.1 localhost\n::1 localhost\n")},
		{place.ExplanationFile, []byte(input.Explanation)},
	}
	if len(input.Certificates) > 0 {
		files = append(files, File{place.CertificatesFile, input.Certificates})
	}
	if input.GitConfig != "" {
		files = append(files, File{"/etc/gitconfig", []byte(input.GitConfig)})
	}
	return files
}

// ground.go works out what each tent has of its own, whatever the finished list opens:
// its home folder, the links of the system, and the small files that tenter writes in it.

package tent

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// Ground is what a tent has of its own.
type Ground struct {
	// Home is the looked-up path of the home folder, which is an empty folder in the tent's memory.
	Home string
	// Links holds the links of the system and those on the way to the home folder, each of the kind Link.
	// None lies in a place that the list opens or closes, or is in the list itself.
	// No two have the same path.
	Links []place.Place
	Files []File
}

// File is a small file that tenter writes in a tent, and that nobody can change there.
type File struct {
	Path    string
	Content []byte
}

// Ground returns what the tent has of its own, as the links outside are now.
func (input Input) Ground() (Ground, error) {
	home, err := input.lookUpHome()
	if err != nil {
		return Ground{}, err
	}
	links, err := systemLinks(input.SystemLinks)
	if err != nil {
		return Ground{}, err
	}
	ground := Ground{Home: home.Path, Files: input.systemFiles()}
	for _, link := range append(home.Links, links...) {
		_, isDecided := input.List.Decide(link.Path)
		isAdded := slices.ContainsFunc(ground.Links, func(one place.Place) bool { return one.Path == link.Path })
		if !isDecided && !isAdded {
			ground.Links = append(ground.Links, place.Place{Path: link.Path, Kind: place.Link, Target: link.Target})
		}
	}
	return ground, nil
}

// lookUpHome returns what the path of the home folder leads to.
func (input Input) lookUpHome() (safepath.Found, error) {
	home, err := safepath.LookUp(input.User.Home)
	if err != nil {
		return safepath.Found{}, fmt.Errorf("the home folder cannot be used: %w", err)
	}
	return home, nil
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
		{explanationFile, []byte(input.Explanation)},
	}
	if len(input.Certificates) > 0 {
		files = append(files, File{place.CertificatesFile, input.Certificates})
	}
	if input.GitConfig != "" {
		files = append(files, File{"/etc/gitconfig", []byte(input.GitConfig)})
	}
	return files
}

// planGround returns the arguments for what the tent has of its own.
func planGround(input Input) ([]argument, error) {
	ground, err := input.Ground()
	if err != nil {
		return nil, err
	}
	var planned []argument
	for _, link := range ground.Links {
		planned = append(planned, texts("--symlink", link.Target, link.Path)...)
	}
	if ground.Home != "/" {
		planned = append(planned, texts("--perms", "0700", "--tmpfs", ground.Home)...)
	}
	for _, file := range ground.Files {
		planned = append(planned, texts("--perms", "0444")...)
		planned = append(planned, withContent("--file", file.Content)...)
		planned = append(planned, argument{text: file.Path})
	}
	return planned, nil
}

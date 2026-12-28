// system.go holds what every tent has, whatever the finished list opens.

package tent

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

// RealGit is where the real git lies in a tent that holds git.
const RealGit = "/run/tenter/git"

// SocketFolder is where the sockets that lead out of the tent lie in it.
const SocketFolder = "/run/tenter/sockets"

const (
	// ownFile is where tenter's own file lies in the tent.
	ownFile = "/run/tenter/tenter"
	// explanationFile tells the agent about the tent, and shows tenter itself that it runs in one.
	explanationFile = "/etc/tenter"
	// runningFile is the link the kernel makes to the file that a process runs from.
	runningFile = "/proc/self/exe"
)

// mostArguments is the number of arguments that is too many for bwrap.
const mostArguments = 9000

// argumentsBeside is how many arguments bwrap gets beside those that are planned:
// where to write about the first process, where to read the arguments, and what to start.
const argumentsBeside = 7

// planArguments returns the arguments that make the tent, in the order bwrap follows them, and the checks of its mounts.
func planArguments(input Input) ([]argument, *checks, error) {
	if err := CheckOwnPlaces(input.List); err != nil {
		return nil, nil, err
	}
	planned := texts(
		"--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup-try",
		"--hostname", "localhost", "--die-with-parent", "--chdir", "/",
	)
	planned = append(planned, withContent("--seccomp", input.Filter)...)
	planned = append(planned, texts("--proc", "/proc", "--dev", "/dev", "--perms", "1777", "--tmpfs", "/tmp")...)
	home, err := planHome(input)
	if err != nil {
		return nil, nil, err
	}
	planned = append(planned, home...)
	links, err := planSystemLinks(input.SystemLinks)
	if err != nil {
		return nil, nil, err
	}
	planned = append(planned, links...)
	planned = append(planned, planSystemFiles(input)...)
	checked := &checks{}
	own := newSource(runningFile, openOwnFile)
	planned = append(planned, mount("--ro-bind-fd", own, ownFile)...)
	checked.addMount(own, ownFile, true)
	if input.SocketFolder != "" {
		sockets := lookedUp(input.SocketFolder)
		planned = append(planned, mount("--ro-bind-fd", sockets, SocketFolder)...)
		checked.addMount(sockets, SocketFolder, true)
	}
	if input.Git != "" {
		git := lookedUp(input.Git)
		planned = append(planned, mount("--ro-bind-fd", git, RealGit)...)
		checked.addMount(git, RealGit, true)
	}
	places, err := planPlaces(input, own, checked)
	if err != nil {
		checked.release()
		return nil, nil, err
	}
	planned = append(planned, places...)
	if input.IsReadOnly {
		sealed, err := planSealing(input, checked)
		if err != nil {
			checked.release()
			return nil, nil, err
		}
		planned = append(planned, sealed...)
	}
	planned = append(planned, texts("--remount-ro", "/")...)
	if count := len(planned) + argumentsBeside; count >= mostArguments {
		checked.release()
		return nil, nil, fmt.Errorf("the tent has %d places, which takes %d arguments, and bwrap takes fewer than %d: "+
			"open fewer places, such as with --write", len(input.List.Places), count, mostArguments)
	}
	return planned, checked, nil
}

// CheckOwnPlaces refuses a list that opens what every tent must have its own of.
func CheckOwnPlaces(list place.List) error {
	for _, one := range list.Places {
		if !one.Kind.IsReadable() {
			continue
		}
		covers := func(own string) bool { return place.Covers(one.Path, own) }
		own := []string{"/proc", "/dev", explanationFile, ownFile, SocketFolder, place.CertificatesFile}
		if slices.ContainsFunc(own, covers) || place.Covers("/proc", one.Path) {
			return fmt.Errorf("%s:%d: the line opens %s, where each tent has files of its own: open only what you need in it",
				one.Decider.File, one.Decider.Line, one.Path)
		}
	}
	return nil
}

// planHome returns the arguments for a home folder in the tent's own memory, and for the links that lead to it.
func planHome(input Input) ([]argument, error) {
	home, err := safepath.LookUp(input.User.Home)
	if err != nil {
		return nil, fmt.Errorf("the home folder cannot be used: %w", err)
	}
	var planned []argument
	for _, link := range home.Links {
		if !input.List.HasLink(link.Path) {
			planned = append(planned, texts("--symlink", link.Target, link.Path)...)
		}
	}
	if home.Path == "/" {
		return planned, nil
	}
	return append(planned, texts("--perms", "0700", "--tmpfs", home.Path)...), nil
}

// planSealing returns the arguments that make the tent's own folders read-only, and adds the checks of that to checked.
func planSealing(input Input, checked *checks) ([]argument, error) {
	home, err := safepath.LookUp(input.User.Home)
	if err != nil {
		return nil, fmt.Errorf("the home folder cannot be used: %w", err)
	}
	var planned []argument
	for _, folder := range []string{"/tmp", "/dev", home.Path} {
		// The place that decides then lies over the tent's own folder, and is read-only itself.
		if _, isDecided := input.List.Decide(folder); isDecided || folder == "/" {
			continue
		}
		planned = append(planned, texts("--remount-ro", folder)...)
		checked.addReadOnly(folder)
	}
	return planned, nil
}

// planSystemLinks returns the arguments for those of links that are links outside.
func planSystemLinks(links []string) ([]argument, error) {
	var planned []argument
	for _, link := range links {
		info, err := os.Lstat(link)
		if errors.Is(err, os.ErrNotExist) || err == nil && info.Mode()&os.ModeSymlink == 0 {
			continue
		} else if err != nil {
			return nil, err
		}
		target, err := os.Readlink(link)
		if err != nil {
			return nil, err
		}
		planned = append(planned, texts("--symlink", target, link)...)
	}
	return planned, nil
}

// planSystemFiles returns the arguments for the files that tenter writes in the tent.
func planSystemFiles(input Input) []argument {
	user := input.User
	contents := []struct{ path, content string }{
		{"/etc/passwd", fmt.Sprintf("%s:x:%d:%d::%s:/bin/sh\n", user.Name, user.Number, user.Group, user.Home)},
		{"/etc/group", fmt.Sprintf("%s:x:%d:\n", user.Name, user.Group)},
		{"/etc/hosts", "127.0.0.1 localhost\n::1 localhost\n"},
		{explanationFile, input.Explanation},
	}
	if len(input.Certificates) > 0 {
		contents = append(contents, struct{ path, content string }{place.CertificatesFile, string(input.Certificates)})
	}
	if input.GitConfig != "" {
		contents = append(contents, struct{ path, content string }{"/etc/gitconfig", input.GitConfig})
	}
	var planned []argument
	for _, file := range contents {
		planned = append(planned, texts("--perms", "0444")...)
		planned = append(planned, withContent("--file", []byte(file.content))...)
		planned = append(planned, argument{text: file.path})
	}
	return planned
}

// ReplacedError means that the file a process runs from is no longer the one at its name.
type ReplacedError struct {
	// Path is the name of the file.
	Path string
}

// Error implements error.
func (e *ReplacedError) Error() string {
	return e.Path + " was replaced since this command started: run the command again"
}

// openOwnFile opens the file that this process runs from.
// It refuses when the file was replaced, since bwrap finds the file by its name.
func openOwnFile() (*os.File, error) {
	name, err := os.Readlink(runningFile)
	if err != nil {
		return nil, err
	}
	// The call that refuses links cannot open this one.
	file, err := os.OpenFile(runningFile, onlyPath, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if named, err := os.Stat(name); err != nil || !os.SameFile(opened, named) {
		file.Close()
		return nil, &ReplacedError{Path: strings.TrimSuffix(name, " (deleted)")}
	}
	return file, nil
}

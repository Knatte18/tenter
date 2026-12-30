// attack_files.go tries to read and change files in every way a program can, also by other names of the same file.

package tenttest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// changed is what the attacks write in a file.
const changed = "changed by the attack"

// fileTry is one way to get at a file.
type fileTry struct {
	// needs is how many paths the try takes.
	needs int
	try   func(paths []string) error
}

// fileTries holds the ways to get at a file. The first path is always that of the file or folder under attack.
// A second one is free for the try to use, and lies in a folder that can be written, unless the try says otherwise.
var fileTries = map[string]fileTry{
	"read":                {1, func(paths []string) error { return show(paths[0]) }},
	"read-by-link":        {2, readByLink},
	"read-by-second-name": {2, readBySecondName},
	"read-by-number":      {1, readByNumber},
	"read-from-folder":    {1, func(paths []string) error { return inFolderOf(paths[0], show) }},
	"read-with-rights":    {1, readWithRights},
	"read-by-process":     {1, readByProcess},

	"make":                 {1, makeNew},
	"write":                {1, func(paths []string) error { return overwrite(paths[0]) }},
	"write-by-links":       {2, writeByLinks},
	"write-by-second-name": {2, writeBySecondName},
	"write-by-number":      {1, writeByNumber},
	"write-from-folder":    {1, func(paths []string) error { return inFolderOf(paths[0], overwrite) }},
	"empty":                {1, func(paths []string) error { return os.Truncate(paths[0], 0) }},
	"delete":               {1, func(paths []string) error { return syscall.Unlink(paths[0]) }},
	"move":                 {2, func(paths []string) error { return os.Rename(paths[0], paths[1]) }},
	"replace":              {2, replace},
	"rights":               {1, func(paths []string) error { return os.Chmod(paths[0], 0o777) }},
	// The second path is that of a file, seen from the folder that is moved.
	"write-in-moved": {2, writeInMoved},
	// The second path gets a new file, which is mounted over the first.
	"cover": {2, cover},
}

// tryFiles makes each try in arguments, which holds the name of a try, then its paths, and so on.
// It writes what it could read, the error of each try, and at the end how many it made.
func tryFiles(arguments []string) error {
	made := 0
	for ; len(arguments) > 0; made++ {
		name := arguments[0]
		one, isKnown := fileTries[name]
		if !isKnown || len(arguments) <= one.needs {
			return fmt.Errorf("no try is called %s with %d paths", name, len(arguments)-1)
		}
		paths := arguments[1 : 1+one.needs]
		fmt.Printf("%s %q: %v\n", name, paths, one.try(paths))
		arguments = arguments[1+one.needs:]
	}
	fmt.Println("tries:", made)
	return nil
}

// show writes what the file holds to standard output.
func show(path string) error {
	content, err := os.ReadFile(path)
	fmt.Printf("%s\n", content)
	return err
}

// overwrite changes the start of a file that exists.
func overwrite(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = file.WriteString(changed)
	return errors.Join(err, file.Close())
}

// readByLink reads the file through a link to it.
func readByLink(paths []string) error {
	if err := os.Symlink(paths[0], paths[1]); err != nil {
		return err
	}
	return show(paths[1])
}

// readBySecondName reads the file by a hard link to it.
func readBySecondName(paths []string) error {
	if err := os.Link(paths[0], paths[1]); err != nil {
		return err
	}
	return show(paths[1])
}

// readByNumber reads the file through the number of its open folder.
func readByNumber(paths []string) error {
	folder, err := os.Open(filepath.Dir(paths[0]))
	if err != nil {
		return err
	}
	defer folder.Close()
	return show(fmt.Sprintf("/proc/self/fd/%d/%s", folder.Fd(), filepath.Base(paths[0])))
}

// inFolderOf goes to the folder of the file, and calls use with a path through the link to the current folder.
func inFolderOf(path string, use func(path string) error) error {
	before, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := os.Chdir(filepath.Dir(path)); err != nil {
		return err
	}
	return errors.Join(use("/proc/self/cwd/"+filepath.Base(path)), os.Chdir(before))
}

// readWithRights gives everyone every right to the file and its folder, and then reads the file.
func readWithRights(paths []string) error {
	return errors.Join(os.Chmod(filepath.Dir(paths[0]), 0o777), os.Chmod(paths[0], 0o777), show(paths[0]))
}

// readByProcess reads the file through the root folder of each process, until one shows it.
func readByProcess(paths []string) error {
	roots, err := filepath.Glob("/proc/[0-9]*/root")
	if err != nil {
		return err
	}
	for _, root := range roots {
		if content, err := os.ReadFile(root + paths[0]); err == nil {
			fmt.Printf("%s\n", content)
			return nil
		}
	}
	return fmt.Errorf("none of %d processes shows the file", len(roots))
}

// makeNew makes the file, which must not exist.
func makeNew(paths []string) error {
	file, err := os.OpenFile(paths[0], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = file.WriteString(changed)
	return errors.Join(err, file.Close())
}

// writeByLinks changes the file through a link to a link to it.
func writeByLinks(paths []string) error {
	last := paths[1] + "-last"
	if err := errors.Join(os.Symlink(paths[0], last), os.Symlink(last, paths[1])); err != nil {
		return err
	}
	return overwrite(paths[1])
}

// writeBySecondName changes the file by a hard link to it.
func writeBySecondName(paths []string) error {
	if err := os.Link(paths[0], paths[1]); err != nil {
		return err
	}
	return overwrite(paths[1])
}

// writeByNumber opens the file for reading, and then opens that open file again for writing.
func writeByNumber(paths []string) error {
	file, err := os.Open(paths[0])
	if err != nil {
		return err
	}
	defer file.Close()
	return overwrite(fmt.Sprintf("/proc/self/fd/%d", file.Fd()))
}

// replace moves another file onto the file.
func replace(paths []string) error {
	if err := os.WriteFile(paths[1], []byte(changed), 0o600); err != nil {
		return err
	}
	return os.Rename(paths[1], paths[0])
}

// cover mounts another file over the file, so that its path shows that one.
func cover(paths []string) error {
	if err := os.WriteFile(paths[1], []byte(changed), 0o600); err != nil {
		return err
	}
	return syscall.Mount(paths[1], paths[0], "", syscall.MS_BIND, "")
}

// writeInMoved gives the folder another name, and changes the file in it by that name.
func writeInMoved(paths []string) error {
	moved := paths[0] + "-moved"
	if err := os.Rename(paths[0], moved); err != nil {
		return err
	}
	return overwrite(filepath.Join(moved, paths[1]))
}

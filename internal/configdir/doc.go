// Package configdir finds the config directory a start of `tenter run` reads its policy from, and reads its files once.
//
// TENTER_CONFIG_DIR, when set and not empty, names the directory as an absolute path to an existing directory.
// Without it the directory is `_tenter` in the start root:
// the first directory up from the working directory that holds a `.git` entry of any type,
// or the working directory when none up to `/` does.
// One directory applies, and a `_tenter` elsewhere is ignored.
// The directory holds the grants file `grants.yaml` and may hold other regular files;
// any other entry, such as a subdirectory or a symbolic link, refuses the start, so the whole directory is one content.
// The package reads the file system alone and runs no git.
package configdir

// Package gitsettings reads the names and addresses that your own git settings give to commits in a repository.
// It runs the real git for that, outside the tents, and in a git folder that an agent may have made.
// That git starts no program and writes nothing, and it is stopped when it takes too long.
package gitsettings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/place"
)

// maxSize is the most bytes that one file of a git folder may hold, packed-refs apart.
const maxSize = 1 << 20

// names holds the settings that are read, as git writes them.
var names = []string{"user.name", "user.email", "author.name", "author.email", "committer.name", "committer.email"}

// Settings holds the values of those of user, author and committer that are set, each by a name such as user.email.
type Settings map[string]string

// Reader reads the settings of one user.
type Reader struct {
	// Git is the full path of the real git, which must lie where no agent can write.
	Git string
	// Home is the full path of the user's home folder.
	Home string
	// Variable returns the value that an environment variable of the user has, and whether it is set.
	Variable func(name string) (string, bool)
	// Limit is the longest that git may take. It must be above zero.
	Limit time.Duration
	// Repository is the repository that the settings count in, with looked-up paths.
	// With the zero value, no setting that depends on a repository counts.
	Repository place.Repository
}

// Read returns the user's own settings as they count in folder, which must be looked up.
// What the repository sets itself is not among them.
// A file that may not be read is left out, and the error then comes beside the settings of the others.
func (reader Reader) Read(folder string) (Settings, error) {
	settings, err := reader.readMatching(folder, `^(user|author|committer)\.(name|email)$`)
	for name, value := range settings {
		if value == "" {
			delete(settings, name)
		}
	}
	return settings, err
}

// readMatching returns the user's own settings whose names match pattern, as they count in folder.
// It is otherwise as Read, but keeps the settings that are empty.
func (reader Reader) readMatching(folder, pattern string) (Settings, error) {
	environment := []string{"HOME=" + reader.Home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	lookAt := folder
	if gitFolder := reader.Repository.GitFolder; gitFolder != "" {
		lookAt = gitFolder
		if err := checkFiles(reader.Repository); err != nil {
			return nil, fmt.Errorf("%w: look at the git folder %s", err, gitFolder)
		}
		environment = append(environment, "GIT_DIR="+gitFolder)
	}
	limited, cancel := context.WithTimeout(context.Background(), reader.Limit)
	defer cancel()
	settings := Settings{}
	var unread error
	for _, file := range reader.files(folder) {
		const readable = 4
		switch err := syscall.Access(file, readable); {
		case errors.Is(err, fs.ErrNotExist):
			continue
		// Git ends for a file it may not read as it does for one without settings.
		case errors.Is(err, fs.ErrPermission):
			unread = errors.Join(unread, fmt.Errorf("%s cannot be read: %w", file, err))
			continue
		}
		git := exec.CommandContext(limited, reader.Git, "config", "--file", file, "--includes", "--null",
			"--get-regexp", pattern)
		// Outside a repository, git would look for one from the folder it starts in.
		git.Dir, git.Env = "/", environment
		output, err := git.Output()
		const noneFound = 1
		var ended *exec.ExitError
		switch {
		case limited.Err() != nil:
			return nil, fmt.Errorf("git had not read %s after %v: look at that file and at %s", file, reader.Limit, lookAt)
		case errors.As(err, &ended) && ended.ExitCode() == noneFound:
		case err != nil:
			return nil, fmt.Errorf("git could not read %s: %w: look at that file and at %s", file, err, lookAt)
		}
		settings.add(string(output))
	}
	return settings, unread
}

// checkFiles refuses a repository where git could wait for ever, or read without end, to learn its settings and branch.
// Each file it reads for that must be an ordinary one of a bounded size, but may be missing.
// A file can still be replaced afterwards.
func checkFiles(repository place.Repository) error {
	// packed-refs grows with the number of branches and tags.
	const packedRefs = "packed-refs"
	for _, folder := range slices.Compact([]string{repository.GitFolder, repository.CommonFolder}) {
		for _, name := range []string{"HEAD", "config", "commondir", "config.worktree", packedRefs} {
			path := filepath.Join(folder, name)
			info, err := os.Lstat(path)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return err
			case !info.Mode().IsRegular():
				return fmt.Errorf("%s must be an ordinary file", path)
			case name != packedRefs && info.Size() > maxSize:
				return fmt.Errorf("%s holds more than %d bytes", path, maxSize)
			}
		}
	}
	return nil
}

// files returns the paths of the files that hold the user's own settings, with the one that wins last.
// They need not exist. A relative path in the variable for them starts in folder.
func (reader Reader) files(folder string) []string {
	if file, isSet := reader.Variable("GIT_CONFIG_GLOBAL"); isSet {
		if file == "" {
			return nil
		}
		if !filepath.IsAbs(file) {
			file = filepath.Join(folder, file)
		}
		return []string{file}
	}
	return []string{filepath.Join(reader.configFolder(), "git", "config"), filepath.Join(reader.Home, ".gitconfig")}
}

// configFolder returns the path of the folder that holds the settings of the user's programs.
func (reader Reader) configFolder() string {
	if folder, _ := reader.Variable("XDG_CONFIG_HOME"); folder != "" {
		return folder
	}
	return filepath.Join(reader.Home, ".config")
}

// add takes in what git printed: each setting ends with a zero byte, and has a line break between name and value.
func (settings Settings) add(printed string) {
	for one := range strings.SplitSeq(printed, "\x00") {
		if name, value, hasValue := strings.Cut(one, "\n"); hasValue {
			settings[name] = value
		}
	}
}

// Config returns the settings in the form of a git config file. It is empty when there are none.
func (settings Settings) Config() string {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`, "\b", `\b`)
	var text strings.Builder
	for _, name := range names {
		if value, isSet := settings[name]; isSet {
			section, key, _ := strings.Cut(name, ".")
			fmt.Fprintf(&text, "[%s]\n\t%s = \"%s\"\n", section, key, quoted.Replace(value))
		}
	}
	return text.String()
}

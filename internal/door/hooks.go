// hooks.go finds the hooks that git would have run without the door, so that the answer can name those that were skipped.

package door

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	// hooksSetting is the setting that names the folder with the hooks, as git writes it.
	hooksSetting = "core.hookspath"
	hooksFolder  = "hooks"
)

// The events that git has hooks for, as far as an add or a commit leads to them.
const (
	preCommit            = "pre-commit"
	prepareMessage       = "prepare-commit-msg"
	commitMessage        = "commit-msg"
	postCommit           = "post-commit"
	postIndexChange      = "post-index-change"
	referenceTransaction = "reference-transaction"
)

// namedHook is a hook that the repository's settings hold under a name of its own.
type namedHook struct {
	events     []string
	hasCommand bool
	isOff      bool
}

// take takes in the value of one of the hook's settings. A setting without a value has no isSet.
func (hook *namedHook) take(key, value string, isSet bool) {
	switch key {
	case "event":
		// Git forgets those before an empty one.
		if hook.events = append(hook.events, value); value == "" {
			hook.events = nil
		}
	case "command":
		hook.hasCommand = value != ""
	case "enabled":
		hook.isOff = isSet && slices.Contains([]string{"", "0", "false", "no", "off"}, strings.ToLower(value))
	}
}

// eventsOf returns the events that request leads to when git does all that it asks for.
func eventsOf(request Request) []string {
	if request.Command == addCommand || request.has("--dry-run") {
		return []string{postIndexChange}
	}
	events := []string{prepareMessage, postCommit, postIndexChange, referenceTransaction}
	if !request.has("--no-verify") {
		events = append(events, preCommit, commitMessage)
	}
	return events
}

// hookedEvents returns those of the events of request that the repository has a hook for.
func (small *smallTent) hookedEvents(ctx context.Context, request Request) ([]string, error) {
	events := eventsOf(request)
	hasNamed := func(event string) bool {
		for _, hook := range small.hooks {
			if hook.hasCommand && !hook.isOff && slices.Contains(hook.events, event) {
				return true
			}
		}
		return false
	}
	runsNamed := false
	if slices.ContainsFunc(events, hasNamed) {
		var err error
		if runsNamed, err = small.runsNamedHooks(ctx); err != nil {
			return nil, err
		}
	}
	folder, err := small.hookFolder()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(events, func(event string) bool {
		return !(runsNamed && hasNamed(event)) && !small.isHook(filepath.Join(folder, event))
	}), nil
}

// runsNamedHooks reports whether git is of a version that runs hooks which the settings name.
func (small *smallTent) runsNamedHooks(ctx context.Context) (bool, error) {
	did, err := small.ask(ctx, run{arguments: []string{"version"}})
	if err != nil {
		return false, err
	}
	var major, minor int
	if _, err := fmt.Sscanf(string(did.output), "git version %d.%d", &major, &minor); err != nil {
		return false, fmt.Errorf("git says that its version is %q: %w", did.output, err)
	}
	return major > 2 || major == 2 && minor >= 54, nil
}

// hookFolder returns the path of the folder where the repository has its hooks, by its own settings.
func (small *smallTent) hookFolder() (string, error) {
	path, isSet := small.own[hooksSetting]
	if !isSet {
		return filepath.Join(small.checkout.CommonFolder, hooksFolder), nil
	}
	// Git looks in the root for an empty path.
	if path == "" {
		return "/", nil
	}
	if afterTilde, isInHome := strings.CutPrefix(path, "~"); isInHome {
		return small.folderInHome(afterTilde)
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(small.checkout.Folder, path), nil
	}
	return path, nil
}

// folderInHome returns the folder that a path names by what follows its ~.
// For a user that the machine does not list, it returns a path that nothing can lie below.
func (small *smallTent) folderInHome(afterTilde string) (string, error) {
	name, below, _ := strings.Cut(afterTilde, "/")
	if name == "" {
		return filepath.Join(small.asking.Home, below), nil
	}
	home, err := homeOfUser(name)
	if err != nil || home == "" {
		return os.DevNull, err
	}
	return filepath.Join(home, below), nil
}

// homeOfUser returns the home folder of the user called name, and "" when the machine's file of users has none.
func homeOfUser(name string) (string, error) {
	// With the C compiler, the standard library looks users up through the C library.
	// That library loads files that a program without shared libraries cannot count on.
	users, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(users)) {
		fields := strings.Split(line, ":")
		if len(fields) > 5 && fields[0] == name {
			return fields[5], nil
		}
	}
	return "", nil
}

// isHook reports whether path leads to a file that git would run and that the tent can read.
// The agent can have chosen the path, so it is told nothing about a file that it cannot read.
func (small *smallTent) isHook(path string) bool {
	found, err := safepath.LookUp(path)
	if err != nil || !found.Exists {
		return false
	}
	if around, _ := small.asking.Decide(found.Path); !around.Kind.IsReadable() {
		return false
	}
	const executable = 1
	info, err := os.Lstat(found.Path)
	return err == nil && info.Mode().IsRegular() && syscall.Access(found.Path, executable) == nil
}

// skippedHooks returns the line that names those of the hooked events that git came to, and nothing when it came to none.
// code is git's exit code for request, and hasNewIndex says whether it left another index.
func skippedHooks(hooked []string, request Request, code int, hasNewIndex bool) string {
	// Git ends with 1 when there is nothing to commit, which it finds out after the first hook.
	const nothingToCommit = 1
	hasLooked := code == 0 || code == nothingToCommit
	skipped := slices.DeleteFunc(slices.Clone(hooked), func(event string) bool {
		switch event {
		case postIndexChange:
			return !hasNewIndex && !(hasLooked && request.writesPassingIndex())
		case preCommit:
			return !hasLooked
		}
		return code != 0
	})
	if len(skipped) == 0 {
		return ""
	}
	slices.Sort(skipped)
	return "tenter: git hooks were skipped: " + strings.Join(skipped, ", ") + "\n"
}

// writesPassingIndex reports whether the request is a dry run for which git writes an index and then throws it away.
func (request Request) writesPassingIndex() bool {
	return request.Command == commitCommand && request.has("--dry-run") &&
		(request.has("--all") || request.has("--include") || len(request.Paths) > 0)
}

// indexFile returns what is known about the index of the checkout, and nil when there is none.
func (small *smallTent) indexFile() os.FileInfo {
	info, err := os.Lstat(filepath.Join(small.checkout.GitFolder, "index"))
	if err != nil {
		return nil
	}
	return info
}

// hasNewIndex reports whether git has written the index since it was as before says.
// Git puts a new file in its place then.
func (small *smallTent) hasNewIndex(before os.FileInfo) bool {
	now := small.indexFile()
	return now != nil && (before == nil || !os.SameFile(before, now))
}

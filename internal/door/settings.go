// settings.go decides which settings git gets: the user's own name, address and ignore file.
// It turns off those that start a program.

package door

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/tenter/internal/gitsettings"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	// ignoreSetting is the setting that names an ignore file, as git writes it.
	ignoreSetting = "core.excludesfile"
	// hookPrefix and filterPrefix are what the settings of a hook and of a filter begin with.
	hookPrefix   = "hook."
	filterPrefix = "filter."
	// askedSettings matches the settings that the guard asks the repository for.
	askedSettings = `^((hook|filter)\..*|(user|author|committer)\.(name|email)|core\.(excludesfile|hookspath))$`
)

// setting is a setting of git and its value.
type setting struct {
	name, value string
}

// fixedSettings holds the settings that win over those of every repository, so that git starts no program.
var fixedSettings = []setting{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", os.DevNull},
	{"commit.gpgSign", "false"},
	{"commit.verbose", "false"},
	{"commit.cleanup", "whitespace"},
	{"rerere.enabled", "false"},
	{"gc.auto", "0"},
	{"maintenance.auto", "false"},
	{"status.submoduleSummary", "false"},
}

// filterOff holds the settings that turn a filter off, by what follows its name.
var filterOff = []setting{{"clean", ""}, {"process", ""}, {"required", "false"}}

// takeSettings learns what the repository sets.
func (room *room) takeSettings(ctx context.Context) error {
	const noneFound = 1
	did, err := room.ask(ctx, run{arguments: []string{"config", "--null", "--show-scope", "--get-regexp", askedSettings}}, noneFound)
	if err != nil {
		return err
	}
	room.own, room.hooks, room.filters = map[string]string{}, map[string]*namedHook{}, map[string]bool{}
	// Each setting has two texts: its scope, and its name with the value.
	for one := range slices.Chunk(splitZero(string(did.output)), 2) {
		// The settings that the guard itself gives git have this scope.
		if one[0] == "command" {
			continue
		}
		name, value, isSet := strings.Cut(one[1], "\n")
		if hook, key, isHook := cutName(name, hookPrefix); isHook {
			if room.hooks[hook] == nil {
				room.hooks[hook] = &namedHook{}
			}
			room.hooks[hook].take(key, value, isSet)
		} else if filter, _, isFilter := cutName(name, filterPrefix); isFilter {
			room.filters[filter] = true
		} else {
			room.own[name] = value
		}
	}
	return nil
}

// cutName returns the name of the hook or the filter that a setting is about, and what follows that name.
// It reports false for a setting that does not begin with prefix, or that has no such name in it, as hook.enabled.
func cutName(setting, prefix string) (name, key string, isIt bool) {
	rest, isPrefixed := strings.CutPrefix(setting, prefix)
	end := strings.LastIndexByte(rest, '.')
	if !isPrefixed || end < 0 {
		return "", "", false
	}
	return rest[:end], rest[end+1:], true
}

// readIgnoreFile returns the content of the user's own ignore file, and nil when none counts.
// It refuses a file that is reached through a link which an agent could have made.
func (room *room) readIgnoreFile(reader gitsettings.Reader) ([]byte, error) {
	path, err := reader.IgnoreFile(room.folder)
	if err != nil || path == "" {
		return nil, err
	}
	found, err := safepath.LookUp(path)
	if err != nil || !found.Exists {
		return nil, err
	}
	for _, link := range found.Links {
		if _, isWritable := room.asking.OpenForWriting(link.Path); isWritable {
			return nil, fmt.Errorf("your ignore file %s is reached through the link %s, which an agent can change", path, link.Path)
		}
	}
	content, isOrdinary, err := readOrdinaryFile(found.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && !isOrdinary:
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("your ignore file cannot be used: %w", err)
	}
	return content, nil
}

// identity returns the variables that give a commit its author and committer.
// For each setting, the value of the repository counts when it has one, and else that of the user.
func (room *room) identity(reader gitsettings.Reader) ([]place.Variable, error) {
	yours, err := reader.Read(room.folder)
	if err != nil {
		return nil, err
	}
	valueOf := func(name string) string {
		if value := room.own[name]; value != "" {
			return value
		}
		return yours[name]
	}
	var variables []place.Variable
	for _, who := range []string{"author", "committer"} {
		for _, what := range []string{"name", "email"} {
			value := valueOf(who + "." + what)
			if value == "" {
				value = valueOf("user." + what)
			}
			if value == "" {
				return nil, fmt.Errorf("a commit needs the setting user.%s: someone outside the tent must set it, "+
					"as with git config --global user.%s", what, what)
			}
			variables = append(variables, place.Variable{Name: "GIT_" + strings.ToUpper(who+"_"+what), Value: value})
		}
	}
	return variables, nil
}

// environment returns the variables that every git in a room gets, with the settings that win over the repository's.
func (room *room) environment(one run) []place.Variable {
	settings := append([]setting{}, fixedSettings...)
	if !one.hasOwnAttributes {
		settings = append(settings, setting{"core.attributesFile", os.DevNull})
	}
	if !one.changes {
		// The real info/attributes lies in the room for questions, so the filters are turned off by their names there.
		for filter := range room.filters {
			for _, off := range filterOff {
				settings = append(settings, setting{filterPrefix + filter + "." + off.name, off.value})
			}
		}
	}
	if room.ignored != nil {
		settings = append(settings, setting{ignoreSetting, ignoreFile})
	}
	for hook := range room.hooks {
		settings = append(settings, setting{hookPrefix + hook + ".enabled", "false"})
	}
	variables := []place.Variable{
		{Name: "HOME", Value: room.asking.Home},
		{Name: "GIT_DIR", Value: room.checkout.GitFolder},
		{Name: "GIT_WORK_TREE", Value: room.checkout.Folder},
		{Name: "GIT_COMMON_DIR", Value: room.checkout.CommonFolder},
		{Name: "GIT_NO_LAZY_FETCH", Value: "1"},
		{Name: "GIT_CONFIG_NOSYSTEM", Value: "1"},
		{Name: "GIT_CONFIG_GLOBAL", Value: os.DevNull},
		{Name: "GIT_EDITOR", Value: ":"},
		{Name: "GIT_CONFIG_COUNT", Value: strconv.Itoa(len(settings))},
	}
	if !one.changes {
		variables = append(variables, place.Variable{Name: "GIT_OPTIONAL_LOCKS", Value: "0"})
	}
	for i, one := range settings {
		variables = append(variables,
			place.Variable{Name: fmt.Sprintf("GIT_CONFIG_KEY_%d", i), Value: one.name},
			place.Variable{Name: fmt.Sprintf("GIT_CONFIG_VALUE_%d", i), Value: one.value})
	}
	return variables
}

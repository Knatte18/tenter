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
	// hookPrefix is what the settings of a hook begin with.
	hookPrefix = "hook."
	// askedSettings matches the settings that the door asks the repository for.
	askedSettings = `^(hook\..*|(user|author|committer)\.(name|email)|core\.(excludesfile|hookspath))$`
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

// takeSettings learns what the repository sets, and reads the user's own ignore file when the repository has none.
func (small *smallTent) takeSettings(ctx context.Context, reader gitsettings.Reader) error {
	const noneFound = 1
	did, err := small.ask(ctx, run{arguments: []string{"config", "--null", "--show-scope", "--get-regexp", askedSettings}}, noneFound)
	if err != nil {
		return err
	}
	small.own, small.hooks = map[string]string{}, map[string]*namedHook{}
	// Each setting has two texts: its scope, and its name with the value.
	for one := range slices.Chunk(splitZero(string(did.output)), 2) {
		// The settings that the door itself gives git have this scope.
		if one[0] == "command" {
			continue
		}
		name, value, isSet := strings.Cut(one[1], "\n")
		if rest, isHook := strings.CutPrefix(name, hookPrefix); isHook {
			// A setting such as hook.enabled has no name of a hook in it.
			if end := strings.LastIndexByte(rest, '.'); end >= 0 {
				hook := rest[:end]
				if small.hooks[hook] == nil {
					small.hooks[hook] = &namedHook{}
				}
				small.hooks[hook].take(rest[end+1:], value, isSet)
			}
			continue
		}
		small.own[name] = value
	}
	if _, isSet := small.own[ignoreSetting]; isSet {
		return nil
	}
	path, err := reader.IgnoreFile(small.folder)
	if err != nil {
		return err
	}
	small.ignored, err = small.readIgnoreFile(path)
	return err
}

// readIgnoreFile returns the content of the user's ignore file at path, and nil when none counts.
// It refuses a path that leads through a link which an agent could have made.
func (small *smallTent) readIgnoreFile(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	found, err := safepath.LookUp(path)
	if err != nil || !found.Exists {
		return nil, err
	}
	for _, link := range found.Links {
		if _, isWritable := small.asking.OpenForWriting(link.Path); isWritable {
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
func (small *smallTent) identity(reader gitsettings.Reader) ([]place.Variable, error) {
	yours, err := reader.Read(small.folder)
	if err != nil {
		return nil, err
	}
	valueOf := func(name string) string {
		if value := small.own[name]; value != "" {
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

// environment returns the variables that every git of the door gets, with the settings that win over the repository's.
func (small *smallTent) environment(one run) []place.Variable {
	settings := append([]setting{}, fixedSettings...)
	if !one.hasFilters {
		settings = append(settings, setting{"core.attributesFile", os.DevNull})
	}
	if small.ignored != nil {
		settings = append(settings, setting{ignoreSetting, ignoreFile})
	}
	for hook := range small.hooks {
		settings = append(settings, setting{hookPrefix + hook + ".enabled", "false"})
	}
	variables := []place.Variable{
		{Name: "HOME", Value: small.asking.Home},
		{Name: "GIT_DIR", Value: small.checkout.GitFolder},
		{Name: "GIT_WORK_TREE", Value: small.checkout.Folder},
		{Name: "GIT_COMMON_DIR", Value: small.checkout.CommonFolder},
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

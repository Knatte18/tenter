// values.go fills in the environment variables of the tent.

package compile

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// environment returns the variables of the tent but PATH.
// Those that the lines let in come after tenter's own, and those of the addresses with rules come last.
func (c *compiler) environment() ([]place.Variable, error) {
	variables := []place.Variable{
		{Name: "HOME", Value: c.input.Home},
		{Name: "USER", Value: c.input.User},
		{Name: "LANG", Value: "C.UTF-8"},
	}
	variables = append(variables, proxyVariables()...)
	if terminal, isSet := c.input.Variable("TERM"); isSet {
		variables = append(variables, place.Variable{Name: "TERM", Value: terminal})
	}

	lines := slices.Clone(c.input.Policy.Env)
	for _, pack := range c.input.Packs {
		lines = append(lines, pack.Env...)
	}
	given := map[string]string{}
	first := map[string]policy.Position{}
	for _, line := range lines {
		for _, entry := range c.list.Entries {
			if entry.Variable == line.Name || entry.Trust == line.Name {
				return nil, line.Refuse(fmt.Sprintf("%s gets the value that programs need for %s: %s",
					line.Name, entry.Host, positionText(entry.Decider)))
			}
		}
		value, isSet := c.valueOf(line)
		if !isSet {
			continue
		}
		if earlier, isGiven := given[line.Name]; !isGiven {
			given[line.Name] = value
			first[line.Name] = line.Position
			variables = append(variables, place.Variable{Name: line.Name, Value: value})
		} else if earlier != value {
			return nil, line.Refuse(fmt.Sprintf("%s has another value on line %d of %s",
				line.Name, first[line.Name].Line, first[line.Name].File))
		}
	}
	for _, entry := range c.list.Entries {
		variable := place.Variable{Name: entry.Variable, Value: entry.LocalAddress()}
		if entry.Trust != "" {
			variable = place.Variable{Name: entry.Trust, Value: place.CertificatesFile}
		}
		if !slices.Contains(variables, variable) {
			variables = append(variables, variable)
		}
	}
	return variables, nil
}

// valueOf returns the value of the variable in the tent, and false when it is not set there.
func (c *compiler) valueOf(variable policy.Variable) (string, bool) {
	if !variable.HasValue {
		return c.input.Variable(variable.Name)
	}
	value := strings.ReplaceAll(variable.Value, policy.FolderAsName, c.startName)
	if value == "~" || strings.HasPrefix(value, "~/") {
		value = c.input.Home + value[1:]
	}
	return value, true
}

// folderAsName returns path as one name, with a - for each character that is not an English letter or a digit.
func folderAsName(path string) string {
	return strings.Map(func(character rune) rune {
		switch {
		case 'a' <= character && character <= 'z', 'A' <= character && character <= 'Z', '0' <= character && character <= '9':
			return character
		}
		return '-'
	}, path)
}

// mapKeys returns the keys of a map in order.
func mapKeys[Value any](values map[string]Value) []string {
	return slices.Sorted(maps.Keys(values))
}

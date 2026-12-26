// network.go gathers the open addresses and the addresses with rules, and the variables that lead programs to the proxy.

package compile

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// addNetwork adds the addresses that the policy and the packs list, each once.
// It refuses those that say different things about one address or one variable.
func (c *compiler) addNetwork() error {
	c.list.EveryAddress = c.input.Policy.EveryAddress != nil
	if err := c.addEntries(c.input.Policy.Lines, true); err != nil {
		return err
	}
	lines := slices.Clone(c.input.Policy.Network)
	for _, pack := range c.input.Packs {
		if err := c.addEntries(pack.Lines, false); err != nil {
			return err
		}
		lines = append(lines, pack.Network...)
	}
	for _, line := range lines {
		if entry, hasEntry := c.list.EntryFor(line.Host, line.Port); hasEntry {
			return line.Refuse(fmt.Sprintf("%s has rules (%s), and a line without rules cannot stand beside them",
				line.Host, positionText(entry.Decider)))
		}
		isListed := slices.ContainsFunc(c.list.Network, func(open place.Address) bool {
			return open.Host == line.Host && open.Port == line.Port
		})
		if !isListed {
			c.list.Network = append(c.list.Network, addressOf(line))
		}
	}
	return nil
}

// addressOf returns the address that a line opens.
func addressOf(line policy.Address) place.Address {
	return place.Address{Host: line.Host, Port: line.Port, Decider: place.Position(line.Position)}
}

// addEntries adds the addresses with rules that one policy or pack lists.
func (c *compiler) addEntries(lines policy.Lines, inPolicy bool) error {
	for _, line := range lines.Entries {
		added, err := c.entryOf(line, inPolicy)
		if err != nil {
			return err
		}
		if added.Login != nil && added.Login.Renew != nil {
			for _, variable := range lines.Env {
				if value, isSet := c.valueOf(variable); isSet {
					added.Login.RenewEnvironment = append(added.Login.RenewEnvironment,
						place.Variable{Name: variable.Name, Value: value})
				}
			}
		}
		if earlier, isListed := c.list.EntryFor(line.Host, line.Port); isListed {
			if !hasSameRules(earlier, added) {
				return line.Refuse(line.Host + " has other rules already: " + positionText(earlier.Decider))
			}
			continue
		}
		earlierVia := 0
		for _, earlier := range c.list.Entries {
			if name, clashes := clashingVariable(earlier, added); clashes {
				return line.Refuse(fmt.Sprintf("the variable %s is set for %s already: %s",
					name, earlier.Host, positionText(earlier.Decider)))
			}
			if earlier.Trust == "" {
				earlierVia++
			}
		}
		if added.Trust == "" {
			added.LocalPort = place.ProxyPort + 1 + earlierVia
		}
		c.list.Entries = append(c.list.Entries, added)
		if added.Login != nil {
			c.list.FalseKey = c.input.FalseKey
		}
	}
	return nil
}

// clashingVariable returns the variable that two entries for different addresses would give different values.
// It reports false when there is none. Under trust, the value is the same for every address.
func clashingVariable(a, b place.Entry) (string, bool) {
	switch {
	case a.Variable != "" && (a.Variable == b.Variable || a.Variable == b.Trust):
		return a.Variable, true
	case a.Trust != "" && a.Trust == b.Variable:
		return a.Trust, true
	}
	return "", false
}

// entryOf returns the entry that a line gives, but for its port in the tent.
func (c *compiler) entryOf(line policy.Entry, inPolicy bool) (place.Entry, error) {
	entry := place.Entry{Host: line.Host, Port: line.Port, Decider: place.Position(line.Position),
		Variable: line.Variable, Trust: line.Trust}
	for _, request := range line.Allow {
		entry.Allow = append(entry.Allow, place.Request(request))
	}
	// The order of the lines means nothing, so it makes no two entries differ.
	slices.SortFunc(entry.Allow, func(a, b place.Request) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
	})
	entry.Allow = slices.Compact(entry.Allow)
	if line.Login == nil {
		return entry, nil
	}
	file, err := c.addLogin(line, inPolicy)
	if err != nil {
		return place.Entry{}, err
	}
	entry.Login = &place.Login{File: file, Key: line.Login.Key, Header: line.Login.Header, Expires: line.Login.Expires,
		Renew: line.Login.Renew}
	for _, added := range line.Login.Adds {
		entry.Login.Adds = append(entry.Login.Adds, place.AddedHeader(added))
	}
	slices.SortFunc(entry.Login.Adds, func(a, b place.AddedHeader) int { return cmp.Compare(a.Name, b.Name) })
	return entry, nil
}

// hasSameRules reports whether two entries for one address differ in nothing but where they stand.
func hasSameRules(a, b place.Entry) bool {
	a.Decider, a.LocalPort = b.Decider, b.LocalPort
	if a.Login != nil && b.Login != nil {
		// The variables come from the file around the entry.
		login := *a.Login
		login.RenewEnvironment = b.Login.RenewEnvironment
		a.Login = &login
	}
	return reflect.DeepEqual(a, b)
}

// proxyVariables returns the variables that programs find the proxy by, and that keep them from using it in the tent.
func proxyVariables() []place.Variable {
	proxy := fmt.Sprintf("http://127.0.0.1:%d", place.ProxyPort)
	const direct = "localhost,127.0.0.1,::1"
	return []place.Variable{
		{Name: "HTTPS_PROXY", Value: proxy}, {Name: "HTTP_PROXY", Value: proxy}, {Name: "NO_PROXY", Value: direct},
		{Name: "https_proxy", Value: proxy}, {Name: "http_proxy", Value: proxy}, {Name: "no_proxy", Value: direct},
	}
}

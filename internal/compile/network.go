// network.go gathers the open addresses, and the variables that lead programs to the proxy.

package compile

import (
	"fmt"
	"slices"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
)

// addNetwork adds the addresses that the policy and the packs open to the list, each once.
func (c *compiler) addNetwork() {
	c.list.EveryAddress = c.input.Policy.EveryAddress != nil
	lines := slices.Clone(c.input.Policy.Network)
	for _, pack := range c.input.Packs {
		lines = append(lines, pack.Network...)
	}
	for _, line := range lines {
		isListed := slices.ContainsFunc(c.list.Network, func(open place.Address) bool {
			return open.Host == line.Host && open.Port == line.Port
		})
		if !isListed {
			c.list.Network = append(c.list.Network, addressOf(line))
		}
	}
}

// addressOf returns the address that a line opens.
func addressOf(line policy.Address) place.Address {
	return place.Address{Host: line.Host, Port: line.Port, Decider: place.Position(line.Position)}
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

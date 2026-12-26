// values.go reads the lines that name no path: network addresses and environment variables.

package policy

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultPort is the port of a line under network that names none, which is that of encrypted web pages.
const DefaultPort = 443

var (
	hostForm         = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]*[a-z0-9_])?\.)+[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?$`)
	packNameForm     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	variableNameForm = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ownVariables holds the variables that tenter gives every tent itself.
var ownVariables = []string{
	"HOME", "USER", "PATH", "TERM", "LANG",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
}

// Address is a network address, which covers the names below it too.
type Address struct {
	Position
	// Host is in small letters.
	Host string
	Port int
}

// network returns the addresses under network, or the position of the word that opens all of them.
func (r reader) network(value *yaml.Node) ([]Address, *Position, error) {
	if value.Kind == yaml.ScalarNode && value.Value == "all" {
		if r.inPack {
			return nil, nil, r.refuse(value, "only the policy can open every address, not a pack")
		}
		position := r.at(value)
		return nil, &position, nil
	}
	if value.Kind == yaml.MappingNode {
		return nil, nil, r.refuse(value, "an address with rules cannot be used: %s", noLogins)
	}
	if value.Kind != yaml.SequenceNode {
		return nil, nil, r.refuse(value, "network takes a list of addresses, or the word all")
	}
	addresses := make([]Address, 0, len(value.Content))
	for _, entry := range value.Content {
		if entry.Kind == yaml.MappingNode {
			return nil, nil, r.refuse(entry, "an address with rules cannot be used: %s", noLogins)
		}
		if err := r.checkText("network", entry); err != nil {
			return nil, nil, err
		}
		address, err := r.address(entry)
		if err != nil {
			return nil, nil, err
		}
		addresses = append(addresses, address)
	}
	return addresses, nil, nil
}

// address returns the address in node, on port 443 when it names none.
func (r reader) address(node *yaml.Node) (Address, error) {
	host, portText, hasPort := strings.Cut(node.Value, ":")
	host = strings.ToLower(host)
	if !hostForm.MatchString(host) {
		return Address{}, r.refuse(node, "%s is not an address with a dot in it, such as nrk.no or example.com:8443", node.Value)
	}
	if !IsHost(host) {
		return Address{}, r.refuse(node, "%s ends in a number, and network takes only names, such as nrk.no", node.Value)
	}
	port := DefaultPort
	if hasPort {
		number, err := strconv.ParseUint(portText, 10, 16)
		if err != nil || number == 0 {
			return Address{}, r.refuse(node, "%s has a port that is not a number from 1 to 65535", node.Value)
		}
		port = int(number)
	}
	return Address{Position: r.at(node), Host: host, Port: port}, nil
}

// IsHost reports whether a line under network can hold host, which must be in small letters and without a port.
func IsHost(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	return hostForm.MatchString(host) && strings.Trim(last, "0123456789") != ""
}

// variables returns the variables listed under env.
func (r reader) variables(value *yaml.Node) ([]Variable, error) {
	entries, err := r.entries("env", value)
	if err != nil {
		return nil, err
	}
	variables := make([]Variable, 0, len(entries))
	for _, entry := range entries {
		name, text, hasValue := strings.Cut(entry.Value, "=")
		switch {
		case !variableNameForm.MatchString(name):
			return nil, r.refuse(entry, "%s cannot be the name of a variable", name)
		case slices.Contains(ownVariables, name):
			return nil, r.refuse(entry, "tenter sets %s itself", name)
		case strings.Contains(text, variableStart):
			return nil, r.refuse(entry, "${env:} works only in paths")
		case strings.Contains(strings.ReplaceAll(text, FolderAsName, ""), "${"):
			return nil, r.refuse(entry, "the value holds a ${ that is not %s", FolderAsName)
		}
		variables = append(variables, Variable{Position: r.at(entry), Name: name, Value: text, HasValue: hasValue})
	}
	return variables, nil
}

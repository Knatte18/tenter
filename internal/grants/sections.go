// sections.go holds a grants file's env and network sections: their shapes and checks.
// It also builds the environment a program gets, and names the Landlock TCP layer a network section asks for.

package grants

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/tenter/internal/landlock"
	"github.com/Knatte18/tenter/internal/proxy"
)

// The values network.access takes.
const (
	// NetworkAccessNone gives the program no network beyond a loopback interface.
	// The interface is that of a network namespace of its own while the machine enforces the namespaces layer.
	NetworkAccessNone = "none"
	// NetworkAccessProxy gives the program, beyond loopback, the proxy its network.proxy section sets up.
	NetworkAccessProxy = "proxy"
)

// accessValues lists the values network.access takes, for a refusal to name.
const accessValues = "[" + NetworkAccessNone + " " + NetworkAccessProxy + "]"

// The values network.local_tcp takes.
const (
	// LocalTCPDeny lets the program bind no TCP port and connect to none, on loopback included, but the proxy's.
	LocalTCPDeny = "deny"
	// LocalTCPAllow lets the program bind and connect TCP ports on the loopback interface of its namespace.
	LocalTCPAllow = "allow"
)

// localTCPValues lists the values network.local_tcp takes, for a refusal to name.
const localTCPValues = "[" + LocalTCPAllow + " " + LocalTCPDeny + "]"

// The values network.proxy.untrusted.mode takes.
const (
	// UntrustedModeLog counts the bytes sent to untrusted hosts, logs each budget they pass and forwards them.
	UntrustedModeLog = "log"
	// UntrustedModeEnforce refuses the bytes, tunnels and host names that would pass a budget.
	UntrustedModeEnforce = "enforce"
)

// modeValues lists the values network.proxy.untrusted.mode takes, for a refusal to name.
const modeValues = "[" + UntrustedModeEnforce + " " + UntrustedModeLog + "]"

// maxPort is the highest TCP port; the lowest is 1.
const maxPort = 65535

// loopbackNames is what NO_PROXY holds under a proxy, so a client reaches loopback without the proxy.
const loopbackNames = "127.0.0.1,localhost,::1"

// keepPrefixMark ends an env.keep name that keeps every variable with the prefix before it.
const keepPrefixMark = "*"

// EnvPolicy is a grants file's env section: the environment variables the program keeps from its caller,
// and those it is given.
type EnvPolicy struct {
	// Keep lists the names of the variables the program keeps; the program gets no other but Set's and the proxy's.
	// A name ending in `*` keeps every variable whose name opens with the prefix before the `*`.
	Keep []string `yaml:"keep"`
	// Set maps the name of each variable the program is given to its value.
	// A value opening with `~/` lies under the home directory, and so does the path of one opening with `file://~/`;
	// any other is taken as it is.
	Set map[string]string `yaml:"set"`
}

// homeOpening opens an env.set value that lies under the home directory.
const homeOpening = homePlaceholder + "/"

// fileURLScheme opens a file URL.
const fileURLScheme = "file://"

// fileURLHomeOpening opens an env.set value that is a file URL whose path lies under the home directory.
const fileURLHomeOpening = fileURLScheme + homeOpening

// NetworkPolicy is a grants file's network section: what the program reaches over the network.
type NetworkPolicy struct {
	// Access is NetworkAccessNone or NetworkAccessProxy.
	Access string `yaml:"access"`
	// LocalTCP is LocalTCPDeny or LocalTCPAllow.
	LocalTCP string `yaml:"local_tcp"`
	// Proxy is the proxy the program reaches the network through, set under NetworkAccessProxy alone.
	Proxy *ProxyPolicy `yaml:"proxy"`
}

// ProxyPolicy is a network section's proxy: its loopback port, its events file and its optional unix listener.
// It also holds what the proxy lets the program reach.
type ProxyPolicy struct {
	// Port is the TCP port the proxy listens on, on the loopback interface of the program's network namespace.
	// For a program that runs without one, it is the host's loopback interface.
	Port int `yaml:"port"`
	// UnixSocket is the path of the unix socket the proxy also listens on for the trusted routes, or empty for none.
	// The path is absolute or opens with `~`.
	UnixSocket string `yaml:"unix_socket"`
	// Events is the path of the file the proxy appends its events to, absolute or opening with `~`.
	Events string `yaml:"events"`
	// Untrusted is what the proxy lets the program reach through CONNECT tunnels.
	Untrusted UntrustedPolicy `yaml:"untrusted"`
	// Trusted maps each trusted route's name to the route.
	Trusted map[string]TrustedRoute `yaml:"trusted"`
}

// UntrustedPolicy is what a proxy lets a program reach through CONNECT tunnels to hosts the caller does not trust,
// and the budgets that bound what the program sends them.
type UntrustedPolicy struct {
	// Ports lists the ports a CONNECT may name; the proxy refuses every other, so an empty list allows no tunnel.
	Ports []int `yaml:"ports"`
	// Hosts lists the hosts a CONNECT may name: host names, `*.` and a host name for the names below it, and IP addresses.
	// Nil lets a CONNECT name any host, and an empty list none; a grants file's `hosts` key with no value is refused.
	// Under UntrustedModeLog a host the list does not match passes, and its connect event is marked.
	Hosts []string `yaml:"hosts"`
	// Mode is UntrustedModeLog or UntrustedModeEnforce.
	Mode string `yaml:"mode"`
	// Budgets bounds the bytes and host names the program sends to untrusted hosts.
	Budgets BudgetPolicy `yaml:"budgets"`
	// Daily names the count and state file the daily_bytes budget is shared through, set with daily_bytes alone.
	Daily *DailyPolicy `yaml:"daily"`
}

// BudgetPolicy is an untrusted section's upload budgets.
// A budget the section does not set is nil and bounds nothing; a budget of 0 allows nothing.
type BudgetPolicy struct {
	// HostBytes bounds the bytes sent to one host name, case-folded, per start.
	HostBytes *int64 `yaml:"host_bytes"`
	// SessionBytes bounds the bytes sent per start across untrusted hosts, refused requests included.
	SessionBytes *int64 `yaml:"session_bytes"`
	// NewHosts bounds the distinct host names, case-folded, a start names in a CONNECT to an allowed port.
	NewHosts *int64 `yaml:"new_hosts"`
	// DailyBytes bounds the bytes sent per UTC day across every start that shares the daily key.
	DailyBytes *int64 `yaml:"daily_bytes"`
}

// DailyPolicy is where an untrusted section's daily_bytes budget is counted across starts.
type DailyPolicy struct {
	// Key names the count the starts share; starts under one key spend one budget.
	Key string `yaml:"key"`
	// State is the path of the file that holds each key's bytes for the current UTC day, absolute or opening with `~`.
	State string `yaml:"state"`
}

// TCPFence answers the Landlock TCP layer network asks for:
// fenced under LocalTCPDeny, and unfenced under LocalTCPAllow.
func (network NetworkPolicy) TCPFence() landlock.TCPFence {
	if network.LocalTCP == LocalTCPAllow {
		return landlock.TCPUnfenced
	}
	return landlock.TCPFenced
}

// TCPConnectPorts answers the TCP ports a program behind network's TCP layer may still connect to:
// the proxy's port under NetworkAccessProxy, and none under NetworkAccessNone.
func (network NetworkPolicy) TCPConnectPorts() []uint16 {
	if network.Proxy == nil {
		return nil
	}
	return []uint16{uint16(network.Proxy.Port)}
}

// CheckEnv refuses an env section that keeps or sets a name which is empty or holds `=`, since neither names a variable.
// A kept name may end in `*`, and is then checked without it.
// It refuses a kept name holding `*` anywhere else, and a bare `*`, which keeps no prefix.
// It refuses a name the section both keeps and sets; a set name a kept prefix matches is no such name.
// The refusal reads as a predicate on the section's file, such as `lists "A=B" under env.keep, ...`.
func CheckEnv(env EnvPolicy) error {
	for _, name := range env.Keep {
		prefix, isPrefix := strings.CutSuffix(name, keepPrefixMark)
		switch {
		case strings.Contains(prefix, keepPrefixMark):
			return fmt.Errorf("lists %q under env.keep, which holds * other than at its end", name)
		case isPrefix && prefix == "":
			return fmt.Errorf("lists %q under env.keep, which keeps no prefix before its *", name)
		case !namesVariable(prefix):
			return fmt.Errorf("lists %q under env.keep, which names no environment variable", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(env.Set)) {
		if !namesVariable(name) {
			return fmt.Errorf("sets %q under env.set, which names no environment variable", name)
		}
		if slices.Contains(env.Keep, name) {
			return fmt.Errorf("names %s under both env.keep and env.set; a variable is kept or set, not both", name)
		}
	}
	return nil
}

// namesVariable reports whether name names an environment variable: it is not empty and holds no `=`.
func namesVariable(name string) bool {
	return name != "" && !strings.Contains(name, "=")
}

// ExpandEnvSet answers env with the `~` of some values of its set expanded to the home directory places names.
// It expands a value opening with `~/`, and one opening with `file://~/`.
// In a `file://~/` value it writes the home directory escaped as a URL path, `,` and `|` included.
// The rest of a `file://~/` value is kept as written, since it may run on past the path, as a GOPROXY list does.
// Any other value is kept as it is.
func ExpandEnvSet(env EnvPolicy, places GrantPlaces) EnvPolicy {
	if env.Set == nil {
		return env
	}
	expanded := make(map[string]string, len(env.Set))
	for name, value := range env.Set {
		if rest, underHome := strings.CutPrefix(value, homeOpening); underHome {
			value = filepath.Join(places.Home, rest)
		} else if rest, underHome := strings.CutPrefix(value, fileURLHomeOpening); underHome {
			// A comma splits a GOPROXY list before its entries are parsed as URLs, and EscapedPath leaves it as it is.
			homePath := strings.ReplaceAll((&url.URL{Path: places.Home}).EscapedPath(), ",", "%2C")
			value = fileURLScheme + homePath + "/" + rest
		}
		expanded[name] = value
	}
	env.Set = expanded
	return env
}

// CheckNetwork refuses a network section whose access is neither none nor proxy.
// It refuses one whose local_tcp is neither deny nor allow.
// It refuses a proxy section under access none, and access proxy without one.
// It refuses a proxy section without a port or an events path, and a port outside 1 to 65535.
// It refuses an events path that is neither absolute nor opens with `~`.
// It refuses an untrusted section whose mode is neither log nor enforce, a malformed host entry and a negative budget.
// It refuses daily_bytes without a daily section, a daily section without daily_bytes,
// and a daily section without a key or a state path that is absolute or opens with `~`.
// It refuses a unix_socket path that is neither absolute nor opens with `~`.
// It refuses a trusted route whose name is not letters, digits, `.`, `_` and `-`.
// It refuses a route without an upstream host name or an allow pattern.
// It refuses one without a credential header and file, unless it sets authorization_tokens and no credential at all.
// It refuses a credential file that is neither absolute nor opens with `~` or a placeholder declared declares.
// It refuses a malformed credential field path, and a credential scheme without a field or that is no HTTP token.
// It refuses a route holding a header name that is no HTTP token, or a malformed allow pattern or body selector.
// It refuses authorization_tokens on a route that does not forward the program's own Authorization,
// and a token entry with a malformed field path.
// It refuses one without a file that is absolute or opens with `~` or a placeholder declared declares.
// It refuses two trusted routes naming one upstream in a proxy section that sets unix_socket.
// An empty value counts as a key the section does not set.
// The refusal reads as a predicate on the section's file, such as `sets no network.access; must be one of [none proxy]`.
func CheckNetwork(network NetworkPolicy, declared map[string]Placeholder) error {
	switch network.Access {
	case NetworkAccessNone:
		if network.Proxy != nil {
			return errors.New("sets network.proxy under network.access none; a proxy serves network.access proxy alone")
		}
	case NetworkAccessProxy:
		if network.Proxy == nil {
			return errors.New("sets network.access to proxy without a network.proxy section")
		}
		if err := checkProxy(*network.Proxy, declared); err != nil {
			return err
		}
	case "":
		return errors.New("sets no network.access; must be one of " + accessValues)
	default:
		return fmt.Errorf("sets network.access to %q; must be one of %s", network.Access, accessValues)
	}
	switch network.LocalTCP {
	case LocalTCPDeny, LocalTCPAllow:
		return nil
	case "":
		return errors.New("sets no network.local_tcp; must be one of " + localTCPValues)
	default:
		return fmt.Errorf("sets network.local_tcp to %q; must be one of %s", network.LocalTCP, localTCPValues)
	}
}

// checkProxy refuses a proxy section without a port or an events path, and a port outside 1 to 65535.
// It refuses an events path neither absolute nor opening with `~`, and an untrusted section checkUntrusted refuses.
// It refuses trusted routes or a unix_socket path checkTrusted refuses against declared, the grants file's placeholders.
func checkProxy(proxy ProxyPolicy, declared map[string]Placeholder) error {
	switch {
	case proxy.Port == 0:
		return errors.New("sets no network.proxy.port")
	case !isTCPPort(proxy.Port):
		return fmt.Errorf("sets network.proxy.port to %d; must be a TCP port from 1 to %d", proxy.Port, maxPort)
	case proxy.Events == "":
		return errors.New("sets no network.proxy.events")
	}
	if _, err := ExpandGrantPath(proxy.Events, GrantPlaces{Home: "/h"}); err != nil {
		return fmt.Errorf("sets network.proxy.events to %q, which is neither absolute nor opens with %s",
			proxy.Events, homePlaceholder)
	}
	if bad := slices.IndexFunc(proxy.Untrusted.Ports, func(port int) bool { return !isTCPPort(port) }); bad >= 0 {
		return fmt.Errorf("lists %d under network.proxy.untrusted.ports; must be a TCP port from 1 to %d",
			proxy.Untrusted.Ports[bad], maxPort)
	}
	if err := checkUntrusted(proxy.Untrusted); err != nil {
		return err
	}
	return checkTrusted(proxy, declared)
}

// checkUntrusted refuses an untrusted section whose mode is neither log nor enforce, and a malformed host entry.
// It refuses a negative budget, daily_bytes without a daily section, a daily section without daily_bytes,
// and a daily section without a key or a state path that is absolute or opens with `~`.
func checkUntrusted(untrusted UntrustedPolicy) error {
	switch untrusted.Mode {
	case UntrustedModeLog, UntrustedModeEnforce:
	case "":
		return errors.New("sets no network.proxy.untrusted.mode; must be one of " + modeValues)
	default:
		return fmt.Errorf("sets network.proxy.untrusted.mode to %q; must be one of %s", untrusted.Mode, modeValues)
	}
	for _, entry := range untrusted.Hosts {
		if err := proxy.CheckHostEntry(entry); err != nil {
			return fmt.Errorf("lists %q under network.proxy.untrusted.hosts: %w", entry, err)
		}
	}
	budgets := untrusted.Budgets
	for _, budget := range []struct {
		name  string
		value *int64
	}{
		{"host_bytes", budgets.HostBytes}, {"session_bytes", budgets.SessionBytes},
		{"new_hosts", budgets.NewHosts}, {"daily_bytes", budgets.DailyBytes},
	} {
		if budget.value != nil && *budget.value < 0 {
			return fmt.Errorf("sets network.proxy.untrusted.budgets.%s to %d; a budget must not be negative",
				budget.name, *budget.value)
		}
	}
	daily := untrusted.Daily
	switch {
	case budgets.DailyBytes != nil && daily == nil:
		return errors.New("sets network.proxy.untrusted.budgets.daily_bytes without a network.proxy.untrusted.daily section")
	case budgets.DailyBytes == nil && daily != nil:
		return errors.New("sets a network.proxy.untrusted.daily section without network.proxy.untrusted.budgets.daily_bytes")
	case daily == nil:
		return nil
	case daily.Key == "":
		return errors.New("sets no network.proxy.untrusted.daily.key")
	case daily.State == "":
		return errors.New("sets no network.proxy.untrusted.daily.state")
	}
	if _, err := ExpandGrantPath(daily.State, GrantPlaces{Home: "/h"}); err != nil {
		return fmt.Errorf("sets network.proxy.untrusted.daily.state to %q, which is neither absolute nor opens with %s",
			daily.State, homePlaceholder)
	}
	return nil
}

// isTCPPort reports whether port is a TCP port from 1 to 65535.
func isTCPPort(port int) bool {
	return port >= 1 && port <= maxPort
}

// KeptEnvironment answers the NAME=value entries of environ, a process's environment, whose names keep lists.
// A name keep lists ending in `*` stands for every name environ sets with the prefix before the `*`, in name order.
// The entries follow keep's order, and a name keep lists twice, or matches twice, is kept once.
// A name environ does not set is skipped, and one environ sets twice keeps its first value, as getenv answers it.
func KeptEnvironment(environ, keep []string) []string {
	values := make(map[string]string, len(environ))
	var names []string
	for _, entry := range environ {
		name, value, found := strings.Cut(entry, "=")
		if _, seen := values[name]; found && !seen {
			values[name] = value
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var kept []string
	added := make(map[string]bool, len(keep))
	keepName := func(name string) {
		value, set := values[name]
		if !set || added[name] {
			return
		}
		added[name] = true
		kept = append(kept, name+"="+value)
	}
	for _, listed := range keep {
		prefix, isPrefix := strings.CutSuffix(listed, keepPrefixMark)
		if !isPrefix {
			keepName(listed)
			continue
		}
		for _, name := range names {
			if strings.HasPrefix(name, prefix) {
				keepName(name)
			}
		}
	}
	return kept
}

// ProgramEnvironment answers the NAME=value entries of a program's environment under env and network.
// It builds them from environ, the caller's environment, and holds the entries KeptEnvironment keeps under env.
// The variables env sets follow them in the order of their names, their values taken as they are;
// each replaces a value a kept prefix keeps under its name.
// Under NetworkAccessProxy it sets HTTP_PROXY, HTTPS_PROXY, http_proxy and https_proxy to the proxy's URL on 127.0.0.1.
// There it also sets NO_PROXY and no_proxy to the loopback names;
// each of the six replaces a value kept or set under its name.
func ProgramEnvironment(environ []string, env EnvPolicy, network NetworkPolicy) []string {
	kept := slices.DeleteFunc(KeptEnvironment(environ, env.Keep), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		_, set := env.Set[name]
		return set
	})
	for _, name := range slices.Sorted(maps.Keys(env.Set)) {
		kept = append(kept, name+"="+env.Set[name])
	}
	if network.Proxy == nil {
		return kept
	}
	proxyURL := "http://127.0.0.1:" + strconv.Itoa(network.Proxy.Port)
	proxyVariables := [][2]string{
		{"HTTP_PROXY", proxyURL}, {"HTTPS_PROXY", proxyURL}, {"http_proxy", proxyURL}, {"https_proxy", proxyURL},
		{"NO_PROXY", loopbackNames}, {"no_proxy", loopbackNames},
	}
	environment := slices.DeleteFunc(kept, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.ContainsFunc(proxyVariables, func(variable [2]string) bool { return variable[0] == name })
	})
	for _, variable := range proxyVariables {
		environment = append(environment, variable[0]+"="+variable[1])
	}
	return environment
}

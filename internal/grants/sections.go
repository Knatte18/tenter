// sections.go holds a grants file's env and network sections: their shapes and checks.
// It also builds the environment an env section keeps and names the Landlock TCP layer a network section asks for.

package grants

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/tenter/internal/landlock"
)

// The values network.access takes.
const (
	// NetworkAccessNone gives the program no network beyond the loopback interface of a network namespace of its own.
	NetworkAccessNone = "none"
	// networkAccessProxy is the access that serves the program's network through a proxy, which this tenter refuses.
	networkAccessProxy = "proxy"
)

// The values network.local_tcp takes.
const (
	// LocalTCPDeny lets the program bind and connect no TCP port, on loopback included.
	LocalTCPDeny = "deny"
	// LocalTCPAllow lets the program bind and connect TCP ports on the loopback interface of its namespace.
	LocalTCPAllow = "allow"
)

// localTCPValues lists the values network.local_tcp takes, for a refusal to name.
const localTCPValues = "[" + LocalTCPAllow + " " + LocalTCPDeny + "]"

// EnvPolicy is a grants file's env section: the environment variables the program keeps from its caller.
type EnvPolicy struct {
	// Keep lists the names of the variables the program keeps; the program gets no other.
	Keep []string `yaml:"keep"`
}

// NetworkPolicy is a grants file's network section: what the program reaches over the network.
type NetworkPolicy struct {
	// Access is NetworkAccessNone.
	Access string `yaml:"access"`
	// LocalTCP is LocalTCPDeny or LocalTCPAllow.
	LocalTCP string `yaml:"local_tcp"`
}

// TCPFence answers the Landlock TCP layer network asks for:
// fenced under LocalTCPDeny, and unfenced under LocalTCPAllow.
func (network NetworkPolicy) TCPFence() landlock.TCPFence {
	if network.LocalTCP == LocalTCPAllow {
		return landlock.TCPUnfenced
	}
	return landlock.TCPFenced
}

// CheckEnv refuses an env section that keeps a name which is empty or holds `=`, since neither names a variable.
// The refusal reads as a predicate on the section's file, such as `lists "A=B" under env.keep, ...`.
func CheckEnv(env EnvPolicy) error {
	for _, name := range env.Keep {
		if name == "" || strings.Contains(name, "=") {
			return fmt.Errorf("lists %q under env.keep, which names no environment variable", name)
		}
	}
	return nil
}

// CheckNetwork refuses a network section whose access is not none, proxy included, which this tenter does not serve.
// It refuses one whose local_tcp is neither deny nor allow.
// An empty value counts as a key the section does not set.
// The refusal reads as a predicate on the section's file, such as `sets no network.access; must be none`.
func CheckNetwork(network NetworkPolicy) error {
	switch network.Access {
	case NetworkAccessNone:
	case "":
		return errors.New("sets no network.access; must be " + NetworkAccessNone)
	case networkAccessProxy:
		return errors.New("sets network.access to proxy, which this tenter does not support yet; must be " + NetworkAccessNone)
	default:
		return fmt.Errorf("sets network.access to %q; must be %s", network.Access, NetworkAccessNone)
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

// KeptEnvironment answers the NAME=value entries of environ, a process's environment, whose names keep lists.
// The entries follow keep's order, and a name keep lists twice is kept once.
// A name environ does not set is skipped, and one environ sets twice keeps its first value, as getenv answers it.
func KeptEnvironment(environ, keep []string) []string {
	values := make(map[string]string, len(environ))
	for _, entry := range environ {
		name, value, found := strings.Cut(entry, "=")
		if _, seen := values[name]; found && !seen {
			values[name] = value
		}
	}
	var kept []string
	added := make(map[string]bool, len(keep))
	for _, name := range keep {
		value, set := values[name]
		if !set || added[name] {
			continue
		}
		added[name] = true
		kept = append(kept, name+"="+value)
	}
	return kept
}

// contract.go states a Landlock ruleset and a network policy as a plain contract:
// the paths a restricted process may read, execute, write or only list, and what it reaches beyond them.

package contract

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
)

// scopedReach is what the ruleset's two scopes keep within the restriction.
const scopedReach = "only to processes of its own domain or one nested below it: " +
	"a restricted process signals no process outside its domain and connects to no abstract unix socket outside it"

// namespaceReach is what the network namespace of a start leaves the process, on a machine that enforces it.
const namespaceReach = "while the namespaces layer is enforced, " +
	"the process runs in a network namespace of its own that holds the loopback interface alone"

// tunnelReach is what the proxy lets a process reach; %v stands for the ports a CONNECT may name.
const tunnelReach = "beyond it the process reaches outside hosts only through CONNECT tunnels the proxy opens " +
	"to the ports %v of global unicast addresses that are not the machine's own, " +
	"and the proxy logs each tunnel and refusal until session_bytes is spent under enforce"

// trustedReach is what the proxy's trusted routes let a process reach; %v stands for their upstream hosts.
const trustedReach = "; through the proxy's trusted routes it also reaches the hosts %v over TLS, " +
	"under the caller's credential and with only the methods, paths, headers and bodies each route lets through"

// networkReach is the network a process reaches, by network.access and then network.local_tcp.
// Under the proxy access, %v stands for the ports a CONNECT may name.
var networkReach = map[string]map[string]string{
	grants.NetworkAccessNone: {
		grants.LocalTCPDeny: "closed: " + namespaceReach + ", and binds and connects no TCP port, on loopback included",
		grants.LocalTCPAllow: "loopback only: " + namespaceReach + ", and may bind and connect TCP ports on that interface, " +
			"so it reaches nothing outside the namespace",
	},
	grants.NetworkAccessProxy: {
		grants.LocalTCPDeny: "proxy only: " + namespaceReach +
			", and binds no TCP port and connects to none but the proxy's on loopback; " + tunnelReach,
		grants.LocalTCPAllow: "loopback and proxy: " + namespaceReach +
			", and may bind and connect TCP ports on that interface, the proxy's included; " + tunnelReach,
	},
}

// Contract is a ruleset stated as what a process restricted by it may do, for a reader who knows no Landlock.
type Contract struct {
	// Inside sorts the granted paths by what the process may do with them.
	Inside InsideContract `json:"inside"`
	// Outside lists what the process reaches beyond those paths.
	Outside OutsideContract `json:"outside"`
}

// InsideContract lists each path a ruleset grants among Read, Execute and Write, by what the process may do with it.
// A path it may write and execute lands in Write and in Execute, and one it may neither write nor execute in Read.
// A path the process may make sockets in without write lands in Sockets as well, or alone when it allows none of those.
// A path the process may make ioctl calls on as a device lands in Ioctl as well.
// A directory the process may list and nothing more lands in List.
// The right to list it reaches every directory beneath it too.
// Each path granted below such a directory lands by its own access.
// A path is neither read nor written unless Read, Execute or Write names it or a directory above it.
type InsideContract struct {
	// Read lists the paths the process may read, and list when a path is a directory, and nothing more.
	// A path Sockets also names allows what Sockets states as well.
	// A directory the process may list and nothing more is in List instead.
	Read []string `json:"read"`
	// Execute lists the paths the process may execute, those Write also names included.
	// The right bounds execve alone: a loader or an interpreter the process may execute runs any file it may read.
	// A path Sockets also names allows what Sockets states as well.
	Execute []string `json:"execute"`
	// Write lists the paths the process may write to.
	Write []string `json:"write"`
	// List lists the directories the process may list the names in, and nothing more.
	// A path Sockets also names allows what Sockets states as well.
	// The right to list reaches every directory beneath them too, which List does not have to name.
	// A path below one of them is read, executed or written only where another list names it or a directory above it.
	List []string `json:"list"`
	// Sockets lists the directories the process may create its own sockets in and remove files from, writing nothing else.
	Sockets []string `json:"sockets"`
	// Ioctl lists the paths whose devices the process may make ioctl calls on, those of every write grant included.
	Ioctl []string `json:"ioctl"`
}

// OutsideContract lists what a restricted process reaches beyond the paths its ruleset grants.
type OutsideContract struct {
	// Connect lists the unix sockets, and the directories of unix sockets, the process may connect to.
	Connect []string `json:"connect"`
	// Network states the process's reach over the network.
	Network string `json:"network"`
	// Signals states which processes the process may signal, or reach through an abstract unix socket.
	Signals string `json:"signals"`
}

// ContractOf answers the contract of the Landlock rules rules, which keeps their order, under the network policy network.
// placeholders are the grants file's declared placeholders, which a token file's path may open with.
// A rule that grants write lands in Write and one that grants execute in Execute, a rule that grants both in each.
// A rule that grants neither and reads a file lands in Read.
// A directory rule that grants listing and none of those lands in List.
// A rule that grants making sockets without write lands in Sockets as well.
// A rule that grants device ioctl lands in Ioctl, and one that grants connecting in Connect.
// The network reach follows network's access and local_tcp.
// Under access proxy it names the ports a tunnel may reach and the hosts of the trusted routes.
// It holds for a program `tenter run` starts with every layer enforced.
// Without the namespaces layer the program runs on the host's network, and UDP to the host and the internet is open.
// Under access proxy its TCP connects then reach the proxy's port on any address,
// and a policy with local_tcp allow refuses such a start.
// Inside, Connect, the TCP clauses of Network and Signals hold only while the landlock layer is enforced.
// The signals are the same for every ruleset the restriction applies.
// It panics on a network policy the network check refuses.
func ContractOf(rules []landlock.Rule, network grants.NetworkPolicy, placeholders map[string]grants.Placeholder) Contract {
	contract := Contract{
		Inside: InsideContract{
			Read: []string{}, Execute: []string{}, Write: []string{}, List: []string{}, Sockets: []string{}, Ioctl: []string{},
		},
		Outside: OutsideContract{
			Connect: []string{},
			Network: networkReachOf(network, placeholders),
			Signals: scopedReach,
		},
	}
	inside := &contract.Inside
	for _, rule := range rules {
		writes := rule.Access&landlock.AccessWriteFile != 0
		executes := rule.Access&landlock.AccessExecute != 0
		if writes {
			inside.Write = append(inside.Write, rule.Path)
		}
		if executes {
			inside.Execute = append(inside.Execute, rule.Path)
		}
		switch {
		case writes || executes:
		case rule.Access&landlock.AccessReadFile != 0:
			inside.Read = append(inside.Read, rule.Path)
		case rule.Access&landlock.AccessReadDir != 0:
			inside.List = append(inside.List, rule.Path)
		}
		if !writes && rule.Access&landlock.AccessMakeSocket != 0 {
			inside.Sockets = append(inside.Sockets, rule.Path)
		}
		if rule.Access&landlock.AccessIoctlDev != 0 {
			inside.Ioctl = append(inside.Ioctl, rule.Path)
		}
		if rule.Access&landlock.AccessResolveUnix != 0 {
			contract.Outside.Connect = append(contract.Outside.Connect, rule.Path)
		}
	}
	return contract
}

// networkReachOf answers the network reach the contract states for network.
// It panics on a network policy the network check refuses under placeholders, the declared placeholders.
func networkReachOf(network grants.NetworkPolicy, placeholders map[string]grants.Placeholder) string {
	if err := grants.CheckNetwork(network, placeholders); err != nil {
		panic(fmt.Sprintf("tenter: no contract states the network policy %+v, which the network check refuses: %v", network, err))
	}
	reach := networkReach[network.Access][network.LocalTCP]
	if network.Proxy == nil {
		return reach
	}
	reach = fmt.Sprintf(reach, network.Proxy.Untrusted.Ports)
	if len(network.Proxy.Trusted) == 0 {
		return reach
	}
	var hosts []string
	for route := range maps.Values(network.Proxy.Trusted) {
		hosts = append(hosts, route.Upstream)
	}
	slices.Sort(hosts)
	return reach + fmt.Sprintf(trustedReach, slices.Compact(hosts))
}

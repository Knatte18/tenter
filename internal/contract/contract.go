// contract.go states a Landlock ruleset and a network policy as a plain contract:
// the paths a restricted process may read, execute and write, and what it reaches beyond them.

package contract

import (
	"fmt"

	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
)

// scopedReach is what the ruleset's two scopes keep within the restriction.
const scopedReach = "only to processes of its own domain or one nested below it: " +
	"a restricted process signals no process outside its domain and connects to no abstract unix socket outside it"

// networkReach is the network a process reaches under network.access none, by the value of network.local_tcp.
var networkReach = map[string]string{
	grants.LocalTCPDeny: "closed: the process runs in a network namespace of its own that holds the loopback interface alone, " +
		"and binds and connects no TCP port, on loopback included",
	grants.LocalTCPAllow: "loopback only: the process runs in a network namespace of its own that holds the loopback interface alone, " +
		"and may bind and connect TCP ports on that interface, so it reaches nothing outside the namespace",
}

// Contract is a ruleset stated as what a process restricted by it may do, for a reader who knows no Landlock.
type Contract struct {
	// Inside lists the paths the process may touch.
	Inside InsideContract `json:"inside"`
	// Outside lists what the process reaches beyond those paths.
	Outside OutsideContract `json:"outside"`
}

// InsideContract lists each path a ruleset grants once, under the widest of read, execute and write it allows.
// A path no list names, and nothing under it, is neither read nor written.
type InsideContract struct {
	// Read lists the paths the process may read, and list when a path is a directory, and nothing more.
	Read []string `json:"read"`
	// Execute lists the paths the process may read and execute, and not write.
	Execute []string `json:"execute"`
	// Write lists the paths the process may write to.
	Write []string `json:"write"`
	// Sockets lists the directories the process may create its own sockets in and remove files from, writing nothing else.
	Sockets []string `json:"sockets"`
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
// A rule that grants write lands in Write, else one that grants execute in Execute, else one that grants read in Read.
// A rule that grants only making sockets lands in Sockets, and one that grants connecting lands in Connect as well.
// The network reach follows network's access and local_tcp;
// it holds for a program `tenter run` starts, which runs in a network namespace of its own.
// The signals are the same for every ruleset the restriction applies.
// It panics on a network policy whose access is not none or whose local_tcp is neither deny nor allow.
func ContractOf(rules []landlock.Rule, network grants.NetworkPolicy) Contract {
	contract := Contract{
		Inside: InsideContract{Read: []string{}, Execute: []string{}, Write: []string{}, Sockets: []string{}},
		Outside: OutsideContract{
			Connect: []string{},
			Network: networkReachOf(network),
			Signals: scopedReach,
		},
	}
	inside := &contract.Inside
	for _, rule := range rules {
		switch {
		case rule.Access&landlock.AccessWriteFile != 0:
			inside.Write = append(inside.Write, rule.Path)
		case rule.Access&landlock.AccessExecute != 0:
			inside.Execute = append(inside.Execute, rule.Path)
		case rule.Access&landlock.AccessRead != 0:
			inside.Read = append(inside.Read, rule.Path)
		case rule.Access&landlock.AccessMakeSocket != 0:
			inside.Sockets = append(inside.Sockets, rule.Path)
		}
		if rule.Access&landlock.AccessResolveUnix != 0 {
			contract.Outside.Connect = append(contract.Outside.Connect, rule.Path)
		}
	}
	return contract
}

// networkReachOf answers the network reach the contract states for network.
// It panics on a network policy whose access is not none or whose local_tcp is neither deny nor allow.
func networkReachOf(network grants.NetworkPolicy) string {
	reach, known := networkReach[network.LocalTCP]
	if network.Access != grants.NetworkAccessNone || !known {
		panic(fmt.Sprintf("tenter: no contract states the network policy %+v, which the network check refuses", network))
	}
	return reach
}

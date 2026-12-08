// contract_test.go covers the contract a ruleset and a network policy state.

package contract_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/contract"
	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
)

// The Landlock ABI 9 filesystem rights the test writes rules with, with the kernel header's bit for each.
const (
	execute     uint64 = 1 << 0
	writeFile   uint64 = 1 << 1
	readFile    uint64 = 1 << 2
	readDir     uint64 = 1 << 3
	makeSocket  uint64 = 1 << 9
	resolveUnix uint64 = 1 << 16
)

func TestContractOfListsEachRuleUnderTheWidestAccessItGrants(t *testing.T) {
	t.Parallel()
	rules := []landlock.Rule{
		{Path: "/srv/write", Access: readFile | readDir | writeFile, Dir: true},
		{Path: "/usr", Access: readFile | readDir | execute, Dir: true},
		{Path: "/etc/hosts", Access: readFile},
		{Path: "/run/sockets", Access: makeSocket, Dir: true},
		{Path: "/run/agent.sock", Access: resolveUnix},
		{Path: "/srv/read", Access: readFile | readDir, Dir: true},
		{Path: "/run/shared", Access: readFile | readDir | resolveUnix, Dir: true},
	}
	got := contract.ContractOf(rules, grants.NetworkPolicy{Access: "none", LocalTCP: "deny"})

	wantInside := contract.InsideContract{
		Read:    []string{"/etc/hosts", "/srv/read", "/run/shared"},
		Execute: []string{"/usr"},
		Write:   []string{"/srv/write"},
		Sockets: []string{"/run/sockets"},
	}
	if diff := cmp.Diff(wantInside, got.Inside); diff != "" {
		t.Errorf("ContractOf().Inside mismatch (-want +got):\n%s", diff)
	}
	wantConnect := []string{"/run/agent.sock", "/run/shared"}
	if diff := cmp.Diff(wantConnect, got.Outside.Connect); diff != "" {
		t.Errorf("ContractOf().Outside.Connect mismatch (-want +got):\n%s", diff)
	}
	if got.Outside.Signals == "" {
		t.Errorf("ContractOf().Outside states no signals; want them stated")
	}
}

func TestContractOfStatesTheNetworkReachOfItsPolicy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		localTCP string
		want     string
	}{
		{"LocalTCPDenyIsClosed", "deny",
			"closed: the process runs in a network namespace of its own that holds the loopback interface alone, " +
				"and binds and connects no TCP port, on loopback included"},
		{"LocalTCPAllowIsLoopbackOnly", "allow",
			"loopback only: the process runs in a network namespace of its own that holds the loopback interface alone, " +
				"and may bind and connect TCP ports on that interface, so it reaches nothing outside the namespace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := contract.ContractOf(nil, grants.NetworkPolicy{Access: "none", LocalTCP: tt.localTCP})
			if got.Outside.Network != tt.want {
				t.Errorf("ContractOf().Outside.Network = %q; want %q", got.Outside.Network, tt.want)
			}
		})
	}
}

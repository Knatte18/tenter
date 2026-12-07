// contract_test.go covers the contract a ruleset states, and holds the Landlock rights the tests write rules with.

package tenter_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter"
)

// The Landlock ABI 9 filesystem rights the tests write rules with, with the kernel header's bit for each.
const (
	execute     uint64 = 1 << 0
	writeFile   uint64 = 1 << 1
	readFile    uint64 = 1 << 2
	readDir     uint64 = 1 << 3
	makeSocket  uint64 = 1 << 9
	truncate    uint64 = 1 << 14
	ioctlDev    uint64 = 1 << 15
	resolveUnix uint64 = 1 << 16
)

func TestContractOfListsEachRuleUnderTheWidestAccessItGrants(t *testing.T) {
	t.Parallel()
	rules := []tenter.Rule{
		{Path: "/srv/write", Access: readFile | readDir | writeFile, Dir: true},
		{Path: "/usr", Access: readFile | readDir | execute, Dir: true},
		{Path: "/etc/hosts", Access: readFile},
		{Path: "/run/sockets", Access: makeSocket, Dir: true},
		{Path: "/run/agent.sock", Access: resolveUnix},
		{Path: "/srv/read", Access: readFile | readDir, Dir: true},
		{Path: "/run/shared", Access: readFile | readDir | resolveUnix, Dir: true},
	}
	got := tenter.ContractOf(rules)

	wantInside := tenter.InsideContract{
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
	if got.Outside.Network == "" || got.Outside.Signals == "" {
		t.Errorf("ContractOf().Outside states the network %q and the signals %q; want both stated", got.Outside.Network, got.Outside.Signals)
	}
}

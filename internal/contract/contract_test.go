// contract_test.go covers the contract a ruleset and a network policy state.

package contract_test

import (
	"os"
	"path/filepath"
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
	removeFile  uint64 = 1 << 5
	makeSocket  uint64 = 1 << 9
	ioctlDev    uint64 = 1 << 15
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
		{Path: "/run/served", Access: readFile | readDir | makeSocket | removeFile, Dir: true},
		{Path: "/srv/listed", Access: readDir, Dir: true},
		{Path: "/srv/tool", Access: readFile | writeFile | execute | ioctlDev},
		{Path: "/dev/zero", Access: readFile | ioctlDev},
		// A single file a pattern matched, a listed child of a grant with except, a device under write and a socket file.
		{Path: "/opt/bin/tool-a", Access: readFile | execute},
		{Path: "/srv/state/child", Access: readFile | readDir | execute | ioctlDev, Dir: true, Listed: true},
		{Path: "/dev/tty", Access: readFile | writeFile | ioctlDev},
		{Path: "/run/daemon.sock", Access: writeFile | ioctlDev | resolveUnix},
	}
	got := contract.ContractOf(rules, grants.NetworkPolicy{Access: "none", LocalTCP: "deny"}, nil)

	wantInside := contract.InsideContract{
		Read:    []string{"/etc/hosts", "/srv/read", "/run/shared", "/run/served", "/dev/zero"},
		Execute: []string{"/usr", "/srv/tool", "/opt/bin/tool-a", "/srv/state/child"},
		Write:   []string{"/srv/write", "/srv/tool", "/dev/tty", "/run/daemon.sock"},
		List:    []string{"/srv/listed"},
		Sockets: []string{"/run/sockets", "/run/served"},
		Ioctl:   []string{"/srv/tool", "/dev/zero", "/srv/state/child", "/dev/tty", "/run/daemon.sock"},
	}
	if diff := cmp.Diff(wantInside, got.Inside); diff != "" {
		t.Errorf("ContractOf().Inside mismatch (-want +got):\n%s", diff)
	}
	wantConnect := []string{"/run/agent.sock", "/run/shared", "/run/daemon.sock"}
	if diff := cmp.Diff(wantConnect, got.Outside.Connect); diff != "" {
		t.Errorf("ContractOf().Outside.Connect mismatch (-want +got):\n%s", diff)
	}
	if got.Outside.Signals == "" {
		t.Errorf("ContractOf().Outside states no signals; want them stated")
	}
}

func TestContractOfNamesTheDirectoryOfAGrantWithExceptUnderListAndEachReachableChildByItsAccess(t *testing.T) {
	t.Parallel()
	// The contract names resolved paths, so the expected ones start from the temp directory's own.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "secret"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := grants.Grant{Kind: grants.GrantKindPath, Path: dir, Access: []string{"read"}, Except: []string{"secret"}}
	resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"state": state}, grants.GrantPlaces{})
	if err != nil {
		t.Fatalf("ResolvePathGrants() error = %v; want nil", err)
	}

	got := contract.ContractOf(grants.RulesFromPathGrants(resolved), grants.NetworkPolicy{Access: "none", LocalTCP: "deny"}, nil)

	want := contract.InsideContract{
		Read:    []string{filepath.Join(dir, "a"), filepath.Join(dir, "sub")},
		Execute: []string{},
		Write:   []string{},
		List:    []string{dir},
		Sockets: []string{},
		Ioctl:   []string{},
	}
	if diff := cmp.Diff(want, got.Inside); diff != "" {
		t.Errorf("ContractOf().Inside mismatch (-want +got):\n%s", diff)
	}
}

func TestContractOfStatesTheNetworkReachOfItsPolicy(t *testing.T) {
	t.Parallel()
	proxy := &grants.ProxyPolicy{Port: 3128, Events: "/srv/events",
		Untrusted: grants.UntrustedPolicy{Ports: []int{443, 8443}, Mode: grants.UntrustedModeLog}}
	trustedRoute := func(upstream string) grants.TrustedRoute {
		return grants.TrustedRoute{
			Upstream:   upstream,
			Credential: grants.CredentialPolicy{Header: "Authorization", File: "~/token"},
			Allow:      []string{"GET /**"},
		}
	}
	// The claude route's token file opens with a placeholder the grants file declares.
	declared := map[string]grants.Placeholder{"account_dir": {Kind: grants.PlaceholderKindDir}}
	claude := grants.TrustedRoute{
		Upstream: "api.anthropic.com", Headers: []string{"Authorization"}, Allow: []string{"POST /v1/messages"},
		AuthorizationTokens: []grants.TokenFile{{File: "${account_dir}/.credentials.json"}},
	}
	const tunnels = "beyond it the process reaches outside hosts only through CONNECT tunnels the proxy opens " +
		"to the ports [443 8443] of global unicast addresses that are not the machine's own, " +
		"and the proxy logs each tunnel and refusal until session_bytes is spent under enforce"
	tests := []struct {
		name    string
		network grants.NetworkPolicy
		want    string
	}{
		{"AccessNoneUnderLocalTCPDenyIsClosed", grants.NetworkPolicy{Access: "none", LocalTCP: "deny"},
			"closed: while the namespaces layer is enforced, the process runs in a network namespace of its own that holds the loopback interface alone, " +
				"and binds and connects no TCP port, on loopback included"},
		{"AccessNoneUnderLocalTCPAllowIsLoopbackOnly", grants.NetworkPolicy{Access: "none", LocalTCP: "allow"},
			"loopback only: while the namespaces layer is enforced, the process runs in a network namespace of its own that holds the loopback interface alone, " +
				"and may bind and connect TCP ports on that interface, so it reaches nothing outside the namespace"},
		{"AccessProxyUnderLocalTCPDenyIsProxyOnly", grants.NetworkPolicy{Access: "proxy", LocalTCP: "deny", Proxy: proxy},
			"proxy only: while the namespaces layer is enforced, the process runs in a network namespace of its own that holds the loopback interface alone, " +
				"and binds no TCP port and connects to none but the proxy's on loopback; " + tunnels},
		{"AccessProxyUnderLocalTCPAllowIsLoopbackAndProxy", grants.NetworkPolicy{Access: "proxy", LocalTCP: "allow", Proxy: proxy},
			"loopback and proxy: while the namespaces layer is enforced, the process runs in a network namespace of its own that holds the loopback interface alone, " +
				"and may bind and connect TCP ports on that interface, the proxy's included; " + tunnels},
		{"TrustedRoutesNameTheirHostsOnce", grants.NetworkPolicy{Access: "proxy", LocalTCP: "deny", Proxy: &grants.ProxyPolicy{
			Port: 3128, Events: "/srv/events", Untrusted: proxy.Untrusted,
			Trusted: map[string]grants.TrustedRoute{
				"gh":      trustedRoute("github.com"),
				"gh-push": trustedRoute("github.com"),
				"claude":  claude,
			},
		}},
			"proxy only: while the namespaces layer is enforced, the process runs in a network namespace of its own that holds the loopback interface alone, " +
				"and binds no TCP port and connects to none but the proxy's on loopback; " + tunnels +
				"; through the proxy's trusted routes it also reaches the hosts [api.anthropic.com github.com] over TLS, " +
				"under the caller's credential and with only the methods, paths, headers and bodies each route lets through"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := contract.ContractOf(nil, tt.network, declared)
			if got.Outside.Network != tt.want {
				t.Errorf("ContractOf().Outside.Network = %q; want %q", got.Outside.Network, tt.want)
			}
		})
	}
}

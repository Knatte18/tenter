// grants_test.go covers the grants file: its load and refusals, and the environment its env and network sections give.
// It also covers the expansion of a grant's path and the rules a resolved list yields.
// It covers the refusal of a grant that writes a file tenter trusts.

package grants_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
)

// The Landlock ABI 9 filesystem rights the expected rules are written with, with the kernel header's bit for each.
const (
	writeFile uint64 = 1 << 1
	readFile  uint64 = 1 << 2
	truncate  uint64 = 1 << 14
	ioctlDev  uint64 = 1 << 15
)

// pathGrant answers a path grant of path with the access names access.
func pathGrant(path string, access ...string) grants.Grant {
	return grants.Grant{Kind: grants.GrantKindPath, Path: path, Access: access}
}

// writeGrantsFile writes body as a grants file under a new temp directory and answers its path.
func writeGrantsFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "grants.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The sections of a valid grants file a test body is built from.
const (
	// oneGrant is a grants section holding the one grant ok.
	oneGrant = "grants:\n  ok:\n    kind: path\n    path: /srv/x\n    access: [read]\n"
	// envSection keeps PATH and HOME.
	envSection = "env:\n  keep: [PATH, HOME]\n"
	// networkSection gives no network and fences TCP.
	networkSection = "network:\n  access: none\n  local_tcp: deny\n"
	// proxyAccess opens a network section with access proxy, for a row to add its own proxy section.
	proxyAccess = "network:\n  access: proxy\n  local_tcp: deny\n"
	// proxySection is a network section's proxy on port 3128 that tunnels to ports 443 and 8443 under log.
	proxySection = "  proxy:\n    port: 3128\n    events: ~/tenter/events.jsonl\n    untrusted:\n" +
		"      ports: [443, 8443]\n      mode: log\n"
	// proxyNetworkSection serves the network through the proxy proxySection sets up.
	proxyNetworkSection = proxyAccess + proxySection
	// untrustedOpening opens an untrusted section that tunnels to port 443, for a row to add its own keys.
	untrustedOpening = proxyAccess + "  proxy:\n    port: 3128\n    events: /srv/events\n    untrusted:\n      ports: [443]\n"
)

func TestLoadPolicy(t *testing.T) {
	t.Parallel()

	t.Run("AGrantsFileLoadsItsOwnGrantsEnvAndNetwork", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "grants:\n"+
			"  extra:\n    kind: path\n    path: /srv/extra\n    access: [read, connect]\n"+
			"  ssh-config:\n    kind: path\n    path: ~/.ssh/config.d\n    access: [write]\n"+
			envSection+"network:\n  access: none\n  local_tcp: allow\n")
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		want := grants.Policy{
			Grants: map[string]grants.Grant{
				"extra":      pathGrant("/srv/extra", "read", "connect"),
				"ssh-config": pathGrant("~/.ssh/config.d", "write"),
			},
			Env:     grants.EnvPolicy{Keep: []string{"PATH", "HOME"}},
			Network: grants.NetworkPolicy{Access: "none", LocalTCP: "allow"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("LoadPolicy() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AProxyFileLoadsItsProxySectionWithItsBudgets", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, oneGrant+envSection+proxyNetworkSection+
			"      budgets: {host_bytes: 1000, session_bytes: 5000, new_hosts: 0, daily_bytes: 90000}\n"+
			"      daily: {key: agent, state: ~/tenter/daily.json}\n")
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		want := grants.NetworkPolicy{
			Access:   "proxy",
			LocalTCP: "deny",
			Proxy: &grants.ProxyPolicy{
				Port:   3128,
				Events: "~/tenter/events.jsonl",
				Untrusted: grants.UntrustedPolicy{
					Ports: []int{443, 8443},
					Mode:  "log",
					Budgets: grants.BudgetPolicy{
						HostBytes: new(int64(1000)), SessionBytes: new(int64(5000)),
						NewHosts: new(int64(0)), DailyBytes: new(int64(90000)),
					},
					Daily: &grants.DailyPolicy{Key: "agent", State: "~/tenter/daily.json"},
				},
			},
		}
		if diff := cmp.Diff(want, got.Network); diff != "" {
			t.Errorf("LoadPolicy().Network mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("APatternWithAStarInACharacterClassLoads", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "grants:\n  keys:\n    kind: path\n    path: '/srv/id*[*[]'\n    access: [read]\n"+
			envSection+networkSection)
		got, err := grants.LoadGrants(path)
		if err != nil {
			t.Fatalf("LoadGrants() error = %v; want nil", err)
		}
		if want := pathGrant("/srv/id*[*[]", "read"); !cmp.Equal(want, got["keys"]) {
			t.Errorf("LoadGrants()[\"keys\"] = %+v; want %+v", got["keys"], want)
		}
	})

	t.Run("ABadGrantsFileIsRefused", func(t *testing.T) {
		t.Parallel()
		const sections = envSection + networkSection
		// A row's file is written from its body, unless absent names a file that does not exist or none names no file.
		const absent, none = "absent", "none"
		tests := []struct {
			name string
			body string
			file string
			// wantPrefix opens the refusal, with {file} standing for the file's path.
			wantPrefix string
		}{
			{"UnknownKind", "grants:\n  bad:\n    kind: socket\n    path: /srv/x\n    access: [read]\n" + sections, "",
				"tenter: the grant bad in {file} "},
			{"NoAccess", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n" + sections, "", "tenter: the grant bad in {file} "},
			{"UnknownAccess", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [own]\n" + sections, "",
				"tenter: the grant bad in {file} "},
			{"RelativePath", "grants:\n  bad:\n    kind: path\n    path: srv/x\n    access: [read]\n" + sections, "",
				"tenter: the grant bad in {file} "},
			{"AreaPlaceholder", "grants:\n  bad:\n    kind: path\n    path: '{area}/x'\n    access: [read]\n" + sections, "",
				"tenter: the grant bad in {file} "},
			{"InvalidPattern", "grants:\n  bad:\n    kind: path\n    path: '/srv/[*'\n    access: [read]\n" + sections, "",
				"tenter: the grant bad in {file} "},
			{"InvalidPatternAfterAStar", "grants:\n  bad:\n    kind: path\n    path: '/srv/id*['\n    access: [read]\n" + sections, "",
				"tenter: the grant bad in {file} "},
			{"UnknownKeyInAGrant", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n    prompt: x\n" + sections, "",
				"tenter: the grants file {file} is not valid: "},
			{"UnknownTopLevelKey", "grant:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n" + sections, "",
				"tenter: the grants file {file} is not valid: "},
			{"InvalidYAML", "grants: [\n", "", "tenter: the grants file {file} is not valid: "},
			{"SecondDocument", oneGrant + sections + "---\ngrant: {}\n", "", "tenter: the grants file {file} is not valid: "},
			{"MissingFile", "", absent, "tenter: read the grants file {file}: "},
			{"EmptyFile", "", "", "tenter: the grants file {file} holds no grant"},
			{"NoGrant", "grants: {}\n" + sections, "", "tenter: the grants file {file} holds no grant"},
			{"NoPath", "", none, "tenter: no grants file given; "},
			{"MissingEnv", oneGrant + networkSection, "", "tenter: the grants file {file} holds no env section"},
			{"NullEnv", oneGrant + "env:\n" + networkSection, "", "tenter: the grants file {file} holds no env section"},
			{"KeptNameHoldingEquals", oneGrant + "env:\n  keep: [A=B]\n" + networkSection, "",
				`tenter: the grants file {file} lists "A=B" under env.keep, which names no environment variable`},
			{"UnknownKeyInEnv", oneGrant + envSection + "  set: {A: b}\n" + networkSection, "",
				"tenter: the grants file {file} is not valid: "},
			{"MissingNetwork", oneGrant + envSection, "", "tenter: the grants file {file} holds no network section"},
			{"MissingAccess", oneGrant + envSection + "network:\n  local_tcp: deny\n", "",
				"tenter: the grants file {file} sets no network.access; must be one of [none proxy]"},
			{"UnknownNetworkAccess", oneGrant + envSection + "network:\n  access: open\n  local_tcp: deny\n", "",
				`tenter: the grants file {file} sets network.access to "open"; must be one of [none proxy]`},
			{"MissingLocalTCP", oneGrant + envSection + "network:\n  access: none\n", "",
				"tenter: the grants file {file} sets no network.local_tcp; must be one of [allow deny]"},
			{"UnknownLocalTCP", oneGrant + envSection + "network:\n  access: none\n  local_tcp: some\n", "",
				`tenter: the grants file {file} sets network.local_tcp to "some"; must be one of [allow deny]`},
			{"ProxyUnderAccessNone", oneGrant + envSection + networkSection + proxySection, "",
				"tenter: the grants file {file} sets network.proxy under network.access none; " +
					"a proxy serves network.access proxy alone"},
			{"ProxyAccessWithoutProxy", oneGrant + envSection + proxyAccess, "",
				"tenter: the grants file {file} sets network.access to proxy without a network.proxy section"},
			{"ProxyWithoutPort", oneGrant + envSection + proxyAccess + "  proxy:\n    events: /srv/events\n", "",
				"tenter: the grants file {file} sets no network.proxy.port"},
			{"ProxyPortOutOfRange", oneGrant + envSection + proxyAccess + "  proxy:\n    port: 65536\n    events: /srv/events\n", "",
				"tenter: the grants file {file} sets network.proxy.port to 65536; must be a TCP port from 1 to 65535"},
			{"ProxyWithoutEvents", oneGrant + envSection + proxyAccess + "  proxy:\n    port: 3128\n", "",
				"tenter: the grants file {file} sets no network.proxy.events"},
			{"ProxyEventsRelative", oneGrant + envSection + proxyAccess + "  proxy:\n    port: 3128\n    events: events\n", "",
				`tenter: the grants file {file} sets network.proxy.events to "events", which is neither absolute nor opens with ~`},
			{"UntrustedPortOutOfRange", oneGrant + envSection + proxyAccess +
				"  proxy:\n    port: 3128\n    events: /srv/events\n    untrusted:\n      ports: [443, 0]\n", "",
				"tenter: the grants file {file} lists 0 under network.proxy.untrusted.ports; must be a TCP port from 1 to 65535"},
			{"UnknownKeyInProxy", oneGrant + envSection + proxyNetworkSection + "    speed: fast\n", "",
				"tenter: the grants file {file} is not valid: "},
			{"MissingMode", oneGrant + envSection + untrustedOpening, "",
				"tenter: the grants file {file} sets no network.proxy.untrusted.mode; must be one of [enforce log]"},
			{"UnknownMode", oneGrant + envSection + untrustedOpening + "      mode: block\n", "",
				`tenter: the grants file {file} sets network.proxy.untrusted.mode to "block"; must be one of [enforce log]`},
			{"NegativeBudget", oneGrant + envSection + untrustedOpening + "      mode: enforce\n      budgets: {host_bytes: -1}\n", "",
				"tenter: the grants file {file} sets network.proxy.untrusted.budgets.host_bytes to -1; " +
					"a budget must not be negative"},
			{"UnknownBudget", oneGrant + envSection + untrustedOpening + "      mode: log\n      budgets: {month_bytes: 1}\n", "",
				"tenter: the grants file {file} is not valid: "},
			{"DailyBytesWithoutDaily", oneGrant + envSection + untrustedOpening + "      mode: log\n      budgets: {daily_bytes: 100}\n",
				"", "tenter: the grants file {file} sets network.proxy.untrusted.budgets.daily_bytes " +
					"without a network.proxy.untrusted.daily section"},
			{"DailyWithoutDailyBytes", oneGrant + envSection + untrustedOpening +
				"      mode: log\n      daily: {key: agent, state: /srv/daily.json}\n", "",
				"tenter: the grants file {file} sets a network.proxy.untrusted.daily section " +
					"without network.proxy.untrusted.budgets.daily_bytes"},
			{"DailyWithoutKey", oneGrant + envSection + untrustedOpening +
				"      mode: log\n      budgets: {daily_bytes: 100}\n      daily: {state: /srv/daily.json}\n", "",
				"tenter: the grants file {file} sets no network.proxy.untrusted.daily.key"},
			{"DailyWithoutState", oneGrant + envSection + untrustedOpening +
				"      mode: log\n      budgets: {daily_bytes: 100}\n      daily: {key: agent}\n", "",
				"tenter: the grants file {file} sets no network.proxy.untrusted.daily.state"},
			{"DailyStateRelative", oneGrant + envSection + untrustedOpening +
				"      mode: log\n      budgets: {daily_bytes: 100}\n      daily: {key: agent, state: daily.json}\n", "",
				`tenter: the grants file {file} sets network.proxy.untrusted.daily.state to "daily.json", ` +
					"which is neither absolute nor opens with ~"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var path string
				switch tt.file {
				case absent:
					path = filepath.Join(t.TempDir(), "absent.yaml")
				case none:
				default:
					path = writeGrantsFile(t, tt.body)
				}
				wantPrefix := strings.ReplaceAll(tt.wantPrefix, "{file}", path)
				_, err := grants.LoadPolicy(path)
				if err == nil || !strings.HasPrefix(err.Error(), wantPrefix) {
					t.Errorf("LoadPolicy() error = %v; want one opening %q", err, wantPrefix)
				}
			})
		}
	})
}

func TestKeptEnvironmentKeepsTheListedNamesAlone(t *testing.T) {
	t.Parallel()
	environ := []string{"PATH=/usr/bin", "TOKEN=secret", "HOME=/home/u", "EMPTY=", "HOME=/home/v"}
	tests := []struct {
		name string
		keep []string
		want []string
	}{
		{"KeptNamesFollowKeepWithTheirFirstValue", []string{"HOME", "EMPTY", "PATH"},
			[]string{"HOME=/home/u", "EMPTY=", "PATH=/usr/bin"}},
		{"NameTheEnvironmentLacksIsSkipped", []string{"MISSING", "PATH"}, []string{"PATH=/usr/bin"}},
		{"NameKeptTwiceIsKeptOnce", []string{"PATH", "PATH"}, []string{"PATH=/usr/bin"}},
		{"NoNameKeepsNothing", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, grants.KeptEnvironment(environ, tt.keep)); diff != "" {
				t.Errorf("KeptEnvironment(%q) mismatch (-want +got):\n%s", tt.keep, diff)
			}
		})
	}
}

func TestProgramEnvironmentSetsTheProxyVariablesOverKeptOnes(t *testing.T) {
	t.Parallel()
	environ := []string{"PATH=/usr/bin", "HTTPS_PROXY=http://elsewhere:8080", "TOKEN=secret", "no_proxy=example.com"}
	env := grants.EnvPolicy{Keep: []string{"no_proxy", "PATH", "HTTPS_PROXY"}}
	tests := []struct {
		name    string
		network grants.NetworkPolicy
		want    []string
	}{
		{"AccessNoneKeepsTheKeptNamesAlone", grants.NetworkPolicy{Access: "none", LocalTCP: "deny"},
			[]string{"no_proxy=example.com", "PATH=/usr/bin", "HTTPS_PROXY=http://elsewhere:8080"}},
		{"AccessProxySetsTheProxyVariablesOverKeptOnes",
			grants.NetworkPolicy{Access: "proxy", LocalTCP: "deny", Proxy: &grants.ProxyPolicy{Port: 3128, Events: "/srv/events"}},
			[]string{
				"PATH=/usr/bin",
				"HTTP_PROXY=http://127.0.0.1:3128", "HTTPS_PROXY=http://127.0.0.1:3128",
				"http_proxy=http://127.0.0.1:3128", "https_proxy=http://127.0.0.1:3128",
				"NO_PROXY=127.0.0.1,localhost,::1", "no_proxy=127.0.0.1,localhost,::1",
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, grants.ProgramEnvironment(environ, env, tt.network)); diff != "" {
				t.Errorf("ProgramEnvironment() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCheckProtectedFilesRefusesAGrantCoveringOne(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, sibling := filepath.Join(dir, "state"), filepath.Join(dir, "state-old")
	for _, made := range []string{state, sibling} {
		if err := os.Mkdir(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	events, grantsFile := filepath.Join(state, "events.jsonl"), filepath.Join(state, "grants.yaml")
	daily, dailyLock := filepath.Join(state, "daily.json"), filepath.Join(state, "daily.json.lock")
	for _, file := range []string{events, grantsFile, daily, dailyLock} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(state, link); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		grant   grants.Grant
		file    grants.ProtectedFile
		wantErr string
	}{
		{"WriteGrantOnTheEventsFilesDirectoryIsRefused", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the events file", Path: events},
			"tenter: the grant g covers the events file " + events + " with write, so the program could rewrite it"},
		{"WriteGrantThroughALinkIsRefused", pathGrant(link, "read", "write"),
			grants.ProtectedFile{Name: "the grants file", Path: grantsFile},
			"tenter: the grant g covers the grants file " + grantsFile + " with write, so the program could rewrite it"},
		{"FileNamedThroughALinkIsRefused", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the grants file", Path: filepath.Join(link, "grants.yaml")},
			"tenter: the grant g covers the grants file " + filepath.Join(link, "grants.yaml") +
				" with write, so the program could rewrite it"},
		{"WriteGrantOnTheDailyStateFileIsRefused", pathGrant(daily, "write"),
			grants.ProtectedFile{Name: "the daily state file", Path: daily},
			"tenter: the grant g covers the daily state file " + daily + " with write, so the program could rewrite it"},
		{"ReadGrantOnTheLockFilesDirectoryIsRefused", pathGrant(state, "read"),
			grants.ProtectedFile{Name: "the daily lock file", Path: dailyLock, AnyAccess: true},
			"tenter: the grant g covers the daily lock file " + dailyLock + ", so the program could open it"},
		{"ReadGrantOnTheFileAloneIsAccepted", pathGrant(events, "read"),
			grants.ProtectedFile{Name: "the events file", Path: events}, ""},
		{"WriteGrantOnADirectorySharingTheNamesOpeningIsAccepted", pathGrant(sibling, "write"),
			grants.ProtectedFile{Name: "the events file", Path: events}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": tt.grant}, grants.GrantPlaces{Home: dir})
			if err != nil {
				t.Fatal(err)
			}
			err = grants.CheckProtectedFiles(resolved, []grants.ProtectedFile{tt.file})
			if got := errorText(err); got != tt.wantErr {
				t.Errorf("CheckProtectedFiles() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

// errorText answers the text of err, or empty for no error.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestGrantsOfAnswersTheGrantsOfOneKindInNameOrder(t *testing.T) {
	t.Parallel()
	other := grants.Grant{Kind: "other", Path: "/srv/other"}
	grantList := map[string]grants.Grant{
		"b": pathGrant("/srv/b", "read"),
		"c": other,
		"a": pathGrant("/srv/a", "write"),
	}
	tests := []struct {
		kind string
		want []grants.Grant
	}{
		{grants.GrantKindPath, []grants.Grant{pathGrant("/srv/a", "write"), pathGrant("/srv/b", "read")}},
		{"other", []grants.Grant{other}},
		{"absent", nil},
	}
	for _, tt := range tests {
		if diff := cmp.Diff(tt.want, grants.GrantsOf(grantList, tt.kind)); diff != "" {
			t.Errorf("GrantsOf(%q) mismatch (-want +got):\n%s", tt.kind, diff)
		}
	}
}

func TestExpandGrantPathExpandsTheHomeDirectoryAlone(t *testing.T) {
	t.Parallel()
	places := grants.GrantPlaces{Home: "/home/u"}
	tests := []struct {
		path    string
		want    string
		wantErr bool
	}{
		{"/dev/tty", "/dev/tty", false},
		{"~/.ssh/config", "/home/u/.ssh/config", false},
		{"~", "/home/u", false},
		{"~u/.ssh", "", true},
		{"{area}/x", "", true},
		{"srv/x", "", true},
		{"", "", true},
	}
	for _, tt := range tests {
		got, err := grants.ExpandGrantPath(tt.path, places)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("ExpandGrantPath(%q) = %q, %v; want %q and an error %v", tt.path, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestRulesFromPathGrantsOfAResolvedList(t *testing.T) {
	t.Parallel()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ssh, data := filepath.Join(home, ".ssh"), filepath.Join(home, "data")
	for _, dir := range []string{ssh, data} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"b.pub", "a.pub", "config"} {
		if err := os.WriteFile(filepath.Join(ssh, file), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(data, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	grantList := map[string]grants.Grant{
		"keys":    pathGrant("~/.ssh/*.pub", "read"),
		"linked":  pathGrant("~/link", "write"),
		"missing": pathGrant("~/absent", "read"),
		"config":  pathGrant("~/.ssh/config", "write"),
	}

	resolved, err := grants.ResolvePathGrants(grantList, grants.GrantPlaces{Home: home})
	if err != nil {
		t.Fatalf("ResolvePathGrants() error = %v; want nil", err)
	}
	got := grants.RulesFromPathGrants(resolved)

	// write grants every ABI 9 right below resolve-unix but execute; on a single file only the file rights stay.
	const writeOnDir uint64 = 0xfffe
	want := []landlock.Rule{
		{Path: filepath.Join(ssh, "config"), Access: writeFile | readFile | truncate | ioctlDev, Source: "config"},
		{Path: filepath.Join(ssh, "a.pub"), Access: readFile, Source: "keys"},
		{Path: filepath.Join(ssh, "b.pub"), Access: readFile, Source: "keys"},
		{Path: data, Access: writeOnDir, Source: "linked", Dir: true},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("RulesFromPathGrants(ResolvePathGrants()) mismatch (-want +got):\n%s", diff)
	}
}

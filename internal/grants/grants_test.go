// grants_test.go covers the grants file: its load and refusals, and the environment its env and network sections give.
// It also covers the expansion of a grant's path, the filling of placeholders and the rules a resolved list yields.
// It covers the files a policy protects, the refusal of a grant that reaches one, and the read of a credential.
// It covers the refusal of a grant that writes over or inside the approval store.
// It covers the refusal of a grant on tenter's own cgroup, or with write near a cgroup v2 mount, for a git_check start.
// It covers whether a grant reaches /dev/pts, and the refusal of a grant on one entry under it.
// It covers the read-only paths' resolution into a start's mounts and pins, and the refusals a mount lifts.
// It covers the git_check entries' resolution into the directories a start checks.

package grants_test

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/internal/landlock"
)

// The Landlock ABI 9 filesystem rights the expected rules are written with, with the kernel header's bit for each.
const (
	writeFile   uint64 = 1 << 1
	readFile    uint64 = 1 << 2
	readDir     uint64 = 1 << 3
	removeFile  uint64 = 1 << 5
	makeSock    uint64 = 1 << 9
	truncate    uint64 = 1 << 14
	ioctlDev    uint64 = 1 << 15
	resolveUnix uint64 = 1 << 16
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
	// trustedOpening opens the trusted section of a proxy section under log, for a row to add its own routes.
	trustedOpening = untrustedOpening + "      mode: log\n    trusted:\n"
	// trustedSection follows a proxy section with a trusted route gh to github.com.
	trustedSection = "    trusted:\n      gh:\n        upstream: github.com\n" +
		"        credential: {header: Authorization, file: ~/tenter/gh-token}\n" +
		"        headers: [Git-Protocol]\n" +
		"        allow: ['GET /Knatte18/**', 'POST /Knatte18/*/git-upload-pack']\n" +
		"        deny_body: ['tools[].type=web_fetch*']\n"
)

// routeLines answers the lines of a trusted route named name to upstream that allows GET on every path.
// The route's credential file is /srv/token, and extra adds lines of its own to the route.
func routeLines(name, upstream, extra string) string {
	return "      " + name + ":\n        upstream: " + upstream + "\n" +
		"        credential: {header: Authorization, file: /srv/token}\n        allow: ['GET /**']\n" + extra
}

// pinnedRouteLines answers the lines of a trusted route claude that forwards the program's own Authorization.
// Its credential sets X-Route, and extra adds lines of its own to the route.
func pinnedRouteLines(extra string) string {
	return "      claude:\n        upstream: api.anthropic.com\n" +
		"        credential: {header: X-Route, file: /srv/marker}\n        headers: [Authorization]\n" +
		"        allow: ['POST /v1/messages']\n" + extra
}

func TestLoadPolicy(t *testing.T) {
	t.Parallel()

	t.Run("AGrantsFileLoadsItsOwnGrantsEnvAndNetwork", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "grants:\n"+
			"  extra:\n    kind: path\n    path: /srv/extra\n    access: [read, connect]\n"+
			"  ssh-config:\n    kind: path\n    path: ~/.ssh/config.d\n    access: [write]\n"+
			"  state:\n    kind: path\n    path: ~/.local/state\n    access: [read]\n    except: [credentials, .hidden]\n"+
			envSection+"network:\n  access: none\n  local_tcp: allow\n")
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		want := grants.Policy{
			Grants: map[string]grants.Grant{
				"extra":      pathGrant("/srv/extra", "read", "connect"),
				"ssh-config": pathGrant("~/.ssh/config.d", "write"),
				"state": {
					Kind: grants.GrantKindPath, Path: "~/.local/state", Access: []string{"read"},
					Except: []string{"credentials", ".hidden"},
				},
			},
			Env:     grants.EnvPolicy{Keep: []string{"PATH", "HOME"}},
			Network: grants.NetworkPolicy{Access: "none", LocalTCP: "allow"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("LoadPolicy() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AFileLoadsItsRequiredKeyPlaceholdersAndEnvSet", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "required: true\n"+
			"placeholders:\n  repo: {kind: dir, default: start-root}\n  login: {kind: file}\n"+
			"grants:\n"+
			"  repo: &repo\n    kind: path\n    path: '${repo}'\n    access: [read, write]\n"+
			"  merged: {<<: *repo}\n"+
			"  listed: {<<: [*repo]}\n"+
			"  src:\n    kind: path\n    path: '${repo}/src'\n    access: [read]\n"+
			"  login:\n    kind: path\n    path: '${login}'\n    access: [read]\n"+
			"read_only:\n  hooks:\n    path: '${repo}/.git/hooks'\n"+
			"env:\n  keep: [PATH]\n  set: {CLAUDE_CONFIG_DIR: ~/.claude, MODE: plain}\n"+networkSection)
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		want := grants.Policy{
			Required: true,
			Placeholders: map[string]grants.Placeholder{
				"repo":  {Kind: "dir", Default: "start-root"},
				"login": {Kind: "file"},
			},
			Grants: map[string]grants.Grant{
				"repo":   pathGrant("${repo}", "read", "write"),
				"merged": pathGrant("${repo}", "read", "write"),
				"listed": pathGrant("${repo}", "read", "write"),
				"src":    pathGrant("${repo}/src", "read"),
				"login":  pathGrant("${login}", "read"),
			},
			ReadOnly: map[string]grants.ReadOnlyPath{"hooks": {Path: "${repo}/.git/hooks"}},
			Env: grants.EnvPolicy{
				Keep: []string{"PATH"}, Set: map[string]string{"CLAUDE_CONFIG_DIR": "~/.claude", "MODE": "plain"},
			},
			Network: grants.NetworkPolicy{Access: "none", LocalTCP: "deny"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("LoadPolicy() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AProxyFileLoadsItsProxySectionWithItsHostsAndBudgets", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, oneGrant+envSection+proxyNetworkSection+
			"      hosts: [GitHub.com., '*.githubusercontent.com', 192.0.2.1, '2001:db8::1']\n"+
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
					Hosts: []string{"GitHub.com.", "*.githubusercontent.com", "192.0.2.1", "2001:db8::1"},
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

	t.Run("AnEmptyHostListLoadsAsAListAndNotAsNone", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, oneGrant+envSection+proxyNetworkSection+"      hosts: []\n")
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		if diff := cmp.Diff([]string{}, got.Network.Proxy.Untrusted.Hosts); diff != "" {
			t.Errorf("LoadPolicy().Network.Proxy.Untrusted.Hosts mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AProxyFileLoadsItsTrustedRoutesAndUnixSocket", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, oneGrant+envSection+proxyNetworkSection+
			"    unix_socket: ~/tenter/proxy.sock\n"+trustedSection+
			"      claude:\n        upstream: api.anthropic.com\n"+
			"        credential: {header: X-Route, file: /srv/marker}\n        headers: [authorization]\n"+
			"        allow: ['POST /v1/messages']\n        authorization_tokens:\n"+
			"          - {file: ~/.claude/.credentials.json, field: claudeAiOauth.accessToken}\n"+
			"          - {file: /srv/token}\n"+
			"      codex:\n        upstream: chatgpt.com\n        headers: [Authorization]\n"+
			"        allow: ['POST /backend-api/codex/responses']\n"+
			"        authorization_tokens: [{file: ~/.codex/auth.json, field: tokens.access_token}]\n")
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		want := &grants.ProxyPolicy{
			Port:       3128,
			UnixSocket: "~/tenter/proxy.sock",
			Events:     "~/tenter/events.jsonl",
			Untrusted:  grants.UntrustedPolicy{Ports: []int{443, 8443}, Mode: "log"},
			Trusted: map[string]grants.TrustedRoute{
				"gh": {
					Upstream:   "github.com",
					Credential: grants.CredentialPolicy{Header: "Authorization", File: "~/tenter/gh-token"},
					Headers:    []string{"Git-Protocol"},
					Allow:      []string{"GET /Knatte18/**", "POST /Knatte18/*/git-upload-pack"},
					DenyBody:   []string{"tools[].type=web_fetch*"},
				},
				"claude": {
					Upstream:   "api.anthropic.com",
					Credential: grants.CredentialPolicy{Header: "X-Route", File: "/srv/marker"},
					Headers:    []string{"authorization"},
					Allow:      []string{"POST /v1/messages"},
					AuthorizationTokens: []grants.TokenFile{
						{File: "~/.claude/.credentials.json", Field: "claudeAiOauth.accessToken"}, {File: "/srv/token"},
					},
				},
				"codex": {
					Upstream:            "chatgpt.com",
					Headers:             []string{"Authorization"},
					Allow:               []string{"POST /backend-api/codex/responses"},
					AuthorizationTokens: []grants.TokenFile{{File: "~/.codex/auth.json", Field: "tokens.access_token"}},
				},
			},
		}
		if diff := cmp.Diff(want, got.Network.Proxy); diff != "" {
			t.Errorf("LoadPolicy().Network.Proxy mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AReadOnlySectionLoadsEachPathFormMissingValueAndAlias", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, oneGrant+"read_only:\n"+
			"  hooks:\n    &pathkey path: /srv/x/.git/hooks\n"+
			"  envrc: &envrc\n    path: ~/src/.envrc\n    missing: skip\n"+
			"  envrc-again: *envrc\n"+
			"  keys:\n    path: '/srv/x/*.key'\n    missing: refuse\n"+
			"  git-file:\n    path: /srv/x/.git\n    missing: forbid\n    type: file\n"+
			"  aliased-key:\n    *pathkey : /srv/x/aliased\n"+
			envSection+networkSection)
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		want := map[string]grants.ReadOnlyPath{
			"hooks":       {Path: "/srv/x/.git/hooks"},
			"envrc":       {Path: "~/src/.envrc", Missing: "skip"},
			"envrc-again": {Path: "~/src/.envrc", Missing: "skip"},
			"keys":        {Path: "/srv/x/*.key", Missing: "refuse"},
			"git-file":    {Path: "/srv/x/.git", Missing: "forbid", Type: "file"},
			"aliased-key": {Path: "/srv/x/aliased"},
		}
		if diff := cmp.Diff(want, got.ReadOnly); diff != "" {
			t.Errorf("LoadPolicy().ReadOnly mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AGitCheckSectionLoadsAnAbsolutePathOneOpeningWithAPlaceholderAndAnAlias", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "placeholders:\n  workdir: {kind: dir, default: start-root}\n"+oneGrant+
			"git_check:\n  workdir:\n    &pathkey path: '${workdir}'\n  srv: &srv\n    path: /srv/x\n  srv-again: *srv\n"+
			"  aliased-key:\n    *pathkey : /srv/y\n"+
			envSection+networkSection)
		got, err := grants.LoadPolicy(path)
		if err != nil {
			t.Fatalf("LoadPolicy() error = %v; want nil", err)
		}
		want := map[string]grants.GitCheckEntry{
			"workdir": {Path: "${workdir}"}, "srv": {Path: "/srv/x"}, "srv-again": {Path: "/srv/x"},
			"aliased-key": {Path: "/srv/y"},
		}
		if diff := cmp.Diff(want, got.GitCheck); diff != "" {
			t.Errorf("LoadPolicy().GitCheck mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("APrivateSectionLoadsEachPlaceItSetsWithItsAccess", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			section string
			want    grants.PrivatePolicy
		}{
			{
				"BothPlaces", "private:\n  tmp: {access: [read, write, exec, connect]}\n  home: {access: [read, write, exec]}\n",
				grants.PrivatePolicy{
					Tmp:  &grants.PrivatePlacePolicy{Access: []string{"read", "write", "exec", "connect"}},
					Home: &grants.PrivatePlacePolicy{Access: []string{"read", "write", "exec"}},
				},
			},
			{
				"OnePlace", "private:\n  home: {access: [read]}\n",
				grants.PrivatePolicy{Home: &grants.PrivatePlacePolicy{Access: []string{"read"}}},
			},
			{
				"SizeWithASuffixAndWithout", "private:\n  tmp: {access: [read], size: 8GiB}\n  home: {access: [read], size: 4096}\n",
				grants.PrivatePolicy{
					Tmp:  &grants.PrivatePlacePolicy{Access: []string{"read"}, Size: "8GiB", SizeBytes: 8589934592},
					Home: &grants.PrivatePlacePolicy{Access: []string{"read"}, Size: "4096", SizeBytes: 4096},
				},
			},
			{"NoSection", "", grants.PrivatePolicy{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				path := writeGrantsFile(t, oneGrant+envSection+networkSection+tt.section)
				got, err := grants.LoadPolicy(path)
				if err != nil {
					t.Fatalf("LoadPolicy() error = %v; want nil", err)
				}
				if diff := cmp.Diff(tt.want, got.Private); diff != "" {
					t.Errorf("LoadPolicy().Private mismatch (-want +got):\n%s", diff)
				}
			})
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
			{"ExceptedNameHoldingASlash", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n" +
				"    except: [a/b]\n" + sections, "", `tenter: the grant bad in {file} lists "a/b" under except; `},
			{"ExceptedNameThatIsADot", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n" +
				"    except: ['.']\n" + sections, "", `tenter: the grant bad in {file} lists "." under except; `},
			{"ExceptedNameThatIsADotDot", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n" +
				"    except: ['..']\n" + sections, "", `tenter: the grant bad in {file} lists ".." under except; `},
			{"ExceptedNameThatIsEmpty", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n" +
				"    except: ['']\n" + sections, "", `tenter: the grant bad in {file} lists "" under except; `},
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
			{"ReadOnlyPathWithAnEmptyName", oneGrant + "read_only:\n  '':\n    path: /srv/x\n" + sections, "",
				"tenter: the grants file {file} names a read-only path with an empty name"},
			{"ReadOnlyPathWithAnUnknownKey", oneGrant + "read_only:\n  hooks:\n    path: /srv/x\n    mode: ro\n" + sections, "",
				`tenter: the read-only path hooks in {file} holds the key "mode"; an entry takes the keys [missing path type] alone`},
			{"ReadOnlyPathThatIsNoMapping", oneGrant + "read_only:\n  hooks: /srv/x\n" + sections, "",
				"tenter: the read-only path hooks in {file} is no mapping; an entry takes the keys [missing path type]"},
			{"ReadOnlyPathWithoutAPath", oneGrant + "read_only:\n  hooks:\n    missing: skip\n" + sections, "",
				"tenter: the read-only path hooks in {file} sets no path"},
			{"ReadOnlyPathRelative", oneGrant + "read_only:\n  hooks:\n    path: srv/x\n" + sections, "",
				`tenter: the read-only path hooks in {file} holds the path "srv/x", which is neither absolute nor opens with ~`},
			{"ReadOnlyPathWithAnInvalidPattern", oneGrant + "read_only:\n  hooks:\n    path: '/srv/[*'\n" + sections, "",
				`tenter: the read-only path hooks in {file} holds the path "/srv/[*", whose last element is no valid pattern: `},
			{"ReadOnlyPathWithAnUnknownMissing", oneGrant + "read_only:\n  hooks:\n    path: /srv/x\n    missing: ignore\n" + sections,
				"", `tenter: the read-only path hooks in {file} sets missing to "ignore"; must be one of [forbid refuse skip]`},
			{"ReadOnlyPathForbiddenOnAPattern", oneGrant + "read_only:\n  keys:\n    path: '/srv/x/*.key'\n    missing: forbid\n" +
				sections, "", `tenter: the read-only path keys in {file} sets missing: forbid on the path "/srv/x/*.key", ` +
				"which holds a *; forbid keeps one literal path from appearing"},
			{"ReadOnlyPathWithAnUnknownType", oneGrant + "read_only:\n  hooks:\n    path: /srv/x\n    type: dir\n" + sections,
				"", `tenter: the read-only path hooks in {file} sets type to "dir"; must be file`},
			{"GitCheckEntryWithAnEmptyName", oneGrant + "git_check:\n  '':\n    path: /srv/x\n" + sections, "",
				"tenter: the grants file {file} names a git_check entry with an empty name"},
			{"GitCheckEntryWithAnUnknownKey", oneGrant + "git_check:\n  work:\n    path: /srv/x\n    missing: skip\n" + sections,
				"", `tenter: the git_check entry work in {file} holds the key "missing"; an entry takes the keys [path] alone`},
			{"GitCheckEntryThatIsNoMapping", oneGrant + "git_check:\n  work: /srv/x\n" + sections, "",
				"tenter: the git_check entry work in {file} is no mapping; an entry takes the keys [path]"},
			{"GitCheckEntryWithoutAPath", oneGrant + "git_check:\n  work: {}\n" + sections, "",
				"tenter: the git_check entry work in {file} sets no path"},
			{"GitCheckEntryRelative", oneGrant + "git_check:\n  work:\n    path: srv/x\n" + sections, "",
				`tenter: the git_check entry work in {file} holds the path "srv/x", which is neither absolute nor opens with ~`},
			{"GitCheckEntryWithAStar", oneGrant + "git_check:\n  work:\n    path: '/srv/*'\n" + sections, "",
				`tenter: the git_check entry work in {file} holds the path "/srv/*", which holds a *; ` +
					"a git_check entry names one directory"},
			{"GitCheckEntryWithAnUndeclaredPlaceholder", oneGrant + "git_check:\n  work:\n    path: '${workdir}'\n" + sections,
				"", `tenter: the git_check entry work in {file} holds the path "${workdir}", ` +
					"whose placeholder ${workdir} the grants file does not declare under placeholders"},
			{"MissingEnv", oneGrant + networkSection, "", "tenter: the grants file {file} holds no env section"},
			{"NullEnv", oneGrant + "env:\n" + networkSection, "", "tenter: the grants file {file} holds no env section"},
			{"KeptNameHoldingEquals", oneGrant + "env:\n  keep: [A=B]\n" + networkSection, "",
				`tenter: the grants file {file} lists "A=B" under env.keep, which names no environment variable`},
			{"UnknownKeyInEnv", oneGrant + envSection + "  unset: {A: b}\n" + networkSection, "",
				"tenter: the grants file {file} is not valid: "},
			{"SetNameHoldingEquals", oneGrant + "env:\n  keep: [PATH]\n  set: {'A=B': c}\n" + networkSection, "",
				`tenter: the grants file {file} sets "A=B" under env.set, which names no environment variable`},
			{"NameKeptAndSet", oneGrant + "env:\n  keep: [PATH, HOME]\n  set: {HOME: /h}\n" + networkSection, "",
				"tenter: the grants file {file} names HOME under both env.keep and env.set; a variable is kept or set, not both"},
			{"UndeclaredPlaceholder", "grants:\n  bad:\n    kind: path\n    path: '${repo}/x'\n    access: [read]\n" + sections, "",
				`tenter: the grant bad in {file} holds the path "${repo}/x", ` +
					"whose placeholder ${repo} the grants file does not declare under placeholders"},
			{"PlaceholderInsideAPath", "placeholders:\n  repo: {kind: dir}\n" +
				"grants:\n  bad:\n    kind: path\n    path: '/srv/${repo}'\n    access: [read]\n" + sections, "",
				`tenter: the grant bad in {file} holds the path "/srv/${repo}", which holds ${ other than at its opening`},
			{"PlaceholderFollowedByOtherThanASlash", "placeholders:\n  repo: {kind: dir}\n" +
				"grants:\n  bad:\n    kind: path\n    path: '${repo}x'\n    access: [read]\n" + sections, "",
				`tenter: the grant bad in {file} holds the path "${repo}x", whose placeholder ${repo} is followed by other than /`},
			{"PlaceholderFollowedByADotDot", "placeholders:\n  repo: {kind: dir}\n" +
				"grants:\n  bad:\n    kind: path\n    path: '${repo}/..'\n    access: [read]\n" + sections, "",
				`tenter: the grant bad in {file} holds the path "${repo}/..", ` +
					"whose placeholder ${repo} is followed by a . or .. element"},
			{"PlaceholderThroughAnAliasInAnEnvSetValue", "placeholders:\n  repo: {kind: dir}\n" +
				"grants:\n  ok:\n    kind: path\n    path: &p '${repo}'\n    access: [read]\n" +
				"env:\n  keep: [PATH]\n  set: {REPO: *p}\n" + networkSection, "",
				`tenter: the grants file {file} sets env.set.REPO to "${repo}", where no placeholder may stand; `},
			{"ReadOnlyPathWithAnUndeclaredPlaceholder", oneGrant + "read_only:\n  hooks:\n    path: '${repo}/.git/hooks'\n" + sections,
				"", `tenter: the read-only path hooks in {file} holds the path "${repo}/.git/hooks", ` +
					"whose placeholder ${repo} the grants file does not declare under placeholders"},
			{"PlaceholderInTheEventsPath", "placeholders:\n  repo: {kind: dir}\n" + oneGrant + envSection + proxyAccess +
				"  proxy:\n    port: 3128\n    events: '${repo}/events'\n", "",
				`tenter: the grants file {file} sets network.proxy.events to "${repo}/events", where no placeholder may stand; `},
			{"PlaceholderInAnEnvSetValue", "placeholders:\n  repo: {kind: dir}\n" + oneGrant +
				"env:\n  keep: [PATH]\n  set: {REPO: '${repo}'}\n" + networkSection, "",
				`tenter: the grants file {file} sets env.set.REPO to "${repo}", where no placeholder may stand; `},
			{"PlaceholderInAKey", "grants:\n  '${a}':\n    kind: path\n    path: /srv/x\n    access: [read]\n" + sections, "",
				`tenter: the grants file {file} holds the key "${a}", where no placeholder may stand; `},
			{"PlaceholderWithAnInvalidName", "placeholders:\n  Repo: {kind: dir}\n" + oneGrant + sections, "",
				`tenter: the grants file {file} declares the placeholder "Repo"; a placeholder's name matches `},
			{"PlaceholderWithoutAKind", "placeholders:\n  repo: {default: start-root}\n" + oneGrant + sections, "",
				"tenter: the grants file {file} sets no placeholders.repo.kind; must be one of [dir file]"},
			{"PlaceholderWithAnUnknownKind", "placeholders:\n  repo: {kind: socket}\n" + oneGrant + sections, "",
				`tenter: the grants file {file} sets placeholders.repo.kind to "socket"; must be one of [dir file]`},
			{"PlaceholderWithAnUnknownDefault", "placeholders:\n  repo: {kind: dir, default: cwd}\n" + oneGrant + sections, "",
				`tenter: the grants file {file} sets placeholders.repo.default to "cwd"; must be start-root`},
			{"RecursiveAliasInAReadOnlyEntry", oneGrant + "read_only:\n  hooks: &x {path: /srv/x, again: *x}\n" + sections, "",
				"tenter: the grants file {file} is not valid: "},
			{"UnknownKeyInAPlaceholder", "placeholders:\n  repo: {kind: dir, mode: ro}\n" + oneGrant + sections, "",
				"tenter: the grants file {file} is not valid: "},
			{"UnknownPlaceInPrivate", oneGrant + sections + "private:\n  var: {access: [read]}\n", "",
				"tenter: the grants file {file} is not valid: "},
			{"UnknownKeyInAPrivatePlace", oneGrant + sections + "private:\n  tmp: {access: [read], mode: ro}\n", "",
				"tenter: the grants file {file} is not valid: "},
			{"PrivatePlaceWithAnEmptyAccessList", oneGrant + sections + "private:\n  tmp: {access: []}\n", "",
				"tenter: the grants file {file} sets private.tmp.access to no access; must hold some of "},
			{"PrivatePlaceWithAnUnknownAccess", oneGrant + sections + "private:\n  home: {access: [read, own]}\n", "",
				`tenter: the grants file {file} lists "own" under private.home.access; must be one of `},
			{"PrivatePlaceWithASizeThatDoesNotParse", oneGrant + sections + "private:\n  tmp: {access: [read], size: 8GB}\n", "",
				`tenter: the grants file {file} sets private.tmp.size to "8GB"; must be a whole number of bytes above zero, ` +
					"optionally followed by KiB, MiB, GiB or TiB"},
			{"PrivatePlaceWithASizeAboveTheMost", oneGrant + sections +
				"private:\n  tmp: {access: [read], size: 18446744073709551615}\n", "",
				`tenter: the grants file {file} sets private.tmp.size to "18446744073709551615"; `},
			{"PrivatePlaceWithAZeroSize", oneGrant + sections + "private:\n  home: {access: [read], size: 0GiB}\n", "",
				`tenter: the grants file {file} sets private.home.size to "0GiB"; must be a whole number of bytes above zero, `},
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
			{"HostEntryWithAScheme", oneGrant + envSection + untrustedOpening + "      mode: enforce\n      hosts: ['https://x.test']\n",
				"", `tenter: the grants file {file} lists "https://x.test" under network.proxy.untrusted.hosts: ` +
					"an entry is a host name, `*.` and a host name, or an IP address"},
			{"HostEntryWithAStarAlone", oneGrant + envSection + untrustedOpening + "      mode: enforce\n      hosts: ['*']\n",
				"", `tenter: the grants file {file} lists "*" under network.proxy.untrusted.hosts: an entry is `},
			{"HostEntrySuffixOfAnAddress", oneGrant + envSection + untrustedOpening + "      mode: log\n      hosts: ['*.192.0.2.1']\n",
				"", `tenter: the grants file {file} lists "*.192.0.2.1" under network.proxy.untrusted.hosts: an entry is ` +
					"a host name, `*.` and a host name, or an IP address; `*.` takes a host name, not an address"},
			{"HostEntryAddressWithAZone", oneGrant + envSection + untrustedOpening + "      mode: log\n      hosts: ['fe80::1%eth0']\n",
				"", `tenter: the grants file {file} lists "fe80::1%eth0" under network.proxy.untrusted.hosts: an entry is ` +
					"a host name, `*.` and a host name, or an IP address, with no zone"},
			{"HostEntryAddressWithATrailingDot", oneGrant + envSection + untrustedOpening + "      mode: log\n      hosts: ['192.0.2.1.']\n",
				"", `tenter: the grants file {file} lists "192.0.2.1." under network.proxy.untrusted.hosts: an entry is ` +
					"a host name, `*.` and a host name, or an IP address, with no trailing dot on an address"},
			{"HostsKeyWithNoValue", oneGrant + envSection + untrustedOpening + "      mode: enforce\n      hosts:\n", "",
				"tenter: the grants file {file} sets network.proxy.untrusted.hosts to no value; " +
					"write [] for no host, or leave the key out"},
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
			{"UnixSocketRelative", oneGrant + envSection + untrustedOpening + "      mode: log\n    unix_socket: proxy.sock\n", "",
				`tenter: the grants file {file} sets network.proxy.unix_socket to "proxy.sock", ` +
					"which is neither absolute nor opens with ~"},
			{"TwoRoutesNamingOneUpstreamUnderUnixSocket", oneGrant + envSection + trustedOpening +
				routeLines("gh", "github.com", "") + routeLines("mirror", "GitHub.com", "") + "    unix_socket: /srv/proxy.sock\n", "",
				"tenter: the grants file {file} sets network.proxy.unix_socket with the trusted routes gh and mirror " +
					"both naming the upstream GitHub.com; the unix listener routes a request by its Host header to one route alone"},
			{"RouteNameHoldingASlash", oneGrant + envSection + trustedOpening + routeLines("'g/h'", "github.com", ""), "",
				`tenter: the grants file {file} names the trusted route "g/h" under network.proxy.trusted; `},
			{"RouteWithoutUpstream", oneGrant + envSection + trustedOpening +
				"      gh:\n        credential: {header: Authorization, file: /srv/token}\n        allow: ['GET /**']\n", "",
				"tenter: the grants file {file} sets no network.proxy.trusted.gh.upstream"},
			{"UpstreamWithAScheme", oneGrant + envSection + trustedOpening + routeLines("gh", "'https://github.com'", ""), "",
				`tenter: the grants file {file} sets network.proxy.trusted.gh.upstream to "https://github.com", which is no host name`},
			{"RouteWithNeitherCredentialNorTokens", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n        allow: ['GET /**']\n", "",
				"tenter: the grants file {file} sets no network.proxy.trusted.gh.credential.header; " +
					"only a route with authorization_tokens may leave out its credential"},
			{"RouteWithoutCredentialFile", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n        credential: {header: Authorization}\n        allow: ['GET /**']\n", "",
				"tenter: the grants file {file} sets no network.proxy.trusted.gh.credential.file"},
			{"CredentialFileRelative", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n        credential: {header: Authorization, file: token}\n" +
				"        allow: ['GET /**']\n", "",
				`tenter: the grants file {file} sets network.proxy.trusted.gh.credential.file to "token", ` +
					"which is neither absolute nor opens with ~"},
			{"HeaderThatIsNoName", oneGrant + envSection + trustedOpening +
				routeLines("gh", "github.com", "        headers: ['Git Protocol']\n"), "",
				`tenter: the grants file {file} lists "Git Protocol" under network.proxy.trusted.gh.headers, which is no header name`},
			{"RouteWithoutAllow", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n        credential: {header: Authorization, file: /srv/token}\n", "",
				"tenter: the grants file {file} sets no network.proxy.trusted.gh.allow; a route without a pattern forwards nothing"},
			{"AllowPatternWithoutAMethod", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n        credential: {header: Authorization, file: /srv/token}\n" +
				"        allow: ['/Knatte18/**']\n", "",
				`tenter: the grants file {file} lists "/Knatte18/**" under network.proxy.trusted.gh.allow: a pattern is a method, `},
			{"MalformedBodySelector", oneGrant + envSection + trustedOpening +
				routeLines("gh", "github.com", "        deny_body: ['tools[.type']\n"), "",
				`tenter: the grants file {file} lists "tools[.type" under network.proxy.trusted.gh.deny_body: a selector is `},
			{"UnknownKeyInARoute", oneGrant + envSection + trustedOpening + routeLines("gh", "github.com", "        budget: 1\n"), "",
				"tenter: the grants file {file} is not valid: "},
			{"AuthorizationTokensOnARouteNotForwardingAuthorization", oneGrant + envSection + trustedOpening +
				routeLines("gh", "github.com", "        authorization_tokens: [{file: /srv/gh-token}]\n"), "",
				"tenter: the grants file {file} sets network.proxy.trusted.gh.authorization_tokens without Authorization " +
					"under network.proxy.trusted.gh.headers; "},
			{"AuthorizationTokensUnderAnAuthorizationCredential", oneGrant + envSection + trustedOpening +
				routeLines("gh", "github.com", "        headers: [Authorization]\n"+
					"        authorization_tokens: [{file: /srv/gh-token}]\n"), "",
				"tenter: the grants file {file} sets network.proxy.trusted.gh.authorization_tokens with Authorization as " +
					"network.proxy.trusted.gh.credential.header, which replaces the Authorization the tokens pin"},
			{"TokenEntryWithoutAFile", oneGrant + envSection + trustedOpening +
				pinnedRouteLines("        authorization_tokens: [{file: /srv/a}, {field: token}]\n"), "",
				"tenter: the grants file {file} sets no network.proxy.trusted.claude.authorization_tokens[1].file"},
			{"TokenFileRelative", oneGrant + envSection + trustedOpening +
				pinnedRouteLines("        authorization_tokens: [{file: token}]\n"), "",
				`tenter: the grants file {file} sets network.proxy.trusted.claude.authorization_tokens[0].file to "token", ` +
					"which is neither absolute nor opens with ~ or a declared placeholder"},
			{"TokenFieldWithAnEmptyMember", oneGrant + envSection + trustedOpening +
				pinnedRouteLines("        authorization_tokens: [{file: /srv/a, field: 'oauth..token'}]\n"), "",
				`tenter: the grants file {file} sets network.proxy.trusted.claude.authorization_tokens[0].field to "oauth..token": ` +
					"a field path is "},
			{"CredentialFieldWithAnEmptyMember", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n" +
				"        credential: {header: Authorization, file: /srv/login.json, field: 'oauth..token'}\n" +
				"        allow: ['GET /**']\n", "",
				`tenter: the grants file {file} sets network.proxy.trusted.gh.credential.field to "oauth..token": ` +
					"a field path is "},
			{"CredentialSchemeWithoutAField", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n" +
				"        credential: {header: Authorization, file: /srv/token, scheme: Bearer}\n        allow: ['GET /**']\n", "",
				"tenter: the grants file {file} sets network.proxy.trusted.gh.credential.scheme without " +
					"network.proxy.trusted.gh.credential.field; a credential read whole is the header's whole value"},
			{"CredentialSchemeThatIsNoToken", oneGrant + envSection + trustedOpening +
				"      gh:\n        upstream: github.com\n" +
				"        credential: {header: Authorization, file: /srv/login.json, field: oauth.token, scheme: 'Bearer token'}\n" +
				"        allow: ['GET /**']\n", "",
				`tenter: the grants file {file} sets network.proxy.trusted.gh.credential.scheme to "Bearer token", ` +
					"which is no HTTP token"},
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

func TestProgramEnvironmentGivesTheSetVariablesAndTheProxyVariablesOverKeptOrSetOnes(t *testing.T) {
	t.Parallel()
	environ := []string{"PATH=/usr/bin", "HTTPS_PROXY=http://elsewhere:8080", "TOKEN=secret", "no_proxy=example.com"}
	env := grants.EnvPolicy{
		Keep: []string{"no_proxy", "PATH", "HTTPS_PROXY"},
		Set:  map[string]string{"https_proxy": "http://set:1", "EDITOR": "vi"},
	}
	tests := []struct {
		name    string
		network grants.NetworkPolicy
		want    []string
	}{
		{"AccessNoneKeepsTheKeptNamesAndAddsTheSetOnesInNameOrder", grants.NetworkPolicy{Access: "none", LocalTCP: "deny"},
			[]string{
				"no_proxy=example.com", "PATH=/usr/bin", "HTTPS_PROXY=http://elsewhere:8080",
				"EDITOR=vi", "https_proxy=http://set:1",
			}},
		{"AccessProxySetsTheProxyVariablesOverKeptAndSetOnes",
			grants.NetworkPolicy{Access: "proxy", LocalTCP: "deny", Proxy: &grants.ProxyPolicy{Port: 3128, Events: "/srv/events"}},
			[]string{
				"PATH=/usr/bin", "EDITOR=vi",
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

func TestRouteFilesTakeAPlaceholderAndEnvKeepTakesAPrefix(t *testing.T) {
	t.Parallel()
	accountDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	environ := []string{"PATH=/usr/bin", "LYM_B=b", "LYMX=x", "LYM_A=a", "XLYM_C=c"}
	const accountPlaceholder = "placeholders:\n  account_dir: {kind: dir}\n"
	tokenRoute := func(file string) string {
		return accountPlaceholder + oneGrant + envSection + trustedOpening +
			pinnedRouteLines("        authorization_tokens: [{file: '"+file+"', field: claudeAiOauth.accessToken}]\n")
	}
	credentialRoute := func(file string) string {
		return accountPlaceholder + oneGrant + envSection + trustedOpening +
			"      gh:\n        upstream: github.com\n" +
			"        credential: {header: Authorization, file: '" + file + "', field: oauth.token, scheme: Bearer}\n" +
			"        allow: ['GET /**']\n"
	}
	keep := func(keep, set string) string {
		return oneGrant + "env:\n  keep: [" + keep + "]\n" + set + networkSection
	}
	tests := []struct {
		name string
		body string
		// wantErr opens the refusal, with {file} standing for the grants file's path; empty for a file that loads.
		wantErr string
		// wantRouteFiles are the routes' files the start protects once --set fills account_dir, or nil for no route.
		wantRouteFiles []grants.ProtectedFile
		// wantEnv is the program's environment, or nil for a row whose environment the test does not read.
		wantEnv []string
	}{
		{name: "TokenFileFollowsAPlaceholderFilledFromSet", body: tokenRoute("${account_dir}/.credentials.json"),
			wantRouteFiles: []grants.ProtectedFile{
				{Name: "the credential file of the trusted route claude", Path: "/srv/marker", AnyAccess: true},
				{Name: "a token file of the trusted route claude", Path: accountDir + "/.credentials.json"},
			}},
		{name: "UndeclaredPlaceholderInATokenFileIsRefused", body: tokenRoute("${other}/.credentials.json"),
			wantErr: "tenter: the grants file {file} sets network.proxy.trusted.claude.authorization_tokens[0].file to " +
				`"${other}/.credentials.json", whose placeholder ${other} the grants file does not declare under placeholders`},
		{name: "CredentialFileFollowsAPlaceholderFilledFromSet", body: credentialRoute("${account_dir}/login.json"),
			wantRouteFiles: []grants.ProtectedFile{
				{Name: "the credential file of the trusted route gh", Path: accountDir + "/login.json", AnyAccess: true},
			}},
		{name: "UndeclaredPlaceholderInACredentialFileIsRefused", body: credentialRoute("${other}/login.json"),
			wantErr: "tenter: the grants file {file} sets network.proxy.trusted.gh.credential.file to " +
				`"${other}/login.json", whose placeholder ${other} the grants file does not declare under placeholders`},
		{name: "KeptPrefixKeepsEveryNameWithItAndNoOther", body: keep("PATH, 'LYM_*'", ""),
			wantEnv: []string{"PATH=/usr/bin", "LYM_A=a", "LYM_B=b"}},
		{name: "SetNameAKeptPrefixMatchesTakesItsSetValue", body: keep("'LYM_*'", "  set: {LYM_B: set}\n"),
			wantEnv: []string{"LYM_A=a", "LYM_B=set"}},
		{name: "StarInsideANameIsRefused", body: keep("'L*M'", ""),
			wantErr: `tenter: the grants file {file} lists "L*M" under env.keep, which holds * other than at its end`},
		{name: "BareStarIsRefused", body: keep("'*'", ""),
			wantErr: `tenter: the grants file {file} lists "*" under env.keep, which keeps no prefix before its *`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeGrantsFile(t, tt.body)

			policy, err := grants.LoadPolicy(path)

			wantErr := strings.ReplaceAll(tt.wantErr, "{file}", path)
			if (wantErr == "") != (err == nil) || !strings.HasPrefix(errorText(err), wantErr) {
				t.Fatalf("LoadPolicy() error = %q; want one opening %q", errorText(err), wantErr)
			}
			if err != nil {
				return
			}
			if tt.wantRouteFiles != nil {
				filled, err := grants.FillPlaceholders(policy.Placeholders, map[string]string{"account_dir": accountDir}, "/")
				if err != nil {
					t.Fatalf("FillPlaceholders() error = %v; want nil", err)
				}
				files, err := grants.ProtectedFiles(policy, grants.GrantPlaces{Home: "/h", Placeholders: filled})
				if err != nil {
					t.Fatalf("ProtectedFiles() error = %v; want nil", err)
				}
				routeFiles := slices.DeleteFunc(files, func(file grants.ProtectedFile) bool {
					return !strings.Contains(file.Name, "of the trusted route")
				})
				if diff := cmp.Diff(tt.wantRouteFiles, routeFiles); diff != "" {
					t.Errorf("ProtectedFiles() route files mismatch (-want +got):\n%s", diff)
				}
			}
			if tt.wantEnv != nil {
				got := grants.ProgramEnvironment(environ, policy.Env, policy.Network)
				if diff := cmp.Diff(tt.wantEnv, got); diff != "" {
					t.Errorf("ProgramEnvironment() mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func TestExpandEnvSetExpandsAnOpeningTildeSlashOrFileURLTildeSlashAlone(t *testing.T) {
	t.Parallel()
	env := grants.EnvPolicy{Keep: []string{"PATH"}, Set: map[string]string{
		"UNDER_HOME": "~/.claude", "HOME_ITSELF": "~/", "OTHER_USER": "~u/x", "INSIDE": "a~/b", "ABSOLUTE": "/srv/x",
		"FILE_URL_LIST":       "file://~/go/pkg/mod/cache/download,https://proxy.golang.org",
		"FILE_URL_OTHER_USER": "file://~u/x", "FILE_URL_INSIDE": "direct,file://~/x",
	}}

	got := grants.ExpandEnvSet(env, grants.GrantPlaces{Home: "/home/u"})

	want := grants.EnvPolicy{Keep: []string{"PATH"}, Set: map[string]string{
		"UNDER_HOME": "/home/u/.claude", "HOME_ITSELF": "/home/u", "OTHER_USER": "~u/x", "INSIDE": "a~/b", "ABSOLUTE": "/srv/x",
		"FILE_URL_LIST":       "file:///home/u/go/pkg/mod/cache/download,https://proxy.golang.org",
		"FILE_URL_OTHER_USER": "file://~u/x", "FILE_URL_INSIDE": "direct,file://~/x",
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ExpandEnvSet() mismatch (-want +got):\n%s", diff)
	}

	escaped := grants.ExpandEnvSet(grants.EnvPolicy{Set: map[string]string{"FILE_URL": "file://~/x"}},
		grants.GrantPlaces{Home: "/home/a,b|c#d?e%f"})
	if diff := cmp.Diff(map[string]string{"FILE_URL": "file:///home/a%2Cb%7Cc%23d%3Fe%25f/x"}, escaped.Set); diff != "" {
		t.Errorf("ExpandEnvSet() under a home to escape mismatch (-want +got):\n%s", diff)
	}
}

func TestFillPlaceholdersTakesTheGivenValueOrTheStartRootAndRefusesABadOne(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, login, repoLink := filepath.Join(dir, "repo"), filepath.Join(dir, "login"), filepath.Join(dir, "repo-link")
	startRoot := filepath.Join(dir, "root")
	sub := filepath.Join(repo, "sub")
	for _, directory := range []string{repo, startRoot, sub} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{login, filepath.Join(repo, "f")} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// deep points into repo, so `deep/..` is repo with the link followed first and dir with it dropped first.
	deep := filepath.Join(dir, "deep")
	for link, target := range map[string]string{repoLink: repo, deep: sub} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	declared := map[string]grants.Placeholder{
		"repo":  {Kind: grants.PlaceholderKindDir, Default: grants.PlaceholderDefaultStartRoot},
		"login": {Kind: grants.PlaceholderKindFile},
	}
	tests := []struct {
		name string
		set  map[string]string
		want map[string]string
		// wantErr opens the refusal, with {dir} standing for the test's directory; empty for values answered.
		wantErr        string
		wantUndeclared bool
	}{
		{"GivenValuesAreTakenCleaned", map[string]string{"repo": repo + "/", "login": login},
			map[string]string{"repo": repo, "login": login}, "", false},
		{"StartRootFillsAPlaceholderGivenNoValue", map[string]string{"login": login},
			map[string]string{"repo": startRoot, "login": login}, "", false},
		{"LinkToAnEntryOfTheKindIsTakenUnresolved", map[string]string{"repo": repoLink, "login": login},
			map[string]string{"repo": repoLink, "login": login}, "", false},
		{"PlaceholderWithNoValueIsRefused", map[string]string{}, nil,
			"tenter: the placeholder login has no value; give it one with --set login=<path>", false},
		{"UndeclaredNameIsRefused", map[string]string{"login": login, "other": repo}, nil,
			"tenter: a value is given for the placeholder other, which the grants file does not declare under placeholders",
			true},
		{"RelativeValueIsRefused", map[string]string{"login": "login"}, nil,
			`tenter: the placeholder login takes "login", which is no absolute path`, false},
		{"RootIsRefused", map[string]string{"repo": "/", "login": login}, nil,
			`tenter: the placeholder repo takes "/", which is /, and a placeholder never stands for the whole file system`, false},
		{"MissingEntryIsRefused", map[string]string{"login": filepath.Join(dir, "absent")}, nil,
			`tenter: the placeholder login takes "{dir}/absent", which does not resolve to an existing entry: `, false},
		{"EntryOfTheWrongKindIsRefused", map[string]string{"repo": login, "login": login}, nil,
			`tenter: the placeholder repo takes "{dir}/login", which is no directory, the kind dir the placeholder declares`,
			false},
		{"LineBreakIsRefused", map[string]string{"login": login + "\n"}, nil,
			`tenter: the placeholder login takes "{dir}/login\n", which holds ${ or a line break`, false},
		{"DirectoryForAFilePlaceholderIsRefused", map[string]string{"login": repo}, nil,
			`tenter: the placeholder login takes "{dir}/repo", which is no regular file, the kind file the placeholder declares`,
			false},
		{"ValueIsCheckedAsCleaned", map[string]string{"login": deep + "/../f"}, nil,
			`tenter: the placeholder login takes "{dir}/deep/../f", which does not resolve to an existing entry: `, false},
		{"GlobCharacterIsRefused", map[string]string{"login": dir + "/a*"}, nil,
			`tenter: the placeholder login takes "{dir}/a*", which holds a character a path pattern reads`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := grants.FillPlaceholders(declared, tt.set, startRoot)
			wantErr := strings.ReplaceAll(tt.wantErr, "{dir}", dir)
			if (wantErr == "") != (err == nil) || !strings.HasPrefix(errorText(err), wantErr) {
				t.Fatalf("FillPlaceholders() error = %q; want one opening %q", errorText(err), wantErr)
			}
			if undeclared := errors.Is(err, grants.ErrUndeclaredPlaceholder); undeclared != tt.wantUndeclared {
				t.Errorf("FillPlaceholders() error matches ErrUndeclaredPlaceholder: %t; want %t", undeclared, tt.wantUndeclared)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("FillPlaceholders() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCheckApprovalStoreRefusesAGrantThatReachesTheApprovalRecord(t *testing.T) {
	t.Parallel()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(home, ".local", "state", "tenter", "approved")
	entry, other := filepath.Join(store, "entry"), filepath.Join(home, "other")
	for _, made := range []string{entry, other} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	unmade := filepath.Join(home, "unmade", "approved")
	dangling, plain := filepath.Join(home, "dangling"), filepath.Join(home, "plain")
	if err := os.Symlink(filepath.Join(other, "gone"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	throughDangling, belowAFile := filepath.Join(dangling, "approved"), filepath.Join(plain, "approved")
	// Beside the store lie the change log, the writers' lock and a staging directory a writer left.
	beside := filepath.Dir(store)
	changeLog, lock := filepath.Join(beside, "standing-changes.jsonl"), store+".lock"
	staging := store + ".new-left"
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{changeLog, lock} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// linkedState is a link in work to the directory that holds the store.
	work := filepath.Join(home, "work")
	linkedState := filepath.Join(work, "state")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(beside, linkedState); err != nil {
		t.Fatal(err)
	}
	throughALink := filepath.Join(linkedState, "approved")
	except := func(path, access string, names ...string) grants.Grant {
		grant := pathGrant(path, access)
		grant.Except = names
		return grant
	}
	covers := "tenter: the grant g covers the approval store %s with write or socket, so the program could rewrite an approval"
	coversLock := "tenter: the grant g covers the approval store's lock file " + lock +
		", so the program could hold the lock and block every approval"
	coversLog := "tenter: the grant g covers the standing change log " + changeLog +
		" with write or socket, so the program could erase what standing approvals let through"
	passesLink := "tenter: the path " + throughALink + " of the approval store passes through the link " + linkedState +
		", which lies in a directory the grant g covers with write or socket; " +
		"the program could replace the link and point the path elsewhere"
	tests := []struct {
		name    string
		grant   grants.Grant
		store   string
		wantErr string
	}{
		{"WriteGrantOnTheHomeIsRefused", pathGrant(home, "write"), store, fmt.Sprintf(covers, store)},
		{"SocketGrantAboveTheStoreIsRefused", pathGrant(filepath.Join(home, ".local"), "socket"), store,
			fmt.Sprintf(covers, store)},
		{"WriteGrantInsideTheStoreIsRefused", pathGrant(entry, "write"), store,
			"tenter: the grant g lies inside the approval store " + store +
				" with write or socket, so the program could rewrite an approval"},
		{"WriteGrantOverAStoreNotYetMadeIsRefused", pathGrant(home, "write"), unmade, fmt.Sprintf(covers, unmade)},
		{"ReadGrantOnTheHomeIsRefusedForTheLockFile", pathGrant(home, "read"), store, coversLock},
		{"ReadGrantOnTheLockFileIsRefused", pathGrant(lock, "read"), store, coversLock},
		{"ReadGrantOnTheStoreIsAccepted", pathGrant(store, "read"), store, ""},
		{"ListingBesideTheStoreThatReadsNoRecordIsAccepted",
			except(beside, "read", "approved", "approved.lock", "standing-changes.jsonl"), store, ""},
		{"WriteGrantOnTheChangeLogIsRefused", pathGrant(changeLog, "write"), store, coversLog},
		{"WriteGrantBesideTheStoreThatExceptsItAndItsLockIsRefusedForTheChangeLog",
			except(beside, "write", "approved", "approved.lock", "approved.new-left"), store, coversLog},
		{"WriteGrantOnAStagingDirectoryIsRefused", pathGrant(staging, "write"), store,
			"tenter: the grant g lies inside a staging directory of the approval store " + store +
				" with write or socket, so the program could rewrite an approval"},
		{"WriteGrantOverALinkOnTheStoresPathIsRefused", pathGrant(work, "write"), throughALink, passesLink},
		{"SocketGrantOverALinkOnTheStoresPathIsRefused", pathGrant(work, "socket"), throughALink, passesLink},
		{"WriteGrantOnASiblingIsAccepted", pathGrant(other, "write"), store, ""},
		{"WriteGrantOverTheTargetOfADanglingLinkOnTheStoresPathIsRefused", pathGrant(other, "write"), throughDangling,
			fmt.Sprintf(covers, throughDangling)},
		{"StoreBelowAFileIsAccepted", pathGrant(other, "write"), belowAFile, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": tt.grant}, grants.GrantPlaces{Home: home})
			if err != nil {
				t.Fatal(err)
			}
			if got := errorText(grants.CheckApprovalStore(resolved, tt.store)); got != tt.wantErr {
				t.Errorf("CheckApprovalStore() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

func TestCheckStandingDirectoriesRefusesAWriteOrSocketGrantThatNoReadOnlyMountKeepsOff(t *testing.T) {
	t.Parallel()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hub := filepath.Join(home, "hub")
	standing := filepath.Join(hub, "_tenter")
	inside, other := filepath.Join(standing, "inside"), filepath.Join(home, "other")
	for _, made := range []string{inside, other} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gone := filepath.Join(hub, "gone")
	const wayForward = "so the program could change what a later start accepts unasked; " +
		"way forward: keep it read-only with a read_only entry at or above it, which a start with namespaces mounts, " +
		"or end its standing approval with tenter approve --revoke-standing"
	covers := func(dir string) string {
		return "tenter: the grant g covers the standing config directory " + dir + " with write or socket, " + wayForward
	}
	mountAt := func(path string) []grants.ReadOnlyMount { return []grants.ReadOnlyMount{{Name: "kept", Path: path}} }
	tests := []struct {
		name    string
		grant   grants.Grant
		dir     string
		mounts  []grants.ReadOnlyMount
		wantErr string
	}{
		{"WriteGrantAboveIsRefused", pathGrant(hub, "write"), standing, nil, covers(standing)},
		{"SocketGrantOnItIsRefused", pathGrant(standing, "socket"), standing, nil, covers(standing)},
		{"WriteGrantInsideIsRefused", pathGrant(inside, "write"), standing, nil,
			"tenter: the grant g lies inside the standing config directory " + standing + " with write or socket, " +
				wayForward},
		{"WriteGrantOverADirectoryNotMadeIsRefused", pathGrant(hub, "write"), gone, nil, covers(gone)},
		{"ReadOnlyMountAtItKeepsItOff", pathGrant(hub, "write"), standing, mountAt(standing), ""},
		{"ReadOnlyMountAboveItKeepsItOff", pathGrant(home, "write"), standing, mountAt(hub), ""},
		{"ReadOnlyMountInsideItLeavesItRefused", pathGrant(hub, "write"), standing, mountAt(inside), covers(standing)},
		{"ReadGrantAboveIsAccepted", pathGrant(hub, "read"), standing, nil, ""},
		{"WriteGrantOnASiblingIsAccepted", pathGrant(other, "write"), standing, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": tt.grant}, grants.GrantPlaces{Home: home})
			if err != nil {
				t.Fatal(err)
			}
			err = grants.CheckStandingDirectories(resolved, []string{tt.dir}, tt.mounts)
			if got := errorText(err); got != tt.wantErr {
				t.Errorf("CheckStandingDirectories() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

func TestCheckCgroupGrantsRefusesAnyGrantOnTheOwnCgroupAndWriteNearACgroupMount(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(base, "cgroup")
	own := filepath.Join(mount, "user.slice", "pane.scope")
	start, sibling := filepath.Join(own, "tenter-0123"), filepath.Join(base, "other")
	for _, made := range []string{start, sibling} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	linkToOwn := filepath.Join(base, "own-link")
	if err := os.Symlink(own, linkToOwn); err != nil {
		t.Fatal(err)
	}
	onOwn := "tenter: the grant g lies at or below tenter's own cgroup " + own + ", which holds the cgroup " +
		"a git_check start runs the program in, so the program could leave that cgroup; " +
		"way forward: drop the grant, or drop git_check"
	nearMount := "tenter: the grant g gives write at, above or below the cgroup v2 mount " + mount + ", " +
		"so the program of a git_check start could move itself into another cgroup; " +
		"way forward: narrow the grant, or drop git_check"
	tests := []struct {
		name    string
		grant   grants.Grant
		wantErr string
	}{
		{"ReadOnTheOwnCgroupIsRefused", pathGrant(own, "read"), onOwn},
		{"ExecBelowTheOwnCgroupOnTheStartsCgroupIsRefused", pathGrant(start, "exec"), onOwn},
		{"ReadThroughALinkToTheOwnCgroupIsRefused", pathGrant(linkToOwn, "read"), onOwn},
		{"ReadAboveTheOwnCgroupIsAccepted", pathGrant(filepath.Dir(own), "read"), ""},
		{"WriteBelowTheMountAboveTheOwnCgroupIsRefused", pathGrant(filepath.Dir(own), "write"), nearMount},
		{"WriteOnTheMountIsRefused", pathGrant(mount, "write"), nearMount},
		{"WriteAboveTheMountIsRefused", pathGrant(base, "write"), nearMount},
		{"ReadAboveTheMountIsAccepted", pathGrant(base, "read"), ""},
		{"WriteBesideTheMountIsAccepted", pathGrant(sibling, "write"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": tt.grant}, grants.GrantPlaces{})
			if err != nil {
				t.Fatal(err)
			}
			if got := errorText(grants.CheckCgroupGrants(resolved, own, []string{mount})); got != tt.wantErr {
				t.Errorf("CheckCgroupGrants() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

func TestCheckRegistrationGrantsRefusesAnyGrantOverOrInsideTheRegistrationDirectory(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(base, "run", "tenter")
	sibling := filepath.Join(base, "run", "other")
	for _, made := range []string{directory, sibling} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	registered := filepath.Join(directory, "tenter-0123.sock")
	if err := os.WriteFile(registered, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	grantLink, directoryLink := filepath.Join(base, "grant-link"), filepath.Join(base, "directory-link")
	for _, link := range []string{grantLink, directoryLink} {
		if err := os.Symlink(directory, link); err != nil {
			t.Fatal(err)
		}
	}
	unmade := filepath.Join(base, "unmade", "tenter")
	refusal := func(name, registration string) string {
		return "tenter: the grant " + name + " lies at, above or below the registration directory " + registration +
			", so the program could reach the freeze sockets of every git_check start; " +
			"way forward: drop or narrow the grant, or drop git_check"
	}
	tests := []struct {
		name      string
		grant     grants.Grant
		directory string
		wantErr   string
	}{
		{"ReadOnTheDirectoryIsRefused", pathGrant(directory, "read"), directory, refusal("g", directory)},
		{"ExecInsideTheDirectoryIsRefused", pathGrant(registered, "exec"), directory, refusal("g", directory)},
		{"WriteOnASiblingIsAccepted", pathGrant(sibling, "write"), directory, ""},
		{"ReadThroughALinkToTheDirectoryIsRefused", pathGrant(grantLink, "read"), directoryLink,
			refusal("g", directoryLink)},
		{"ReadAboveADirectoryNotYetMadeIsRefused", pathGrant(base, "read"), unmade, refusal("g", unmade)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": tt.grant}, grants.GrantPlaces{})
			if err != nil {
				t.Fatal(err)
			}
			if got := errorText(grants.CheckRegistrationGrants(resolved, tt.directory)); got != tt.wantErr {
				t.Errorf("CheckRegistrationGrants() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

func TestReachesDevptsDecidesByThePathAndTheRightsToOpenAFile(t *testing.T) {
	t.Parallel()
	link := filepath.Join(t.TempDir(), "terminals")
	if err := os.Symlink("/dev/pts", link); err != nil {
		t.Fatal(err)
	}
	// A grant's path carries every link resolved, as its resolution leaves it.
	linked, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": pathGrant(link, "read")}, grants.GrantPlaces{})
	if err != nil || len(linked) != 1 {
		t.Fatalf("ResolvePathGrants of a link to /dev/pts = %v, %v; want one grant", linked, err)
	}
	tests := []struct {
		name   string
		path   string
		access []string
		want   bool
	}{
		{"ReadOnDevptsReaches", "/dev/pts", []string{"read"}, true},
		{"ExecOnDevptsReaches", "/dev/pts", []string{"exec"}, true},
		{"WriteOnDevptsReaches", "/dev/pts", []string{"write"}, true},
		{"IoctlOnDevptsReaches", "/dev/pts", []string{"ioctl"}, true},
		{"ReadBeneathDevptsReaches", "/dev/pts/7", []string{"read"}, true},
		{"ExecBeneathDevptsReaches", "/dev/pts/7", []string{"exec"}, true},
		{"WriteBeneathDevptsReaches", "/dev/pts/7", []string{"write"}, true},
		{"IoctlBeneathDevptsReaches", "/dev/pts/7", []string{"ioctl"}, true},
		{"ReadAboveDevptsReaches", "/dev", []string{"read"}, true},
		{"ExecAboveDevptsReaches", "/", []string{"exec"}, true},
		{"WriteAboveDevptsReaches", "/dev", []string{"write"}, true},
		{"IoctlAboveDevptsReaches", "/dev", []string{"ioctl"}, true},
		{"LinkResolvingToDevptsReaches", linked[0].Path, []string{"read"}, true},
		{"ConnectAloneOnDevptsDoesNotReach", "/dev/pts", []string{"connect"}, false},
		{"SocketAloneAboveDevptsDoesNotReach", "/dev", []string{"socket"}, false},
		{"DevPtmxDoesNotReach", "/dev/ptmx", []string{"read", "write", "ioctl"}, false},
		{"DevptsMultiplexerDoesNotReach", "/dev/pts/ptmx", []string{"read", "write", "ioctl"}, false},
		{"SiblingOfDevptsDoesNotReach", "/dev/null", []string{"read", "write"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := grants.ReachesDevpts(tt.path, grants.GrantAccess(tt.access))
			if got != tt.want || err != nil {
				t.Errorf("ReachesDevpts(%q, %v) = %t, %v; want %t", tt.path, tt.access, got, err, tt.want)
			}
		})
	}
}

func TestCheckDevptsEntriesRefusesAGrantOnOneEntryUnderDevpts(t *testing.T) {
	t.Parallel()
	refusal := func(relation, path string) string {
		return "tenter: the grant g " + relation + " " + path + ", one entry under /dev/pts, " +
			"which names a pseudo-terminal by a number the host reuses; way forward: drop the grant"
	}
	stdin := filepath.Join(t.TempDir(), "stdin")
	tests := []struct {
		name string
		path string
		// resolved stands in for the grant's resolution on the machine when not nil.
		resolved []grants.PathGrant
		wantErr  string
	}{
		{"EntryNoPseudoTerminalHoldsIsRefused", "/dev/pts/99999", nil, refusal("names", "/dev/pts/99999")},
		{"PatternUnderDevptsIsRefused", "/dev/pts/*", nil, refusal("names", "/dev/pts/*")},
		{"PathResolvingBeneathDevptsIsRefused", stdin,
			[]grants.PathGrant{{Name: "g", Path: "/dev/pts/7", Named: stdin, Access: grants.GrantAccess([]string{"read"})}},
			refusal("resolves to", "/dev/pts/7")},
		{"DevptsItselfIsAccepted", "/dev/pts", nil, ""},
		{"DevptsMultiplexerIsAccepted", "/dev/pts/ptmx", nil, ""},
		{"DevPtmxIsAccepted", "/dev/ptmx", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			grantList := map[string]grants.Grant{"g": pathGrant(tt.path, "read")}
			resolved := tt.resolved
			if resolved == nil {
				var err error
				if resolved, err = grants.ResolvePathGrants(grantList, grants.GrantPlaces{}); err != nil {
					t.Fatal(err)
				}
			}
			if got := errorText(grants.CheckDevptsEntries(grantList, grants.GrantPlaces{}, resolved)); got != tt.wantErr {
				t.Errorf("CheckDevptsEntries() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

// The test sets HOME, which is process-global, so it does not run in parallel.
func TestApprovalStorePathLiesUnderThePasswordDatabasesHomeWhateverHOMESays(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}

	got, err := grants.ApprovalStorePath()

	if want := filepath.Join(account.HomeDir, ".local/state/tenter/approved"); got != want || err != nil {
		t.Errorf("ApprovalStorePath() = %q, %v; want %q", got, err, want)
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
	sub := filepath.Join(state, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	events, subEvents := filepath.Join(state, "events.jsonl"), filepath.Join(sub, "events.jsonl")
	daily, dailyLock := filepath.Join(state, "daily.json"), filepath.Join(state, "daily.json.lock")
	credential := filepath.Join(state, "credential")
	for _, file := range []string{events, subEvents, daily, dailyLock, credential} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(state, link); err != nil {
		t.Fatal(err)
	}
	// innerLink lies in state, so a write grant on state covers the directory it lies in.
	innerLink := filepath.Join(state, "inner-link")
	if err := os.Symlink(sub, innerLink); err != nil {
		t.Fatal(err)
	}
	readOnlyState := map[string]grants.ReadOnlyPath{"state": {Path: state}}
	exceptingCredential := pathGrant(state, "read")
	exceptingCredential.Except = []string{"credential"}
	tests := []struct {
		name  string
		grant grants.Grant
		file  grants.ProtectedFile
		// readOnly, when set, holds the read-only paths whose mounts the check takes.
		readOnly map[string]grants.ReadOnlyPath
		wantErr  string
	}{
		{"WriteGrantOnTheEventsFilesDirectoryIsRefused", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the events file", Path: events}, nil,
			"tenter: the grant g covers the events file " + events + " with write, so the program could rewrite it"},
		{"WriteGrantThroughALinkIsRefused", pathGrant(link, "read", "write"),
			grants.ProtectedFile{Name: "the events file", Path: events}, nil,
			"tenter: the grant g covers the events file " + events + " with write, so the program could rewrite it"},
		{"FileNamedThroughALinkIsRefused", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the events file", Path: filepath.Join(link, "events.jsonl")}, nil,
			"tenter: the grant g covers the events file " + filepath.Join(link, "events.jsonl") +
				" with write, so the program could rewrite it"},
		{"WriteGrantOnTheDailyStateFileIsRefused", pathGrant(daily, "write"),
			grants.ProtectedFile{Name: "the daily state file", Path: daily}, nil,
			"tenter: the grant g covers the daily state file " + daily + " with write, so the program could rewrite it"},
		{"SocketGrantOnTheEventsFilesDirectoryIsRefused", pathGrant(state, "socket"),
			grants.ProtectedFile{Name: "the events file", Path: events}, nil,
			"tenter: the grant g covers the events file " + events + " with the right to remove files, so the program could remove it"},
		{"ReadGrantOnTheLockFilesDirectoryIsRefused", pathGrant(state, "read"),
			grants.ProtectedFile{Name: "the daily lock file", Path: dailyLock, AnyAccess: true}, nil,
			"tenter: the grant g covers the daily lock file " + dailyLock + ", so the program could open it"},
		{"ReadGrantExceptingACredentialFileIsAccepted", exceptingCredential,
			grants.ProtectedFile{Name: "the credential file of the trusted route gh", Path: credential, AnyAccess: true}, nil, ""},
		{"ReadGrantOnTheFileAloneIsAccepted", pathGrant(events, "read"),
			grants.ProtectedFile{Name: "the events file", Path: events}, nil, ""},
		{"WriteGrantOnADirectorySharingTheNamesOpeningIsAccepted", pathGrant(sibling, "write"),
			grants.ProtectedFile{Name: "the events file", Path: events}, nil, ""},
		{"WriteGrantOverTheEventsFileIsAcceptedUnderAReadOnlyPath", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the events file", Path: events}, readOnlyState, ""},
		{"SocketGrantOverTheEventsFileIsAcceptedUnderAReadOnlyPathOnTheFile", pathGrant(state, "socket"),
			grants.ProtectedFile{Name: "the events file", Path: events},
			map[string]grants.ReadOnlyPath{"events-file": {Path: events}}, ""},
		{"WriteGrantIsRefusedUnderASkippedReadOnlyPath", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the events file", Path: events},
			map[string]grants.ReadOnlyPath{"absent": {Path: filepath.Join(state, "absent"), Missing: "skip"}},
			"tenter: the grant g covers the events file " + events + " with write, so the program could rewrite it"},
		{"WriteGrantIsRefusedWhenALinkOnTheFilesPathLiesInAWriteCoveredDirectory", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the events file", Path: filepath.Join(innerLink, "events.jsonl")},
			map[string]grants.ReadOnlyPath{"sub": {Path: sub}},
			"tenter: the grant g covers the events file " + filepath.Join(innerLink, "events.jsonl") +
				" with write, so the program could rewrite it"},
		{"ReadGrantOnTheLockFileIsRefusedUnderAReadOnlyPath", pathGrant(state, "read"),
			grants.ProtectedFile{Name: "the daily lock file", Path: dailyLock, AnyAccess: true}, readOnlyState,
			"tenter: the grant g covers the daily lock file " + dailyLock + ", so the program could open it"},
		{"ReadGrantOnACredentialFileIsRefusedUnderAReadOnlyPath", pathGrant(state, "read"),
			grants.ProtectedFile{Name: "the credential file of the trusted route gh", Path: credential, AnyAccess: true}, readOnlyState,
			"tenter: the grant g covers the credential file of the trusted route gh " + credential + ", so the program could open it"},
		{"WriteGrantOnTheDailyStateFileIsRefusedUnderAReadOnlyPath", pathGrant(state, "write"),
			grants.ProtectedFile{Name: "the daily state file", Path: daily, RenamedByTenter: true}, readOnlyState,
			"tenter: the grant g covers the daily state file " + daily + " with write, so the program could rewrite it"},
		{"SocketGrantOnTheDailyStateFileIsRefusedUnderAReadOnlyPath", pathGrant(state, "socket"),
			grants.ProtectedFile{Name: "the daily state file", Path: daily, RenamedByTenter: true}, readOnlyState,
			"tenter: the grant g covers the daily state file " + daily +
				" with the right to remove files, so the program could remove it"},
		{"SocketGrantIsRefusedWhenALinkOnTheFilesPathLiesInADirectoryItCovers", pathGrant(state, "socket"),
			grants.ProtectedFile{Name: "the events file", Path: filepath.Join(innerLink, "events.jsonl")},
			map[string]grants.ReadOnlyPath{"sub": {Path: sub}},
			"tenter: the grant g covers the events file " + filepath.Join(innerLink, "events.jsonl") +
				" with the right to remove files, so the program could remove it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			places := grants.GrantPlaces{Home: dir}
			resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": tt.grant}, places)
			if err != nil {
				t.Fatal(err)
			}
			files := []grants.ProtectedFile{tt.file}
			if tt.readOnly == nil {
				err = grants.CheckProtectedFiles(resolved, files)
			} else {
				plan, planErr := grants.ResolveReadOnlyPaths(tt.readOnly, places, resolved, nil, nil)
				if planErr != nil {
					t.Fatal(planErr)
				}
				err = grants.CheckProtectedFilesUnderReadOnlyPaths(resolved, files, plan.Mounts)
			}
			if got := errorText(err); got != tt.wantErr {
				t.Errorf("CheckProtectedFiles() = %q; want %q", got, tt.wantErr)
			}
		})
	}
}

func TestProtectedFilesListsEveryFileOfAPolicyAGrantMustNotReach(t *testing.T) {
	t.Parallel()
	policy := grants.Policy{Network: grants.NetworkPolicy{Access: "proxy", LocalTCP: "deny", Proxy: &grants.ProxyPolicy{
		Port: 3128, Events: "~/state/events.jsonl", UnixSocket: "/run/tenter/proxy.sock",
		Untrusted: grants.UntrustedPolicy{
			Mode: "log", Budgets: grants.BudgetPolicy{DailyBytes: new(int64(100))},
			Daily: &grants.DailyPolicy{Key: "agent", State: "~/state/daily.json"},
		},
		Trusted: map[string]grants.TrustedRoute{
			"gh": {Credential: grants.CredentialPolicy{Header: "Authorization", File: "~/keys/gh"}},
			"claude": {
				Credential: grants.CredentialPolicy{Header: "x-api-key", File: "/srv/keys/claude"},
				AuthorizationTokens: []grants.TokenFile{
					{File: "~/.claude/.credentials.json", Field: "claudeAiOauth.accessToken"}, {File: "/srv/keys/token"},
				},
			},
			"codex": {AuthorizationTokens: []grants.TokenFile{{File: "~/.codex/auth.json", Field: "tokens.access_token"}}},
		},
	}}}
	tests := []struct {
		name   string
		policy grants.Policy
		want   []grants.ProtectedFile
	}{
		{"WithoutAProxyNone", grants.Policy{Network: grants.NetworkPolicy{Access: "none", LocalTCP: "deny"}}, nil},
		{"AProxyAddsItsFilesWithTheLockAndCredentialFilesUnderAnyAccessAndTheTokenFilesUnderWrite", policy, []grants.ProtectedFile{
			{Name: "the events file", Path: "/home/u/state/events.jsonl"},
			{Name: "the daily state file", Path: "/home/u/state/daily.json", RenamedByTenter: true},
			{Name: "the daily lock file", Path: "/home/u/state/daily.json.lock", AnyAccess: true},
			{Name: "the unix socket's lock file", Path: "/run/tenter/proxy.sock.lock", AnyAccess: true},
			{Name: "the credential file of the trusted route claude", Path: "/srv/keys/claude", AnyAccess: true},
			{Name: "a token file of the trusted route claude", Path: "/home/u/.claude/.credentials.json"},
			{Name: "a token file of the trusted route claude", Path: "/srv/keys/token"},
			{Name: "a token file of the trusted route codex", Path: "/home/u/.codex/auth.json"},
			{Name: "the credential file of the trusted route gh", Path: "/home/u/keys/gh", AnyAccess: true},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := grants.ProtectedFiles(tt.policy, grants.GrantPlaces{Home: "/home/u"})
			if err != nil {
				t.Fatalf("ProtectedFiles() error = %v; want nil", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ProtectedFiles() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestResolveReadOnlyPathsAnswersTheMountsAndPinsOfAStart(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The grants name the home directory through homeLink, which lies outside every write grant.
	home, homeLink, outside := filepath.Join(base, "home"), filepath.Join(base, "home-link"), filepath.Join(base, "outside")
	// plain is a work directory without a .git, whose parent no write grant covers.
	proj, plain := filepath.Join(home, "proj"), filepath.Join(home, "plain")
	gitDir, keys := filepath.Join(proj, ".git"), filepath.Join(proj, "keys")
	subHooks := filepath.Join(gitDir, "modules", "sub", "hooks")
	served := filepath.Join(home, "served")
	for _, made := range []string{subHooks, keys, outside, plain, served} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(gitDir, "config")
	for _, file := range []string{config, filepath.Join(keys, "b.key"), filepath.Join(keys, "a.key")} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	links := map[string]string{
		homeLink:                          home,
		filepath.Join(proj, "inner-link"): gitDir,
		filepath.Join(outside, "link"):    config,
		filepath.Join(served, "link"):     gitDir,
	}
	for link, target := range links {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	places := grants.GrantPlaces{Home: homeLink}
	resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{
		"proj":  pathGrant("~/proj", "read", "write"),
		"plain": pathGrant("~/plain", "read", "write"),
		// served lets the program remove and bind, and write nothing.
		"served": pathGrant("~/served", "socket"),
	}, places)
	if err != nil {
		t.Fatal(err)
	}
	subModules := filepath.Join(gitDir, "modules", "sub")
	tests := []struct {
		name     string
		readOnly map[string]grants.ReadOnlyPath
		want     grants.ReadOnlyPlan
		wantErr  string
	}{
		{"PathsSharingAnAncestorThroughALinkedHomePinEachCoveredAncestorOnceOutermostFirst",
			map[string]grants.ReadOnlyPath{
				"sub-hooks": {Path: "~/proj/.git/modules/sub/hooks"},
				"config":    {Path: "~/proj/.git/config"},
			},
			grants.ReadOnlyPlan{
				Mounts: []grants.ReadOnlyMount{{Name: "config", Path: config}, {Name: "sub-hooks", Path: subHooks}},
				Pins:   []string{gitDir, filepath.Join(gitDir, "modules"), filepath.Join(gitDir, "modules", "sub")},
			}, ""},
		{"AGlobYieldsOneReadOnlyPathPerMatch",
			map[string]grants.ReadOnlyPath{"keys": {Path: "~/proj/keys/*.key"}},
			grants.ReadOnlyPlan{
				Mounts: []grants.ReadOnlyMount{
					{Name: "keys", Path: filepath.Join(keys, "a.key")}, {Name: "keys", Path: filepath.Join(keys, "b.key")},
				},
				Pins: []string{keys},
			}, ""},
		{"ALinkOutsideEveryWriteGrantResolves",
			map[string]grants.ReadOnlyPath{"linked": {Path: filepath.Join(outside, "link")}},
			grants.ReadOnlyPlan{Mounts: []grants.ReadOnlyMount{{Name: "linked", Path: config}}, Pins: []string{gitDir}}, ""},
		{"ALinkInAWriteCoveredDirectoryIsRefused",
			map[string]grants.ReadOnlyPath{"linked": {Path: "~/proj/inner-link/config"}},
			grants.ReadOnlyPlan{},
			"tenter: the read-only path linked reaches " + filepath.Join(homeLink, "proj", "inner-link", "config") +
				" through the link " + filepath.Join(proj, "inner-link") + ", which lies in a directory the grant proj covers with write or socket; " +
				"the program could replace the link and point the path elsewhere"},
		{"ALinkInASocketCoveredDirectoryIsRefused",
			map[string]grants.ReadOnlyPath{"linked": {Path: "~/served/link/config"}},
			grants.ReadOnlyPlan{},
			"tenter: the read-only path linked reaches " + filepath.Join(homeLink, "served", "link", "config") +
				" through the link " + filepath.Join(served, "link") + ", which lies in a directory the grant served covers with write or socket; " +
				"the program could replace the link and point the path elsewhere"},
		{"AMissingPathIsRefusedUnderRefuse",
			map[string]grants.ReadOnlyPath{"absent": {Path: "~/proj/absent"}},
			grants.ReadOnlyPlan{},
			"tenter: the read-only path absent names " + filepath.Join(homeLink, "proj", "absent") +
				", which matches no existing path; set missing: skip on the entry to start without it"},
		{"AMissingPathIsSkippedUnderSkipWithNoMountOrPin",
			map[string]grants.ReadOnlyPath{"absent": {Path: "~/proj/absent", Missing: "skip"}},
			grants.ReadOnlyPlan{Skipped: []grants.SkippedReadOnlyPath{{Name: "absent", Path: filepath.Join(homeLink, "proj", "absent")}}},
			""},
		{"APathBelowAFileIsSkippedUnderSkip",
			map[string]grants.ReadOnlyPath{"below": {Path: "~/proj/.git/config/x", Missing: "skip"}},
			grants.ReadOnlyPlan{Skipped: []grants.SkippedReadOnlyPath{
				{Name: "below", Path: filepath.Join(homeLink, "proj", ".git", "config", "x")},
			}},
			""},
		{"AnEmptyGlobIsRefusedUnderRefuse",
			map[string]grants.ReadOnlyPath{"pem": {Path: "~/proj/keys/*.pem", Missing: "refuse"}},
			grants.ReadOnlyPlan{},
			"tenter: the read-only path pem names " + filepath.Join(homeLink, "proj", "keys", "*.pem") +
				", which matches no existing path; set missing: skip on the entry to start without it"},
		{"AnEmptyGlobIsSkippedUnderSkip",
			map[string]grants.ReadOnlyPath{"pem": {Path: "~/proj/keys/*.pem", Missing: "skip"}},
			grants.ReadOnlyPlan{Skipped: []grants.SkippedReadOnlyPath{{Name: "pem", Path: filepath.Join(homeLink, "proj", "keys", "*.pem")}}},
			""},
		{"AMissingPathUnderForbidYieldsItsWatchedElementAndPinsItsAncestorAndTheCoveredDirectoriesAbove",
			map[string]grants.ReadOnlyPath{"sub-commondir": {Path: "~/proj/.git/modules/sub/commondir", Missing: "forbid"}},
			grants.ReadOnlyPlan{
				Pins: []string{gitDir, filepath.Join(gitDir, "modules"), subModules},
				Forbidden: []grants.ForbiddenPath{
					{Element: filepath.Join(subModules, "commondir"), Names: []string{"sub-commondir"}, Watched: true},
				},
			}, ""},
		{"EntriesSharingAMissingElementYieldItOnce",
			map[string]grants.ReadOnlyPath{
				"worktrees":    {Path: "~/proj/.git/worktrees", Missing: "forbid"},
				"wt-commondir": {Path: "~/proj/.git/worktrees/a/commondir", Missing: "forbid"},
			},
			grants.ReadOnlyPlan{
				Pins: []string{gitDir},
				Forbidden: []grants.ForbiddenPath{
					{Element: filepath.Join(gitDir, "worktrees"), Names: []string{"worktrees", "wt-commondir"}, Watched: true},
				},
			}, ""},
		{"AMissingGitInAWorkDirectoryPinsAndWatchesTheWorkDirectoryWhateverItsParent",
			map[string]grants.ReadOnlyPath{"git-file": {Path: "~/plain/.git", Missing: "forbid", Type: "file"}},
			grants.ReadOnlyPlan{
				Pins:      []string{plain},
				Forbidden: []grants.ForbiddenPath{{Element: filepath.Join(plain, ".git"), Names: []string{"git-file"}, Watched: true}},
			}, ""},
		{"AMissingPathBelowAFileUnderForbidPinsTheFileAndIsNotWatched",
			map[string]grants.ReadOnlyPath{"below": {Path: "~/proj/.git/config/x", Missing: "forbid"}},
			grants.ReadOnlyPlan{
				Pins:      []string{gitDir, config},
				Forbidden: []grants.ForbiddenPath{{Element: filepath.Join(config, "x"), Names: []string{"below"}}},
			}, ""},
		{"AMissingPathOutsideEveryWriteGrantUnderForbidIsNotWatched",
			map[string]grants.ReadOnlyPath{"absent": {Path: filepath.Join(outside, "absent"), Missing: "forbid"}},
			grants.ReadOnlyPlan{
				Pins:      []string{outside},
				Forbidden: []grants.ForbiddenPath{{Element: filepath.Join(outside, "absent"), Names: []string{"absent"}}},
			}, ""},
		{"AMissingPathThroughALinkInAWriteCoveredDirectoryIsRefusedUnderForbid",
			map[string]grants.ReadOnlyPath{"linked": {Path: "~/proj/inner-link/commondir", Missing: "forbid"}},
			grants.ReadOnlyPlan{},
			"tenter: the read-only path linked reaches " + filepath.Join(homeLink, "proj", "inner-link", "commondir") +
				" through the link " + filepath.Join(proj, "inner-link") + ", which lies in a directory the grant proj covers with write or socket; " +
				"the program could replace the link and point the path elsewhere"},
		{"ATypeFileEntryOnADirectoryIsSkippedWithNoLine",
			map[string]grants.ReadOnlyPath{"git-file": {Path: "~/proj/.git", Missing: "forbid", Type: "file"}},
			grants.ReadOnlyPlan{SkippedByType: []grants.SkippedReadOnlyPath{{Name: "git-file", Path: gitDir}}}, ""},
		{"ATypeFileEntryOnARegularFileIsMounted",
			map[string]grants.ReadOnlyPath{"config": {Path: "~/proj/.git/config", Missing: "forbid", Type: "file"}},
			grants.ReadOnlyPlan{Mounts: []grants.ReadOnlyMount{{Name: "config", Path: config}}, Pins: []string{gitDir}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := grants.ResolveReadOnlyPaths(tt.readOnly, places, resolved, nil, nil)
			if errorText(err) != tt.wantErr {
				t.Fatalf("ResolveReadOnlyPaths() error = %q; want %q", errorText(err), tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ResolveReadOnlyPaths() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestResolveGitCheckTreesAnswersEachDirectoryResolvedOrRefusesNamingTheEntry(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work, outside := filepath.Join(base, "work"), filepath.Join(base, "outside")
	tree := filepath.Join(work, "tree")
	for _, made := range []string{tree, outside} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(work, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// inner lies in the write-covered work directory, and outsideLink in a directory no write grant covers.
	inner, outsideLink := filepath.Join(work, "inner"), filepath.Join(outside, "link")
	for link, target := range map[string]string{inner: tree, outsideLink: tree} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	places := grants.GrantPlaces{Home: "/home/u", Placeholders: map[string]string{"workdir": work}}
	resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"work": pathGrant(work, "read", "write")}, places)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		entries map[string]grants.GitCheckEntry
		want    []grants.GitCheckTree
		wantErr string
	}{
		{"APlaceholderPathAndALinkOutsideEveryWriteGrantResolveInNameOrder",
			map[string]grants.GitCheckEntry{"workdir": {Path: "${workdir}"}, "linked": {Path: outsideLink}},
			[]grants.GitCheckTree{{Name: "linked", Path: tree}, {Name: "workdir", Path: work}}, ""},
		{"AMissingPathIsRefused",
			map[string]grants.GitCheckEntry{"absent": {Path: "${workdir}/absent"}}, nil,
			"tenter: the git_check entry absent names " + filepath.Join(work, "absent") +
				", which does not exist; a git_check entry names an existing directory"},
		{"AFileIsRefused",
			map[string]grants.GitCheckEntry{"file": {Path: file}}, nil,
			"tenter: the git_check entry file names " + file + ", which is no directory"},
		{"ALinkInAWriteCoveredDirectoryIsRefused",
			map[string]grants.GitCheckEntry{"inner": {Path: inner}}, nil,
			"tenter: the git_check entry inner reaches " + inner + " through the link " + inner +
				", which lies in a directory the grant work covers with write; " +
				"the program could replace the link and point the check at another tree"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := grants.ResolveGitCheckTrees(tt.entries, places, resolved)
			if errorText(err) != tt.wantErr {
				t.Fatalf("ResolveGitCheckTrees() error = %q; want %q", errorText(err), tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ResolveGitCheckTrees() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestReadCredentialAnswersTheFileTrimmedOfItsFinalNewline(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		want    string
		// wantErr is the refusal, with {file} standing for the file's path; empty for a credential read.
		wantErr string
	}{
		{"FinalNewlineIsTrimmed", "Bearer token\n", "Bearer token", ""},
		{"NoFinalNewlineIsKept", "Bearer token", "Bearer token", ""},
		{"EmptyFileIsRefused", "", "", "tenter: the credential file {file} holds no credential"},
		{"NewlineAloneIsRefused", "\n", "", "tenter: the credential file {file} holds no credential"},
		{"SecondLineIsRefused", "token\nmore\n", "", "tenter: the credential file {file} holds a line break inside its credential"},
		{"CarriageReturnIsRefused", "token\r\n", "", "tenter: the credential file {file} holds a line break inside its credential"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := grants.ReadCredential(path)
			if wantErr := strings.ReplaceAll(tt.wantErr, "{file}", path); got != tt.want || errorText(err) != wantErr {
				t.Errorf("ReadCredential() = %q, %q; want %q, %q", got, errorText(err), tt.want, wantErr)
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

func TestGrantAccessOfSocketIsMakingASocketAndRemovingAFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		names []string
		want  uint64
	}{
		{[]string{"socket"}, makeSock | removeFile},
		{[]string{"socket", "connect"}, makeSock | removeFile | resolveUnix},
	}
	for _, tt := range tests {
		if got := grants.GrantAccess(tt.names); got != tt.want {
			t.Errorf("GrantAccess(%q) = %#x; want %#x", tt.names, got, tt.want)
		}
	}
}

func TestExpandGrantPathExpandsTheHomeDirectoryAndAnOpeningPlaceholder(t *testing.T) {
	t.Parallel()
	places := grants.GrantPlaces{Home: "/home/u", Placeholders: map[string]string{"repo": "/work/repo"}}
	tests := []struct {
		path    string
		want    string
		wantErr bool
	}{
		{"/dev/tty", "/dev/tty", false},
		{"~/.ssh/config", "/home/u/.ssh/config", false},
		{"~", "/home/u", false},
		{"${repo}", "/work/repo", false},
		{"${repo}/src/", "/work/repo/src", false},
		{"${other}/x", "", true},
		{"/srv/${repo}", "", true},
		{"${repo}x", "", true},
		{"${repo}/..", "", true},
		{"${Repo}", "", true},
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

func TestResolvePathGrantsRefusesALinkAGrantLetsTheProgramRemove(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work, outside := filepath.Join(base, "work"), filepath.Join(base, "outside")
	for _, made := range []string{filepath.Join(work, "keys"), filepath.Join(outside, "lib")} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	canary := filepath.Join(outside, "canary")
	if err := os.WriteFile(canary, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dirLink, fileLink := filepath.Join(work, "dir-link"), filepath.Join(work, "file-link")
	match, alias := filepath.Join(work, "keys", "planted.pem"), filepath.Join(base, "alias")
	dangling := filepath.Join(work, "dangling")
	links := map[string]string{
		dirLink: outside, fileLink: canary, match: canary, alias: outside, dangling: filepath.Join(base, "nothing"),
	}
	for link, target := range links {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	refusal := func(named, link, covering string) string {
		return "tenter: the grant g reaches " + named + " through the link " + link +
			", which lies in a directory the grant " + covering + " covers with write or socket; " +
			"the program could replace the link and point the grant elsewhere"
	}
	excepting := pathGrant(dirLink, "read")
	excepting.Except = []string{"absent"}
	writes := pathGrant(work, "write")
	tests := []struct {
		name string
		// grant is the grant g, beside the grant around it.
		grant, around grants.Grant
		// wantPaths are the paths the grant g resolves to when the list is accepted.
		wantPaths []string
		wantErr   string
	}{
		{"ADirectory", pathGrant(dirLink, "read"), writes, nil, refusal(dirLink, dirLink, "around")},
		{"AFile", pathGrant(fileLink, "read"), writes, nil, refusal(fileLink, fileLink, "around")},
		{"APatternMatch", pathGrant(filepath.Join(work, "keys", "*.pem"), "read"), writes, nil,
			refusal(match, match, "around")},
		{"AParentOfTheGrant", pathGrant(filepath.Join(dirLink, "lib"), "read"), writes, nil,
			refusal(filepath.Join(dirLink, "lib"), dirLink, "around")},
		{"AnExceptDirectory", excepting, writes, nil, refusal(dirLink, dirLink, "around")},
		{"APlaceholderValue", pathGrant("${link}", "read"), writes, nil, refusal(dirLink, dirLink, "around")},
		{"ALinkOutsideEveryWriteGrant", pathGrant(alias, "read"), writes, []string{outside}, ""},
		{"ALinkUnderASocketGrantAlone", pathGrant(dirLink, "read"), pathGrant(work, "socket"), nil,
			refusal(dirLink, dirLink, "around")},
		{"ADanglingLinkGrantsNothing", pathGrant(dangling, "read"), writes, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolved, err := grants.ResolvePathGrants(map[string]grants.Grant{"g": tt.grant, "around": tt.around},
				grants.GrantPlaces{Placeholders: map[string]string{"link": dirLink}})
			if got := errorText(err); got != tt.wantErr {
				t.Fatalf("ResolvePathGrants() error = %q; want %q", got, tt.wantErr)
			}
			var paths []string
			for _, grant := range resolved {
				if grant.Name == "g" {
					paths = append(paths, grant.Path)
				}
			}
			if diff := cmp.Diff(tt.wantPaths, paths); diff != "" {
				t.Errorf("the paths of the grant g mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRulesFromPathGrantsOfAResolvedList(t *testing.T) {
	t.Parallel()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ssh, data, state := filepath.Join(home, ".ssh"), filepath.Join(home, "data"), filepath.Join(home, "state")
	for _, dir := range []string{ssh, data, state, filepath.Join(state, "sub")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{
		filepath.Join(ssh, "b.pub"), filepath.Join(ssh, "a.pub"), filepath.Join(ssh, "config"),
		filepath.Join(state, "a"), filepath.Join(state, "secret"),
	} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(data, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(state, "a"), filepath.Join(state, "link")); err != nil {
		t.Fatal(err)
	}
	// A second name of the excepted file is left out with it.
	if err := os.Link(filepath.Join(state, "secret"), filepath.Join(state, "second-name")); err != nil {
		t.Fatal(err)
	}
	stateExcept := pathGrant("~/state", "read")
	stateExcept.Except = []string{"secret", "absent"}
	grantList := map[string]grants.Grant{
		"keys":         pathGrant("~/.ssh/*.pub", "read"),
		"linked":       pathGrant("~/link", "write"),
		"missing":      pathGrant("~/absent", "read"),
		"config":       pathGrant("~/.ssh/config", "write"),
		"socket-file":  pathGrant("~/.ssh/config", "socket"),
		"state-except": stateExcept,
	}

	resolved, err := grants.ResolvePathGrants(grantList, grants.GrantPlaces{Home: home})
	if err != nil {
		t.Fatalf("ResolvePathGrants() error = %v; want nil", err)
	}
	got := grants.RulesFromPathGrants(resolved)

	// write grants every ABI 9 right below resolve-unix but execute; on a single file only the file rights stay.
	// socket on a single file keeps no right, so it gets no rule.
	// except gives the directory listing alone.
	// Each child but the excepted one, its second name and the link gets its own rule.
	// Every rule follows no link.
	const writeOnDir uint64 = 0xfffe
	want := []landlock.Rule{
		{Path: filepath.Join(ssh, "config"), Access: writeFile | readFile | truncate | ioctlDev, Source: "config",
			NoLinks: true},
		{Path: filepath.Join(ssh, "a.pub"), Access: readFile, Source: "keys", NoLinks: true},
		{Path: filepath.Join(ssh, "b.pub"), Access: readFile, Source: "keys", NoLinks: true},
		{Path: data, Access: writeOnDir, Source: "linked", Dir: true, NoLinks: true},
		{Path: state, Access: readDir, Source: "state-except", Dir: true, NoLinks: true},
		{Path: filepath.Join(state, "a"), Access: readFile, Source: "state-except", Listed: true, NoLinks: true},
		{Path: filepath.Join(state, "sub"), Access: readFile | readDir, Source: "state-except", Dir: true, Listed: true,
			NoLinks: true},
	}
	// A listed child's identity is the machine's to give; a start that compares it is driven through tenter run.
	if diff := cmp.Diff(want, got, cmpopts.IgnoreFields(landlock.Rule{}, "Identity")); diff != "" {
		t.Errorf("RulesFromPathGrants(ResolvePathGrants()) mismatch (-want +got):\n%s", diff)
	}
}

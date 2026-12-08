// grants_test.go covers the grants file: its load and refusals, and the environment its env section keeps.
// It also covers the expansion of a grant's path and the rules a resolved list yields.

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
				"tenter: the grants file {file} sets no network.access; must be none"},
			{"ProxyAccessIsNotYetSupported", oneGrant + envSection + "network:\n  access: proxy\n  local_tcp: deny\n", "",
				"tenter: the grants file {file} sets network.access to proxy, which this tenter does not support yet; must be none"},
			{"UnknownAccess", oneGrant + envSection + "network:\n  access: open\n  local_tcp: deny\n", "",
				`tenter: the grants file {file} sets network.access to "open"; must be none`},
			{"MissingLocalTCP", oneGrant + envSection + "network:\n  access: none\n", "",
				"tenter: the grants file {file} sets no network.local_tcp; must be one of [allow deny]"},
			{"UnknownLocalTCP", oneGrant + envSection + "network:\n  access: none\n  local_tcp: some\n", "",
				`tenter: the grants file {file} sets network.local_tcp to "some"; must be one of [allow deny]`},
			{"ProxyKeyInNetwork", oneGrant + envSection + networkSection + "  proxy:\n    port: 3128\n", "",
				"tenter: the grants file {file} is not valid: "},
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

// grants_test.go covers the grant list: a grants file's load and refusals.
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

func TestLoadGrants(t *testing.T) {
	t.Parallel()

	t.Run("AGrantsFileLoadsItsOwnGrantsAlone", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "grants:\n"+
			"  extra:\n    kind: path\n    path: /srv/extra\n    access: [read, connect]\n"+
			"  ssh-config:\n    kind: path\n    path: ~/.ssh/config.d\n    access: [write]\n")
		got, err := grants.LoadGrants(path)
		if err != nil {
			t.Fatalf("LoadGrants() error = %v; want nil", err)
		}
		want := map[string]grants.Grant{
			"extra":      pathGrant("/srv/extra", "read", "connect"),
			"ssh-config": pathGrant("~/.ssh/config.d", "write"),
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("LoadGrants() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("APatternWithAStarInACharacterClassLoads", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "grants:\n  keys:\n    kind: path\n    path: '/srv/id*[*[]'\n    access: [read]\n")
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
		const namesTheGrant, namesTheFile, cannotRead, holdsNoGrant, noPath = "grant", "file", "read", "empty", "no path"
		tests := []struct {
			name   string
			body   string
			refuse string
		}{
			{"UnknownKind", "grants:\n  bad:\n    kind: socket\n    path: /srv/x\n    access: [read]\n", namesTheGrant},
			{"NoAccess", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n", namesTheGrant},
			{"UnknownAccess", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [own]\n", namesTheGrant},
			{"RelativePath", "grants:\n  bad:\n    kind: path\n    path: srv/x\n    access: [read]\n", namesTheGrant},
			{"AreaPlaceholder", "grants:\n  bad:\n    kind: path\n    path: '{area}/x'\n    access: [read]\n", namesTheGrant},
			{"InvalidPattern", "grants:\n  bad:\n    kind: path\n    path: '/srv/[*'\n    access: [read]\n", namesTheGrant},
			{"InvalidPatternAfterAStar", "grants:\n  bad:\n    kind: path\n    path: '/srv/id*['\n    access: [read]\n", namesTheGrant},
			{"UnknownKeyInAGrant", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n    prompt: x\n", namesTheFile},
			{"UnknownTopLevelKey", "grant:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [read]\n", namesTheFile},
			{"InvalidYAML", "grants: [\n", namesTheFile},
			{"SecondDocument", "grants:\n  ok:\n    kind: path\n    path: /srv/x\n    access: [read]\n---\ngrant: {}\n", namesTheFile},
			{"MissingFile", "", cannotRead},
			{"EmptyFile", "", holdsNoGrant},
			{"NoGrant", "grants: {}\n", holdsNoGrant},
			{"NoPath", "", noPath},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var path string
				switch tt.refuse {
				case cannotRead:
					path = filepath.Join(t.TempDir(), "absent.yaml")
				case noPath:
				default:
					path = writeGrantsFile(t, tt.body)
				}
				wantPrefix := map[string]string{
					namesTheGrant: "tenter: the grant bad in " + path + " ",
					namesTheFile:  "tenter: the grants file " + path + " is not valid: ",
					cannotRead:    "tenter: read the grants file " + path + ": ",
					holdsNoGrant:  "tenter: the grants file " + path + " holds no grant",
					noPath:        "tenter: no grants file given; ",
				}[tt.refuse]
				_, err := grants.LoadGrants(path)
				if err == nil || !strings.HasPrefix(err.Error(), wantPrefix) {
					t.Errorf("LoadGrants() error = %v; want one opening %q", err, wantPrefix)
				}
			})
		}
	})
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

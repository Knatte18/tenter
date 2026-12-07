// grants_test.go covers the grant list: the default list, and a grants file's merge and refusals.
// It also covers the expansion of a grant's path and the rules a resolved list yields.

package tenter_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter"
)

// pathGrant answers a path grant of path with the access names access.
func pathGrant(path string, access ...string) tenter.Grant {
	return tenter.Grant{Kind: tenter.GrantKindPath, Path: path, Access: access}
}

// defaultGrants answers the default grant list as tenter ships it.
func defaultGrants() map[string]tenter.Grant {
	return map[string]tenter.Grant{
		"dev-tty":         pathGrant("/dev/tty", "read", "write", "ioctl"),
		"git-config":      pathGrant("~/.gitconfig", "read"),
		"git-config-dir":  pathGrant("~/.config/git", "read"),
		"ssh-known-hosts": pathGrant("~/.ssh/known_hosts", "read"),
		"ssh-config":      pathGrant("~/.ssh/config", "read"),
		"ssh-public-keys": pathGrant("~/.ssh/*.pub", "read"),
		"system-proc":     pathGrant("/proc", "read"),
		"system-sys":      pathGrant("/sys", "read"),
		"system-dev":      pathGrant("/dev", "read"),
		"system-run":      pathGrant("/run", "read"),
		"system-usr":      pathGrant("/usr", "exec"),
		"system-bin":      pathGrant("/bin", "exec"),
		"system-lib":      pathGrant("/lib", "exec"),
		"system-lib64":    pathGrant("/lib64", "exec"),
		"system-etc":      pathGrant("/etc", "exec"),
		"system-opt":      pathGrant("/opt", "exec"),
		"dev-null":        pathGrant("/dev/null", "read", "write", "ioctl"),
		"dev-pts":         pathGrant("/dev/pts", "read", "write", "ioctl"),
		"dev-ptmx":        pathGrant("/dev/ptmx", "read", "write", "ioctl"),
	}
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

	t.Run("NoGrantsFileLoadsTheDefaultsAlone", func(t *testing.T) {
		t.Parallel()
		got, err := tenter.LoadGrants("")
		if err != nil {
			t.Fatalf("LoadGrants(\"\") error = %v; want nil", err)
		}
		if diff := cmp.Diff(defaultGrants(), got); diff != "" {
			t.Errorf("LoadGrants(\"\") mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AGrantsFileAddsByANewNameAndReplacesByADefaultsName", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "grants:\n"+
			"  extra:\n    kind: path\n    path: /srv/extra\n    access: [read, connect]\n"+
			"  ssh-config:\n    kind: path\n    path: ~/.ssh/config.d\n    access: [write]\n")
		got, err := tenter.LoadGrants(path)
		if err != nil {
			t.Fatalf("LoadGrants() error = %v; want nil", err)
		}
		want := defaultGrants()
		maps.Copy(want, map[string]tenter.Grant{
			"extra":      pathGrant("/srv/extra", "read", "connect"),
			"ssh-config": pathGrant("~/.ssh/config.d", "write"),
		})
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("LoadGrants() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("APatternWithAStarInACharacterClassLoads", func(t *testing.T) {
		t.Parallel()
		path := writeGrantsFile(t, "grants:\n  keys:\n    kind: path\n    path: '/srv/id*[*[]'\n    access: [read]\n")
		got, err := tenter.LoadGrants(path)
		if err != nil {
			t.Fatalf("LoadGrants() error = %v; want nil", err)
		}
		if want := pathGrant("/srv/id*[*[]", "read"); !cmp.Equal(want, got["keys"]) {
			t.Errorf("LoadGrants()[\"keys\"] = %+v; want %+v", got["keys"], want)
		}
	})

	t.Run("ABadGrantsFileIsRefused", func(t *testing.T) {
		t.Parallel()
		const namesTheGrant, namesTheFile, cannotRead = "grant", "file", "read"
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
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				path := filepath.Join(t.TempDir(), "absent.yaml")
				if tt.refuse != cannotRead {
					path = writeGrantsFile(t, tt.body)
				}
				wantPrefix := map[string]string{
					namesTheGrant: "tenter: the grant bad in " + path + " ",
					namesTheFile:  "tenter: the grants file " + path + " is not valid: ",
					cannotRead:    "tenter: read the grants file " + path + ": ",
				}[tt.refuse]
				_, err := tenter.LoadGrants(path)
				if err == nil || !strings.HasPrefix(err.Error(), wantPrefix) {
					t.Errorf("LoadGrants() error = %v; want one opening %q", err, wantPrefix)
				}
			})
		}
	})
}

func TestExpandGrantPathExpandsTheHomeDirectoryAlone(t *testing.T) {
	t.Parallel()
	places := tenter.GrantPlaces{Home: "/home/u"}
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
		got, err := tenter.ExpandGrantPath(tt.path, places)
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
	grants := map[string]tenter.Grant{
		"keys":    pathGrant("~/.ssh/*.pub", "read"),
		"linked":  pathGrant("~/link", "write"),
		"missing": pathGrant("~/absent", "read"),
		"config":  pathGrant("~/.ssh/config", "write"),
	}

	resolved, err := tenter.ResolvePathGrants(grants, tenter.GrantPlaces{Home: home})
	if err != nil {
		t.Fatalf("ResolvePathGrants() error = %v; want nil", err)
	}
	got := tenter.RulesFromPathGrants(resolved)

	// write grants every ABI 9 right below resolve-unix but execute; on a single file only the file rights stay.
	const writeOnDir uint64 = 0xfffe
	want := []tenter.Rule{
		{Path: filepath.Join(ssh, "config"), Access: writeFile | readFile | truncate | ioctlDev, Source: "config"},
		{Path: filepath.Join(ssh, "a.pub"), Access: readFile, Source: "keys"},
		{Path: filepath.Join(ssh, "b.pub"), Access: readFile, Source: "keys"},
		{Path: data, Access: writeOnDir, Source: "linked", Dir: true},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("RulesFromPathGrants(ResolvePathGrants()) mismatch (-want +got):\n%s", diff)
	}
}

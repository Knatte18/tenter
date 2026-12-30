// place_test.go tests the forms that a finished list and settled logins have in a file, on the examples of them.

package place_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/place"
)

func TestListAndLoginsKeepTheirForms(t *testing.T) {
	t.Parallel()
	at := place.Position{File: "/p\xff/policy.yaml", Line: 3}
	list := place.List{
		Places: []place.Place{
			{Path: "/a\xff\n *", Kind: place.Write, Decider: at},
			{Path: "/b", Kind: place.Link, Decider: at, Target: "a\xff"},
			{Path: "/c", Kind: place.PutIn, Decider: at, Content: []byte{0, 0xff}},
			{Path: "/d", Kind: place.Locked},
			{Path: "/e", Kind: place.PutIn, Decider: place.Position{File: "/p\xff/packs/a.yaml"}},
			{Path: "/f", Kind: place.Read, Decider: at},
			{Path: "/g", Kind: place.ClosedFolder, Decider: at},
			{Path: "/h", Kind: place.ClosedFile, Decider: at},
			{Path: "/i", Kind: place.EmptyFolder, Decider: at},
			{Path: "/j", Kind: place.Sockets, Decider: at},
		},
		Skipped:       []place.Skipped{{Position: at, InPolicy: true, Key: "read", Text: "/x\xff", Reason: "gone\xff"}},
		FoldersToMake: []place.Folder{{Path: "/m\xff", Decider: at}},
		Repositories: []place.Repository{
			{Folder: "/r\xff", GitFolder: "/g/worktrees/r\xff", CommonFolder: "/g", NarrowedByWrite: true},
			{GitFolder: "/s.git", CommonFolder: "/s.git"},
		},
		Warnings:       []string{"a link \xff"},
		Notes:          []string{"a worktree \xff"},
		Environment:    []place.Variable{{Name: "A", Value: "\xff"}, {Name: "EMPTY"}},
		SearchPath:     []string{"/bin\xff"},
		Programs:       []place.Program{{Name: "a\xff", Path: "/bin\xff/a\xff"}},
		StartFolder:    "/s\xff",
		ProjectFolder:  "/\xff",
		ProtectedNames: []string{"/a\xff/.git"},
		PolicyFolders:  []string{"/a\xff"},
		Caches:         []string{"/k\xff"},
		OpenedInCaches: []string{"/k\xff/l"},
		Network:        []place.Address{{Host: "nrk.no", Port: 443, Decider: at}},
		EveryAddress:   true,
		Entries: []place.Entry{
			{Host: "api.example.com", Port: 443, Decider: at, Variable: "API_URL", LocalPort: 28129,
				Allow: []place.Request{{Method: "GET", Path: "/a/*"}},
				Login: &place.Login{File: "/l\xff", Key: []string{"a", "b"}, Header: "Authorization",
					Adds: []place.AddedHeader{{Name: "X-Account", Field: []string{"c"}}}}},
			{Host: "open.example.com", Port: 8443, Decider: at, Variable: "OPEN_URL", LocalPort: 28130,
				Allow: []place.Request{{Method: "GET", Path: "/"}}},
			{Host: "trust.example.com", Port: 443, Decider: at, Trust: "SSL_CERT_FILE", Allow: []place.Request{{Method: "GET", Path: "/"}},
				Login: &place.Login{File: "/l", Key: []string{"a"}, Header: "Authorization", Expires: []string{"d", "e"},
					Renew: []string{"a\xff", "b"}, RenewEnvironment: []place.Variable{{Name: "A", Value: "\xff"}}}},
		},
		Logins: place.WrittenLogins{{File: "/p\xff/policy.yaml", Address: "api.example.com:443", Rules: []string{"key: a.b"},
			Environment: []string{"A=\xff"}}},
		FalseKey:    "FALSE",
		Home:        "/h\xff",
		OutsidePath: "/bin\xff:",
		Widest:      []place.Place{{Path: "/w\xff", Kind: place.Write, Decider: at}},
	}
	checkReading(t, "finished-list", list, place.Decode)
	checkReading(t, "settled-logins", list.Logins, place.DecodeLogins)
	agreed := compactExample(t, "finished-list")
	if got, err := list.Encode(); err != nil || string(got) != agreed {
		t.Errorf("the finished list is written as %s, %v; want %s", got, err, agreed)
	}
}

// compactExample returns the example called name without the space between its values.
func compactExample(t *testing.T, name string) string {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, readExample(t, name+".json")); err != nil {
		t.Fatal(err)
	}
	return compact.String()
}

// checkReading checks that decode reads want from the example called name.
// It also checks that the example is refused when anything in it breaks the form, and that the one of v1.1.0 is.
// want must hold the login that the example has.
func checkReading[T any](t *testing.T, name string, want T, decode func([]byte) (T, error)) {
	t.Helper()
	example, agreed := readExample(t, name+".json"), compactExample(t, name)
	if got, err := decode(example); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%s is read as %+v, %v; want %+v", name, got, err, want)
	}
	if _, err := decode(example[:len(example)-2]); err == nil {
		t.Errorf("%s is read when it is cut off", name)
	}
	if _, err := decode(readOldExample(t, name)); err == nil {
		t.Errorf("%s is read in the form of v1.1.0", name)
	}
	for _, wrong := range []struct{ fault, part, instead string }{
		{"another version", `{"version":`, `{"version":9`},
		{"an unknown field", `{"version":`, `{"new":1,"version":`},
		{"an unknown field further in", `"logins":[{`, `"logins":[{"new":1,`},
		{"a missing field further in", `,"environment":["QT3/"]}`, `}`},
		{"a field that is there twice", `"logins":[{`, `"logins":[],"logins":[{`},
		{"null for a list", `"rules":["a2V5OiBhLmI="]`, `"rules":null`},
		{"text that is not in base64", `"environment":["QT3/"]`, `"environment":["A=x"]`},
	} {
		changed := strings.Replace(agreed, wrong.part, wrong.instead, 1)
		if changed == agreed {
			t.Errorf("%s has no %s", name, wrong.part)
		}
		if _, err := decode([]byte(changed)); err == nil {
			t.Errorf("%s is read with %s", name, wrong.fault)
		}
	}
}

// readOldExample returns the content that v1.1.0 wrote for the example called name.
func readOldExample(t *testing.T, name string) []byte {
	t.Helper()
	content, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(readExample(t, "v1.1.0/"+name+".base64"))))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// readExample returns the content of an example that the tests of several packages and languages share.
func readExample(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

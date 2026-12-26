// place_test.go tests that a finished list survives its form in a file.

package place_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/tenter/internal/place"
)

func TestListIsTheSameWhenWrittenAndReadBack(t *testing.T) {
	t.Parallel()
	at := place.Position{File: "/p\xff/policy.yaml", Line: 3}
	list := place.List{
		Places: []place.Place{
			{Path: "/a\xff\n *", Kind: place.Write, Decider: at},
			{Path: "/b", Kind: place.Link, Decider: at, Target: "a\xff"},
			{Path: "/c", Kind: place.PutIn, Decider: at, Content: []byte{0, 0xff}},
			{Path: "/d", Kind: place.Locked},
		},
		Skipped:       []place.Skipped{{Position: at, InPolicy: true, Key: "read", Text: "/x\xff", Reason: "gone\xff"}},
		FoldersToMake: []place.Folder{{Path: "/m\xff", Decider: at}},
		Repositories:  []place.Repository{{Folder: "/r\xff", GitFolder: "/g/worktrees/r\xff", CommonFolder: "/g", NarrowedByWrite: true}},
		Warnings:      []string{"a link \xff"},
		Notes:         []string{"a worktree \xff"},
		Environment:   []place.Variable{{Name: "A", Value: "\xff"}, {Name: "EMPTY"}},
		SearchPath:    []string{"/bin\xff"},
		Programs:      []place.Program{{Name: "a\xff", Path: "/bin\xff/a\xff"}},
		StartFolder:   "/s\xff",
		ProjectFolder: "/\xff",

		ProtectedNames: []string{"/a\xff/.git"},
		PolicyFolders:  []string{"/a\xff"},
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
	content, err := list.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if read, err := place.Decode(content); err != nil || !reflect.DeepEqual(read, list) {
		t.Errorf("Decode = %+v, %v; want %+v", read, err, list)
	}
	if _, err := place.Decode(content[:len(content)-1]); err == nil {
		t.Error("Decode took a list that is cut off")
	}
}

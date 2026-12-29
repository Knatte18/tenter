// handover_test.go compares what Go writes with the files in testdata, which the tests of the Rust program read too.

package handover_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
)

func TestListIsWrittenInTheAgreedForm(t *testing.T) {
	t.Parallel()
	me := handover.User{Name: "me", Number: 1000, Group: 1001, Home: "/home/me"}
	tests := []struct {
		file string
		list handover.List
	}{
		{"program.json", handover.List{
			Kind: handover.Tent,
			Finished: place.List{
				Places: []place.Place{
					{Path: "/p", Kind: place.Write, Decider: place.Position{File: "/policy.yaml", Line: 3}},
					{Path: "/p-old", Kind: place.Read},
					{Path: "/p-old/c", Kind: place.ClosedFolder},
					{Path: "/p-old/d", Kind: place.ClosedFile},
					{Path: "/p-old/e", Kind: place.Locked},
					{Path: "/p-old/f", Kind: place.EmptyFolder},
					{Path: "/p-old/g", Kind: place.Sockets},
					{Path: "/p/a\xff\n", Kind: place.Link, Target: "a\xff"},
					{Path: "/p/b", Kind: place.PutIn, Content: []byte("put in\n")},
					{Path: "/p/c", Kind: place.PutIn},
				},
				Environment: []place.Variable{{Name: "EDITOR", Value: "vi\xff"}, {Name: "EMPTY"}},
				SearchPath:  []string{"/usr/bin"},
				StartFolder: "/p",
			},
			Bwrap:            "/usr/bin/bwrap",
			User:             me,
			Explanation:      "You are in a tent.\n",
			Certificates:     []byte("a certificate\n"),
			Git:              "/usr/bin/git",
			GitSettings:      "[user]\n",
			Program:          &handover.Program{Name: "a.sh", Path: "/p/a.sh", Arguments: []string{"-x", ""}},
			SocketFolder:     "/run/user/1000/tenter/s",
			Relays:           []handover.Relay{{Port: 28128, Socket: "proxy"}},
			OutcomeFile:      "/run/o",
			FirstProcessFile: "/run/p",
			AtEnd:            &handover.Command{Path: "/home/me/.local/bin/tenter", Arguments: []string{"end"}},
		}},
		{"command.json", handover.List{
			Kind:     handover.RoomForTheCommand,
			Finished: place.List{Places: []place.Place{{Path: "/p", Kind: place.Write}}, StartFolder: "/p"},
			Bwrap:    "/usr/bin/bwrap",
			User:     me,
			Program:  &handover.Program{Name: "git", Path: "/usr/bin/git", Arguments: []string{"commit"}},
		}},
		{"orders.json", handover.List{
			Kind:     handover.RoomForQuestions,
			Finished: place.List{StartFolder: "/"},
			Bwrap:    "/usr/bin/bwrap",
			User:     me,
			Orders:   new(uint32(3)),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			t.Parallel()
			agreed, err := os.ReadFile(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			var want bytes.Buffer
			if err := json.Compact(&want, agreed); err != nil {
				t.Fatal(err)
			}
			if got, err := tt.list.Encode(); err != nil || string(got) != want.String() {
				t.Errorf("Encode = %s, %v; want %s", got, err, want.String())
			}
		})
	}
}

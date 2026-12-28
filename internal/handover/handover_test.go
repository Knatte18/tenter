// handover_test.go compares what Go writes with the files in testdata, which the tests of the Rust program read too.

package handover_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/tenter/internal/filter"
	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
)

func TestTentsOfTheRustTestsHaveTheRealFilters(t *testing.T) {
	t.Parallel()
	for file, made := range map[string][]byte{
		"filter.base64":       filter.Bytes(),
		"order-filter.base64": filter.BytesWithoutProcesses(),
	} {
		kept, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		if want := base64.StdEncoding.EncodeToString(made) + "\n"; string(kept) != want {
			t.Errorf("%s is not the filter that Go makes; write this in it:\n%s", file, want)
		}
	}
}

func TestListIsWrittenInTheAgreedForm(t *testing.T) {
	t.Parallel()
	tests := []struct {
		file string
		list handover.List
	}{
		{"program.json", handover.List{
			Bwrap:  "/usr/bin/bwrap",
			Filter: []byte{1, 2, 0xff},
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
			Home:             "/home/me",
			Files:            []handover.File{{Path: "/etc/tenter", Content: []byte("You are in a tent.\n")}},
			Environment:      []place.Variable{{Name: "EDITOR", Value: "vi\xff"}, {Name: "EMPTY"}},
			SearchPath:       []string{"/usr/bin"},
			StartFolder:      "/p",
			Program:          &handover.Program{Name: "a.sh", Path: "/p/a.sh", Arguments: []string{"-x", ""}},
			SocketFolder:     "/run/user/1000/tenter/s",
			Relays:           []handover.Relay{{Port: 28128, Socket: "proxy"}},
			OutcomeFile:      "/run/o",
			FirstProcessFile: "/run/p",
			AtEnd:            &handover.Command{Path: "/home/me/.local/bin/tenter", Arguments: []string{"end"}},
			Git:              "/usr/bin/git",
			ReplacesFirst:    true,
		}},
		{"orders.json", handover.List{
			Bwrap:       "/usr/bin/bwrap",
			Filter:      []byte{1, 2, 0xff},
			Home:        "/home/me",
			StartFolder: "/p",
			IsReadOnly:  true,
			Orders:      &handover.Orders{Socket: 3, Filter: []byte{3}},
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

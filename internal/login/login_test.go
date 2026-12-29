// login_test.go tests which login files can be read, and which texts and ends of keys in them can be used.
// It also tests how the Rust program is asked to renew one.

package login_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/tenter/internal/login"
)

// readExample reads the example called name, which the tests of the Rust program read too, into into.
func readExample(t *testing.T, name string, into any) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "examples", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, into); err != nil {
		t.Fatal(err)
	}
}

// realFolder returns a new folder with no link in its path.
func realFolder(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

// fileState is what lies at the path of a login file.
type fileState struct {
	// Kind is file, link, pipe or gone.
	Kind    string `json:"kind"`
	Content string `json:"content"`
	// Size is what the content is filled up to with spaces.
	Size int `json:"size"`
}

// put makes the file at path as the state says.
func (state fileState) put(path string) error {
	content := []byte(state.Content + strings.Repeat(" ", max(0, state.Size-len(state.Content))))
	switch state.Kind {
	case "file":
		return os.WriteFile(path, content, 0o600)
	case "link":
		return errors.Join(os.WriteFile(path+".real", content, 0o600), os.Symlink(path+".real", path))
	case "pipe":
		return syscall.Mkfifo(path, 0o600)
	case "gone":
		return os.RemoveAll(path)
	}
	return fmt.Errorf("there is no kind %q", state.Kind)
}

func TestOnlyWholeOrdinaryFilesAreRead(t *testing.T) {
	t.Parallel()
	var example struct {
		Cases []struct {
			Name  string    `json:"name"`
			First fileState `json:"first"`
			// Later is what the file becomes while it is being read, and nil when it stays.
			Later *fileState `json:"later"`
			Found string     `json:"found"`
		} `json:"cases"`
	}
	readExample(t, "login-files", &example)
	// Each is a part of the error.
	reasons := map[string]string{"whole": "", "missing": "missing", "not whole": "whole JSON", "too large": "1 MiB",
		"not ordinary": "ordinary", "link": "symbolic links"}
	for _, tt := range example.Cases {
		t.Run(tt.Name, func(t *testing.T) {
			t.Parallel()
			reason, isKnown := reasons[tt.Found]
			if !isKnown {
				t.Fatalf("there is no outcome %q", tt.Found)
			}
			file := filepath.Join(realFolder(t), "login.json")
			if err := tt.First.put(file); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				const change = 500 * time.Millisecond
				// The reading waits this long, but for the last pause between two tries.
				var wait time.Duration
				if tt.Later != nil {
					wait = change
					go func() {
						time.Sleep(change)
						if err := tt.Later.put(file); err != nil {
							t.Error(err)
						}
					}()
				} else if tt.Found == "not whole" {
					wait = time.Second
				}
				begun := time.Now()
				read, err := login.Read(t.Context(), file)
				if took := time.Since(begun); took < wait || took > wait+100*time.Millisecond {
					t.Errorf("Read waited %v; want about %v", took, wait)
				}
				if reason != "" {
					if err == nil || !strings.Contains(err.Error(), reason) {
						t.Errorf("error = %v; want it to name %q", err, reason)
					}
					if errors.Is(err, login.ErrMissing) != (tt.Found == "missing") {
						t.Errorf("error = %v; want ErrMissing only for a missing file", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if key, isUsable := read.Key([]string{"token"}); key != "real" || !isUsable {
					t.Errorf("Key = %q, %v; want real", key, isUsable)
				}
			})
		})
	}
}

// readContent returns what a login file with the content given holds.
func readContent(t *testing.T, content string) login.File {
	t.Helper()
	file := filepath.Join(realFolder(t), "login.json")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := login.Read(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	return read
}

func TestOnlyUsableTextsAndEndsAreTakenFromAFile(t *testing.T) {
	t.Parallel()
	read := readContent(t, `{"a": {"b": {"c": "deep~!"}}, "spaced": "two words", "line": "a\r\nX: b", "letter": "blåbær", `+
		`"delete": "a\u007f", "empty": "", "number": 7, "list": ["x"]}`)
	for _, tt := range []struct {
		field         string
		isKey, isText bool
	}{
		{"a.b.c", true, true}, {"spaced", false, true},
		{"line", false, false}, {"letter", false, false}, {"delete", false, false}, {"empty", false, false},
		{"number", false, false}, {"list", false, false}, {"a.b", false, false}, {"a.b.c.d", false, false}, {"gone", false, false},
	} {
		field := strings.Split(tt.field, ".")
		if _, isKey := read.Key(field); isKey != tt.isKey {
			t.Errorf("Key(%s) is usable: %v; want %v", tt.field, isKey, tt.isKey)
		}
		if _, isText := read.Text(field); isText != tt.isText {
			t.Errorf("Text(%s) is usable: %v; want %v", tt.field, isText, tt.isText)
		}
	}

	var example struct {
		File json.RawMessage `json:"file"`
		// Ends holds the seconds since 1970 of each field with an end. A point leads one level down.
		Ends       map[string]string `json:"ends"`
		WithoutEnd []string          `json:"without_end"`
	}
	readExample(t, "ends-of-keys", &example)
	read = readContent(t, string(example.File))
	if len(example.Ends) == 0 || len(example.WithoutEnd) == 0 {
		t.Fatal("the example holds no ends, or no fields without one")
	}
	for field, want := range example.Ends {
		end, isKnown := read.End(strings.Split(field, "."))
		if got := fmt.Sprintf("%d.%09d", end.Unix(), end.Nanosecond()); !isKnown || got != want {
			t.Errorf("End(%s) = %s, %v; want %s", field, got, isKnown, want)
		}
	}
	for _, field := range example.WithoutEnd {
		if end, isKnown := read.End(strings.Split(field, ".")); isKnown {
			t.Errorf("End(%s) = %v; want none", field, end)
		}
	}
}

func TestARenewalIsAskedForAndAnsweredInTheAgreedForm(t *testing.T) {
	t.Parallel()
	var example struct {
		Arguments []string                   `json:"arguments"`
		Answers   map[string]json.RawMessage `json:"answers"`
	}
	readExample(t, "renewal-of-a-login", &example)
	file := example.Arguments[2]
	notRenewed := "the login file " + file + " is not renewed: "
	folder := realFolder(t)
	for name, tt := range map[string]struct{ script, want string }{
		"renewed":       {"echo '" + string(example.Answers["renewed"]) + "'", ""},
		"missing":       {"echo '" + string(example.Answers["missing"]) + "'", notRenewed + "the login file is missing"},
		"unknown field": {`echo '{"fault":null,"new":1}'`, notRenewed + "the process that renews it gave an answer that cannot be read: "},
		"refused":       {"echo 'tenter: error: no such word' >&2; exit 125", notRenewed + "no such word"},
		"killed":        {"echo secret >&2; kill -9 $$", notRenewed + "the process that renews it ended without a reason: signal: killed"},
	} {
		// The stand-in is a script, which its shell reads through the number that it was handed over with.
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + folder + "/arguments'\n" + tt.script + "\n"
		path := filepath.Join(folder, "program")
		if err := errors.Join(os.WriteFile(path+".new", []byte(script), 0o700), os.Rename(path+".new", path)); err != nil {
			t.Fatal(err)
		}
		program, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		// The open file is what counts, also when the path leads nowhere.
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		said := login.Job{Program: program, CampFolder: example.Arguments[1], File: file, Expires: example.Arguments[3:]}.Run()
		program.Close()
		if said != tt.want && (name != "unknown field" || !strings.HasPrefix(said, tt.want)) {
			t.Errorf("%s: Run said %q; want %q", name, said, tt.want)
		}
		got, err := os.ReadFile(folder + "/arguments")
		if err != nil {
			t.Fatal(err)
		}
		if arguments := strings.Split(strings.TrimSpace(string(got)), "\n"); !slices.Equal(arguments, example.Arguments) {
			t.Errorf("%s: the program got the arguments %q; want %q", name, arguments, example.Arguments)
		}
	}
}

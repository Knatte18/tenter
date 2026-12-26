// login_test.go tests which login files can be read, and which texts and ends of keys in them can be used.

package login_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/tenter/internal/login"
)

func TestOnlyWholeOrdinaryFilesAreRead(t *testing.T) {
	t.Parallel()
	const whole = `{"token": "real"}`
	write := func(content string) func(string) error {
		return func(file string) error { return os.WriteFile(file, []byte(content), 0o600) }
	}
	tests := []struct {
		name string
		// make makes the file, and later changes it half a second after the reading has begun. Both may be nil.
		make, later func(file string) error
		// reason is part of the error, and empty when the file is read.
		reason string
		// takes is how long the reading waits, but for the last pause between two tries.
		takes time.Duration
	}{
		{"whole", write(whole), nil, "", 0},
		{"missing", nil, nil, "missing", 0},
		{"being written", write(whole[:9]), write(whole), "", 500 * time.Millisecond},
		{"removed while it is being written", write(""), os.Remove, "missing", 500 * time.Millisecond},
		{"never whole", write(whole + "}"), nil, "whole JSON", time.Second},
		{"just small enough", write(whole + strings.Repeat(" ", 1<<20-len(whole))), nil, "", 0},
		{"too large", write(whole + strings.Repeat(" ", 1<<20)), nil, "1 MiB", 0},
		{"pipe", func(file string) error { return syscall.Mkfifo(file, 0o600) }, nil, "ordinary", 0},
		{"link", func(file string) error {
			return errors.Join(write(whole)(file+".real"), os.Symlink(file+".real", file))
		}, nil, "symbolic links", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			folder, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(folder, "login.json")
			if tt.make != nil {
				if err := tt.make(file); err != nil {
					t.Fatal(err)
				}
			}
			synctest.Test(t, func(t *testing.T) {
				if tt.later != nil {
					go func() {
						time.Sleep(500 * time.Millisecond)
						if err := tt.later(file); err != nil {
							t.Error(err)
						}
					}()
				}
				begun := time.Now()
				read, err := login.Read(t.Context(), file)
				if took := time.Since(begun); took < tt.takes || took > tt.takes+100*time.Millisecond {
					t.Errorf("Read waited %v; want about %v", took, tt.takes)
				}
				if tt.reason != "" {
					if err == nil || !strings.Contains(err.Error(), tt.reason) {
						t.Errorf("error = %v; want it to name %q", err, tt.reason)
					}
					if errors.Is(err, login.ErrMissing) != (tt.reason == "missing") {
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
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "login.json")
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

	// The payload of the first JWT is {"exp":1798189860}, and that of the second {"sub":"me"}.
	read = readContent(t, `{"seconds": 1798189860, "milliseconds": 1798189860123, "date": "2026-12-25T09:11:00Z",
		"zone": "2026-12-25T11:11:00.1234567891234+02:00", "jwt": "e30.eyJleHAiOjE3OTgxODk4NjB9.c2ln",
		"endless": "e30.eyJzdWIiOiJtZSJ9.c2ln", "parts": "a.b", "broken": "a.%.c", "local": "2026-12-25T09:11:00",
		"word": "soon", "digits": "1798189860", "none": null, "zero": 0, "negative": -1, "huge": 1e300, "yes": true}`)
	whole := time.Date(2026, 12, 25, 9, 11, 0, 0, time.UTC)
	for field, want := range map[string]time.Time{
		"seconds": whole, "milliseconds": whole.Add(123 * time.Millisecond), "date": whole,
		"zone": whole.Add(123456789), "jwt": whole,
	} {
		if end, isKnown := read.End([]string{field}); !isKnown || !end.Equal(want) {
			t.Errorf("End(%s) = %v, %v; want %v", field, end, isKnown, want)
		}
	}
	for _, field := range []string{"endless", "parts", "broken", "local", "word", "digits", "none", "zero", "negative", "huge", "yes", "gone"} {
		if end, isKnown := read.End([]string{field}); isKnown {
			t.Errorf("End(%s) = %v; want none", field, end)
		}
	}
}

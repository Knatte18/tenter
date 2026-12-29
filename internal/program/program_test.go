// program_test.go tests how the camp daemon is started and asked, with a stand-in for the daemon.
// It also tests which files in .tenter are opened. The tests of the daemon read the same examples.

package program_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/program"
)

// readExample reads the example called name into into.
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

// mustBeSameJSON fails the test unless got and want hold the same JSON value.
func mustBeSameJSON(t *testing.T, what string, got, want []byte) {
	t.Helper()
	var gotValue, wantValue any
	if err := errors.Join(json.Unmarshal(got, &gotValue), json.Unmarshal(want, &wantValue)); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("%s is %s; want %s", what, got, want)
	}
}

func TestTheDaemonIsStartedInTheAgreedForm(t *testing.T) {
	t.Parallel()
	var example struct {
		Arguments []string        `json:"arguments"`
		Variables json.RawMessage `json:"variables"`
		Answers   struct {
			Serves, Refused json.RawMessage
		} `json:"answers"`
	}
	readExample(t, "start-of-the-daemon", &example)
	var refused struct{ Reason string }
	var told struct{ Environment []string }
	if err := errors.Join(json.Unmarshal(example.Answers.Refused, &refused), json.Unmarshal(example.Variables, &told)); err != nil {
		t.Fatal(err)
	}
	var environment []string
	for _, one := range told.Environment {
		variable, err := base64.StdEncoding.DecodeString(one)
		if err != nil {
			t.Fatal(err)
		}
		environment = append(environment, string(variable))
	}
	place := program.Place{CampFolder: example.Arguments[1], Records: example.Arguments[2]}
	for name, tt := range map[string]struct{ end, want string }{
		"serves":  {"echo '" + string(example.Answers.Serves) + "' >&3", ""},
		"refused": {"echo '" + string(example.Answers.Refused) + "' >&3; exit 1", refused.Reason},
		"ended":   {"exit 7", "it ended without a reason: exit status 7"},
	} {
		folder := t.TempDir()
		file := filepath.Join(folder, "daemon")
		script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > '%[1]s/arguments'\n/bin/cat <&4 > '%[1]s/variables'\n%s\n", folder, tt.end)
		// A process that another test starts would keep the file open for writing, and the kernel then refuses to run it.
		syscall.ForkLock.RLock()
		err := os.WriteFile(file, []byte(script), 0o700)
		syscall.ForkLock.RUnlock()
		if err != nil {
			t.Fatal(err)
		}
		if err := program.Start(file, place, environment); (err != nil || tt.want != "") && (err == nil || err.Error() != tt.want) {
			t.Errorf("%s: Start gave %v; want %q", name, err, tt.want)
		}
		arguments, argumentsErr := os.ReadFile(filepath.Join(folder, "arguments"))
		variables, variablesErr := os.ReadFile(filepath.Join(folder, "variables"))
		if err := errors.Join(argumentsErr, variablesErr); err != nil {
			t.Fatal(err)
		}
		if got := strings.Split(strings.TrimSpace(string(arguments)), "\n"); !slices.Equal(got, example.Arguments) {
			t.Errorf("%s: the daemon got the arguments %q; want %q", name, got, example.Arguments)
		}
		mustBeSameJSON(t, name+": what the daemon was told", variables, example.Variables)
	}
}

func TestTheDaemonIsAskedToServeATentInTheAgreedForm(t *testing.T) {
	t.Parallel()
	var example struct {
		Request json.RawMessage `json:"request"`
		Answers struct {
			Serves, Refused json.RawMessage
		} `json:"answers"`
	}
	readExample(t, "request-to-serve-a-tent", &example)
	var asked struct{ Tent string }
	var refused struct{ Reason string }
	if err := errors.Join(json.Unmarshal(example.Request, &asked), json.Unmarshal(example.Answers.Refused, &refused)); err != nil {
		t.Fatal(err)
	}
	campFolder := t.TempDir()
	listener, err := net.Listen("unix", filepath.Join(campFolder, "socket"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	for _, tt := range []struct {
		name   string
		answer []byte
		// check reports whether AskToServe gave the right error.
		check func(error) bool
	}{
		{"serves", example.Answers.Serves, func(err error) bool { return err == nil }},
		{"refused", example.Answers.Refused, func(err error) bool {
			var notServed *program.NotServedError
			return errors.As(err, &notServed) && notServed.Reason == refused.Reason
		}},
		{"no answer", nil, func(err error) bool { return err != nil && !errors.As(err, new(*program.NotServedError)) }},
	} {
		got := make(chan json.RawMessage, 1)
		go func() {
			defer close(got)
			connection, err := listener.Accept()
			if err != nil {
				t.Error(err)
				return
			}
			defer connection.Close()
			var request json.RawMessage
			if err := json.NewDecoder(connection).Decode(&request); err != nil {
				t.Error(err)
				return
			}
			got <- request
			if _, err := connection.Write(tt.answer); err != nil {
				t.Error(err)
			}
		}()
		if err := program.AskToServe(campFolder, asked.Tent); !tt.check(err) {
			t.Errorf("%s: AskToServe gave %v", tt.name, err)
		}
		mustBeSameJSON(t, tt.name+": the request", <-got, example.Request)
	}
}

func TestOnlyOrdinaryFilesInRecordsAreOpened(t *testing.T) {
	t.Parallel()
	var example struct {
		FolderRights string `json:"folder_rights"`
		Ignored      string `json:"ignored"`
		Cases        []struct {
			Name string `json:"name"`
			// Folder and File are what lies there before: missing, ordinary, link or pipe, and for a file also folder.
			Folder   string `json:"folder"`
			File     string `json:"file"`
			IsOpened bool   `json:"is_opened"`
		} `json:"cases"`
	}
	readExample(t, "files-in-the-records", &example)
	const before, after = "before\n", "after\n"
	for _, tt := range example.Cases {
		base := t.TempDir()
		records, target := filepath.Join(base, ".tenter"), filepath.Join(base, "target")
		file := filepath.Join(records, "faults")
		inFolder := records
		var errs []error
		switch tt.Folder {
		case "missing":
		case "ordinary":
			errs = append(errs, os.Mkdir(records, 0o700))
		case "link":
			inFolder = filepath.Join(base, "real")
			errs = append(errs, os.Mkdir(inFolder, 0o700), os.Symlink(inFolder, records))
		default:
			t.Fatalf("there is no folder %q", tt.Folder)
		}
		errs = append(errs, os.WriteFile(target, []byte(before), 0o600))
		switch tt.File {
		case "missing":
		case "ordinary":
			errs = append(errs, os.WriteFile(file, []byte(before), 0o600))
		case "link":
			errs = append(errs, os.Symlink(target, file))
		case "pipe":
			errs = append(errs, syscall.Mkfifo(file, 0o600))
		case "folder":
			errs = append(errs, os.Mkdir(file, 0o700))
		default:
			t.Fatalf("there is no file %q", tt.File)
		}
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}

		opened, err := program.RecordsFolder{Path: records}.OpenToAdd("faults")
		if (err == nil) != tt.IsOpened {
			t.Errorf("%s: OpenToAdd gave %v; want it opened: %v", tt.Name, err, tt.IsOpened)
		}
		if err == nil {
			_, err = opened.WriteString(after)
			if err := errors.Join(err, opened.Close()); err != nil {
				t.Fatal(err)
			}
		}
		if tt.IsOpened {
			want := after
			if tt.File == "ordinary" {
				want = before + after
			}
			if content, err := os.ReadFile(file); err != nil || string(content) != want {
				t.Errorf("%s: the file holds %q, %v; want %q", tt.Name, content, err, want)
			}
		} else if err == nil || !strings.Contains(err.Error(), "remove it") {
			t.Errorf("%s: error = %v; want what to remove", tt.Name, err)
		}
		if content, err := os.ReadFile(target); err != nil || !bytes.Equal(content, []byte(before)) {
			t.Errorf("%s: what the link leads to holds %q, %v; want it unchanged", tt.Name, content, err)
		}
		ignored, _ := os.ReadFile(filepath.Join(inFolder, ".gitignore"))
		want := ""
		if tt.Folder == "missing" {
			want = example.Ignored
			if info, err := os.Lstat(records); err != nil || fmt.Sprintf("%o", info.Mode().Perm()) != example.FolderRights {
				t.Errorf("%s: the folder is %v, %v; want the rights %s", tt.Name, info, err, example.FolderRights)
			}
		}
		if string(ignored) != want {
			t.Errorf("%s: .gitignore holds %q; want %q", tt.Name, ignored, want)
		}
	}
}

package approval_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/approval"
)

func TestHashChangesWithAnyByteOrNameOfAnyFile(t *testing.T) {
	t.Parallel()
	const want = "d111bd52b5b0762b90ad7eee406879b07483b5f90f397270da284f6b377ff2f6"
	if got := approval.Hash(map[string][]byte{"a": []byte("x")}); got != want {
		t.Errorf("Hash(a: x) = %q; want %q", got, want)
	}

	base := approval.Hash(map[string][]byte{"a": []byte("x"), "b": []byte("yz")})
	tests := []struct {
		name  string
		files map[string][]byte
	}{
		{"OneByte", map[string][]byte{"a": []byte("x"), "b": []byte("yZ")}},
		{"OneName", map[string][]byte{"a": []byte("x"), "c": []byte("yz")}},
		{"AddedEmptyFile", map[string][]byte{"a": []byte("x"), "b": []byte("yz"), "c": nil}},
		{"RemovedFile", map[string][]byte{"a": []byte("x")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := approval.Hash(tt.files); got == base {
				t.Errorf("Hash(%q) = %q, the base set's hash", tt.files, got)
			}
		})
	}
}

// entryOf is an approval of dir holding files, with every layer enforced.
func entryOf(dir string, files map[string][]byte) approval.Entry {
	return approval.Entry{
		Dir:    dir,
		Files:  files,
		Hash:   approval.Hash(files),
		Report: reportMissing(),
		Commit: "0123abc",
		Time:   time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC),
	}
}

// reportMissing is a report that enforces every layer but the named ones.
func reportMissing(names ...string) approval.Report {
	var report approval.Report
	for _, name := range []string{
		approval.LayerLandlock, approval.LayerNamespaces, approval.LayerProc, approval.LayerTerminal,
	} {
		layer := approval.Layer{Name: name, Enforced: true}
		for _, missing := range names {
			if missing == name {
				layer = approval.Layer{Name: name, Reason: "not here"}
			}
		}
		report.Layers = append(report.Layers, layer)
	}
	return report
}

// entryDirectory is where a store keeps the approval of dir.
func entryDirectory(store, dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(store, hex.EncodeToString(sum[:]))
}

func writeEntry(t *testing.T, store string, entry approval.Entry) {
	t.Helper()
	if err := approval.Write(store, entry); err != nil {
		t.Fatalf("Write(%s) = %v", entry.Dir, err)
	}
}

func checkReads(t *testing.T, store string, want approval.Entry) {
	t.Helper()
	got, err := approval.Read(store, want.Dir)
	if err != nil {
		t.Fatalf("Read(%s) = %v", want.Dir, err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Read(%s) mismatch (-want +got):\n%s", want.Dir, diff)
	}
}

func checkNoBuildDirectoryBeside(t *testing.T, store string) {
	t.Helper()
	left, err := filepath.Glob(store + ".new-*")
	if err != nil || len(left) != 0 {
		t.Errorf("directories left beside the store = %q, %v; want none", left, err)
	}
}

func TestWriteSwapsTheEntryInWhole(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "state", "approved")
	const dir = "/work/_tenter"

	if _, err := approval.Read(store, dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Read before any Write = %v; want fs.ErrNotExist", err)
	}
	first := entryOf(dir, map[string][]byte{"grants.yaml": []byte("one"), "extra": []byte("two")})
	writeEntry(t, store, first)
	checkReads(t, store, first)
	err := filepath.WalkDir(filepath.Dir(store), func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		want := fs.FileMode(0o600)
		if item.IsDir() {
			want = 0o700
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %o; want %o", path, got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	leftover := store + ".new-left"
	if err := os.MkdirAll(filepath.Join(leftover, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leftover, "files", "grants.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// A program can change these modes with chmod, and the next write goes through all the same.
	// Each path comes before the directory that holds it.
	damaged := []string{
		filepath.Join(leftover, "files"), leftover,
		filepath.Join(entryDirectory(store, dir), "files"), entryDirectory(store, dir),
		filepath.Join(store, ".lock"), store,
	}
	for _, path := range damaged {
		if err := os.Chmod(path, 0o400); err != nil {
			t.Fatal(err)
		}
		// The cleanups run in reverse, so a failed test restores each directory before what it holds.
		t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	}
	second := entryOf(dir, map[string][]byte{"grants.yaml": []byte("changed")})
	writeEntry(t, store, second)
	checkReads(t, store, second)
	removed := filepath.Join(entryDirectory(store, dir), "files", "extra")
	if _, err := os.Lstat(removed); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lstat(%s) = %v; want fs.ErrNotExist", removed, err)
	}
	checkNoBuildDirectoryBeside(t, store)

	shared := filepath.Join(t.TempDir(), "approved")
	var entries []approval.Entry
	for i := range 8 {
		entries = append(entries, entryOf(fmt.Sprintf("/work/%d", i), map[string][]byte{"grants.yaml": []byte("one")}))
	}
	var writers sync.WaitGroup
	for _, entry := range entries {
		writers.Go(func() {
			if err := approval.Write(shared, entry); err != nil {
				t.Errorf("Write(%s) = %v", entry.Dir, err)
			}
		})
	}
	writers.Wait()
	for _, entry := range entries {
		checkReads(t, shared, entry)
	}
	checkNoBuildDirectoryBeside(t, shared)
}

func TestCheckRefusesWithItsSentinels(t *testing.T) {
	t.Parallel()
	const dir = "/work/_tenter"
	const notApproved = "tenter: config /work/_tenter is not approved; run tenter approve from a terminal outside tenter"
	approved := map[string][]byte{"grants.yaml": []byte("one")}
	tests := []struct {
		name string
		// atApproval is nil for a store without an entry.
		atApproval *approval.Report
		corrupt    bool
		// unsearchable takes the search permission from the entry's directory.
		unsearchable bool
		// standing makes the approval a standing one.
		standing bool
		files    map[string][]byte
		now      approval.Report
		// want is the error's text, with <entry> for the entry's path, or empty for no error.
		want     string
		sentinel error
		// wantChange marks a row whose check answers a change.
		wantChange bool
	}{
		{
			name:     "NoEntry",
			files:    approved,
			now:      reportMissing(),
			want:     notApproved,
			sentinel: approval.ErrNotApproved,
		},
		{
			name:       "ChangedFile",
			atApproval: new(reportMissing()),
			files:      map[string][]byte{"grants.yaml": []byte("two")},
			now:        reportMissing(),
			want:       notApproved,
			sentinel:   approval.ErrNotApproved,
		},
		{
			name:       "LayersDropped",
			atApproval: new(reportMissing()),
			files:      approved,
			now:        reportMissing(approval.LayerNamespaces, approval.LayerTerminal),
			want: "tenter: namespaces was enforced when config /work/_tenter was approved and is missing now; " +
				"run tenter approve",
			sentinel: approval.ErrLayerDropped,
		},
		{
			name:       "LayerGained",
			atApproval: new(reportMissing(approval.LayerLandlock)),
			files:      approved,
			now:        reportMissing(),
		},
		{
			name:       "AsApproved",
			atApproval: new(reportMissing(approval.LayerTerminal)),
			files:      approved,
			now:        reportMissing(approval.LayerTerminal),
		},
		{
			name:       "StandingApprovalPassesAChangedFileAndAnswersTheChange",
			atApproval: new(reportMissing()),
			standing:   true,
			files:      map[string][]byte{"grants.yaml": []byte("two")},
			now:        reportMissing(),
			wantChange: true,
		},
		{
			name:       "StandingApprovalOfUnchangedFilesAnswersNoChange",
			atApproval: new(reportMissing()),
			standing:   true,
			files:      approved,
			now:        reportMissing(),
		},
		{
			name:       "StandingApprovalStillRefusesADroppedLayer",
			atApproval: new(reportMissing()),
			standing:   true,
			files:      map[string][]byte{"grants.yaml": []byte("two")},
			now:        reportMissing(approval.LayerNamespaces),
			want: "tenter: namespaces was enforced when config /work/_tenter was approved and is missing now; " +
				"run tenter approve",
			sentinel: approval.ErrLayerDropped,
		},
		{
			name:       "UndecodableEntry",
			atApproval: new(reportMissing()),
			corrupt:    true,
			files:      approved,
			now:        reportMissing(),
			want: "tenter: read the approval of config /work/_tenter at <entry>: " +
				"entry.json: invalid character '}' looking for beginning of value; run tenter approve, which replaces it",
		},
		{
			name:         "UnsearchableEntry",
			atApproval:   new(reportMissing()),
			unsearchable: true,
			files:        approved,
			now:          reportMissing(),
			want: "tenter: read the approval of config /work/_tenter at <entry>: " +
				"statat .: permission denied; run tenter approve, which replaces it",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := filepath.Join(t.TempDir(), "approved")
			if tt.atApproval != nil {
				entry := entryOf(dir, approved)
				entry.Report = *tt.atApproval
				entry.Standing = tt.standing
				writeEntry(t, store, entry)
			}
			if tt.corrupt {
				encoded := filepath.Join(entryDirectory(store, dir), "entry.json")
				if err := os.WriteFile(encoded, []byte("}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if tt.unsearchable {
				if os.Getuid() == 0 {
					t.Skip("root searches a directory whatever its mode")
				}
				directory := entryDirectory(store, dir)
				if err := os.Chmod(directory, 0o600); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
			}

			change, err := approval.Check(store, dir, tt.files, tt.now)

			if (change != nil) != tt.wantChange {
				t.Errorf("Check() answered the change %+v; want a change: %t", change, tt.wantChange)
			}
			got := ""
			if err != nil {
				got = err.Error()
			}
			want := strings.ReplaceAll(tt.want, "<entry>", entryDirectory(store, dir))
			if got != want {
				t.Errorf("Check() = %q; want %q", got, want)
			}
			for _, sentinel := range []error{approval.ErrNotApproved, approval.ErrLayerDropped} {
				if is := errors.Is(err, sentinel); is != (sentinel == tt.sentinel) {
					t.Errorf("errors.Is(%v, %v) = %t; want %t", err, sentinel, is, !is)
				}
			}
		})
	}
}

func TestRecordLogsTheChangeAndMovesTheStandingApproval(t *testing.T) {
	t.Parallel()
	const dir = "/work/_tenter"
	approvedFiles := map[string][]byte{"grants.yaml": []byte("one"), "gone": []byte("x"), "kept": []byte("k")}
	changedFiles := map[string][]byte{"grants.yaml": []byte("two"), "kept": []byte("k"), "new": []byte("y")}
	tests := []struct {
		name string
		// logBlocked puts a directory where the log would be, so the log cannot be written.
		logBlocked bool
		// rewrite, when set, changes the stored approval between the check and the record.
		rewrite func(*approval.Entry)
		// wantErr is the error's text, with <log> for the log's path, or empty for no error.
		wantErr string
	}{
		{name: "LogWritten"},
		{
			name: "ApprovalAlreadyMovedToTheSameFiles",
			rewrite: func(entry *approval.Entry) {
				entry.Files, entry.Hash = changedFiles, approval.Hash(changedFiles)
			},
		},
		{
			name:    "ApprovalMadeOrdinarySinceTheCheck",
			rewrite: func(entry *approval.Entry) { entry.Standing = false },
			wantErr: "tenter: the approval of config /work/_tenter changed while this start recorded its change; start it again",
		},
		{
			name:       "LogThatCannotBeWritten",
			logBlocked: true,
			wantErr: "tenter: log the change of config /work/_tenter under its standing approval to <log>: " +
				"open <log>: is a directory; way forward: start it outside every tenter start, where tenter can write the log, " +
				"or approve the change with tenter approve --standing",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := filepath.Join(t.TempDir(), "state", "approved")
			log := filepath.Join(filepath.Dir(store), "standing-changes.jsonl")
			approved := entryOf(dir, approvedFiles)
			approved.Standing = true
			writeEntry(t, store, approved)
			if tt.logBlocked {
				if err := os.Mkdir(log, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			change, err := approval.Check(store, dir, changedFiles, reportMissing())
			if err != nil || change == nil {
				t.Fatalf("Check() = %+v, %v; want a change", change, err)
			}
			stored := approved
			if tt.rewrite != nil {
				tt.rewrite(&stored)
				writeEntry(t, store, stored)
			}

			err = change.Record(store, time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC))

			if got, want := errorText(err), strings.ReplaceAll(tt.wantErr, "<log>", log); got != want {
				t.Fatalf("Record() = %q; want %q", got, want)
			}
			if tt.wantErr != "" {
				checkReads(t, store, stored)
				if !tt.logBlocked {
					if _, err := os.Lstat(log); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("Lstat(%s) = %v; want fs.ErrNotExist", log, err)
					}
				}
				return
			}
			logged, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			want := `{"time":"2026-12-13T16:00:00Z","dir":"/work/_tenter","old_hash":"` + approved.Hash +
				`","new_hash":"` + approval.Hash(changedFiles) + `","added":["new"],"removed":["gone"],"modified":["grants.yaml"]}` +
				"\n"
			if string(logged) != want {
				t.Errorf("the log holds %q; want %q", logged, want)
			}
			moved := approved
			moved.Files, moved.Hash = changedFiles, approval.Hash(changedFiles)
			checkReads(t, store, moved)
			if again, err := approval.Check(store, dir, changedFiles, reportMissing()); again != nil || err != nil {
				t.Errorf("Check() after the record = %+v, %v; want no change and no error", again, err)
			}
		})
	}
}

func TestStandingDirectoriesListsTheStandingApprovalsAlone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		standing []string
		ordinary []string
		// corrupt names the directory whose entry record is replaced with one that does not decode.
		corrupt string
		want    []string
		// wantErr is the error's text, with <entry> for the corrupt entry's path, or empty for no error.
		wantErr string
	}{
		{name: "NoStore"},
		{
			name:     "StandingAmongOrdinary",
			standing: []string{"/work/c", "/work/a"},
			ordinary: []string{"/work/b"},
			want:     []string{"/work/a", "/work/c"},
		},
		{
			name:     "UndecodableEntry",
			standing: []string{"/work/a"},
			ordinary: []string{"/work/b"},
			corrupt:  "/work/b",
			wantErr: "tenter: read the approval entry <entry> to find the standing approvals: " +
				"invalid character '}' looking for beginning of value; " +
				"way forward: remove the entry, after giving its directories the mode 0700 again where that was changed, " +
				"then run tenter approve in each config directory whose start then refuses as not approved",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := filepath.Join(t.TempDir(), "approved")
			for _, dir := range tt.standing {
				entry := entryOf(dir, map[string][]byte{"grants.yaml": []byte("one")})
				entry.Standing = true
				writeEntry(t, store, entry)
			}
			for _, dir := range tt.ordinary {
				writeEntry(t, store, entryOf(dir, map[string][]byte{"grants.yaml": []byte("one")}))
			}
			if tt.corrupt != "" {
				encoded := filepath.Join(entryDirectory(store, tt.corrupt), "entry.json")
				if err := os.WriteFile(encoded, []byte("}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := approval.StandingDirectories(store)

			wantErr := strings.ReplaceAll(tt.wantErr, "<entry>", entryDirectory(store, tt.corrupt))
			if errorText(err) != wantErr {
				t.Errorf("StandingDirectories() = %v; want %q", err, wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("StandingDirectories() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// errorText answers the text of err, or empty for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

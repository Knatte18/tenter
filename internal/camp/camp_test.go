// camp_test.go tests how camps start, are found and stop, and what is kept in .tenter under its lock.

package camp_test

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Knatte18/tenter/internal/camp"
)

// newCamps returns a runtime folder that does not exist yet.
func newCamps(t *testing.T) camp.Camps {
	t.Helper()
	return camp.Camps{Folder: filepath.Join(t.TempDir(), "tenter")}
}

func TestCampIsFoundUntilItIsStopped(t *testing.T) {
	t.Parallel()
	camps := newCamps(t)
	const tenterFolder, path = "/code/a\xff/_tenter", "/code/a\xff"
	if _, err := camps.Find(path); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("Find before the start: error = %v; want ErrNoCamp", err)
	}
	for _, wantNew := range []bool{true, false} {
		if isNew, err := camps.Start(tenterFolder, path); err != nil || isNew != wantNew {
			t.Errorf("Start = %v, %v; want %v", isNew, err, wantNew)
		}
	}
	var moved *camp.MovedError
	if _, err := camps.Start(tenterFolder, "/code"); !errors.As(err, &moved) {
		t.Errorf("Start with another path: error = %v; want a MovedError", err)
	}
	if err := camps.RemoveStopped(tenterFolder); err != nil {
		t.Errorf("RemoveStopped of a started camp: %v", err)
	}
	want := camp.Camp{TenterFolder: tenterFolder, Path: path, State: camp.Started}
	if found, err := camps.Find(path + "/deep/folder"); err != nil || found != want {
		t.Errorf("Find = %+v, %v; want %+v", found, err, want)
	}
	if _, err := camps.Find(path + "-other"); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("Find beside the camp: error = %v; want ErrNoCamp", err)
	}

	tent := camp.Tent{ProcessID: os.Getpid(), Program: "claude\xff", StartFolder: path}
	if _, err := camps.AddTent("/other/_tenter", tent, nil); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("AddTent without a camp: error = %v; want ErrNoCamp", err)
	}
	own, err := camps.AddTent(tenterFolder, tent, []byte("list"))
	if err != nil {
		t.Fatal(err)
	}
	if err := own.SetFirstProcess(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	var refused *camp.LiveTentsError
	err = camps.MarkStopping(tenterFolder, func(camp.Tent) bool { return false })
	if !errors.As(err, &refused) || len(refused.Tents) != 1 {
		t.Fatalf("MarkStopping with a tent nobody agreed to: error = %v; want a LiveTentsError with one tent", err)
	}
	if found, err := camps.Find(path); err != nil || found != want {
		t.Errorf("Find after a refused MarkStopping = %+v, %v; want %+v", found, err, want)
	}
	live := refused.Tents
	if live[0].FirstProcessStart == 0 {
		t.Error("the live tent has no start time")
	}
	tent.FirstProcess, tent.FirstProcessStart = os.Getpid(), live[0].FirstProcessStart
	if live[0] != tent {
		t.Errorf("the live tent is %+v; want %+v", live[0], tent)
	}
	// The tent's processes are those of this test, which a camp that is not stopping must leave alone.
	if err := camps.StopTents(tenterFolder, 0, 0); err != nil {
		t.Errorf("StopTents of a started camp: %v", err)
	}
	if err := camps.MarkStopping(tenterFolder, func(camp.Tent) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if err := camps.RemoveStopped(tenterFolder); !errors.As(err, new(*camp.LiveTentsError)) {
		t.Errorf("RemoveStopped with a live tent: error = %v; want a LiveTentsError", err)
	}
	if err := own.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := camps.AddTent(tenterFolder, tent, nil); !errors.As(err, new(*camp.StoppingError)) {
		t.Errorf("AddTent while stopping: error = %v; want a StoppingError", err)
	}
	var stopping *camp.StoppingError
	if _, err := camps.Start(tenterFolder, path); !errors.As(err, &stopping) {
		t.Errorf("Start while stopping: error = %v; want a StoppingError", err)
	}
	var overlap *camp.OverlapError
	if _, err := camps.Start("/code/_tenter", "/code"); !errors.As(err, &overlap) {
		t.Errorf("Start around a stopping camp: error = %v; want an OverlapError", err)
	}
	if err := camps.RemoveStopped(tenterFolder); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(camps.Folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "lock" {
		t.Errorf("the runtime folder holds %v; want only the lock file", entries)
	}
}

func TestOnlyOneOfOverlappingCampsStarts(t *testing.T) {
	t.Parallel()
	camps := newCamps(t)
	paths := []string{"/", "/code", "/code/a", "/code/a/b", "/code/a/b/c"}
	errs := make([]error, len(paths))
	var starts sync.WaitGroup
	for i, path := range paths {
		starts.Go(func() {
			_, errs[i] = camps.Start(filepath.Join(path, "_tenter"), path)
		})
	}
	starts.Wait()

	started := 0
	for i, err := range errs {
		var overlap *camp.OverlapError
		if err == nil {
			started++
		} else if !errors.As(err, &overlap) {
			t.Errorf("Start for %s: error = %v; want an OverlapError", paths[i], err)
		}
	}
	if started != 1 {
		t.Errorf("%d camps started; want 1", started)
	}
}

func TestRecordsHaveOneWriterAndFollowNoLink(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	tenterFolder := filepath.Join(project, "_tenter")
	var inside atomic.Int32
	var writers sync.WaitGroup
	for range 20 {
		writers.Go(func() {
			records, err := camp.LockRecords(tenterFolder)
			if err != nil {
				t.Error(err)
				return
			}
			defer records.Release()
			if holders := inside.Add(1); holders != 1 {
				t.Errorf("%d writers hold the lock; want 1", holders)
			}
			inside.Add(-1)
		})
	}
	writers.Wait()
	ignored, err := os.ReadFile(filepath.Join(project, ".tenter", ".gitignore"))
	if err != nil || string(ignored) != "*\n" {
		t.Errorf(".gitignore = %q, %v; want *", ignored, err)
	}

	records, err := camp.LockRecords(tenterFolder)
	if err != nil {
		t.Fatal(err)
	}
	if files, isThere, err := records.Last(); err != nil || isThere {
		t.Errorf("Last before any copy = %q, %v, %v; want none", files, isThere, err)
	}
	for _, want := range []map[string][]byte{
		{"policy.yaml": []byte("a\xff"), "packs/go.yaml": []byte("b"), "files/deep/x": nil},
		{"policy.yaml": []byte("c")},
	} {
		if err := records.ReplaceLast(want); err != nil {
			t.Fatal(err)
		}
		if files, isThere, err := records.Last(); err != nil || !isThere || !maps.EqualFunc(files, want, bytes.Equal) {
			t.Errorf("Last = %q, %v, %v; want %q", files, isThere, err, want)
		}
	}
	// This is what is left when the replacing stops between its two moves.
	last := filepath.Join(records.Folder, "last")
	if err := os.Rename(last, last+".old"); err != nil {
		t.Fatal(err)
	}
	if files, isThere, err := records.Last(); err != nil || !isThere || string(files["policy.yaml"]) != "c" {
		t.Errorf("Last after a replacing that was cut off = %q, %v, %v; want the copy before", files, isThere, err)
	}
	records.Release()

	linked, target := t.TempDir(), t.TempDir()
	if err := os.Symlink(target, filepath.Join(linked, ".tenter")); err != nil {
		t.Fatal(err)
	}
	if records, err := camp.LockRecords(filepath.Join(linked, "_tenter")); err == nil {
		records.Release()
		t.Error("LockRecords followed a link")
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Errorf("the link's target holds %v, %v; want nothing", entries, err)
	}
}

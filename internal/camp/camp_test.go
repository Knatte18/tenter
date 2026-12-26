// camp_test.go tests how camps start, are found and stop, and the lock on .tenter.

package camp_test

import (
	"errors"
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

	if err := camps.MarkStopping(tenterFolder); err != nil {
		t.Fatal(err)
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

// camp_test.go tests how camps are found and get tents, and what is kept in .tenter under its lock.

package camp_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// What the example of a camp's record says about the camp, and the name of the folder that such a camp has.
const (
	path           = "/home/me/Code/webshop"
	tenterFolder   = path + "/_tenter"
	campFolderName = "0469a0824539"
)

// examples is the folder with the forms that both languages know.
var examples = filepath.Join("..", "..", "examples")

// addCamp returns a runtime folder with the camp of the examples in it, and the folder of the camp.
func addCamp(t *testing.T) (camps camp.Camps, campFolder string) {
	t.Helper()
	camps = camp.Camps{Folder: filepath.Join(t.TempDir(), "tenter")}
	if _, err := camps.Find(path); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("Find before the start: error = %v; want ErrNoCamp", err)
	}
	campFolder = filepath.Join(camps.Folder, campFolderName)
	content, err := os.ReadFile(filepath.Join(examples, "record-of-a-camp.json"))
	err = errors.Join(err, os.MkdirAll(campFolder, 0o700), os.WriteFile(filepath.Join(campFolder, "camp.json"), content, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	return camps, campFolder
}

// readObject returns the JSON object that the file holds.
func readObject(t *testing.T, file string) map[string]any {
	t.Helper()
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(content, &object); err != nil {
		t.Fatal(err)
	}
	return object
}

// writeObject writes object as JSON to the file.
func writeObject(t *testing.T, file string, object map[string]any) {
	t.Helper()
	content, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// holdAlone makes the file and locks it for one. It returns what lets go of it.
func holdAlone(t *testing.T, file string) (letGo func()) {
	t.Helper()
	lock, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return func() { lock.Close() }
}

// beDaemon makes this process the daemon of the camp of the examples, as the program for it does.
// It returns what lets go of the camp.
func beDaemon(t *testing.T, camps camp.Camps, campFolder string) (end func()) {
	t.Helper()
	end = holdAlone(t, filepath.Join(campFolder, "program.lock"))
	started, err := tenttest.StartTime(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	record := readObject(t, filepath.Join(examples, "record-of-a-daemon.json"))
	record["process_id"], record["process_start"] = os.Getpid(), started
	writeObject(t, filepath.Join(campFolder, "program.json"), record)
	want := camp.Program{ProcessID: os.Getpid(), Start: started}
	if got, err := camps.ProgramOf(tenterFolder); err != nil || got != want {
		t.Errorf("ProgramOf = %+v, %v; want %+v", got, err, want)
	}
	return end
}

func TestCampIsFoundUntilItIsStopped(t *testing.T) {
	t.Parallel()
	camps, campFolder := addCamp(t)
	mustFind := func(state camp.State) {
		t.Helper()
		want := camp.Camp{TenterFolder: tenterFolder, Path: path, State: state, Started: 1798189860}
		if found, err := camps.Find(path + "/deep/folder"); err != nil || found != want {
			t.Errorf("Find = %+v, %v; want %+v", found, err, want)
		}
	}
	mustFind(camp.Crashed)
	tent := camp.Tent{ProcessID: os.Getpid(), Program: "claude\xff", StartFolder: path, Started: 1798189860,
		Bwrap: "/bin\xff/bwrap", Git: "/bin\xff/git"}
	takeAny := func([]byte) error { return nil }
	if _, err := camps.AddTent(tenterFolder, tent, nil, takeAny); !errors.As(err, new(*camp.CrashedError)) {
		t.Errorf("AddTent to a crashed camp: error = %v; want a CrashedError", err)
	}

	endReplacing := holdAlone(t, filepath.Join(campFolder, "replacing"))
	mustFind(camp.Replacing)
	var own *camp.OwnTent
	added := make(chan error)
	go func() {
		var err error
		own, err = camps.AddTent(tenterFolder, tent, []byte("list"), func(settled []byte) error {
			if string(settled) != "new" {
				return fmt.Errorf("the settled logins are %q", settled)
			}
			return nil
		})
		added <- err
	}()
	if err := os.WriteFile(filepath.Join(campFolder, "logins"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	endDaemon := beDaemon(t, camps, campFolder)
	endReplacing()
	if err := <-added; err != nil {
		t.Fatalf("AddTent while the camp was replaced: %v", err)
	}
	mustFind(camp.Started)

	if _, err := camps.Find(path + "-other"); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("Find beside the camp: error = %v; want ErrNoCamp", err)
	}
	if _, err := camps.AddTent("/other/_tenter", tent, nil, takeAny); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("AddTent without a camp: error = %v; want ErrNoCamp", err)
	}
	errNotSettled := errors.New("not settled")
	if _, err := camps.AddTent(tenterFolder, tent, nil, func([]byte) error { return errNotSettled }); !errors.Is(err, errNotSettled) {
		t.Errorf("AddTent with a login that is not settled: error = %v; want the one of the check", err)
	}
	everywhere, err := camps.AllLiveTents()
	if err != nil || len(everywhere) != 1 || everywhere[0].Tent != tent || string(everywhere[0].List) != "list" ||
		everywhere[0].Camp.TenterFolder != tenterFolder {
		t.Errorf("the live tents are %+v, %v; want the one with its list", everywhere, err)
	}
	endDaemon()
	mustFind(camp.Crashed)

	file := filepath.Join(campFolder, "camp.json")
	record := readObject(t, file)
	record["state"] = "stopping"
	writeObject(t, file, record)
	if err := own.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := camps.AddTent(tenterFolder, tent, nil, takeAny); !errors.As(err, new(*camp.StoppingError)) {
		t.Errorf("AddTent while stopping: error = %v; want a StoppingError", err)
	}
}

func TestRecordsAreWrittenAsTheExamples(t *testing.T) {
	t.Parallel()
	camps, campFolder := addCamp(t)
	t.Cleanup(beDaemon(t, camps, campFolder))

	own, err := camps.AddTent(tenterFolder, camp.Tent{ProcessID: 4711, Program: "claude", StartFolder: path,
		Started: 1798189860, Bwrap: "/usr/bin/bwrap", Git: "/usr/bin/git",
		Maker: "/usr/local/bin/tenter-tent"},
		nil, func([]byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	written := readObject(t, filepath.Join(own.Folder(), "tent.json"))
	want := readObject(t, filepath.Join(examples, "record-of-a-tent.json"))
	// Nothing has made the tent, so it has no first process.
	for _, key := range []string{"first_process", "first_process_start"} {
		if written[key] != 0.0 {
			t.Errorf("tent.json holds %v for %s; want 0", written[key], key)
		}
		written[key] = want[key]
	}
	if !reflect.DeepEqual(written, want) {
		t.Errorf("tent.json holds %v; want %v", written, want)
	}
	if err := own.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own.Folder()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record that was removed is left: %v", err)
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

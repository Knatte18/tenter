// camp_test.go tests how camps start, are found and stop, and what is kept in .tenter under its lock.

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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
)

// newCamps returns a runtime folder that does not exist yet.
func newCamps(t *testing.T) camp.Camps {
	t.Helper()
	return camp.Camps{Folder: filepath.Join(t.TempDir(), "tenter")}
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

// beDaemon makes this process the daemon of the camp of tenterFolder, whose folder is given, as the program for it does.
// It returns what lets go of the camp.
func beDaemon(t *testing.T, camps camp.Camps, tenterFolder, folder string) (end func()) {
	t.Helper()
	lock, err := os.OpenFile(filepath.Join(folder, "program.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	started, err := camp.StartTime(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	record := readObject(t, filepath.Join("..", "..", "examples", "record-of-a-daemon.json"))
	record["process_id"], record["process_start"] = os.Getpid(), started
	content, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "program.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	want := camp.Program{ProcessID: os.Getpid(), Start: started}
	if got, err := camps.ProgramOf(tenterFolder); err != nil || got != want {
		t.Errorf("ProgramOf = %+v, %v; want %+v", got, err, want)
	}
	return func() { lock.Close() }
}

// mustWriteRecordsAsTheExamples records the tent of the examples in their camp, and checks both records against them.
func mustWriteRecordsAsTheExamples(t *testing.T, camps camp.Camps, tenterFolder, campFolder string) {
	t.Helper()
	own, err := camps.AddTent(tenterFolder, camp.Tent{ProcessID: 4711, Program: "claude",
		StartFolder: "/home/me/Code/webshop", Started: 1798189860, Bwrap: "/usr/bin/bwrap", Git: "/usr/bin/git",
		Maker: "/usr/local/bin/tenter-tent", FirstProcess: 4712, FirstProcessStart: 123456},
		nil, func([]byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	examples := filepath.Join("..", "..", "examples")
	written := readObject(t, filepath.Join(own.Folder(), "tent.json"))
	if want := readObject(t, filepath.Join(examples, "record-of-a-tent.json")); !reflect.DeepEqual(written, want) {
		t.Errorf("tent.json holds %v; want %v", written, want)
	}
	written = readObject(t, filepath.Join(campFolder, "camp.json"))
	want := readObject(t, filepath.Join(examples, "record-of-a-camp.json"))
	// The camp got its time from the clock.
	if started, isNumber := written["started"].(float64); isNumber && started > 0 {
		written["started"] = want["started"]
	}
	if !reflect.DeepEqual(written, want) {
		t.Errorf("camp.json holds %v; want %v", written, want)
	}
	if err := own.Remove(); err != nil {
		t.Fatal(err)
	}
}

func TestCampIsFoundUntilItIsStopped(t *testing.T) {
	t.Parallel()
	camps := newCamps(t)
	const tenterFolder, path = "/code/a\xff/_tenter", "/code/a\xff"
	if _, err := camps.Find(path); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("Find before the start: error = %v; want ErrNoCamp", err)
	}
	want := camp.Camp{TenterFolder: tenterFolder, Path: path}
	mustFind := func(state camp.State) {
		t.Helper()
		want.State = state
		found, err := camps.Find(path + "/deep/folder")
		if want.Started == 0 {
			// Every later command must leave the time as the first one set it.
			want.Started = max(found.Started, 1)
		}
		if err != nil || found != want {
			t.Errorf("Find = %+v, %v; want %+v", found, err, want)
		}
	}
	replace := func(before camp.State) *camp.Replacement {
		t.Helper()
		replacement, err := camps.Replace(tenterFolder, path)
		if err != nil {
			t.Fatal(err)
		}
		if replacement.Before != before {
			t.Errorf("Replace found the camp %q; want %q", replacement.Before, before)
		}
		mustFind(camp.Replacing)
		return replacement
	}
	for _, before := range []camp.State{"", camp.Crashed} {
		replace(before).Release()
		mustFind(camp.Crashed)
	}
	tent := camp.Tent{ProcessID: os.Getpid(), Program: "claude\xff", StartFolder: path, Started: 1798189860,
		Bwrap: "/bin\xff/bwrap", Git: "/bin\xff/git"}
	takeAny := func([]byte) error { return nil }
	if _, err := camps.AddTent(tenterFolder, tent, nil, takeAny); !errors.As(err, new(*camp.CrashedError)) {
		t.Errorf("AddTent to a crashed camp: error = %v; want a CrashedError", err)
	}

	replacement := replace(camp.Crashed)
	var own *camp.OwnTent
	added := make(chan error)
	errNotSettled := errors.New("not settled")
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
	if settled, err := camps.Settled(tenterFolder); err != nil || settled != nil {
		t.Errorf("Settled before any was = %q, %v; want none", settled, err)
	}
	for _, content := range []string{"old", "new"} {
		if err := replacement.Settle([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	endDaemon := beDaemon(t, camps, tenterFolder, replacement.Folder)
	replacement.Release()
	if err := <-added; err != nil {
		t.Fatalf("AddTent while the camp was replaced: %v", err)
	}
	mustFind(camp.Started)

	var moved *camp.MovedError
	if _, err := camps.Replace(tenterFolder, "/code"); !errors.As(err, &moved) {
		t.Errorf("Replace with another path: error = %v; want a MovedError", err)
	}
	var cleared []string
	clear := func(campFolder string) error {
		cleared = append(cleared, campFolder)
		return nil
	}
	if err := camps.RemoveStopped(tenterFolder, clear); err != nil {
		t.Errorf("RemoveStopped of a started camp: %v", err)
	}
	if _, err := camps.Find(path + "-other"); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("Find beside the camp: error = %v; want ErrNoCamp", err)
	}
	if _, err := camps.AddTent("/other/_tenter", tent, nil, takeAny); !errors.Is(err, camp.ErrNoCamp) {
		t.Errorf("AddTent without a camp: error = %v; want ErrNoCamp", err)
	}
	if _, err := camps.AddTent(tenterFolder, tent, nil, func([]byte) error { return errNotSettled }); !errors.Is(err, errNotSettled) {
		t.Errorf("AddTent with a login that is not settled: error = %v; want the one of the check", err)
	}
	again := replace(camp.Started)
	again.Release()
	mustFind(camp.Started)
	everywhere, err := camps.AllLiveTents()
	if err != nil || len(everywhere) != 1 || everywhere[0].Tent != tent || string(everywhere[0].List) != "list" ||
		everywhere[0].Camp.TenterFolder != tenterFolder || again.Unserved != nil {
		t.Errorf("the live tents are %+v, %v, and Replace cannot serve %+v; want the one with its list, and none",
			everywhere, err, again.Unserved)
	}
	const started = 7
	written := fmt.Sprintf(`{"first_process":%d,"first_process_start":%d}`, os.Getpid(), started)
	if err := os.WriteFile(own.HandedFiles().FirstProcess, []byte(written), 0o600); err != nil {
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
	tent.FirstProcess, tent.FirstProcessStart = os.Getpid(), started
	if live[0] != tent {
		t.Errorf("the live tent is %+v; want %+v", live[0], tent)
	}
	if all, err := camps.AllLiveTents(); err != nil || len(all) != 1 || all[0].Tent != tent {
		t.Errorf("AllLiveTents = %+v, %v; want only %+v", all, err, tent)
	}
	// The processes of the tent and the daemon are those of this test, which a camp that is not stopping must leave alone.
	if err := errors.Join(camps.StopTents(tenterFolder, 0, 0), camps.StopProgram(tenterFolder, 0, 0)); err != nil {
		t.Errorf("stopping what a started camp has: %v", err)
	}
	endDaemon()
	if err := camps.MarkStopping(tenterFolder, func(camp.Tent) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if err := camps.RemoveStopped(tenterFolder, clear); !errors.As(err, new(*camp.LiveTentsError)) {
		t.Errorf("RemoveStopped with a live tent: error = %v; want a LiveTentsError", err)
	}
	if len(cleared) > 0 {
		t.Errorf("RemoveStopped cleared %q of a camp that stays", cleared)
	}
	if err := own.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := camps.AddTent(tenterFolder, tent, nil, takeAny); !errors.As(err, new(*camp.StoppingError)) {
		t.Errorf("AddTent while stopping: error = %v; want a StoppingError", err)
	}
	var stopping *camp.StoppingError
	if _, err := camps.Replace(tenterFolder, path); !errors.As(err, &stopping) {
		t.Errorf("Replace while stopping: error = %v; want a StoppingError", err)
	}
	var overlap *camp.OverlapError
	if _, err := camps.Replace("/code/_tenter", "/code"); !errors.As(err, &overlap) {
		t.Errorf("Replace around a stopping camp: error = %v; want an OverlapError", err)
	}
	if err := camps.RemoveStopped(tenterFolder, clear); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cleared, []string{replacement.Folder}) {
		t.Errorf("RemoveStopped cleared %q; want the camp's folder once", cleared)
	}
	entries, err := os.ReadDir(camps.Folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "lock" {
		t.Errorf("the runtime folder holds %v; want only the lock file", entries)
	}
}

func TestAStoppedDaemonIsGoneOnlyWithItsLock(t *testing.T) {
	t.Parallel()
	camps := newCamps(t)
	const tenterFolder, path = "/home/me/Code/webshop/_tenter", "/home/me/Code/webshop"
	replacement, err := camps.Replace(tenterFolder, path)
	if err != nil {
		t.Fatal(err)
	}
	replacement.Release()
	if err := camps.MarkStopping(tenterFolder, func(camp.Tent) bool { return true }); err != nil {
		t.Fatal(err)
	}
	endDaemon := beDaemon(t, camps, tenterFolder, replacement.Folder)
	// No process with this number started at this time, so the daemon that is written is gone.
	gone := fmt.Sprintf(`{"version":1,"process_id":%d,"process_start":1}`, os.Getpid())
	if err := os.WriteFile(filepath.Join(replacement.Folder, "program.json"), []byte(gone), 0o600); err != nil {
		t.Fatal(err)
	}

	err = camps.StopProgram(tenterFolder, 100*time.Millisecond, 100*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), tenterFolder) || !strings.Contains(err.Error(), "program.lock") {
		t.Errorf("StopProgram with a lock that is held: error = %v; want one that names the folder and the lock", err)
	}
	time.AfterFunc(100*time.Millisecond, endDaemon)
	if err := camps.StopProgram(tenterFolder, 10*time.Second, 10*time.Second); err != nil {
		t.Errorf("StopProgram with a lock that is let go during the wait: %v", err)
	}
}

func TestRecordIsTakenOverOnlyWithItsOwnLock(t *testing.T) {
	t.Parallel()
	camps := newCamps(t)
	const tenterFolder, path = "/home/me/Code/webshop/_tenter", "/home/me/Code/webshop"
	replacement, err := camps.Replace(tenterFolder, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(beDaemon(t, camps, tenterFolder, replacement.Folder))
	replacement.Release()
	mustWriteRecordsAsTheExamples(t, camps, tenterFolder, replacement.Folder)
	addTent := func() *camp.OwnTent {
		t.Helper()
		own, err := camps.AddTent(tenterFolder, camp.Tent{ProcessID: os.Getpid()}, nil, func([]byte) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return own
	}
	own, other := addTent(), addTent()
	// A refused number is closed later without a word, so each try gets one of its own.
	openAgain := func(name string) int {
		t.Helper()
		number, err := syscall.Open(filepath.Join(own.Folder(), name), syscall.O_RDWR|syscall.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		return number
	}
	copyOf := func(tent *camp.OwnTent) int {
		t.Helper()
		number, err := syscall.Dup(tent.LockNumber())
		if err != nil {
			t.Fatal(err)
		}
		return number
	}

	outside := t.TempDir()
	for name, forged := range map[string]struct {
		folder string
		number int
	}{
		"lock file that is opened again":  {own.Folder(), openAgain("lock")},
		"another file of the tent":        {own.Folder(), openAgain("list")},
		"lock of another tent":            {own.Folder(), copyOf(other)},
		"number of no open file":          {own.Folder(), 1 << 20},
		"folder outside the camps":        {outside, copyOf(own)},
		"folder of the camp":              {own.CampFolder(), copyOf(own)},
		"folder that leads out by a part": {own.Folder() + "/../../../../" + filepath.Base(outside), copyOf(own)},
	} {
		if _, err := camps.TakeOver(forged.folder, forged.number); err == nil {
			t.Errorf("TakeOver took the %s", name)
		}
	}
	if live, err := camps.AllLiveTents(); err != nil || len(live) != 2 {
		t.Errorf("after the refused tries, the live tents are %+v, %v; want both", live, err)
	}

	taken, err := camps.TakeOver(own.Folder(), copyOf(own))
	if err != nil {
		t.Fatalf("TakeOver with the lock itself: %v", err)
	}
	if err := taken.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own.Folder()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record that was taken over is left: %v", err)
	}
}

func TestFoldersOfTriedTentsAreRemovedWhenNobodyHoldsThem(t *testing.T) {
	t.Parallel()
	camps := newCamps(t)
	first, err := camps.AddTriedTent()
	if err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(camps.Folder, "try-left")
	if err := os.Mkdir(left, 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := camps.AddTriedTent()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder that nobody holds is left: %v", err)
	}
	for _, tried := range []*camp.TriedTent{first, second} {
		if err := tried.HandedFiles().WriteList([]byte("list")); err != nil {
			t.Errorf("the folder of a tent that is being tried is gone: %v", err)
		}
		if err := tried.Remove(); err != nil {
			t.Error(err)
		}
	}
	if entries, err := os.ReadDir(camps.Folder); err != nil || len(entries) != 1 || entries[0].Name() != "lock" {
		t.Errorf("the runtime folder holds %v, %v; want only the lock file", entries, err)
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
			replacement, err := camps.Replace(filepath.Join(path, "_tenter"), path)
			if errs[i] = err; err == nil {
				replacement.Release()
			}
		})
	}
	starts.Wait()

	started := 0
	for i, err := range errs {
		var overlap *camp.OverlapError
		if err == nil {
			started++
		} else if !errors.As(err, &overlap) {
			t.Errorf("Replace for %s: error = %v; want an OverlapError", paths[i], err)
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

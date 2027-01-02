// netlog_test.go tests which requests get a line, that the rest are counted, and which files are kept.

package netlog_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/program"
)

// begun is when the clock of each test starts.
var begun = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// allLines returns the lines of the log in folder, those of the oldest day first.
func allLines(t *testing.T, folder string) []netlog.Line {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(folder, "network-*.log"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []netlog.Line
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for text := range bytes.Lines(content) {
			var line netlog.Line
			if err := json.Unmarshal(text, &line); err != nil {
				t.Fatalf("%s holds the line %q: %v", file, text, err)
			}
			lines = append(lines, line)
		}
	}
	return lines
}

// countRequests returns how many requests the lines tell about, by outcome.
func countRequests(lines []netlog.Line) map[netlog.Outcome]int {
	counts := map[netlog.Outcome]int{}
	for _, line := range lines {
		if line.Outcome != "" {
			counts[line.Outcome] += max(1, line.Count)
		}
		for outcome, count := range line.Counts {
			counts[outcome] += count
		}
	}
	return counts
}

func TestRequestsAreWrittenOnceThenCounted(t *testing.T) {
	t.Parallel()
	folder := filepath.Join(t.TempDir(), ".tenter")
	synctest.Test(t, func(t *testing.T) {
		log := netlog.NewWriter(program.RecordsFolder{Path: folder}, func(text string) { t.Error(text) }, netlog.LongestFile)
		first, second := log.Tent("1", "app"), log.Tent("2", "b\nc")
		open := netlog.Request{Address: "nrk.no", Outcome: netlog.LetThrough}
		ruled := netlog.Request{Address: "api.example.com:8443", Method: "GET", Path: "/a", Outcome: netlog.RefusedNotAllowed}
		for range 3 {
			first.Add(open)
		}
		second.Add(open)
		first.Add(ruled)
		first.Add(netlog.Request{Address: "\x1bå" + strings.Repeat("x", 300), Outcome: netlog.RefusedForm})
		want := []netlog.Line{
			{Time: begun, Folder: "app", Tent: "1", Request: open},
			{Time: begun, Folder: "b?c", Tent: "2", Request: open},
			{Time: begun, Folder: "app", Tent: "1", Request: ruled},
			{Time: begun, Folder: "app", Tent: "1", Request: netlog.Request{Address: "??" + strings.Repeat("x", 198), Outcome: netlog.RefusedForm}},
		}
		if got := allLines(t, folder); !reflect.DeepEqual(got, want) {
			t.Errorf("at once the log is\n%+v; want\n%+v", got, want)
		}

		time.Sleep(time.Minute)
		synctest.Wait()
		want = append(want, netlog.Line{Time: begun.Add(time.Minute), Folder: "app", Tent: "1", Request: open, Count: 2})
		if got := allLines(t, folder); !reflect.DeepEqual(got, want) {
			t.Errorf("after the minute the log is\n%+v; want\n%+v", got, want)
		}

		const refused, others = 150, 1100
		for i := range refused {
			first.Add(netlog.Request{Address: fmt.Sprintf("r%d.no", i), Outcome: netlog.RefusedNotListed})
		}
		for i := range others {
			first.Add(netlog.Request{Address: fmt.Sprintf("o%d.no", i), Outcome: netlog.LetThrough})
		}
		second.Add(open)
		log.Stop()
		got := allLines(t, folder)
		// A tent gets 100 lines for refusals and 1000 for the rest, and the other tent has its own.
		const linesOfMinute = 100 + 1000 + 1
		if len(got) != len(want)+linesOfMinute+1 {
			t.Fatalf("the log has %d lines; want %d", len(got), len(want)+linesOfMinute+1)
		}
		last := netlog.Line{Time: begun.Add(time.Minute), Folder: "app", Tent: "1",
			Counts: map[netlog.Outcome]int{netlog.RefusedNotListed: 50, netlog.LetThrough: 100}}
		if !reflect.DeepEqual(got[len(got)-1], last) {
			t.Errorf("the last line is %+v; want %+v", got[len(got)-1], last)
		}
	})
	if info, err := os.Stat(filepath.Join(folder, "network-2000-01-01.log")); err != nil || info.Mode() != 0o600 {
		t.Errorf("the file of the day is %v, %v; want one that only the user can read", info, err)
	}
}

func TestLogIsWrittenInTheAgreedForm(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(filepath.Join("..", "..", "examples", "network-log.json"))
	if err != nil {
		t.Fatal(err)
	}
	var example struct {
		// NamesOfDays are all of days so long ago that the log keeps none of their files.
		NamesOfDays []string `json:"names_of_days"`
		OtherNames  []string `json:"other_names"`
		Lines       []string `json:"lines"`
	}
	if err := json.Unmarshal(content, &example); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	for _, name := range slices.Concat(example.NamesOfDays, example.OtherNames) {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const linesUntilFull = 4
	synctest.Test(t, func(t *testing.T) {
		longestFile := len(strings.Join(example.Lines[:linesUntilFull], "\n") + "\n")
		log := netlog.NewWriter(program.RecordsFolder{Path: folder}, func(text string) { t.Error(text) }, int64(longestFile))
		app, other := log.Tent("1", "app"), log.Tent("2", "/home/me/docs")
		open := netlog.Request{Address: "nrk.no", Outcome: netlog.LetThrough}
		for range 3 {
			app.Add(open)
		}
		time.Sleep(1500 * time.Millisecond)
		app.Add(netlog.Request{Address: "api.example.com:8443", Method: "GET", Path: "/a", Outcome: netlog.RefusedNotAllowed})
		other.Add(netlog.Request{Outcome: netlog.RefusedForm})
		time.Sleep(time.Minute)
		app.Add(open)
		app.Add(netlog.Request{Address: "other.no", Outcome: netlog.RefusedNotListed})
		app.Add(netlog.Request{Address: "gone.no", Outcome: netlog.NotReached})
		log.Stop()
	})

	const today = "network-2000-01-01.log"
	written, err := os.ReadFile(filepath.Join(folder, today))
	if want := strings.Join(example.Lines, "\n") + "\n"; err != nil || string(written) != want {
		t.Errorf("the log is\n%s, %v; want\n%s", written, err, want)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	want := append(slices.Clone(example.OtherNames), today)
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Errorf("the log keeps the files %q; want %q", left, want)
	}
}

func TestLogLosesNoCountAndKeepsNoOldFile(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	inFolder := func(name string) string { return filepath.Join(folder, name) }
	for _, name := range []string{"network-1999-12-01.log", "network-1999-12-02.log", "network-1999-12-03.log", "network-old.log", "faults"} {
		if err := os.WriteFile(inFolder(name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	isThere := func(name string) bool {
		_, err := os.Lstat(inFolder(name))
		return err == nil
	}
	synctest.Test(t, func(t *testing.T) {
		var reported []string
		const longestFile, requests = 1000, 50
		log := netlog.NewWriter(program.RecordsFolder{Path: folder}, func(text string) { reported = append(reported, text) }, longestFile)
		if isThere("network-1999-12-01.log") || !isThere("network-1999-12-02.log") {
			t.Error("at the start the log does not keep the files of just the last 30 days")
		}
		tent := log.Tent("1", ".")
		for i := range requests {
			tent.Add(netlog.Request{Address: fmt.Sprintf("a%d.no", i), Outcome: netlog.LetThrough})
		}
		if info, err := os.Stat(inFolder("network-2000-01-01.log")); err != nil || info.Size() > 2*longestFile {
			t.Errorf("the full file is %v, %v; want it to stay near %d bytes", info, err, longestFile)
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if isThere("network-1999-12-02.log") || !isThere("network-1999-12-03.log") || !isThere("network-old.log") || !isThere("faults") {
			t.Error("on the new day the log does not remove just its own file that is too old")
		}
		got := allLines(t, folder)
		full := 0
		for _, line := range got {
			if line.IsFull {
				full++
			}
		}
		if counts := countRequests(got); full != 1 || counts[netlog.LetThrough] != requests {
			t.Errorf("the full log says %d times that it is full, and tells about %v; want once, and %d let through", full, counts, requests)
		}

		// Something else has the name of the day's file for a while.
		const today = "network-2000-01-02.log"
		if err := os.Mkdir(inFolder(today), 0o700); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			tent.Add(netlog.Request{Address: "nrk.no", Outcome: netlog.LetThrough})
			tent.Add(netlog.Request{Address: "other.no", Outcome: netlog.RefusedNotListed})
		}
		if err := os.Remove(inFolder(today)); err != nil {
			t.Fatal(err)
		}

		// The last line is cut off, and made whole again once the lines after it are written.
		tent.Add(netlog.Request{Address: "one.no", Outcome: netlog.LetThrough})
		whole, err := os.ReadFile(inFolder(today))
		if err != nil {
			t.Fatal(err)
		}
		cut := whole[:len(whole)-30]
		if err := os.WriteFile(inFolder(today), cut, 0o600); err != nil {
			t.Fatal(err)
		}
		tent.Add(netlog.Request{Address: "two.no", Outcome: netlog.LetThrough})
		tent.Add(netlog.Request{Address: "three.no", Outcome: netlog.LetThrough})
		log.Stop()
		written, err := os.ReadFile(inFolder(today))
		if err != nil {
			t.Fatal(err)
		}
		added, beginsNewLine := bytes.CutPrefix(written, slices.Concat(cut, []byte("\n")))
		if !beginsNewLine {
			t.Fatalf("after a cut line the log is\n%s; want the next request on a new line", written)
		}
		if err := os.WriteFile(inFolder(today), slices.Concat(whole, added), 0o600); err != nil {
			t.Fatal(err)
		}
		got = allLines(t, folder)
		want := map[netlog.Outcome]int{netlog.LetThrough: requests + 6, netlog.RefusedNotListed: 3}
		if counts := countRequests(got); !reflect.DeepEqual(counts, want) {
			t.Errorf("the log tells about %v; want %v", counts, want)
		}
		if len(reported) != 1 || !strings.Contains(reported[0], today+" must be an ordinary file: remove it") {
			t.Errorf("reported %q; want the reason once", reported)
		}
	})
}

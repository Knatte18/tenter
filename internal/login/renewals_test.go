// renewals_test.go tests when login files are renewed and how long requests wait for that, and which programs may do it.

package login_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
)

// renewedFile is a login file that one tent uses, in a world with a clock of its own.
type renewedFile struct {
	*login.Renewals
	login *place.Login
	// renew is what a try does. It returns what went wrong.
	renew func() string
	tries atomic.Int32
	// slept is how far the wall clock is ahead of the clock that stands still while the machine sleeps.
	slept   atomic.Int64
	reports atomic.Int32
}

// now returns the time of the wall clock.
func (file *renewedFile) now() time.Time {
	return time.Now().Add(time.Duration(file.slept.Load()))
}

// setEnd writes the file with a key that ends after left.
func (file *renewedFile) setEnd(t *testing.T, left time.Duration) {
	t.Helper()
	content := fmt.Sprintf(`{"end": %d}`, file.now().Add(left).UnixMilli())
	if err := os.WriteFile(file.login.File, []byte(content), 0o600); err != nil {
		t.Error(err)
	}
}

func TestLoginIsRenewedInTimeAndRequestsWaitForIt(t *testing.T) {
	t.Parallel()
	const hour = time.Hour
	helps := func(t *testing.T, file *renewedFile) func() string {
		return func() string { file.setEnd(t, hour); return "" }
	}
	helpsLate := func(t *testing.T, file *renewedFile) func() string {
		return func() string { time.Sleep(20 * time.Second); return helps(t, file)() }
	}
	neverHelps := func(*testing.T, *renewedFile) func() string { return func() string { return "it did not help" } }
	mustTry := func(t *testing.T, file *renewedFile, want int32) {
		t.Helper()
		synctest.Wait()
		if tries := file.tries.Load(); tries != want {
			t.Errorf("there were %d tries; want %d", tries, want)
		}
	}
	mustWait := func(t *testing.T, file *renewedFile, want error, least, most time.Duration) {
		t.Helper()
		begun := time.Now()
		err := file.Wait(t.Context(), file.login)
		if took := time.Since(begun); !errors.Is(err, want) || took < least || took > most {
			t.Errorf("a request got %v after %v; want %v after %v to %v", err, took, want, least, most)
		}
	}
	tests := []struct {
		name string
		// left is how long the key lasts when the tent starts.
		left  time.Duration
		renew func(*testing.T, *renewedFile) func() string
		check func(*testing.T, *renewedFile)
	}{
		{"three minutes before the end", 10 * time.Minute, helps, func(t *testing.T, file *renewedFile) {
			time.Sleep(7*time.Minute - time.Second)
			mustTry(t, file, 0)
			time.Sleep(11 * time.Second)
			mustTry(t, file, 1)
			time.Sleep(50 * time.Minute)
			mustTry(t, file, 1)
		}},
		{"at once for a request", -hour, helps, func(t *testing.T, file *renewedFile) {
			mustWait(t, file, nil, 0, time.Second)
			mustTry(t, file, 1)
		}},
		{"late for a request", -hour, helpsLate, func(t *testing.T, file *renewedFile) {
			mustWait(t, file, nil, 19*time.Second, 21*time.Second)
			mustTry(t, file, 1)
		}},
		{"never", -hour, neverHelps, func(t *testing.T, file *renewedFile) {
			mustWait(t, file, login.ErrStillRenewing, 30*time.Second, 31*time.Second)
			time.Sleep(5 * time.Minute)
			mustWait(t, file, login.ErrNotRenewed, 0, 0)
			before := file.tries.Load()
			// The tries begin at most twice a minute, and at most every five minutes after the first five.
			if before < 8 || before > 12 {
				t.Errorf("there were %d tries in the first minutes; want about 10", before)
			}
			time.Sleep(20 * time.Minute)
			if later := file.tries.Load() - before; later < 3 || later > 5 {
				t.Errorf("there were %d tries in the next 20 minutes; want about 4", later)
			}
			if reports := file.reports.Load(); reports != 1 {
				t.Errorf("the same fault was reported %d times; want once", reports)
			}
			file.setEnd(t, hour)
			mustWait(t, file, nil, 0, 0)
		}},
		{"outside, by someone who logs in", -hour, neverHelps, func(t *testing.T, file *renewedFile) {
			time.AfterFunc(5*time.Second, func() { file.setEnd(t, hour) })
			mustWait(t, file, nil, 5*time.Second, 6*time.Second)
		}},
		{"after the machine slept past the end", hour, helps, func(t *testing.T, file *renewedFile) {
			time.Sleep(time.Minute)
			mustTry(t, file, 0)
			file.slept.Add(int64(8 * hour))
			mustWait(t, file, nil, 0, time.Second)
			mustTry(t, file, 1)
		}},
		{"after the machine slept in the middle of the tries", -hour, neverHelps, func(t *testing.T, file *renewedFile) {
			time.Sleep(2 * time.Minute)
			file.slept.Add(int64(8 * hour))
			mustWait(t, file, login.ErrStillRenewing, 30*time.Second, 31*time.Second)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			folder, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				file := &renewedFile{login: &place.Login{File: filepath.Join(folder, "login.json"),
					Expires: []string{"end"}, Renew: []string{"renewer"}}}
				file.renew = tt.renew(t, file)
				file.Renewals = &login.Renewals{
					Renew: func(string, []string) string {
						file.tries.Add(1)
						return file.renew()
					},
					Report: func(string) { file.reports.Add(1) },
					Now:    file.now,
					Guard:  func(work func()) { work() },
				}
				file.setEnd(t, tt.left)
				release := file.Use(place.List{Entries: []place.Entry{{Login: file.login}}})
				defer release()
				tt.check(t, file)
			})
		})
	}
}

func TestRenewProgramThatAnAgentCouldReplaceIsRefused(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"agent/deep", "safe"} {
		if err := os.MkdirAll(filepath.Join(base, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"safe/plain": "#! /bin/sh -e\n", "safe/by-agent": "#!" + base + "/agent/run -x\n", "agent/run": "",
		"safe/by-script": "#!" + base + "/safe/by-agent", "safe/run": "", "safe/relative": "#!sh\n",
		"safe/by-none": "#!" + base + "/none\n",
	} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// An agent can replace agent/deep by a link, and then decides where the way goes on.
	for name, target := range map[string]string{"safe/through": base + "/agent/deep/../../safe/run", "agent/to-safe": "../safe/run"} {
		if err := os.Symlink(target, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	writer := login.Writer{
		Tent: &camp.CampTent{Tent: camp.Tent{ProcessID: 7}, Camp: camp.Camp{TenterFolder: "/other/_tenter"}},
		List: place.List{Widest: []place.Place{
			{Path: base, Kind: place.Read},
			{Path: base + "/agent", Kind: place.Write, Decider: place.Position{File: "policy", Line: 3}}}},
	}
	const byAgent = "in the camp of /other/_tenter, opens for writing (policy:3)"
	for _, tt := range []struct {
		// command and program have BASE for the test's folder.
		command string
		program string
		// reason is part of the error, and empty when the program can be started.
		reason string
	}{
		{"plain ok", "BASE/safe/plain", ""},
		{"BASE/safe/run", "BASE/safe/run", ""},
		{"by-agent", "", byAgent},
		{"by-script", "", byAgent},
		{"through", "", byAgent},
		{"BASE/agent/to-safe", "", byAgent},
		{"relative", "", "by its full path"},
		{"by-none", "", "not on this machine"},
		{"gone", "", "gone is not a program"},
	} {
		inBase := func(text string) string { return strings.ReplaceAll(text, "BASE", base) }
		program, err := login.CheckProgram(strings.Fields(inBase(tt.command)), "relative:"+base+"/safe", []login.Writer{writer})
		if tt.reason == "" && (err != nil || program != inBase(tt.program)) {
			t.Errorf("CheckProgram(%s) = %q, %v; want %q", tt.command, program, err, inBase(tt.program))
		}
		if tt.reason != "" && (err == nil || !strings.Contains(err.Error(), tt.reason)) {
			t.Errorf("CheckProgram(%s): error = %v; want it to name %q", tt.command, err, tt.reason)
		}
		if isOpen := errors.As(err, new(*login.OpenProgramError)); isOpen != (tt.reason == byAgent) {
			t.Errorf("CheckProgram(%s): error = %v; an OpenProgramError: %v", tt.command, err, isOpen)
		}
	}
}

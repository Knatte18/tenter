// helper_test.go tests the daemon's side of the messages to a helper, and how it serves tents with helpers.
// The test binary stands in for each helper.

package program

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/place"
)

// standInArgument is the first argument that makes the test binary stand in for a helper.
const standInArgument = "stand-in-helper"

// The ways in which the test binary stands in for a helper.
const (
	// standInReplies writes each line that it reads to a file, and replies to it with the next of the replies.
	standInReplies = "replies"
	// standInSleeps is ready, and then reads nothing and does not end.
	standInSleeps = "sleeps"
	// standInEnds writes a line to its errors and ends.
	standInEnds = "ends"
)

// relayWord begins the word of a stand-in that a daemon starts, and whose part the test plays.
const relayWord = "relay-"

const readyAnswer = `{"version":1,"refusal":null}`

// lastReport is what a stand-in that replies says once the daemon sends no more. Its text is "ending".
const lastReport = `{"message":"report","text":"ZW5kaW5n"}`

func TestMain(m *testing.M) {
	if len(os.Args) == 4 && strings.HasPrefix(os.Args[1], relayWord) {
		relay(filepath.Join(os.Args[2], os.Args[1]))
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == standInArgument {
		standIn(os.Args[2], os.Args[3:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// standIn is a helper that behaves in the way given. The arguments of one that replies are the file and the replies.
func standIn(way string, arguments []string) {
	if way == standInEnds {
		_, _ = io.WriteString(os.Stderr, "no such word\n")
		os.Exit(1)
	}
	socket, err := net.FileConn(os.NewFile(3, "daemon"))
	if err != nil {
		panic(err)
	}
	lines := bufio.NewReader(socket)
	if way == standInSleeps {
		_, _ = lines.ReadBytes('\n')
		_, _ = io.WriteString(socket, readyAnswer+"\n")
		time.Sleep(time.Hour)
		return
	}
	read, err := os.Create(arguments[0])
	if err != nil {
		panic(err)
	}
	replies := arguments[1:]
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			_, _ = io.WriteString(socket, lastReport+"\n")
			return
		}
		if _, err := read.Write(line); err != nil {
			panic(err)
		}
		if len(replies) > 0 {
			_, _ = io.WriteString(socket, replies[0]+"\n")
			replies = replies[1:]
		}
	}
}

// relay carries what passes between the daemon and the socket at path, until the daemon closes its end.
func relay(path string) {
	daemon, err := net.FileConn(os.NewFile(3, "daemon"))
	if err != nil {
		panic(err)
	}
	test, err := net.Dial("unix", path)
	if err != nil {
		panic(err)
	}
	go func() { _, _ = io.Copy(daemon, test) }()
	_, _ = io.Copy(test, daemon)
}

// playedHelper is the test's end of a helper of a daemon.
type playedHelper struct {
	connection net.Conn
	lines      *bufio.Reader
}

// playHelper waits at path for a stand-in, answers that it is ready, and then gives the helper to play.
func playHelper(t *testing.T, path string) <-chan playedHelper {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	played := make(chan playedHelper, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		one := playedHelper{connection: connection, lines: bufio.NewReader(connection)}
		// A failure here shows as a daemon that does not start.
		_ = connection.SetDeadline(time.Now().Add(time.Minute))
		_, _ = one.lines.ReadBytes('\n')
		_, _ = io.WriteString(connection, readyAnswer+"\n")
		played <- one
	}()
	return played
}

// expect reads the next message of the daemon, which must be of the kind given, and returns its tent as it is written.
func (one playedHelper) expect(t *testing.T, kind string) string {
	t.Helper()
	line, err := one.lines.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read the message %s: %v", kind, err)
	}
	var message struct{ Message, Tent string }
	if err := json.Unmarshal(line, &message); err != nil || message.Message != kind {
		t.Fatalf("the daemon said %s, %v; want the message %s", line, err, kind)
	}
	return message.Tent
}

// answer says about the tent that it is served, when refusal is null, or why it is not.
func (one playedHelper) answer(t *testing.T, tent, refusal string) {
	t.Helper()
	_, err := fmt.Fprintf(one.connection, `{"message":"serves","tent":%q,"refusal":%s}`+"\n", tent, refusal)
	if err != nil {
		t.Fatal(err)
	}
}

// playedDaemon is a daemon with two helpers that the test plays, and a live tent that it has not been asked to serve.
type playedDaemon struct {
	all           *served
	held          *heldCamp
	camps         camp.Camps
	faults        faultFile
	first, second playedHelper
	// askedToEnd asks the daemon to end.
	askedToEnd context.CancelFunc
	ctx        context.Context
	// maker is the process that the tent lives by.
	maker *exec.Cmd
	tent  string
}

const playedTenterFolder, playedPath = "/home/me/Code/webshop/_tenter", "/home/me/Code/webshop"

// startPlayedDaemon returns a serving daemon, and locks the test to its thread, which the helpers live by.
func startPlayedDaemon(t *testing.T) *playedDaemon {
	t.Helper()
	// The folder that the test framework makes has a path too long for a socket.
	folder, err := os.MkdirTemp("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(folder); err != nil {
			t.Error(err)
		}
	})
	daemon := &playedDaemon{camps: camp.Camps{Folder: filepath.Join(folder, "tenter")}}
	replacement, err := daemon.camps.Replace(playedTenterFolder, playedPath)
	if err != nil {
		t.Fatal(err)
	}
	replacement.Release()
	if daemon.held, err = hold(replacement.Folder); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.held.release)
	first := playHelper(t, filepath.Join(replacement.Folder, relayWord+"first"))
	second := playHelper(t, filepath.Join(replacement.Folder, relayWord+"second"))
	daemon.ctx, daemon.askedToEnd = context.WithCancel(context.Background())
	t.Cleanup(daemon.askedToEnd)
	daemon.faults = faultFile{records: RecordsFolder{Path: filepath.Join(folder, ".tenter")}}
	settings := Settings{Renewer: os.Args[0], Guard: []string{os.Args[0], relayWord + "first"},
		Proxy: []string{os.Args[0], relayWord + "second"}, Waits: Waits{Answer: time.Minute, End: time.Minute}}
	runtime.LockOSThread()
	daemon.all, err = beginServing(daemon.ctx, Place{CampFolder: replacement.Folder, Records: daemon.faults.records.Path},
		settings, nil, daemon.held, daemon.faults)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.all.end)
	daemon.first, daemon.second = <-first, <-second

	daemon.maker = exec.Command("sleep", "60")
	if err := daemon.maker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Both fail for a process that the test has ended.
		_ = daemon.maker.Process.Kill()
		_ = daemon.maker.Wait()
	})
	// The key ends in the year 2100, so that nothing is renewed.
	loginFile := filepath.Join(folder, "login.json")
	if err := os.WriteFile(loginFile, []byte(`{"token": "KEY", "end": 4102444800}`), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := place.List{Entries: []place.Entry{
		{Host: "api.example.com", Port: 443, Login: &place.Login{File: loginFile, Key: []string{"token"},
			Header: "Authorization", Expires: []string{"end"}, Renew: []string{"shop", "login"}}},
		{Host: "open.example.com", Port: 443},
	}}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	own, err := daemon.camps.AddTent(playedTenterFolder, camp.Tent{ProcessID: daemon.maker.Process.Pid}, list,
		func([]byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := own.Remove(); err != nil {
			t.Error(err)
		}
	})
	daemon.tent = own.Name()
	return daemon
}

// ask asks the daemon to serve its tent, and gives the result when there is one.
func (daemon *playedDaemon) ask() <-chan error {
	result := make(chan error, 1)
	go func() { result <- AskToServe(daemon.all.campFolder, daemon.tent) }()
	return result
}

func TestTentIsServedOnlyByEveryHelper(t *testing.T) {
	t.Parallel()
	refusedFor := func(t *testing.T, err error, reason string) {
		t.Helper()
		var refused *NotServedError
		if !errors.As(err, &refused) || refused.Reason != reason {
			t.Errorf("AskToServe = %v; want a refusal for %q", err, reason)
		}
	}
	t.Run("one refuses the tent", func(t *testing.T) {
		t.Parallel()
		daemon := startPlayedDaemon(t)
		result := daemon.ask()
		daemon.first.answer(t, daemon.first.expect(t, "serve"), `"bm8gZG9vcg=="`)
		daemon.second.answer(t, daemon.second.expect(t, "serve"), "null")

		refusedFor(t, <-result, "no door")
		daemon.second.expect(t, "forget")
	})
	t.Run("one never answers", func(t *testing.T) {
		t.Parallel()
		daemon := startPlayedDaemon(t)
		daemon.all.helpers[1].waits.Answer = 100 * time.Millisecond
		result := daemon.ask()
		daemon.first.answer(t, daemon.first.expect(t, "serve"), "null")

		reason := daemon.held.waitUntilGone(daemon.ctx.Done(), daemon.all.failed, daemon.faults)
		if want := "its helper tenter-proxy failed: it gave no answer in time"; reason != want {
			t.Errorf("waitUntilGone = %q; want %q", reason, want)
		}
		refusedFor(t, <-result, "it gave no answer in time")
	})
	t.Run("the tent ends before the answer comes", func(t *testing.T) {
		t.Parallel()
		daemon := startPlayedDaemon(t)
		result := daemon.ask()
		first, second := daemon.first.expect(t, "serve"), daemon.second.expect(t, "serve")
		// This waits for the lock on all camps, which the daemon must not hold while it waits for its helpers.
		if live, err := daemon.camps.AllLiveTents(); err != nil || len(live) != 1 {
			t.Fatalf("AllLiveTents = %v, %v; want the one tent", live, err)
		}
		if err := daemon.maker.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		// It ends by the signal, which is no failure here.
		_ = daemon.maker.Wait()
		daemon.first.answer(t, first, "null")
		daemon.second.answer(t, second, "null")

		refusedFor(t, <-result, "the tent has ended")
		daemon.first.expect(t, "forget")
		daemon.second.expect(t, "forget")
	})
	t.Run("the daemon is asked to end during the wait", func(t *testing.T) {
		t.Parallel()
		daemon := startPlayedDaemon(t)
		result := daemon.ask()
		daemon.first.expect(t, "serve")
		daemon.askedToEnd()

		var refused *NotServedError
		if err := <-result; err == nil || errors.As(err, &refused) || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("AskToServe = %v; want no answer, and at once", err)
		}
	})
}

func TestProxyWaitsOnlyForLoginsThatAreRenewed(t *testing.T) {
	t.Parallel()
	daemon := startPlayedDaemon(t)
	result := daemon.ask()
	daemon.first.answer(t, daemon.first.expect(t, "serve"), "null")
	tent := daemon.second.expect(t, "serve")
	daemon.second.answer(t, tent, "null")
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	wait := func(number int, tent string, entry int) {
		t.Helper()
		_, err := fmt.Fprintf(daemon.second.connection,
			`{"message":"wait","number":%d,"tent":%q,"entry":%d}`+"\n", number, tent, entry)
		if err != nil {
			t.Fatal(err)
		}
	}

	wait(7, tent, 0)
	if got, err := daemon.second.lines.ReadString('\n'); got != `{"message":"waited","number":7,"result":"renewed"}`+"\n" {
		t.Errorf("about a key that has not expired, the daemon said %q, %v; want that it is renewed", got, err)
	}
	wait(8, "Z29uZQ==", 0)
	if got, err := daemon.second.lines.ReadString('\n'); got != `{"message":"waited","number":8,"result":"still-renewing"}`+"\n" {
		t.Errorf("about a tent that is gone, the daemon said %q, %v; want that it is still being renewed", got, err)
	}
	wait(9, tent, 1)
	reason := daemon.held.waitUntilGone(daemon.ctx.Done(), daemon.all.failed, daemon.faults)
	if want := "its helper tenter-proxy failed: it asked about an entry without a login that is renewed"; reason != want {
		t.Errorf("waitUntilGone = %q; want %q", reason, want)
	}
}

// startStandIn starts the test binary as a helper of the kind given, whose command it sets.
// It locks the test to its thread, which the helper lives by.
func startStandIn(t *testing.T, kind helperKind, lock *os.File, waits Waits, report func(string),
	arguments ...string) *helper {
	t.Helper()
	runtime.LockOSThread()
	kind.command = append([]string{os.Args[0], standInArgument}, arguments...)
	one, err := startHelper(kind, lock, waits, report, func(work func()) { work() })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { endHelpers([]*helper{one}, 0) })
	return one
}

func TestMessagesToAHelperHaveTheAgreedForm(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(filepath.Join("..", "..", "examples", "messages-of-the-helpers.json"))
	if err != nil {
		t.Fatal(err)
	}
	var example map[string]map[string]json.RawMessage
	if err := json.Unmarshal(content, &example); err != nil {
		t.Fatal(err)
	}
	said := func(name string) string {
		var line bytes.Buffer
		if err := json.Compact(&line, example["helper"][name]); err != nil {
			t.Fatal(err)
		}
		return line.String()
	}
	renewed := func(tent string, entry int) (WaitResult, error) {
		if tent != "shop" || entry != 0 {
			t.Errorf("the proxy waits for the entry %d of %q; want the first of shop", entry, tent)
		}
		return Renewed, nil
	}
	tests := []struct {
		name    string
		kind    helperKind
		replies []string
		// messages holds where in the example each message is that the helper must read.
		messages [][2]string
	}{
		{"guard", helperKind{environment: []string{"HOME=/home/me"}, askToServe: askGuard},
			[]string{said("ready"), said("report") + "\n" + said("serves"), said("refused")},
			[][2]string{{"guard", "first"}, {"guard", "serve"}, {"guard", "serve"}, {"daemon", "forget"}}},
		// The report follows the answer to the wait, so that the order of the messages is known.
		{"proxy", helperKind{askToServe: askProxy, waitForLogin: renewed},
			[]string{said("ready"), said("wait") + "\n" + said("serves"), said("report"), said("refused")},
			[][2]string{{"proxy", "first"}, {"proxy", "serve"}, {"daemon", "waited"}, {"proxy", "serve"}, {"daemon", "forget"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines := talkWithStandIn(t, tt.kind, said("not_ready"), tt.replies)
			if len(lines) != len(tt.messages) {
				t.Fatalf("the helper read %d lines; want %d", len(lines), len(tt.messages))
			}
			for i, at := range tt.messages {
				var got, want map[string]any
				err := errors.Join(json.Unmarshal([]byte(lines[i]), &got), json.Unmarshal(example[at[0]][at[1]], &want))
				if err != nil {
					t.Fatal(err)
				}
				// The finished list has an example of its own, and an empty object stands for it in this one.
				if list, isList := got["list"].(map[string]any); isList && len(list) > 0 {
					got["list"] = map[string]any{}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("message %s = %v; want %v", at, got, want)
				}
			}
		})
	}
}

// talkWithStandIn has a stand-in of the kind given serve a tent and refuse it the next time, and returns what it read.
// The stand-in says replies. Another one says notReady, and must then count as not ready.
func talkWithStandIn(t *testing.T, kind helperKind, notReady string, replies []string) []string {
	t.Helper()
	lock, err := os.Create(filepath.Join(t.TempDir(), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	waits := Waits{Answer: time.Minute, End: time.Minute}
	reports := make(chan string, 1)
	read := filepath.Join(t.TempDir(), "read")
	one := startStandIn(t, kind, lock, waits, func(text string) { reports <- text },
		append([]string{standInReplies, read}, replies...)...)
	ctx := context.Background()
	policy := "/home/me/Code/webshop/_tenter/policy.yaml"
	tent := helperTent{
		name:         "shop",
		socketFolder: "/run/user/1000/tenter/0123456789ab/shop",
		bwrap:        "/usr/bin/bwrap",
		git:          "/usr/bin/git",
		list: place.List{
			StartFolder:   "/home/me/Code/webshop/app",
			ProjectFolder: "/home/me/Code/webshop",
			Network:       []place.Address{{Host: "nrk.no", Port: 443, Decider: place.Position{File: policy, Line: 3}}},
			Entries: []place.Entry{{Host: "api.example.com", Port: 443, Decider: place.Position{File: policy, Line: 4},
				Variable: "SHOP_URL", LocalPort: 28129, Allow: []place.Request{{Method: "GET", Path: "/"}},
				Login: &place.Login{File: "/home/me/.shop/login.json", Key: []string{"token"}, Header: "Authorization",
					Expires: []string{"end"}, Renew: []string{"shop", "login"},
					RenewEnvironment: []place.Variable{{Name: "SHOP_SECRET", Value: "secret"}}}}},
			FalseKey: "FALSEKEY234567",
			// No helper but the git guard may know the home folder.
			Home: "/home/me",
		},
	}

	if err := one.waitUntilReady(ctx); err != nil {
		t.Fatal(err)
	}
	if err := one.serve(ctx, tent); err != nil {
		t.Error(err)
	}
	if got, want := <-reports, "a command of git was not cleared up after"; got != want {
		t.Errorf("report = %q; want %q", got, want)
	}
	const refusal = "the socket folder is gone"
	if err := one.serve(ctx, tent); err == nil || err.Error() != refusal {
		t.Errorf("serve of a refused tent = %v; want %q", err, refusal)
	}
	one.forget(tent.name)
	endHelpers([]*helper{one}, time.Minute)
	select {
	case got := <-reports:
		if got != "ending" {
			t.Errorf("report of an ending helper = %q; want %q", got, "ending")
		}
	default:
		t.Error("the report of an ending helper is not taken")
	}

	other := startStandIn(t, kind, lock, waits, func(string) {}, standInReplies, filepath.Join(t.TempDir(), "read"), notReady)
	const unready = "the camp daemon is of another version of tenter than the program that helps it"
	if err := other.waitUntilReady(ctx); err == nil || err.Error() != unready {
		t.Errorf("waitUntilReady = %v; want %q", err, unready)
	}
	written, err := os.ReadFile(read)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(written), "\n"), "\n")
}

func TestHelperThatFailsSaysWhy(t *testing.T) {
	t.Parallel()
	const short = 100 * time.Millisecond
	replies := func(lines ...string) []string { return append([]string{standInReplies}, lines...) }
	tests := []struct {
		name      string
		arguments []string
		// answer is the wait for the helper to be ready, and later that for each step after it.
		answer, later time.Duration
		// list makes the tent's list larger than a socket holds.
		isLarge bool
		want    string
		hasFail bool
	}{
		{"not ready", replies(`{"version":1,"refusal":"bm8gZ2l0"}`), time.Minute, time.Minute, false, "no git", false},
		{"refuses a tent", replies(readyAnswer, `{"message":"serves","tent":"c2hvcA==","refusal":"bm8gZG9vcg=="}`),
			time.Minute, time.Minute, false, "no door", false},
		{"never answers", replies(), short, short, false, "no answer in time", true},
		{"never reads a large list", []string{standInSleeps}, time.Minute, short, true, "reads no more", true},
		{"another version", replies(`{"version":2,"refusal":null}`), time.Minute, time.Minute, false,
			"another version", true},
		{"asks about a login as a guard", replies(readyAnswer, `{"message":"wait","number":1,"tent":"c2hvcA==","entry":0}`),
			time.Minute, time.Minute, false, "is not to know of any", true},
		{"ends by itself", []string{standInEnds}, time.Minute, time.Minute, false, "no such word", true},
		{"ignores the closing of its socket", []string{standInSleeps}, time.Minute, time.Minute, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			lock, err := camp.LockFolder(folder)
			if err != nil {
				t.Fatal(err)
			}
			arguments := tt.arguments
			if arguments[0] == standInReplies {
				read := filepath.Join(t.TempDir(), "read")
				arguments = append([]string{standInReplies, read}, arguments[1:]...)
			}
			waits := Waits{Answer: tt.answer, End: time.Minute}
			one := startStandIn(t, helperKind{askToServe: askGuard}, lock.File(), waits, func(string) {}, arguments...)
			lock.Release()

			tent := helperTent{name: "shop"}
			if tt.isLarge {
				tent.list = place.List{Notes: []string{strings.Repeat("a", 4<<20)}}
			}
			err = one.waitUntilReady(context.Background())
			one.waits.Answer = tt.later
			// A helper that sleeps is served no tent but the large one, since it answers none.
			if err == nil && (tt.arguments[0] != standInSleeps || tt.isLarge) {
				err = one.serve(context.Background(), tent)
			}
			switch {
			case tt.want == "":
				if err != nil {
					t.Errorf("error = %v; want none", err)
				}
				if lockIsFree(folder, 0) {
					t.Error("the lock is free; want it held by the helper")
				}
			case err == nil || !strings.Contains(err.Error(), tt.want):
				t.Errorf("error = %v; want one that says %q", err, tt.want)
			}
			if got := len(one.failed) == 1; got != tt.hasFail {
				t.Errorf("the helper has failed = %v; want %v", got, tt.hasFail)
			}

			endHelpers([]*helper{one}, short)
			if one.command.ProcessState == nil {
				t.Error("the process is not waited for")
			}
			if !lockIsFree(folder, time.Minute) {
				t.Error("the lock is still held; want it free")
			}
		})
	}
}

// lockIsFree reports whether the lock of folder can be taken, and looks again for as long as wait.
func lockIsFree(folder string, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Millisecond) {
		lock, err := camp.LockFolder(folder)
		if err == nil {
			lock.Release()
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

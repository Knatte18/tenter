// update_test.go tests that a camp goes on when tenter is updated, and what comes of its live tents.

package cli_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// oldExamples is the folder with files as v1.1.0 wrote them.
var oldExamples = filepath.Join("..", "..", "examples", "v1.1.0")

// readOldForm returns what the example called name holds in base64.
func readOldForm(t *testing.T, name string) []byte {
	t.Helper()
	content, err := base64.StdEncoding.DecodeString(strings.TrimSpace(readFile(t, filepath.Join(oldExamples, name+".base64"))))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// mustWrite puts content in the file at path.
func mustWrite(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// answerInPlaceOfDaemon takes the place of the camp's daemon at its socket.
// It refuses the tent for the reason that refuse returns for the version and the tent's name in the request.
// It says that it serves the tent when that reason is empty.
// It ends when the listener is closed, which removes the socket.
func answerInPlaceOfDaemon(t *testing.T, socket string, refuse func(version int, tent string) string) net.Listener {
	t.Helper()
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			var asked struct {
				Version int    `json:"version"`
				Tent    string `json:"tent"`
			}
			if err := json.NewDecoder(connection).Decode(&asked); err == nil {
				reason := refuse(asked.Version, asked.Tent)
				_ = json.NewEncoder(connection).Encode(map[string]any{"serves": reason == "", "reason": reason})
			}
			connection.Close()
		}
	}()
	return listener
}

// startWithListOf starts a tent and gives it the finished list that a release would have written for it.
// The version is that of the list: 9 for v1.5.0, or 10 for v1.6.0.
// ask has the tent get an address, commit in the repository main, or run greet outside, and returns what came of it.
func startWithListOf(t *testing.T, project *tenttest.Project, version int) (ask func(line string) string) {
	t.Helper()
	tent, ask := startAsker(t, project, `while read -r asked; do
	if [ "$asked" = commit ]; then
		git -C main commit --quiet --allow-empty -m x 2> /tmp/said
		echo "$? $(cat /tmp/said)"
	elif [ "$asked" = greet ]; then
		echo "$(tenter outside greet < /dev/null 2>&1)"
	else
		"$@" "$asked"
	fi
done`, "fetch")
	if got := ask("commit"); got != "0 \n" {
		t.Errorf("a commit before the update gave %q; want 0", got)
	}
	record, _ := recordOf(t, project, tent)
	file := filepath.Join(filepath.Dir(record), "list")
	list := map[string]any{}
	if err := json.Unmarshal([]byte(readFile(t, file)), &list); err != nil {
		t.Fatal(err)
	}
	list["version"] = version
	delete(list, "links_out")
	delete(list, "files_to_make")
	delete(list, "memory")
	if version == 9 {
		delete(list, "outside")
	}
	content, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, file, content)
	return ask
}

func TestCampOfTheVersionBeforeGoesOnAfterUp(t *testing.T) {
	t.Parallel()
	const address, refused = "http://old.example.com/", "network: [old.example.com:80]"
	project := tenttest.NewCamp(t, `write: [.]
packs: [git]
git: [add, commit]
env: [MODE=a]
outside:
  greet: echo hello there
network:
  - open.example.com
  - open.example.com:80
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [GET /first]
    login: {file: ~/login.json, key: token}`)
	routeToServer(t, project, "old.example.com", "23.1.2.3")
	routeToServer(t, project, "open.example.com", "23.1.2.4")
	project.WriteHome(t, ".gitconfig", "[user]\n\tname = You\n\temail = you@example.com\n")
	project.MakeRepository(t, "main")
	askWithOutside := startWithListOf(t, project, 10)
	keepNetwork := []struct {
		release string
		ask     func(line string) string
	}{
		{"v1.5.0", startWithListOf(t, project, 9)},
		{"v1.6.0", askWithOutside},
	}
	tent, fetch := startFetcher(t, project)
	if got := fetch(address); !strings.Contains(got, refused) {
		t.Errorf("by its own list, the tent got %s; want %q in it", got, refused)
	}

	// The live tent gets the record of the example, whose list opens every address.
	record, holds := recordOf(t, project, tent)
	content, err := os.ReadFile(filepath.Join(oldExamples, "tent.json"))
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]any{}
	if err := json.Unmarshal(content, &old); err != nil {
		t.Fatal(err)
	}
	old["process_id"] = holds["process_id"]
	if content, err = json.Marshal(old); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, record, content)
	mustWrite(t, filepath.Join(filepath.Dir(record), "list"), readOldForm(t, "finished-list"))

	// The daemons of these versions are that of v1.1.0, one that carries the network traffic itself, and the last in Go.
	// The newest takes no proposals.
	socket := filepath.Join(project.CampFolder(t), "socket")
	for _, version := range []int{1, 3, 4, 5} {
		daemon := answerInPlaceOfDaemon(t, socket, func(asked int, _ string) string {
			if asked == version {
				return ""
			}
			return "it is of another version of tenter, so run tenter up"
		})
		mustRefuse(t, project, "the camp daemon does not serve the tent: it is of another version of tenter, so run tenter up", "run", "true")
		daemon.Close()
	}

	// The daemon of v1.3.0 takes the request, but not the list of the new tent.
	const unread = "/list cannot be read: the finished list has version 14 and not 8 at line 1 column 13"
	daemon := answerInPlaceOfDaemon(t, socket, func(_ int, tent string) string {
		return filepath.Join(filepath.Dir(socket), "tents", tent) + unread
	})
	output, code := project.Tenter(t, "run", "true")
	if want := unread + ": run tenter up to replace the daemon\n"; code != 125 || !strings.HasSuffix(output, want) {
		t.Errorf("with the daemon of v1.3.0, tenter run ended with %d and said %q; want 125 and %q at the end", code, output, want)
	}
	daemon.Close()

	// Logins that were settled in a form that is no longer read count as not settled.
	settledFile := filepath.Join(project.CampFolder(t), "logins")
	settled, err := os.ReadFile(settledFile)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, settledFile, readOldForm(t, "settled-logins"))
	const ofOtherVersion = " was written by another version of tenter"
	mustRefuse(t, project, "what is settled cannot be read: "+settledFile+ofOtherVersion+": run tenter up to look at it and settle it",
		"run", "true")
	mustEndWith(t, project, 3, "the logins and commands above are not settled, and there is no terminal to ask in", "up")
	said := project.MustRun(t, "up", "--yes")
	for _, want := range []string{
		settledFile + ofOtherVersion + ", so each login, each command under outside and each address to push to needs your yes once more",
		"the login for api.example.com:443 in " + filepath.Join(project.Folder, "_tenter", "policy.yaml") + " is new",
		"was made by another version of tenter, so it has no network and no commits until you start it again",
		"does not say where its agent can write, so no login is renewed and nothing is pushed while it lives",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("tenter up said %q; want %q about the old tents", said, want)
		}
	}
	const lostGit = "was made by an older version of tenter, so the commands of its git door fail until you start it again"
	if got := strings.Count(said, lostGit); got != len(keepNetwork) {
		t.Errorf("tenter up said %q; want %q about %d tents, not %d", said, lostGit, len(keepNetwork), got)
	}
	for _, tent := range keepNetwork {
		if got := tent.ask("commit"); !strings.HasPrefix(got, "128 ") || !strings.Contains(got, "must run tenter up") {
			t.Errorf("a commit in the tent of %s gave %q; want 128 and what to do", tent.release, got)
		}
		if got := tent.ask("http://open.example.com/"); !strings.Contains(got, "served") {
			t.Errorf("the tent of %s got %q; want its network", tent.release, got)
		}
	}
	if got := askWithOutside("greet"); got != "hello there\n" {
		t.Errorf("the command outside the tent of v1.6.0 gave %q; want its output", got)
	}
	if after, err := os.ReadFile(settledFile); err != nil || !bytes.Equal(after, settled) {
		t.Errorf("after tenter up the settled logins are %q, %v; want %q", after, err, settled)
	}
	if got := fetch(address); !strings.Contains(got, "must run tenter up") {
		t.Errorf("the tent of v1.1.0 got %s; want no network", got)
	}
	if got := project.InTent(t, "main", "git commit --quiet --allow-empty -m y"); got.Code != 0 {
		t.Errorf("a commit in a new tent ended with %d: %s", got.Code, got.Errors)
	}
	mustWrite(t, settledFile, readOldForm(t, "settled-logins"))
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]")
	if said := project.MustRun(t, "up"); strings.Contains(said, settledFile) {
		t.Errorf("tenter up of a camp without a login said %q; want nothing about the settled logins", said)
	}
	project.MustRun(t, "down", "--yes")
	_ = tent.Wait()
	if tent.ProcessState == nil || tent.ProcessState.Success() {
		t.Errorf("tenter down left the tent of v1.1.0 with %v; want it stopped", tent.ProcessState)
	}
}

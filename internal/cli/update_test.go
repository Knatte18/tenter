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
// It says that it serves a tent when serves is true for the version of the request.
// It ends when the listener is closed, which removes the socket.
func answerInPlaceOfDaemon(t *testing.T, socket string, serves func(version int) bool) net.Listener {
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
				Version int `json:"version"`
			}
			answer := `{"serves":true,"reason":""}`
			if err := json.NewDecoder(connection).Decode(&asked); err != nil || !serves(asked.Version) {
				answer = `{"serves":false,"reason":"it is of another version of tenter, so run tenter up"}`
			}
			_, _ = connection.Write([]byte(answer + "\n"))
			connection.Close()
		}
	}()
	return listener
}

func TestCampOfTheVersionBeforeGoesOnAfterUp(t *testing.T) {
	t.Parallel()
	const address, refused = "http://old.example.com/", "network: [old.example.com:80]"
	project := tenttest.NewCamp(t, `write: [.]
env: [MODE=a]
network:
  - open.example.com
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [GET /first]
    login: {file: ~/login.json, key: token}`)
	routeToServer(t, project, "old.example.com", "23.1.2.3")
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
	for _, version := range []int{1, 3, 4, 5} {
		daemon := answerInPlaceOfDaemon(t, filepath.Join(project.CampFolder(t), "socket"), func(asked int) bool { return asked == version })
		mustRefuse(t, project, "the camp daemon does not serve the tent: it is of another version of tenter, so run tenter up", "run", "true")
		daemon.Close()
	}

	// Logins that were settled in a form that is no longer read count as not settled.
	settledFile := filepath.Join(project.CampFolder(t), "logins")
	settled, err := os.ReadFile(settledFile)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, settledFile, readOldForm(t, "settled-logins"))
	const ofOtherVersion = " was written by another version of tenter, or is damaged"
	mustRefuse(t, project, "the settled logins cannot be read: "+settledFile+ofOtherVersion+": run tenter up to look at it and settle it",
		"run", "true")
	mustEndWith(t, project, 3, "the logins above are not settled, and there is no terminal to ask in", "up")
	said := project.MustRun(t, "up", "--yes")
	for _, want := range []string{
		settledFile + ofOtherVersion + ", so each login counts as new",
		"the login for api.example.com:443 in " + filepath.Join(project.Folder, "_tenter", "policy.yaml") + " is new",
		"was made by another version of tenter, so it has no network and no commits until you start it again",
		"does not say where its agent can write, so no login is renewed while it lives",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("tenter up said %q; want %q about the tent of v1.1.0", said, want)
		}
	}
	if after, err := os.ReadFile(settledFile); err != nil || !bytes.Equal(after, settled) {
		t.Errorf("after tenter up the settled logins are %q, %v; want %q", after, err, settled)
	}
	if got := fetch(address); !strings.Contains(got, "must run tenter up") {
		t.Errorf("the tent of v1.1.0 got %s; want no network", got)
	}
	project.MustRun(t, "run", "true")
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

// update_test.go tests that a camp and its live tents go on when tenter is updated.

package cli_test

import (
	"bytes"
	"encoding/base64"
	"encoding/gob"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// oldExamples holds the record of a tent as v1.1.0 wrote it.
var oldExamples = filepath.Join("..", "..", "examples", "v1.1.0")

// mustWrite puts content in the file at path.
func mustWrite(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// answerAsOldDaemon takes the place of the camp's daemon at its socket.
// It answers as an older daemon does, which takes only requests of the version given.
// It ends when the listener is closed, which removes the socket.
func answerAsOldDaemon(t *testing.T, socket string, version int) net.Listener {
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
			if err := json.NewDecoder(connection).Decode(&asked); err != nil || asked.Version != version {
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
	const address, served, refused = "http://old.example.com/", `200 "served"`, "network: [old.example.com:80]"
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
	if content, err = os.ReadFile(filepath.Join(oldExamples, "finished-list.base64")); err != nil {
		t.Fatal(err)
	}
	list, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(filepath.Dir(record), "list"), list)
	// The settled logins name the policy of this project, so they are written here as v1.1.0 did.
	settledFile := filepath.Join(project.CampFolder(t), "logins")
	settled, err := os.ReadFile(settledFile)
	if err != nil {
		t.Fatal(err)
	}
	logins, err := place.DecodeLogins(settled)
	if err != nil || len(logins) != 1 {
		t.Fatalf("the camp has the settled logins %+v, %v; want one", logins, err)
	}
	var oldLogins bytes.Buffer
	if err := gob.NewEncoder(&oldLogins).Encode(struct {
		Version int
		Logins  place.WrittenLogins
	}{1, logins}); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, settledFile, oldLogins.Bytes())

	// The first version is that of v1.1.0, and the other that of a daemon that carries the network traffic itself.
	for _, version := range []int{1, 3} {
		daemon := answerAsOldDaemon(t, filepath.Join(project.CampFolder(t), "socket"), version)
		mustRefuse(t, project, "the camp daemon does not serve the tent: it is of another version of tenter, so run tenter up", "run", "true")
		daemon.Close()
	}

	// Without --yes and a terminal, a question about a login would be refused.
	const keepsLogins = "was made by an older version of tenter, so no login is renewed while it lives"
	if said := project.MustRun(t, "up"); strings.Contains(said, "made by another version") || !strings.Contains(said, keepsLogins) {
		t.Errorf("tenter up said %q; want the tent of v1.1.0 served, and %q in it", said, keepsLogins)
	}
	if after, err := os.ReadFile(settledFile); err != nil || !bytes.Equal(after, settled) {
		t.Errorf("after tenter up the settled logins are %q, %v; want %q", after, err, settled)
	}
	if got := fetch(address); !strings.Contains(got, served) {
		t.Errorf("by the list of v1.1.0, the tent got %s; want %q in it", got, served)
	}
	project.MustRun(t, "run", "true")
}

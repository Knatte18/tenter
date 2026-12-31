// serve_test.go tests the proxy as a helper: what it does with each message of the camp daemon, and what it says.
// The test plays the daemon.

package proxy_test

import (
	"bufio"
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
)

// playedDaemon is the test's end of a proxy.
type playedDaemon struct {
	socket net.Conn
	lines  *bufio.Reader
	// stopped is closed when the proxy has ended, with code.
	stopped chan struct{}
	code    int
}

// builtFrom is the commit that the proxy of the example was built from.
const builtFrom = "58f9cf7a1c0d4e5b6a798f0e1d2c3b4a59687766"

// startProxy starts a proxy in the world w for the camp at place, which ends with the test.
func startProxy(t *testing.T, w *world, at program.Place) *playedDaemon {
	t.Helper()
	ours, theirs := net.Pipe()
	daemon := &playedDaemon{socket: ours, lines: bufio.NewReader(ours), stopped: make(chan struct{})}
	go func() {
		defer close(daemon.stopped)
		daemon.code = proxy.Run(theirs, at, w.outside(), builtFrom)
	}()
	t.Cleanup(func() {
		ours.Close()
		<-daemon.stopped
	})
	return daemon
}

// say sends the proxy a message.
func (daemon *playedDaemon) say(t *testing.T, message string) {
	t.Helper()
	if _, err := io.WriteString(daemon.socket, message+"\n"); err != nil {
		t.Fatal(err)
	}
}

// next returns what the proxy says next.
func (daemon *playedDaemon) next(t *testing.T) string {
	t.Helper()
	line, err := daemon.lines.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(line, "\n")
}

// socketFolder returns a new folder, whose path is short enough for a socket.
func socketFolder(t *testing.T) string {
	t.Helper()
	// The folder that the test framework makes has the test's name in its path.
	folder, err := os.MkdirTemp("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(folder); err != nil {
			t.Error(err)
		}
	})
	return folder
}

// pathFromWorkingFolder returns the relative path that leads from the working folder to folder.
func pathFromWorkingFolder(t *testing.T, folder string) string {
	t.Helper()
	working, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// A link on the way would make the steps up lead elsewhere.
	if working, err = filepath.EvalSymlinks(working); err != nil {
		t.Fatal(err)
	}
	if folder, err = filepath.EvalSymlinks(folder); err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(working, folder)
	if err != nil {
		t.Fatal(err)
	}
	return relative
}

// inBase64 returns text as the messages have it.
func inBase64(text string) string {
	return base64.StdEncoding.EncodeToString([]byte(text))
}

// readMessages returns a function that gives a message of the example, on one line.
func readMessages(t *testing.T) func(whose, name string) string {
	t.Helper()
	content, err := os.ReadFile("../../examples/messages-of-the-helpers.json")
	if err != nil {
		t.Fatal(err)
	}
	var example map[string]map[string]json.RawMessage
	if err := json.Unmarshal(content, &example); err != nil {
		t.Fatal(err)
	}
	return func(whose, name string) string {
		t.Helper()
		var line bytes.Buffer
		if err := json.Compact(&line, example[whose][name]); err != nil {
			t.Fatal(err)
		}
		return line.String()
	}
}

func TestProxyServesATentUntilTheDaemonForgetsIt(t *testing.T) {
	t.Parallel()
	message := readMessages(t)
	got := &receiver{keyHeader: "Authorization"}
	server := httptest.NewTLSServer(got)
	t.Cleanup(server.Close)
	w := &world{server: server.Listener.Addr().String(), roots: x509.NewCertPool()}
	w.roots.AddCert(server.Certificate())
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	loginFile := filepath.Join(home, "login.json")
	writeLogin := func(content string) {
		t.Helper()
		if err := os.WriteFile(loginFile, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeLogin(`{"token": "KEY-OLD", "end": 1}`)
	// serve returns the message for a tent with the name given, whose sockets come to lie in folder.
	serve := func(name, folder string) string {
		return strings.NewReplacer(
			inBase64("shop")+`","socket_folder"`, inBase64(name)+`","socket_folder"`,
			inBase64("/run/user/1000/tenter/0123456789ab/shop"), inBase64(folder),
			inBase64("/home/me/.shop/login.json"), inBase64(loginFile),
		).Replace(message("proxy", "serve"))
	}
	at := program.Place{CampFolder: t.TempDir(), Records: filepath.Join(home, ".tenter")}

	other := startProxy(t, w, at)
	other.say(t, strings.Replace(message("proxy", "first"), `"version":2`, `"version":3`, 1))
	if said := other.next(t); said != message("helper", "not_ready") {
		t.Errorf("to a daemon of another version, the proxy said %s; want %s", said, message("helper", "not_ready"))
	}
	if <-other.stopped; other.code == 0 {
		t.Error("the proxy that was not ready ended with 0")
	}

	daemon := startProxy(t, w, at)
	daemon.say(t, message("proxy", "first"))
	if said := daemon.next(t); said != message("helper", "ready") {
		t.Fatalf("the proxy said %s; want %s", said, message("helper", "ready"))
	}
	certificate, err := os.ReadFile(filepath.Join(at.CampFolder, "certificate.pem"))
	if err != nil || !strings.HasPrefix(string(certificate), "-----BEGIN CERTIFICATE-----\n") ||
		strings.Contains(string(certificate), "PRIVATE") {
		t.Errorf("a ready proxy has left the certificate %q, %v; want it without the private key", certificate, err)
	}
	shop, two, three := socketFolder(t), socketFolder(t), socketFolder(t)
	mustServe := func(name, folder string) {
		t.Helper()
		daemon.say(t, serve(name, folder))
		want := strings.Replace(message("helper", "serves"), inBase64("shop"), inBase64(name), 1)
		if said := daemon.next(t); said != want {
			t.Errorf("asked to serve %s, the proxy said %s; want %s", name, said, want)
		}
	}
	mustServe("shop", shop)
	mustServe("two", two)
	// A proxy that took the relative path would put its socket in the place of the file.
	kept := socketFolder(t)
	keptFile := filepath.Join(kept, proxy.SocketName)
	if err := os.WriteFile(keptFile, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{filepath.Join(home, "gone"), "", pathFromWorkingFolder(t, kept)} {
		daemon.say(t, serve("gone", folder))
		if said := daemon.next(t); strings.Contains(said, `"refusal":null`) {
			t.Errorf("asked to serve a tent with the socket folder %q, the proxy said %s; want a refusal", folder, said)
		}
	}
	if content, err := os.ReadFile(keptFile); string(content) != "kept" {
		t.Errorf("after the refusals, the file holds %q, %v; want it kept", content, err)
	}
	if entries, err := os.ReadDir(kept); len(entries) != 1 {
		t.Errorf("after the refusals, the folder holds %v, %v; want only the file", entries, err)
	}

	connection, err := net.Dial("unix", filepath.Join(shop, "via-28129"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	if _, err := io.WriteString(connection, "GET / HTTP/1.1\r\nHost: here\r\nAuthorization: Bearer "+falseKey+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if said := daemon.next(t); said != message("helper", "wait") {
		t.Errorf("for a key that has expired, the proxy said %s; want %s", said, message("helper", "wait"))
	}
	writeLogin(`{"token": "KEY-NEW", "end": 4102444800}`)
	daemon.say(t, message("daemon", "waited"))
	if answer, whole := readAnswer(t, bufio.NewReader(connection)); answer.StatusCode != http.StatusFound {
		t.Errorf("after the renewal, the answer is\n%s; want that of the server", whole)
	}
	got.mutex.Lock()
	if keys := strings.Join(got.keys, " and "); keys != "Bearer KEY-NEW" {
		t.Errorf("the server got the keys %q; want the new one", keys)
	}
	got.mutex.Unlock()

	daemon.say(t, message("daemon", "forget"))
	// The proxy takes the messages in their order, so its next answer comes after it has forgotten the tent.
	mustServe("three", three)
	for folder, isServed := range map[string]bool{shop: false, two: true, three: true} {
		connection, err := net.Dial("unix", filepath.Join(folder, proxy.SocketName))
		if (err == nil) != isServed {
			t.Errorf("connecting to a tent gives %v; it is served: %v", err, isServed)
		}
		if err == nil {
			connection.Close()
		}
	}
	daemon.socket.Close()
	if <-daemon.stopped; daemon.code != 0 {
		t.Errorf("the proxy ended with %d; want 0 when the daemon closes its socket", daemon.code)
	}
}

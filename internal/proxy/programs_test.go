// programs_test.go tests whole entries, as three made-up programs would have them, from the policy to the server.

package proxy_test

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/compile"
	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/proxy"
)

// programsPolicy has an entry for each of the three programs, and two whose keys have no end that lies ahead.
const programsPolicy = `path: ..
network:
  - address: one.example.com
    via: ONE_URL
    allow: [POST /v1/messages]
    login: {file: ~/one.json, key: oauth.access, expires: oauth.expiresAt}
  - address: two.example.com
    trust: TWO_CERTIFICATES
    allow: [POST /backend/responses, GET /backend/files/*/content]
    login: {file: ~/two.json, key: tokens.access, adds: {X-Account: tokens.account}, expires: tokens.access}
  - address: three.example.com
    via: THREE_URL
    allow: ["POST /v1internal:generate"]
    login: {file: ~/three.json, key: token.access, expires: token.expiry}
  - address: api.example.com
    via: OLD_URL
    allow: [GET /]
    login: {file: ~/one.json, key: oauth.access, expires: oauth.issuedAt}
  - address: here.example.com
    via: UNKNOWN_URL
    allow: [GET /]
    login: {file: ~/one.json, key: oauth.access, expires: oauth.gone}
`

// programsList returns the finished list of programsPolicy, for a home folder with the content given for each file.
func programsList(t *testing.T, homeFiles map[string]string) place.List {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"project/_tenter", "home", "run/tenter"} {
		if err := os.MkdirAll(filepath.Join(base, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range homeFiles {
		if err := os.WriteFile(filepath.Join(base, "home", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read, err := policy.ReadPolicy("policy", []byte(programsPolicy))
	if err != nil {
		t.Fatal(err)
	}
	list, err := compile.Compile(compile.Input{
		Policy: read, ProjectFolder: base + "/project", TenterFolder: base + "/project/_tenter", StartFolder: base + "/project/app",
		RuntimeFolder: base + "/run/tenter", Home: base + "/home", User: "me", FalseKey: falseKey,
		Variable: func(string) (string, bool) { return "", false },
	})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// encrypt opens a tunnel to host over connection, and begins the encryption with the name given.
// It trusts only the certificate of the tent's camp.
func encrypt(t *testing.T, tent servedTent, connection net.Conn, host, name string) (*tls.Conn, error) {
	t.Helper()
	if code, text := ask(t, connection, bufio.NewReader(connection), "CONNECT "+host+":443 HTTP/1.1\r\nHost: "+host+"\r\n\r\n"); code != 200 {
		t.Fatalf("the tunnel gave %d %q; want 200", code, text)
	}
	certificate, err := proxy.CampCertificate(tent.campFolder)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certificate)
	encrypted := tls.Client(connection, &tls.Config{RootCAs: roots, ServerName: name, NextProtos: []string{"h2", "http/1.1"}})
	return encrypted, encrypted.HandshakeContext(t.Context())
}

func TestWholeEntriesGetTheirKeyFromPolicyToServer(t *testing.T) {
	t.Parallel()
	// The key of the second program holds its own end, which lies in the year 2100.
	jwt := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":4102444800}`)) + ".c2ln"
	list := programsList(t, map[string]string{
		"one.json":   `{"oauth": {"access": "KEY-ONE", "expiresAt": 4102444800000, "issuedAt": 1700000000}}`,
		"two.json":   `{"tokens": {"access": "` + jwt + `", "account": "acc-2"}}`,
		"three.json": `{"token": {"access": "KEY-THREE", "expiry": "2100-01-01T00:00:00.123456789+01:00"}}`,
	})
	const one, two, three = "one.example.com", "two.example.com", "three.example.com"
	tests := []struct {
		name  string
		entry string
		// server is the name in the handshake, and host the one in the request. Each is the entry's when it is empty.
		server, host string
		// asked is the first line of the request, without the version.
		asked   string
		headers []string
		// code is 0 when no encryption is to begin.
		code int
		// text is part of the answer.
		text string
		// key is what the server got in Authorization, and empty when no request may come.
		key     string
		outcome netlog.Outcome
	}{
		{"first", one, "", "", "POST /v1/messages?beta=true", nil, 302, "POST one.example.com /v1/messages?beta=true ", "Bearer KEY-ONE", netlog.LetThrough},
		{"first, not listed", one, "", "", "GET /v1/messages", nil, 403, "under allow", "", netlog.RefusedNotAllowed},
		{"second", two, "", "", "POST /backend/responses", []string{"X-Account: mine"}, 302, " X-Account=acc-2 ", "Bearer " + jwt, netlog.LetThrough},
		{"second, star and port", two, "", "two.example.com:443", "GET /backend/files/f1/content", nil, 302,
			"GET two.example.com /backend/files/f1/content HTTP/1.1", "Bearer " + jwt, netlog.LetThrough},
		{"second, websocket", two, "", "", "GET /backend/responses", []string{"Connection: Upgrade", "Upgrade: websocket"}, 426,
			"another protocol", "", netlog.RefusedProtocol},
		{"second, not listed", two, "", "", "GET /backend/files/content", nil, 403, "under allow", "", netlog.RefusedNotAllowed},
		{"second, another host", two, "", one, "POST /backend/responses", nil, 403, one, "", netlog.RefusedOtherName},
		{"second, another name in the handshake", two, one, "", "POST /backend/responses", nil, 0, "", "", netlog.RefusedOtherName},
		{"third", three, "", "", "POST /v1internal:generate", nil, 302, "/v1internal:generate ", "Bearer KEY-THREE", netlog.LetThrough},
		{"expired", "api.example.com", "", "", "GET /", nil, 401, "has expired", "", netlog.RefusedLoginExpired},
		{"end that cannot be read", "here.example.com", "", "", "GET /", nil, 401, "counts as expired", "", netlog.RefusedLoginExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := &receiver{keyHeader: "Authorization"}
			server := httptest.NewTLSServer(got)
			t.Cleanup(server.Close)
			w := &world{server: server.Listener.Addr().String(), roots: x509.NewCertPool()}
			w.roots.AddCert(server.Certificate())
			tent := serveList(t, w, list)
			entry, _ := list.EntryFor(tt.entry, 443)
			socket := proxy.SocketName
			if entry.Trust == "" {
				socket = proxy.EntrySocketName(entry)
			}
			connection := tent.connect(t, socket)
			if entry.Trust != "" {
				encrypted, err := encrypt(t, tent, connection, tt.entry, orElse(tt.server, tt.entry))
				if (err == nil) != (tt.code != 0) {
					t.Fatalf("the handshake gave %v; want an answer with %d", err, tt.code)
				}
				if err == nil && encrypted.ConnectionState().NegotiatedProtocol != "http/1.1" {
					t.Errorf("the proxy chose %q; want http/1.1", encrypted.ConnectionState().NegotiatedProtocol)
				}
				connection = encrypted
			}
			var whole string
			if tt.code != 0 {
				lines := append([]string{tt.asked + " HTTP/1.1", "Host: " + orElse(tt.host, tt.entry), "Authorization: Bearer " + falseKey}, tt.headers...)
				if _, err := io.WriteString(connection, strings.Join(lines, "\r\n")+"\r\n\r\n"); err != nil {
					t.Fatal(err)
				}
				answer, text := readAnswer(t, bufio.NewReader(connection))
				if whole = text; answer.StatusCode != tt.code || !strings.Contains(whole, tt.text) {
					t.Errorf("the answer is\n%s; want %d with %q", whole, tt.code, tt.text)
				}
			}
			got.mutex.Lock()
			defer got.mutex.Unlock()
			if keys := strings.Join(got.keys, " and "); keys != tt.key {
				t.Errorf("the server got the keys %q; want %q", keys, tt.key)
			}
			// A handshake that fails is logged when the proxy sees it, which can be after the program does.
			text, logged := tent.logged(t)
			for tooLate := time.Now().Add(10 * time.Second); len(logged) == 0 && time.Now().Before(tooLate); {
				text, logged = tent.logged(t)
			}
			if len(logged) != 1 || logged[0].Address != tt.entry || logged[0].Outcome != tt.outcome || logged[0].Folder != "app" {
				t.Errorf("the log holds %+v; want one line for %s in app: %s", logged, tt.entry, tt.outcome)
			}
			for _, key := range []string{"KEY-", jwt, falseKey} {
				if strings.Contains(whole+text, key) {
					t.Errorf("the answer or the log holds the key %q:\n%s\n%s", key, whole, text)
				}
			}
		})
	}
}

// orElse returns text, and other when text is empty.
func orElse(text, other string) string {
	if text == "" {
		return other
	}
	return text
}

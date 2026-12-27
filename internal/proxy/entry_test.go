// entry_test.go tests which requests to an address with rules are passed on, and where the real key goes.

package proxy_test

import (
	"bufio"
	"crypto/x509"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/proxy"
)

// The keys of the test. The false one is that of the tent.
const (
	realKey  = "REAL-KEY.abc_123"
	falseKey = "FALSEKEY234567"
)

// receiver is a server that encrypts, and that keeps the header with the key in each request it gets.
type receiver struct {
	keyHeader string

	mutex sync.Mutex
	keys  []string
}

// ServeHTTP answers with the request line and every header and trailer but the key's own.
// It leads elsewhere, and sets a cookie before, in and after the answer.
func (server *receiver) ServeHTTP(to http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	server.mutex.Lock()
	server.keys = append(server.keys, strings.Join(request.Header[server.keyHeader], "|"))
	server.mutex.Unlock()

	to.Header().Set("Set-Cookie", "early=1")
	to.WriteHeader(http.StatusEarlyHints)
	to.Header().Set("Set-Cookie", "login=1")
	to.Header().Set("Location", "https://other.no/")
	to.WriteHeader(http.StatusFound)
	// Only an answer in pieces has trailers.
	_ = http.NewResponseController(to).Flush()
	fmt.Fprintf(to, "%s %s %s %s body %q", request.Method, request.Host, request.RequestURI, request.Proto, body)
	for _, name := range slices.Sorted(maps.Keys(request.Header)) {
		if name != server.keyHeader {
			fmt.Fprintf(to, " %s=%s", name, strings.Join(request.Header[name], "|"))
		}
	}
	fmt.Fprintf(to, " trailers %d", len(request.Trailer))
	to.Header().Set(http.TrailerPrefix+"Set-Cookie", "late=1")
}

func TestRequestsToAnAddressWithRulesAreJudged(t *testing.T) {
	t.Parallel()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	loginFile := filepath.Join(folder, "login.json")
	content := `{"tokens": {"access": "` + realKey + `", "account": "acc 1"}, "past": 1, "spaced": "` + realKey + ` b"}`
	if err := os.WriteFile(loginFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	access := []string{"tokens", "access"}
	ordinary := &place.Login{File: loginFile, Key: access, Header: "Authorization",
		Adds: []place.AddedHeader{{Name: "X-Account", Field: []string{"tokens", "account"}}}}
	ownHeader := &place.Login{File: loginFile, Key: access, Header: "X-Api-Key"}
	expired := &place.Login{File: loginFile, Key: access, Header: "Authorization", Expires: []string{"past"}}
	renewed, stillRenewed := *expired, *expired
	renewed.Renew, stillRenewed.Renew = []string{"renewer"}, []string{"renewer"}
	waited := map[*place.Login]error{&renewed: login.ErrNotRenewed, &stillRenewed: login.ErrStillRenewing}

	const own = "Authorization: Bearer " + falseKey
	const notListed, noFalseKey, wrongHeader = "under allow", "needs the login that this tent was given", "may stand only in"
	const tooLarge = "can take at most 4096 to an address with a login"
	// With own, the request to / then takes 4096 bytes:
	// 16 for each of the first two lines, 38 for own, and 9 around the padding.
	largest := "X-Pad: " + strings.Repeat("a", 4017)
	tests := []struct {
		name string
		// login is nil for an entry without one.
		login *place.Login
		// host is api.example.com when it is empty.
		host string
		// asked is the first line of the request, without the version.
		asked   string
		headers []string
		code    int
		// text is part of the answer.
		text string
		// key is what the header of the key held when the request came to the server, and empty when none may come.
		key string
	}{
		{"listed", ordinary, "", "POST /v1/run?a=%2F..;b", []string{own}, 302,
			"POST api.example.com /v1/run?a=%2F..;b HTTP/1.1 body", "Bearer " + realKey},
		{"root path with an empty query", ordinary, "", "GET /?", []string{own}, 302, "GET api.example.com /? ", "Bearer " + realKey},
		{"star", ordinary, "", "GET /v1/items/a:b/content", []string{own}, 302, "/v1/items/a:b/content ", "Bearer " + realKey},
		{"key alone", ordinary, "", "GET /", []string{"authorization: " + falseKey}, 302, "GET", realKey},
		{"key in a longer word", ordinary, "", "GET /", []string{"Authorization: Bearer aa.bb." + falseKey}, 302, "GET", "Bearer " + realKey},
		{"key in a header of its own", ownHeader, "", "GET /", []string{"X-Api-Key: " + falseKey, "Authorization: mine"}, 302,
			"HTTP/1.1 body \"\" Connection=close trailers", realKey},
		{"other headers", ordinary, "", "GET /", []string{own, "X-Account: mine", "x-account: mine", "Cookie: mine", "X-Api-Key: mine",
			"Proxy-Authorization: mine", "X-Other: kept", "Connection: X-Account, Authorization"}, 302,
			"body \"\" Connection=close X-Account=acc 1 X-Other=kept trailers", "Bearer " + realKey},
		{"without a login", nil, "", "GET /", []string{"Authorization: mine", "Cookie: mine"}, 302, "Cookie=mine", "mine"},
		{"largest headers", ordinary, "", "GET /", []string{own, largest}, 302, "X-Pad=aaa", "Bearer " + realKey},
		{"larger headers without a login", nil, "", "GET /", []string{"Authorization: mine", largest + largest}, 302, "X-Pad=aaa", "mine"},

		{"too large headers", ordinary, "", "GET /", []string{own, largest + "a"}, 431, tooLarge, ""},
		{"too large with what follows ?", ordinary, "", "GET /?", []string{own, largest}, 431, tooLarge, ""},
		{"too large headers and no login file", &place.Login{File: loginFile + ".gone", Key: access, Header: "Authorization"}, "",
			"GET /", []string{own, largest + "a"}, 431, tooLarge, ""},

		{"star for nothing", ordinary, "", "GET /v1/items//content", []string{own}, 403, notListed, ""},
		{"star for no part", ordinary, "", "GET /v1/items/content", []string{own}, 403, notListed, ""},
		{"star for two parts", ordinary, "", "GET /v1/items/a/b/content", []string{own}, 403, notListed, ""},
		{"star for a dot", ordinary, "", "GET /v1/items/./content", []string{own}, 403, notListed, ""},
		{"star for two dots", ordinary, "", "GET /v1/items/../content", []string{own}, 403, notListed, ""},
		{"star for an encoded sign", ordinary, "", "GET /v1/items/a%2fb/content", []string{own}, 403, notListed, ""},
		{"star for a backslash", ordinary, "", `GET /v1/items/a\b/content`, []string{own}, 403, notListed, ""},
		{"star for a sign that would be encoded", ordinary, "", `GET /v1/items/a"b/content`, []string{own}, 403, notListed, ""},
		{"another method", ordinary, "", "GET /v1/run", []string{own}, 403, notListed, ""},
		{"slash at the end", ordinary, "", "POST /v1/run/", []string{own}, 403, notListed, ""},
		{"two slashes first", ordinary, "", "POST //v1/run", []string{own}, 403, notListed, ""},
		{"rest of a path", ordinary, "", "POST /v1/run/more", []string{own}, 403, notListed, ""},
		{"not listed without a login", nil, "", "GET /other", nil, 403, notListed, ""},
		{"full address", ordinary, "", "GET https://api.example.com/", []string{own}, 403, "full address", ""},
		{"CONNECT", ordinary, "", "CONNECT api.example.com:443", []string{own}, 403, "full address", ""},
		{"websocket", ordinary, "", "GET /", []string{own, "Connection: Upgrade", "Upgrade: websocket"}, 426, "another protocol", ""},
		{"websocket at another path", nil, "", "GET /other", []string{"Connection: Upgrade", "Upgrade: websocket"}, 426, "another protocol", ""},

		{"no key", ordinary, "", "GET /", nil, 401, noFalseKey, ""},
		{"key of one's own", ordinary, "", "GET /", []string{"Authorization: Bearer mine"}, 401, noFalseKey, ""},
		{"another tent's key", ordinary, "", "GET /", []string{"Authorization: Bearer FALSEKEY765432"}, 401, noFalseKey, ""},
		{"key's header twice", ordinary, "", "GET /", []string{own, "Authorization: Bearer mine"}, 401, noFalseKey, ""},
		{"two words before the key", ordinary, "", "GET /", []string{"Authorization: a b " + falseKey}, 401, noFalseKey, ""},
		{"word after the key", ordinary, "", "GET /", []string{"Authorization: " + falseKey + " a"}, 401, noFalseKey, ""},
		{"key also in another header", ordinary, "", "GET /", []string{own, "X-Other: a" + falseKey}, 403, wrongHeader, ""},
		{"key only in another header", ownHeader, "", "GET /", []string{own}, 403, wrongHeader, ""},

		{"login file that is missing", &place.Login{File: loginFile + ".gone", Key: access, Header: "Authorization"}, "",
			"GET /", []string{own}, 401, "is missing", ""},
		{"real key with a space", &place.Login{File: loginFile, Key: []string{"spaced"}, Header: "Authorization"}, "",
			"GET /", []string{own}, 503, "no key that can be sent", ""},
		{"added text that is missing", &place.Login{File: loginFile, Key: access, Header: "Authorization",
			Adds: []place.AddedHeader{{Name: "X-Account", Field: []string{"gone"}}}}, "", "GET /", []string{own}, 503, "X-Account", ""},
		{"expired key", expired, "", "GET /", []string{own}, 401, "has expired", ""},
		{"expired key that is being renewed", &stillRenewed, "", "GET /", []string{own}, 503, "is being renewed", ""},
		{"expired key that could not be renewed", &renewed, "", "GET /", []string{own}, 401, "has expired", ""},
		{"address that leads to this machine", ordinary, "here.example.com", "GET /", []string{own}, 403, "leads to this machine", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := &receiver{keyHeader: "Authorization"}
			if tt.login != nil {
				got.keyHeader = tt.login.Header
			}
			server := httptest.NewUnstartedServer(got)
			server.EnableHTTP2 = true
			server.StartTLS()
			t.Cleanup(server.Close)
			w := &world{server: server.Listener.Addr().String(), roots: x509.NewCertPool(), waited: waited[tt.login]}
			w.roots.AddCert(server.Certificate())
			entry := place.Entry{Host: "api.example.com", Port: 443, LocalPort: 28129, Login: tt.login, Allow: []place.Request{
				{Method: "GET", Path: "/"}, {Method: "POST", Path: "/v1/run"}, {Method: "GET", Path: "/v1/items/*/content"}}}
			if tt.host != "" {
				entry.Host = tt.host
			}
			list := place.List{Entries: []place.Entry{entry}, FalseKey: falseKey}
			tent := serveList(t, w, list)
			connection := tent.connect(t, proxy.EntrySocketName(entry))

			lines := append([]string{tt.asked + " HTTP/1.1", "Host: other.no"}, tt.headers...)
			if _, err := io.WriteString(connection, strings.Join(lines, "\r\n")+"\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			answer, whole := readAnswer(t, bufio.NewReader(connection))
			if answer.StatusCode != tt.code || !strings.Contains(whole, tt.text) {
				t.Errorf("the answer is\n%s; want %d with %q", whole, tt.code, tt.text)
			}
			if strings.Contains(whole, realKey) {
				t.Errorf("the answer holds the real key:\n%s", whole)
			}
			if setsCookie := strings.Contains(whole, "Set-Cookie"); setsCookie != (tt.login == nil && tt.code == 302) {
				t.Errorf("the answer sets a cookie: %v\n%s", setsCookie, whole)
			}
			got.mutex.Lock()
			defer got.mutex.Unlock()
			if keys := strings.Join(got.keys, " and "); keys != tt.key {
				t.Errorf("the server got the keys %q; want %q", keys, tt.key)
			}
			text, logged := tent.logged(t)
			if len(logged) != 1 || logged[0].Outcome.IsRefused() != (tt.code != 302) || logged[0].Address != entry.Host {
				t.Errorf("the log holds %+v; want one line with the address and the outcome", logged)
			}
			for _, never := range []string{realKey, falseKey, "mine", "?"} {
				if strings.Contains(text, never) {
					t.Errorf("the log holds %q:\n%s", never, text)
				}
			}
		})
	}
}

// readAnswer returns the last answer to a request, and the text of all answers to it with their headers and trailers.
func readAnswer(t *testing.T, answers *bufio.Reader) (last *http.Response, whole string) {
	t.Helper()
	for {
		answer, err := http.ReadResponse(answers, nil)
		if err != nil {
			t.Fatal(err)
		}
		content, err := httputil.DumpResponse(answer, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, answer.Body); err != nil {
			t.Fatal(err)
		}
		whole += string(content) + fmt.Sprint(answer.Trailer)
		if answer.StatusCode >= http.StatusOK {
			return answer, whole
		}
	}
}

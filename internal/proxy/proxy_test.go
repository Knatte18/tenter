// proxy_test.go tests which requests of a tent the proxy lets through, and which number each of them goes to.

package proxy_test

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/carry"
	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
)

// numbers holds where the names of the test lead.
var numbers = map[string][]string{
	"nrk.no":             {"23.1.2.3"},
	"www.nrk.no":         {"23.1.2.4"},
	"six.nrk.no":         {"2606:4700::1"},
	"other.no":           {"23.1.2.5"},
	"here.nrk.no":        {"127.0.0.1"},
	"here6.nrk.no":       {"::1"},
	"router.nrk.no":      {"192.168.1.1"},
	"cloud.nrk.no":       {"169.254.169.254"},
	"private6.nrk.no":    {"fd00::1"},
	"mapped.nrk.no":      {"::ffff:10.0.0.1"},
	"translated.nrk.no":  {"64:ff9b::127.0.0.1"},
	"translated2.nrk.no": {"64:ff9b::23.1.2.6"},
	"six-to-four.nrk.no": {"2002:7f00:1::"},
	"neighbour.nrk.no":   {"23.9.9.9"},
	"neighbour6.nrk.no":  {"64:ff9b::23.9.9.9"},
	"mixed.nrk.no":       {"127.0.0.1", "23.1.2.7"},
	"api.nrk.no":         {"23.1.2.8"},
	"below.api.nrk.no":   {"23.1.2.9"},
	"api.example.com":    {"23.1.2.10"},
	"here.example.com":   {"127.0.0.1"},
	"one.example.com":    {"23.1.2.11"},
	"two.example.com":    {"23.1.2.12"},
	"three.example.com":  {"23.1.2.13"},
	"trusted.nrk.no":     {"23.1.2.14"},
	unvouchedHost:        {"23.1.2.15"},
}

// rules is the example of what a request is judged by that a policy is checked against too.
type rules struct {
	DefaultPort uint16 `json:"default_port"`
	Hosts       struct{ Accepted, Refused []string }
	// Below holds an open address, the names that it covers and some that it does not.
	Below struct {
		Open            string
		Covered, Others []string
	}
	Paths struct{ Clear, Ambiguous []string }
}

// readRules returns the example of the rules.
func readRules(t *testing.T) rules {
	t.Helper()
	content, err := os.ReadFile("../../examples/rules-of-a-request.json")
	if err != nil {
		t.Fatal(err)
	}
	var example rules
	if err := json.Unmarshal(content, &example); err != nil {
		t.Fatal(err)
	}
	return example
}

// world is a network where every connection goes to one server, and that remembers what the proxy did.
type world struct {
	server string
	// roots vouches for the server, when it encrypts.
	roots *x509.CertPool
	// waited is what waiting for a login to be renewed gives.
	waited program.WaitResult

	mutex sync.Mutex
	// lookedUp holds the names that were looked up, and reached the numbers that were connected to.
	lookedUp, reached []string
	// connectBy is when the last connection had to be there, and connectWithin how long that was after it was asked for.
	connectBy     time.Time
	connectWithin time.Duration
}

// outside returns the network as the proxy uses it. The machine has an address in 23.9.9.0/24.
func (w *world) outside() proxy.Outside {
	return proxy.Outside{
		LookUp: func(_ context.Context, host string) ([]netip.Addr, error) {
			w.mutex.Lock()
			defer w.mutex.Unlock()
			w.lookedUp = append(w.lookedUp, host)
			var found []netip.Addr
			for _, number := range numbers[host] {
				found = append(found, netip.MustParseAddr(number))
			}
			if found == nil {
				return nil, errors.New("no such name")
			}
			return found, nil
		},
		Networks: func() ([]netip.Prefix, error) { return []netip.Prefix{netip.MustParsePrefix("23.9.9.1/24")}, nil },
		Connect: func(ctx context.Context, to netip.AddrPort) (carry.Connection, error) {
			w.mutex.Lock()
			w.reached = append(w.reached, to.String())
			w.connectBy, _ = ctx.Deadline()
			w.connectWithin = time.Until(w.connectBy)
			w.mutex.Unlock()
			connection, err := net.Dial("tcp", w.server)
			if err != nil {
				return nil, err
			}
			return connection.(*net.TCPConn), nil
		},
		Roots: w.roots,
	}
}

// serveTent serves a tent with the list given in a world with a server that does not encrypt.
// The server cuts off a request for /cut without an answer, and answers one for /large with too large headers.
// The headers for /nearly-large take a little less than the 64 KiB that the proxy lets through.
// It returns a connection from the tent and what ends the tent.
func serveTent(t *testing.T, w *world, list place.List) (connection net.Conn, end func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/cut":
			taken, _, err := http.NewResponseController(to).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			// Without a wait for what is unsent, closing resets the connection.
			if err := errors.Join(taken.(*net.TCPConn).SetLinger(0), taken.Close()); err != nil {
				t.Error(err)
			}
			return
		case "/large":
			to.Header().Set("X-Large", strings.Repeat("a", 70<<10))
		case "/nearly-large":
			to.Header().Set("X-Large", strings.Repeat("a", 63<<10))
		}
		fmt.Fprintf(to, "host %s, path %s, login %q", request.Host, request.RequestURI, request.Header.Get("Proxy-Authorization"))
	}))
	t.Cleanup(server.Close)
	w.server = server.Listener.Addr().String()
	return connectTo(t, w, list, proxy.SocketName)
}

// connectTo serves a tent with the list given, and returns a connection from the tent to the socket called name.
// It also returns what ends the tent.
func connectTo(t *testing.T, w *world, list place.List, name string) (connection net.Conn, end func()) {
	t.Helper()
	tent := serveList(t, w, list)
	return tent.connect(t, name), tent.end
}

// servedTent is a tent that a proxy of its own serves.
type servedTent struct {
	// sockets is the folder of the tent's sockets.
	sockets    string
	campFolder string
	// records is the folder that holds the log.
	records string
	// end ends the proxy, and with it the tent.
	end func()
	// stopped is closed when the proxy no longer serves the tent.
	stopped <-chan struct{}
}

// connect returns a connection from the tent to the socket called name.
func (tent servedTent) connect(t *testing.T, name string) net.Conn {
	t.Helper()
	connection, err := net.Dial("unix", filepath.Join(tent.sockets, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	return connection
}

// logged returns what the log holds, first as it is written and then line by line.
func (tent servedTent) logged(t *testing.T) (string, []netlog.Line) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(tent.records, "network-*"))
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text += string(content)
	}
	var lines []netlog.Line
	for written := range strings.Lines(text) {
		var line netlog.Line
		if err := json.Unmarshal([]byte(written), &line); err != nil {
			t.Fatalf("the log holds the line %q: %v", written, err)
		}
		lines = append(lines, line)
	}
	return text, lines
}

// serveList serves a tent with the list given until the test ends.
func serveList(t *testing.T, w *world, list place.List) servedTent {
	t.Helper()
	tent := servedTent{sockets: socketFolder(t), campFolder: t.TempDir(), records: filepath.Join(t.TempDir(), ".tenter")}
	answered := make(chan struct{})
	// This runs once the proxy has ended.
	t.Cleanup(func() { <-answered })
	daemon := startProxy(t, w, program.Place{CampFolder: tent.campFolder, Records: tent.records})
	tent.end, tent.stopped = func() { daemon.socket.Close() }, daemon.stopped
	go func() {
		defer close(answered)
		answerProxy(t, daemon, w.waited)
	}()
	network, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	daemon.say(t, `{"version":2,"environment":[]}`)
	daemon.say(t, fmt.Sprintf(`{"message":"serve","tent":"b25l","socket_folder":%q,"network":%s}`,
		inBase64(tent.sockets), network))
	// The proxy listens once it takes the next message.
	daemon.say(t, `{"message":"forget","tent":"b3RoZXI="}`)
	return tent
}

// answerProxy answers each question of the proxy about a login with waited, until the proxy ends.
// Every refusal and every report fails the test.
func answerProxy(t *testing.T, daemon *playedDaemon, waited program.WaitResult) {
	for {
		line, err := daemon.lines.ReadBytes('\n')
		if err != nil {
			return
		}
		var said struct {
			Message string  `json:"message"`
			Number  int     `json:"number"`
			Refusal *string `json:"refusal"`
		}
		if err := json.Unmarshal(line, &said); err != nil || said.Refusal != nil || said.Message == program.ReportKind {
			t.Errorf("the proxy said %s, %v", line, err)
		}
		if said.Message == program.WaitKind {
			// This fails when the test has ended the proxy.
			_, _ = fmt.Fprintf(daemon.socket, `{"message":"waited","number":%d,"result":%q}`+"\n", said.Number, waited)
		}
	}
}

// ask sends a request, and returns the code of the answer, and its text unless a tunnel was opened.
func ask(t *testing.T, connection net.Conn, answers *bufio.Reader, request string) (code int, text string) {
	t.Helper()
	answer, text := askWhole(t, connection, answers, request)
	return answer.StatusCode, text
}

// askWhole sends a request, and returns the answer, and its text unless a tunnel was opened.
func askWhole(t *testing.T, connection net.Conn, answers *bufio.Reader, request string) (answer *http.Response, text string) {
	t.Helper()
	if _, err := io.WriteString(connection, request); err != nil {
		t.Fatal(err)
	}
	answer, err := http.ReadResponse(answers, nil)
	if err != nil {
		t.Fatalf("%q got no answer: %v", request, err)
	}
	if strings.HasPrefix(request, "CONNECT ") && answer.StatusCode == http.StatusOK {
		return answer, ""
	}
	content, err := io.ReadAll(answer.Body)
	if err != nil {
		t.Fatal(err)
	}
	return answer, string(content)
}

func TestAddressesAreJudgedBeforeTheyAreReached(t *testing.T) {
	t.Parallel()
	const some, all = false, true
	const numberReason, formReason, localReason = "is a number, and only names", "not an ordinary name", "leads to this machine"
	const entryReason = "the address in the variable API_URL"
	// longestConnect is how long the proxy tries to connect to a server.
	const longestConnect = 10 * time.Second
	tests := []struct {
		name string
		// every is true when the policy opens every address, and otherwise it opens nrk.no on the ports 443 and 80.
		every bool
		// asked is the first line of a request, without the version.
		asked string
		code  int
		// text is part of the answer.
		text string
		// reached is the number that the proxy connects to, and empty when it must connect to none.
		reached string
	}{
		{"listed", some, "CONNECT nrk.no:443", 200, "", "23.1.2.3:443"},
		{"below a listed one", some, "CONNECT www.nrk.no:443", 200, "", "23.1.2.4:443"},
		{"capital letters", some, "CONNECT WWW.NRK.no:443", 200, "", "23.1.2.4:443"},
		{"IPv6", some, "CONNECT six.nrk.no:443", 200, "", "[2606:4700::1]:443"},
		{"page that is not encrypted", some, "GET http://nrk.no/a%2Fb?c=1;d", 200, "host nrk.no, path /a%2Fb?c=1;d", "23.1.2.3:80"},
		{"not listed", some, "CONNECT other.no:443", 403, "\nnetwork: [other.no]\n", ""},
		{"page that is not listed", some, "GET http://other.no/", 403, "\nnetwork: [other.no:80]\n", ""},
		{"listed as the end of another name", some, "CONNECT evilnrk.no:443", 403, "network: [evilnrk.no]", ""},
		{"another port", some, "CONNECT nrk.no:22", 403, "network: [nrk.no:22]", ""},
		{"every address", all, "CONNECT other.no:8443", 200, "", "23.1.2.5:8443"},

		{"address with rules", some, "CONNECT API.nrk.no:443", 403, entryReason, ""},
		{"address with rules and every address", all, "CONNECT api.nrk.no:443", 403, entryReason, ""},
		{"address with rules as a page", all, "GET http://api.nrk.no:443/", 403, entryReason, ""},
		{"another port of an address with rules", some, "GET http://api.nrk.no/", 200, "host api.nrk.no,", "23.1.2.8:80"},
		{"below an address with rules", some, "CONNECT below.api.nrk.no:443", 200, "", "23.1.2.9:443"},
		{"address with trust as a page", some, "GET http://trusted.nrk.no:443/", 403, "ask for https:// and not http://", ""},
		{"address with trust as a page and every address", all, "GET http://trusted.nrk.no:443/", 403, "ask for https:// and not http://", ""},
		{"another port of an address with trust", some, "GET http://trusted.nrk.no/", 200, "host trusted.nrk.no,", "23.1.2.14:80"},

		{"dot at the end with every address", all, "CONNECT nrk.no.:443", 403, formReason, ""},
		{"letter outside ASCII", some, "CONNECT blåbær.no:443", 403, formReason, ""},
		{"user name", some, "CONNECT user:pw@nrk.no:443", 403, "user name", ""},
		{"user name for a page", all, "GET http://nrk.no@other.no/", 403, "user name", ""},
		{"no port", some, "CONNECT nrk.no", 403, "port", ""},
		{"port 0", all, "CONNECT nrk.no:0", 403, "port", ""},
		{"full address of an encrypted page", all, "GET https://nrk.no/", 400, "http://", ""},
		{"no address", all, "GET /", 400, "http://", ""},

		{"number", some, "CONNECT 23.1.2.3:443", 403, numberReason, ""},
		{"number of this machine", some, "GET http://127.0.0.1/", 403, numberReason, ""},
		{"short number", some, "CONNECT 127.1:443", 403, numberReason, ""},
		{"hexadecimal number", some, "CONNECT 0x7f000001:443", 403, numberReason, ""},
		{"IPv6 number", some, "CONNECT [::1]:443", 403, numberReason, ""},
		{"number with every address", all, "CONNECT 23.1.2.3:443", 200, "", "23.1.2.3:443"},
		{"IPv6 number with every address", all, "CONNECT [2606:4700::1]:443", 200, "", "[2606:4700::1]:443"},
		{"short number with every address", all, "CONNECT 127.1:443", 403, "unusual form", ""},
		{"hexadecimal number with every address", all, "CONNECT 0x7f000001:443", 403, "unusual form", ""},
		{"whole number with every address", all, "CONNECT 2130706433:443", 403, "unusual form", ""},
		{"number of this machine with every address", all, "CONNECT 127.0.0.1:443", 403, localReason, ""},
		{"0.0.0.0 with every address", all, "CONNECT 0.0.0.0:443", 403, localReason, ""},
		{"IPv4 in IPv6 with every address", all, "CONNECT [::ffff:127.0.0.1]:443", 403, localReason, ""},

		{"name of this machine", some, "CONNECT here.nrk.no:443", 403, localReason, ""},
		{"name of this machine with every address", all, "GET http://here.nrk.no/", 403, localReason, ""},
		{"name of this machine in IPv6", some, "CONNECT here6.nrk.no:443", 403, localReason, ""},
		{"name of a router", some, "CONNECT router.nrk.no:443", 403, localReason, ""},
		{"name of a cloud's own server", some, "CONNECT cloud.nrk.no:443", 403, localReason, ""},
		{"name in a private IPv6 network", some, "CONNECT private6.nrk.no:443", 403, localReason, ""},
		{"name of a mapped number", some, "CONNECT mapped.nrk.no:443", 403, localReason, ""},
		{"name of a translated number", some, "CONNECT translated.nrk.no:443", 403, localReason, ""},
		{"name of a translated public number", some, "CONNECT translated2.nrk.no:443", 200, "", "[64:ff9b::1701:206]:443"},
		{"name of a 6to4 number", some, "CONNECT six-to-four.nrk.no:443", 403, localReason, ""},
		{"name in a public network of this machine", some, "CONNECT neighbour.nrk.no:443", 403, localReason, ""},
		{"translated name in such a network", some, "CONNECT neighbour6.nrk.no:443", 403, localReason, ""},
		{"name with a local and a public number", some, "CONNECT mixed.nrk.no:443", 200, "", "23.1.2.7:443"},
		{"name that does not exist", some, "CONNECT gone.nrk.no:443", 502, "no such name", ""},
	}
	example := readRules(t)
	// add appends a row for a host of the example, asked for on a port, that must be answered with 403.
	add := func(host string, port uint16, text string) {
		asked := fmt.Sprintf("CONNECT %s:%d", host, port)
		row := tests[0]
		row.name, row.every, row.asked, row.code, row.text, row.reached = asked, some, asked, 403, text, ""
		tests = append(tests, row)
	}
	for _, host := range example.Hosts.Accepted {
		add(host, example.DefaultPort, "\nnetwork: ["+host+"]\n")
		other := example.DefaultPort + 1
		add(host, other, fmt.Sprintf("\nnetwork: [%s:%d]\n", host, other))
	}
	for _, host := range example.Below.Others {
		add(host, example.DefaultPort, "\nnetwork: ["+host+"]\n")
	}
	for _, host := range example.Below.Covered {
		row := tests[0]
		row.name, row.asked = "covered "+host, fmt.Sprintf("CONNECT %s:%d", host, example.DefaultPort)
		// The names that the test leads nowhere are looked up all the same.
		if numbers[host] == nil {
			row.code, row.text, row.reached = 502, "no such name", ""
		}
		tests = append(tests, row)
	}
	for _, host := range example.Hosts.Refused {
		reason := formReason
		// The proxy asks whether a name is a number before it asks for its form.
		if host == "example.123" {
			reason = numberReason
		}
		add(host, example.DefaultPort, reason)
	}
	// addNumber appends a row for a number that is asked for while every address is open.
	addNumber := func(number string, code int, text, reached string) {
		row := tests[0]
		row.name, row.every, row.asked = "number "+number, all, "CONNECT "+number+":443"
		row.code, row.text, row.reached = code, text, reached
		tests = append(tests, row)
	}
	// There is one number for each range that is not on the public internet.
	for _, number := range []string{
		"0.255.255.255", "10.255.255.255", "100.64.0.0", "127.255.255.255", "169.254.0.0", "172.31.255.255",
		"192.0.0.255", "192.0.2.1", "192.31.196.1", "192.52.193.1", "192.88.99.1", "192.168.255.255",
		"192.175.48.1", "198.19.255.255", "198.51.100.1", "203.0.113.1", "224.0.0.0", "255.255.255.255",
		"[2001:1ff::1]", "[2001:db8:ffff::1]", "[2620:4f:8000::1]", "[3fff:fff::1]",
	} {
		addNumber(number, 403, localReason, "")
	}
	// Each of these lies right beside one of those ranges.
	for _, number := range []string{
		"100.63.255.255", "100.128.0.0", "172.15.255.255", "172.32.0.0", "192.0.1.255", "192.0.3.0",
		"198.17.255.255", "198.20.0.0", "223.255.255.255",
		"[2001:200::1]", "[2001:db7:ffff::1]", "[2001:db9::1]", "[2620:4f:8001::1]", "[3fff:1000::1]",
	} {
		addNumber(number, 200, "", number+":443")
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			list := place.List{EveryAddress: tt.every, Entries: []place.Entry{
				{Host: "api.nrk.no", Port: 443, Variable: "API_URL"}, {Host: "trusted.nrk.no", Port: 443, Trust: "SSL_CERT_FILE"}}}
			if !tt.every {
				list.Network = []place.Address{{Host: example.Below.Open, Port: 443}, {Host: example.Below.Open, Port: 80}}
			}
			w := &world{}
			connection, _ := serveTent(t, w, list)
			begun := time.Now()
			answer, text := askWhole(t, connection, bufio.NewReader(connection), tt.asked+" HTTP/1.1\r\nHost: nrk.no\r\n\r\n")
			code := answer.StatusCode
			if code != tt.code || !strings.Contains(text, tt.text) {
				t.Errorf("the answer is %d %q; want %d with %q", code, text, tt.code, tt.text)
			}
			if strings.HasPrefix(tt.asked, "CONNECT ") && code != http.StatusOK {
				isOdd := func(sign rune) bool { return sign < ' ' || sign > '~' }
				if !strings.Contains(answer.Status, strings.TrimSpace(tt.text)) || strings.ContainsFunc(answer.Status, isOdd) {
					t.Errorf("the status is %q; want %q in it, and only ordinary signs", answer.Status, tt.text)
				}
			}
			if code == http.StatusForbidden && strings.Contains(text, "network: [") != strings.Contains(tt.text, "network: [") {
				t.Errorf("the answer is %q; want a line only when one can open the address", text)
			}
			w.mutex.Lock()
			defer w.mutex.Unlock()
			if got := strings.Join(w.reached, " "); got != tt.reached {
				t.Errorf("the proxy connected to %q; want %q", got, tt.reached)
			}
			isTooShort := w.connectBy.Before(begun.Add(longestConnect))
			if tt.reached != "" && (isTooShort || w.connectWithin > longestConnect) {
				t.Errorf("the proxy gave the server %v to connect; want %v in all", w.connectWithin, longestConnect)
			}
			isJudgedByName := code == http.StatusForbidden && tt.text != localReason
			if isJudgedByName && len(w.lookedUp) > 0 {
				t.Errorf("the proxy looked up %q for a refused address; want nothing looked up", w.lookedUp)
			}
		})
	}
}

func TestEachRequestOnAConnectionIsJudgedByItself(t *testing.T) {
	t.Parallel()
	w := &world{}
	connection, end := serveTent(t, w, place.List{Network: []place.Address{{Host: "nrk.no", Port: 443}, {Host: "nrk.no", Port: 80}}})
	answers := bufio.NewReader(connection)
	const listed = "GET http://nrk.no/ HTTP/1.1\r\nHost: other.no\r\nProxy-Authorization: secret\r\n\r\n"
	const wantPage = `host nrk.no, path /, login ""`
	for _, one := range []struct {
		request string
		code    int
		text    string
	}{
		{listed, 200, wantPage},
		{"GET http://other.no/ HTTP/1.1\r\nHost: nrk.no\r\n\r\n", 403, "other.no"},
		{"POST http://nrk.no/cut HTTP/1.1\r\nHost: nrk.no\r\nContent-Length: 0\r\n\r\n", 502, "may have carried out the request"},
		{"GET http://nrk.no/large HTTP/1.1\r\nHost: nrk.no\r\n\r\n", 502, "headers exceeded 65536 bytes"},
		{"GET http://nrk.no/nearly-large HTTP/1.1\r\nHost: nrk.no\r\n\r\n", 200, "path /nearly-large"},
		{listed, 200, wantPage},
	} {
		code, text := ask(t, connection, answers, one.request)
		if code != one.code || !strings.Contains(text, one.text) {
			t.Errorf("%q gave %d %q; want %d with %q", one.request, code, text, one.code, one.text)
		}
		if strings.Contains(text, "did not reach") || strings.Contains(text, "->") {
			t.Errorf("%q gave %q; want no word of a server not reached, or of the address the proxy connected from", one.request, text)
		}
	}

	// The first request through the tunnel comes together with the one that opens it.
	const inTunnel = "GET /in HTTP/1.1\r\nHost: anything\r\n\r\n"
	if code, _ := ask(t, connection, answers, "CONNECT nrk.no:443 HTTP/1.1\r\nHost: nrk.no\r\n\r\n"+inTunnel); code != 200 {
		t.Fatalf("the tunnel gave %d; want 200", code)
	}
	for _, request := range []string{"", inTunnel} {
		if code, text := ask(t, connection, answers, request); code != 200 || !strings.Contains(text, "host anything, path /in") {
			t.Errorf("through the tunnel came %d %q; want the answer of the server", code, text)
		}
	}
	w.mutex.Lock()
	want := []string{"23.1.2.3:80", "23.1.2.3:80", "23.1.2.3:80", "23.1.2.3:80", "23.1.2.3:80", "23.1.2.3:443"}
	if !slices.Equal(w.reached, want) {
		t.Errorf("the proxy connected to %q; want %q", w.reached, want)
	}
	w.mutex.Unlock()

	end()
	if left, err := io.ReadAll(answers); len(left) > 0 {
		t.Errorf("the tunnel gave %q, %v after the tent ended; want nothing", left, err)
	}
}

// This test is not parallel, since it turns the garbage collector of the whole process off.
func TestConnectionsFarBeyondTheLimitAreClosedWithoutAnAnswer(t *testing.T) {
	// The collector closes a socket that nothing refers to, which would pass for the close that is tested.
	previous := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(previous) })
	// A tent can have the first number of connections, and the second is how many beyond those get an answer at once.
	const most, answered = 256, 16
	const request = "GET http://nrk.no/ HTTP/1.1\r\nHost: nrk.no\r\nConnection: close\r\n\r\n"
	tent := serveList(t, &world{}, place.List{})
	for range most {
		tent.connect(t, proxy.SocketName)
	}
	// The proxy answers these only once they send something.
	var waiting []net.Conn
	for range answered {
		waiting = append(waiting, tent.connect(t, proxy.SocketName))
	}
	for range 5 {
		connection := tent.connect(t, proxy.SocketName)
		if err := connection.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		// The write or the read can fail, depending on whether the proxy closed the connection before the request came.
		_, _ = io.WriteString(connection, request)
		answer, err := io.ReadAll(connection)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal("a connection far beyond the limit was not closed")
		}
		if len(answer) > 0 {
			t.Errorf("a connection far beyond the limit got %q; want it closed without an answer", answer)
		}
	}
	for _, connection := range waiting {
		code, text := ask(t, connection, bufio.NewReader(connection), request)
		if code != http.StatusServiceUnavailable || !strings.Contains(text, "too many open at once") {
			t.Errorf("a connection right beyond the limit got %d %q; want 503 with the reason", code, text)
		}
	}
}

func TestServingEndsWithAConnectionThatChangedItsProtocol(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(to http.ResponseWriter, _ *http.Request) {
		taken, _, err := http.NewResponseController(to).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer taken.Close()
		// The server says all it has to say, and goes on listening.
		_, err = io.WriteString(taken, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		if err := errors.Join(err, taken.(*net.TCPConn).CloseWrite()); err != nil {
			t.Error(err)
		}
		// This ends with an error or without one, as the proxy closes its side.
		_, _ = io.Copy(io.Discard, taken)
	}))
	t.Cleanup(server.Close)
	tent := serveList(t, &world{server: server.Listener.Addr().String()},
		place.List{Network: []place.Address{{Host: "nrk.no", Port: 80}}})
	connection := tent.connect(t, proxy.SocketName)
	answers := bufio.NewReader(connection)
	const upgrade = "GET http://nrk.no/ HTTP/1.1\r\nHost: nrk.no\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n"
	if code, _ := ask(t, connection, answers, upgrade); code != http.StatusSwitchingProtocols {
		t.Fatalf("the request for another protocol gave %d; want 101", code)
	}
	// The end of the server's side has come through when the connection gives nothing more.
	if _, err := io.ReadAll(answers); err != nil {
		t.Fatal(err)
	}

	tent.end()
	select {
	case <-tent.stopped:
	case <-time.After(10 * time.Second):
		t.Error("the proxy still serves the tent after it ended")
	}
}

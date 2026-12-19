// server_test.go drives the proxy in process, through a fake resolver, dialer and interface list.
// It checks the proxy's answers, its dials and the events it writes.

package proxy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/tenter/internal/proxy"
)

// fakeHosts maps each host name the tests name to the addresses the fake resolver answers for it.
var fakeHosts = map[string][]netip.Addr{
	// allowed.test answers a private address before a global one, which the proxy dials.
	"allowed.test":   {netip.MustParseAddr("10.0.0.7"), netip.MustParseAddr("93.184.217.1")},
	"mapped.test":    {netip.MustParseAddr("::ffff:10.0.0.1")},
	"nat64.test":     {netip.MustParseAddr("64:ff9b::a00:1")},
	"sixtofour.test": {netip.MustParseAddr("2002:a00:1::")},
	"own.test":       {netip.MustParseAddr("93.184.216.10")},
	"onlink.test":    {netip.MustParseAddr("93.184.216.77")},
	"upper.test":     {netip.MustParseAddr("93.184.217.2")},
	"a.sub.test":     {netip.MustParseAddr("93.184.217.3")},
	"sub.test":       {netip.MustParseAddr("93.184.217.4")},
	// An address literal resolves to itself.
	"93.184.217.1": {netip.MustParseAddr("93.184.217.1")},
	"93.184.217.9": {netip.MustParseAddr("93.184.217.9")},
}

// fakeLocalPrefixes is the fake machine's one interface: the address 93.184.216.10 with a /24 on-link prefix.
var fakeLocalPrefixes = []netip.Prefix{netip.MustParsePrefix("93.184.216.10/24")}

// fakeNow is the time the tests' clock answers, in a zone other than UTC.
var fakeNow = time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("CET", 3600))

// fakeNowInUTC is fakeNow as an event writes it.
const fakeNowInUTC = "2026-12-08T09:00:00Z"

// fakeUpstream is the fake network's far side: each dial reaches an upstream that reads ping and answers pong!.
type fakeUpstream struct {
	mu       sync.Mutex
	resolved []string
	dialed   []netip.AddrPort
}

// network answers the fake network that resolves fakeHosts, case-folded and without a trailing dot.
// It lists fakeLocalPrefixes and dials upstream.
func (upstream *fakeUpstream) network() proxy.Network {
	return proxy.Network{
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			upstream.mu.Lock()
			upstream.resolved = append(upstream.resolved, host)
			upstream.mu.Unlock()
			addresses, known := fakeHosts[strings.TrimSuffix(strings.ToLower(host), ".")]
			if !known {
				return nil, fmt.Errorf("no such host %s", host)
			}
			return addresses, nil
		},
		Dial: func(_ context.Context, address netip.AddrPort) (net.Conn, error) {
			upstream.mu.Lock()
			upstream.dialed = append(upstream.dialed, address)
			upstream.mu.Unlock()
			near, far := net.Pipe()
			go answerPing(far)
			return near, nil
		},
		InterfacePrefixes: func() ([]netip.Prefix, error) { return fakeLocalPrefixes, nil },
	}
}

// dials answers the addresses the proxy has dialled, in order.
func (upstream *fakeUpstream) dials() []netip.AddrPort {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	return append([]netip.AddrPort(nil), upstream.dialed...)
}

// lookups answers the host names the proxy has resolved, in order.
func (upstream *fakeUpstream) lookups() []string {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	return append([]string(nil), upstream.resolved...)
}

// fakeClock answers fakeNow.
func fakeClock() time.Time {
	return fakeNow
}

// answerPing reads ping from connection, answers pong! and closes it.
func answerPing(connection net.Conn) {
	defer connection.Close()
	ping := make([]byte, len("ping"))
	if _, err := io.ReadFull(connection, ping); err != nil {
		return
	}
	_, _ = io.WriteString(connection, "pong!")
}

// failingWriter fails every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// failableWriter discards every write until failing is set, and fails every write after.
type failableWriter struct {
	failing atomic.Bool
}

func (writer *failableWriter) Write(data []byte) (int, error) {
	if writer.failing.Load() {
		return 0, errors.New("disk full")
	}
	return len(data), nil
}

// serveProxy serves a proxy for the ports [443] on a new loopback listener, writing events through events.
// It counts the program's bytes with budget, or against no budget when budget is nil.
// It answers the listener's address and the proxy.
func serveProxy(t *testing.T, events *proxy.EventWriter, budget *proxy.BudgetCounter, upstream *fakeUpstream) (
	string, *proxy.Server,
) {
	t.Helper()
	return serveProxyWithHosts(t, events, budget, nil, upstream)
}

// serveProxyWithHosts serves a proxy as serveProxy does, holding its untrusted tunnels to hosts when hosts is not nil.
func serveProxyWithHosts(t *testing.T, events *proxy.EventWriter, budget *proxy.BudgetCounter, hosts *proxy.HostList,
	upstream *fakeUpstream,
) (string, *proxy.Server) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := proxy.NewServer(listener, proxy.Config{
		Ports: []int{443}, Hosts: hosts, Network: upstream.network(), Events: events, Budget: budget, Clock: fakeClock,
	})
	served := make(chan error, 1)
	go func() { served <- server.Serve() }()
	t.Cleanup(func() {
		server.Shutdown()
		if err := <-served; err != nil {
			t.Errorf("Serve() = %v; want nil after Shutdown", err)
		}
	})
	return listener.Addr().String(), server
}

// exchange sends request on a new connection to the proxy at address.
// It answers all it reads until the proxy closes the connection for writing.
func exchange(t testing.TB, address, request string) string {
	t.Helper()
	connection, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(connection, request); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(connection)
	if err != nil {
		t.Fatalf("read the proxy's reply to %q: %v", request, err)
	}
	return string(reply)
}

// sortByConnection sorts events by their connection, keeping the order of each connection's own events.
// A client reads the end of its answer before the connection's last event is written,
// so the events of the client's next connection can land ahead of that one.
func sortByConnection(events []map[string]any) []map[string]any {
	slices.SortStableFunc(events, func(a, b map[string]any) int {
		return int(a["conn"].(float64) - b["conn"].(float64))
	})
	return events
}

// readEvents decodes each line of text, the events of one start.
// It checks that each is one JSON object on one line, carrying the start's one id of 26 characters.
// It answers the events with the start id replaced by `<start>`.
func readEvents(t *testing.T, text string) []map[string]any {
	t.Helper()
	var events []map[string]any
	var start any
	for _, line := range strings.SplitAfter(text, "\n") {
		if line == "" {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil || !strings.HasSuffix(line, "}\n") {
			t.Fatalf("the event line %q is no JSON object on one line: %v", line, err)
		}
		if id, _ := event["start"].(string); len(id) != 26 || (start != nil && id != start) {
			t.Fatalf("the event line %q carries the start id %q; want the start's one id of 26 characters", line, id)
		}
		start = event["start"]
		event["start"] = "<start>"
		events = append(events, event)
	}
	return events
}

func TestProxyCarriesATunnelAndCountsItsBytesInItsCloseEvent(t *testing.T) {
	t.Parallel()
	var written bytes.Buffer
	// The start's label rides in every event; the other tests' starts have none, and their events no label field.
	events := proxy.NewEventWriter(&written, fakeClock, "hub/run-7")
	upstream := &fakeUpstream{}
	address, server := serveProxy(t, events, nil, upstream)
	if err := events.Start("proxy", "log", []int{443}); err != nil {
		t.Fatal(err)
	}

	// The tunnel's first bytes follow the head in the same write, so the proxy holds them in its read buffer.
	reply := exchange(t, address, "CONNECT allowed.test:443 HTTP/1.1\r\nHost: allowed.test:443\r\n\r\nping")
	server.Shutdown()
	if err := events.End(0); err != nil {
		t.Fatal(err)
	}

	if want := "HTTP/1.1 200 Connection established\r\n\r\npong!"; reply != want {
		t.Errorf("the tunnel answered %q; want %q", reply, want)
	}
	if diff := cmp.Diff([]netip.AddrPort{netip.MustParseAddrPort("93.184.217.1:443")}, upstream.dials(),
		cmpopts.EquateComparable(netip.AddrPort{})); diff != "" {
		t.Errorf("the proxy's dials mismatch (-want +got):\n%s", diff)
	}
	// bytes_out is the head's 61 bytes and ping's 4; bytes_in is pong!'s 5.
	want := []map[string]any{
		{
			"time": fakeNowInUTC, "start": "<start>", "label": "hub/run-7", "event": "start",
			"access": "proxy", "mode": "log", "ports": []any{443.0},
		},
		{
			"time": fakeNowInUTC, "start": "<start>", "label": "hub/run-7", "event": "connect", "conn": 1.0,
			"host": "allowed.test", "port": 443.0, "address": "93.184.217.1", "route": "untrusted",
		},
		{
			"time": fakeNowInUTC, "start": "<start>", "label": "hub/run-7", "event": "close", "conn": 1.0,
			"bytes_out": 65.0, "bytes_in": 5.0, "duration_ms": 0.0,
		},
		{"time": fakeNowInUTC, "start": "<start>", "label": "hub/run-7", "event": "end", "status": 0.0},
	}
	if diff := cmp.Diff(want, readEvents(t, written.String())); diff != "" {
		t.Errorf("the events mismatch (-want +got):\n%s", diff)
	}
}

func TestProxyRefusesARequestItMayNotServe(t *testing.T) {
	t.Parallel()
	const noAddress = " has no address the proxy may dial: "
	tests := []struct {
		name       string
		target     string
		request    string
		wantReason string
	}{
		{"MappedAddressOfARefusedClass", "mapped.test:443", "",
			"mapped.test" + noAddress + "10.0.0.1 is not a global unicast address"},
		{"NAT64AddressOfARefusedClass", "nat64.test:443", "",
			"nat64.test" + noAddress + "64:ff9b::a00:1 embeds 10.0.0.1, which is not a global unicast address"},
		{"SixToFourAddressOfARefusedClass", "sixtofour.test:443", "",
			"sixtofour.test" + noAddress + "2002:a00:1:: embeds 10.0.0.1, which is not a global unicast address"},
		{"TheMachinesOwnAddress", "own.test:443", "",
			"own.test" + noAddress + "93.184.216.10 lies inside 93.184.216.10/24, a prefix of the machine's own interfaces"},
		{"AnAddressInsideAnInterfacesOnLinkPrefix", "onlink.test:443", "",
			"onlink.test" + noAddress + "93.184.216.77 lies inside 93.184.216.10/24, a prefix of the machine's own interfaces"},
		{"APortOutsideThePorts", "allowed.test:80", "", "port 80 is not among the untrusted ports [443]"},
		{"AnAbsoluteFormRequest", "http://allowed.test/", "GET http://allowed.test/ HTTP/1.1\r\nHost: allowed.test\r\n\r\n",
			"an absolute-form request; the proxy serves CONNECT and the trusted routes' origin-form requests alone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written bytes.Buffer
			upstream := &fakeUpstream{}
			address, server := serveProxy(t, proxy.NewEventWriter(&written, fakeClock, ""), nil, upstream)
			request := tt.request
			if request == "" {
				request = "CONNECT " + tt.target + " HTTP/1.1\r\nHost: " + tt.target + "\r\n\r\n"
			}

			reply := exchange(t, address, request)
			server.Shutdown()

			if reply != forbidden {
				t.Errorf("the proxy answered %q; want %q", reply, forbidden)
			}
			if dials := upstream.dials(); len(dials) != 0 {
				t.Errorf("the proxy dialled %v; want no dial", dials)
			}
			want := []map[string]any{{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 1.0,
				"target": tt.target, "reason": tt.wantReason}}
			if diff := cmp.Diff(want, readEvents(t, written.String())); diff != "" {
				t.Errorf("the events mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestProxyAnswersAnOversizedHeadWhileTheClientStillSends(t *testing.T) {
	t.Parallel()
	var written bytes.Buffer
	address, server := serveProxy(t, proxy.NewEventWriter(&written, fakeClock, ""), nil, &fakeUpstream{})
	// The head passes the proxy's 64 KiB bound many times over, so the proxy refuses it with most of it unread.
	request := "GET / HTTP/1.1\r\nX-Padding: " + strings.Repeat("a", 4<<20) + "\r\n\r\n"

	reply := exchange(t, address, request)
	server.Shutdown()

	if want := "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"; reply != want {
		t.Errorf("the proxy answered %q; want %q", reply, want)
	}
	want := []map[string]any{{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 1.0,
		"target": "", "reason": "unreadable request: the request's line and headers pass 65536 bytes"}}
	if diff := cmp.Diff(want, readEvents(t, written.String())); diff != "" {
		t.Errorf("the events mismatch (-want +got):\n%s", diff)
	}
}

func TestProxyClosesTheConnectionOfALostEventAndRefusesTheNext(t *testing.T) {
	t.Parallel()
	events := proxy.NewEventWriter(failingWriter{}, fakeClock, "")
	upstream := &fakeUpstream{}
	address, _ := serveProxy(t, events, nil, upstream)
	const request = "CONNECT allowed.test:443 HTTP/1.1\r\nHost: allowed.test:443\r\n\r\n"

	first := exchange(t, address, request)
	next := exchange(t, address, request)

	if first != "" {
		t.Errorf("the connection whose connect event was lost read %q; want it closed with no answer", first)
	}
	if next != forbidden {
		t.Errorf("the connection after a lost event read %q; want %q", next, forbidden)
	}
	if events.Failure() == nil {
		t.Errorf("EventWriter.Failure() = nil after a failed write; want its error")
	}
	if diff := cmp.Diff([]netip.AddrPort{netip.MustParseAddrPort("93.184.217.1:443")}, upstream.dials(),
		cmpopts.EquateComparable(netip.AddrPort{})); diff != "" {
		t.Errorf("the proxy's dials mismatch (-want +got):\n%s", diff)
	}
}

func TestProxyClosesAnOpenTunnelOnceAnEventIsLost(t *testing.T) {
	t.Parallel()
	writer := &failableWriter{}
	address, _ := serveProxy(t, proxy.NewEventWriter(writer, fakeClock, ""), nil, &fakeUpstream{})
	tunnel, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer tunnel.Close()
	if err := tunnel.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tunnel, connectRequest("allowed.test:443")); err != nil {
		t.Fatal(err)
	}
	established := make([]byte, len("HTTP/1.1 200 Connection established\r\n\r\n"))
	if _, err := io.ReadFull(tunnel, established); err != nil {
		t.Fatal(err)
	}
	writer.failing.Store(true)

	// The refused port's event is the write that fails; the fake upstream waits for the tunnel's ping meanwhile.
	refused := exchange(t, address, connectRequest("allowed.test:80"))
	rest, err := io.ReadAll(tunnel)

	if refused != "" {
		t.Errorf("the connection whose refused event was lost read %q; want it closed with no answer", refused)
	}
	if err != nil || len(rest) != 0 {
		t.Errorf("the open tunnel read %q and %v after the lost event; want it closed with nothing more", rest, err)
	}
}

// forbidden is the proxy's answer to a request it refuses with 403.
const forbidden = "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"

// connectRequest answers the head of a CONNECT to target.
func connectRequest(target string) string {
	return "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n"
}

// exchangeAll sends each of requests on a new connection to the proxy at address, one after another.
// It answers what the proxy sent back on each.
func exchangeAll(t *testing.T, address string, requests ...string) []string {
	t.Helper()
	replies := make([]string, 0, len(requests))
	for _, request := range requests {
		replies = append(replies, exchange(t, address, request))
	}
	return replies
}

func TestProxyHoldsUntrustedTunnelsToTheHostList(t *testing.T) {
	t.Parallel()
	const established = "HTTP/1.1 200 Connection established\r\n\r\npong!"
	entries := []string{"allowed.test", "Upper.TEST.", "*.sub.test", "k8s.test", "93.184.217.9"}
	// connectEvent answers the connect event of a tunnel to host, reaching address.
	connectEvent := func(host, address string) map[string]any {
		return map[string]any{"time": fakeNowInUTC, "start": "<start>", "event": "connect", "conn": 1.0,
			"host": host, "port": 443.0, "address": address, "route": "untrusted"}
	}
	// refusedEvent answers the refused event of a CONNECT to host on port 443 that the list does not match.
	refusedEvent := func(host string) map[string]any {
		return map[string]any{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 1.0,
			"target": host + ":443", "reason": host + " is not among the untrusted hosts"}
	}
	tests := []struct {
		name      string
		enforce   bool
		host      string
		wantReply string
		// wantEvent is the tunnel's first event.
		wantEvent map[string]any
	}{
		{"AListedNameInAnotherCaseWithATrailingDot", true, "ALLOWED.test.", established,
			connectEvent("ALLOWED.test.", "93.184.217.1")},
		{"ANameAnEntryListsInAnotherCaseWithATrailingDot", true, "upper.test", established,
			connectEvent("upper.test", "93.184.217.2")},
		{"ANameBelowASuffix", true, "a.sub.test", established, connectEvent("a.sub.test", "93.184.217.3")},
		{"TheSuffixItself", true, "sub.test", forbidden, refusedEvent("sub.test")},
		{"AnUnlistedName", true, "own.test", forbidden, refusedEvent("own.test")},
		{"AListedAddress", true, "93.184.217.9", established, connectEvent("93.184.217.9", "93.184.217.9")},
		{"AnUnlistedAddressOfAListedName", true, "93.184.217.1", forbidden, refusedEvent("93.184.217.1")},
		{"AnUnlistedAddressWithATrailingDot", true, "93.184.217.1.", forbidden, refusedEvent("93.184.217.1.")},
		// U+212A, the Kelvin sign, lower-cases to `k` under Unicode folding.
		{"ANameOnlyUnicodeFoldingWouldMatch", true, "K8s.test", forbidden, refusedEvent("K8s.test")},
		{"LogForwardsAnUnlistedNameAndMarksItsConnect", false, "sub.test", established,
			map[string]any{"time": fakeNowInUTC, "start": "<start>", "event": "connect", "conn": 1.0,
				"host": "sub.test", "port": 443.0, "address": "93.184.217.4", "route": "untrusted", "would_refuse": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written bytes.Buffer
			upstream := &fakeUpstream{}
			address, server := serveProxyWithHosts(t, proxy.NewEventWriter(&written, fakeClock, ""), nil,
				proxy.NewHostList(entries, tt.enforce), upstream)

			reply := exchange(t, address, connectRequest(tt.host+":443")+"ping")
			server.Shutdown()

			if reply != tt.wantReply {
				t.Errorf("the proxy answered %q; want %q", reply, tt.wantReply)
			}
			if events := readEvents(t, written.String()); len(events) == 0 || !cmp.Equal(tt.wantEvent, events[0]) {
				t.Errorf("the events are %v; want the first %v", events, tt.wantEvent)
			}
			if lookups := upstream.lookups(); tt.wantReply == forbidden && len(lookups) != 0 {
				t.Errorf("the proxy resolved %v for a host the list refuses; want no lookup", lookups)
			}
		})
	}
}

func TestProxyHoldsUntrustedHostsToTheirBudgets(t *testing.T) {
	t.Parallel()
	const noAddress = " has no address the proxy may dial: "
	const established = "HTTP/1.1 200 Connection established\r\n\r\n"
	portRefused := connectRequest("allowed.test:80")
	tests := []struct {
		name    string
		budgets proxy.Budgets
		// daily, when set, is the daily budget, counted in a state file of the test's own that holds dailyInitial.
		// An empty dailyInitial leaves the state file missing.
		daily        *proxy.DailyBudget
		dailyInitial string
		requests     []string
		wantReplies  []string
		// wantEvents writes the state file's path as <state>.
		wantEvents []map[string]any
		// wantLookups, wantDials and wantState, the daily state once the lease is given back, are checked when set.
		wantLookups []string
		wantDials   []netip.AddrPort
		wantState   map[string]any
	}{
		{
			// The first two heads take 59 and 39 bytes, the whole budget; the third passes it.
			name:        "RefusedRequestsCountAgainstTheSessionBudgetAndGoSilentPastIt",
			budgets:     proxy.Budgets{Enforce: true, SessionBytes: new(int64(98))},
			requests:    []string{portRefused, "GET /x HTTP/1.1\r\nHost: allowed.test\r\n\r\n", portRefused, portRefused},
			wantReplies: []string{forbidden, forbidden, forbidden, forbidden},
			wantEvents: []map[string]any{
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 1.0,
					"target": "allowed.test:80", "reason": "port 80 is not among the untrusted ports [443]"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 2.0,
					"target": "/x", "reason": "no route serves the path /x"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 3.0,
					"budget": "session_bytes", "limit": 98.0, "amount": 157.0, "enforced": true},
			},
		},
		{
			// The two names the proxy refuses count; MAPPED.TEST folds to a name already counted.
			// own.test is the third name and writes the budget event; sixtofour.test, the fourth, writes none.
			name:    "ANewHostNamePastTheNewHostsBudgetIsRefusedBeforeItsLookup",
			budgets: proxy.Budgets{Enforce: true, NewHosts: new(int64(2))},
			requests: []string{connectRequest("mapped.test:443"), connectRequest("nat64.test:443"),
				connectRequest("MAPPED.TEST:443"), connectRequest("own.test:443"), connectRequest("sixtofour.test:443")},
			wantReplies: []string{forbidden, forbidden, forbidden, forbidden, forbidden},
			wantEvents: []map[string]any{
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 1.0, "target": "mapped.test:443",
					"reason": "mapped.test" + noAddress + "10.0.0.1 is not a global unicast address"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 2.0, "target": "nat64.test:443",
					"reason": "nat64.test" + noAddress + "64:ff9b::a00:1 embeds 10.0.0.1, which is not a global unicast address"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 3.0, "target": "MAPPED.TEST:443",
					"reason": "MAPPED.TEST" + noAddress + "10.0.0.1 is not a global unicast address"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 4.0, "host": "own.test",
					"budget": "new_hosts", "limit": 2.0, "amount": 3.0, "enforced": true},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 4.0, "target": "own.test:443",
					"reason": "own.test is a new host name past the new_hosts budget of 2"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 5.0, "target": "sixtofour.test:443",
					"reason": "sixtofour.test is a new host name past the new_hosts budget of 2"},
			},
			wantLookups: []string{"mapped.test", "nat64.test", "MAPPED.TEST"},
		},
		{
			// Each budget is passed by the head's 61 bytes, or by the one new name, and logged once.
			name:        "LogLogsEveryPassedBudgetAndForwardsTheBytes",
			budgets:     proxy.Budgets{HostBytes: new(int64(10)), SessionBytes: new(int64(10)), NewHosts: new(int64(0))},
			daily:       &proxy.DailyBudget{Key: "agent", Limit: 10},
			requests:    []string{connectRequest("allowed.test:443") + "ping"},
			wantReplies: []string{established + "pong!"},
			wantEvents: []map[string]any{
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 1.0,
					"budget": "session_bytes", "limit": 10.0, "amount": 61.0, "enforced": false},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 1.0, "host": "allowed.test",
					"budget": "new_hosts", "limit": 0.0, "amount": 1.0, "enforced": false},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 1.0, "host": "allowed.test",
					"budget": "host_bytes", "limit": 10.0, "amount": 61.0, "enforced": false},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 1.0,
					"budget": "daily_bytes", "limit": 10.0, "amount": 61.0, "enforced": false},
				{"time": fakeNowInUTC, "start": "<start>", "event": "connect", "conn": 1.0,
					"host": "allowed.test", "port": 443.0, "address": "93.184.217.1", "route": "untrusted"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "close", "conn": 1.0,
					"bytes_out": 65.0, "bytes_in": 5.0, "duration_ms": 0.0},
			},
			wantState: map[string]any{"day": "2026-12-08", "bytes": map[string]any{"agent": 65.0}},
		},
		{
			// The first head's 61 bytes fit the host's budget and ping's 4 do not.
			// Two heads of 61 bytes fit the session's budget, and a third of 59 does not.
			name:    "EnforceClosesATunnelAtItsHostBudgetAndRefusesPastTheSessionBudget",
			budgets: proxy.Budgets{Enforce: true, HostBytes: new(int64(63)), SessionBytes: new(int64(150))},
			requests: []string{connectRequest("allowed.test:443") + "ping", connectRequest("allowed.test:443"),
				connectRequest("onlink.test:443"), connectRequest("allowed.test:80")},
			wantReplies: []string{established, forbidden, forbidden, forbidden},
			wantEvents: []map[string]any{
				{"time": fakeNowInUTC, "start": "<start>", "event": "connect", "conn": 1.0,
					"host": "allowed.test", "port": 443.0, "address": "93.184.217.1", "route": "untrusted"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 1.0, "host": "allowed.test",
					"budget": "host_bytes", "limit": 63.0, "amount": 65.0, "enforced": true},
				{"time": fakeNowInUTC, "start": "<start>", "event": "close", "conn": 1.0,
					"bytes_out": 61.0, "bytes_in": 0.0, "duration_ms": 0.0},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 2.0, "target": "allowed.test:443",
					"reason": "allowed.test has spent its host_bytes budget of 63"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 3.0,
					"budget": "session_bytes", "limit": 150.0, "amount": 181.0, "enforced": true},
			},
			wantDials: []netip.AddrPort{netip.MustParseAddrPort("93.184.217.1:443")},
		},
		{
			// The first head's 61 bytes fit the day's 63 and ping's 4 do not, so the day's budget refuses own.test.
			// The day's count keeps the head's 61 bytes once the lease's unspent 2 are given back.
			name:        "EnforceClosesATunnelAtTheDailyBudgetAndRefusesEveryLaterTunnel",
			budgets:     proxy.Budgets{Enforce: true},
			daily:       &proxy.DailyBudget{Key: "agent", Limit: 63, Enforce: true},
			requests:    []string{connectRequest("allowed.test:443") + "ping", connectRequest("own.test:443")},
			wantReplies: []string{established, forbidden},
			wantEvents: []map[string]any{
				{"time": fakeNowInUTC, "start": "<start>", "event": "connect", "conn": 1.0,
					"host": "allowed.test", "port": 443.0, "address": "93.184.217.1", "route": "untrusted"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 1.0,
					"budget": "daily_bytes", "limit": 63.0, "amount": 65.0, "enforced": true},
				{"time": fakeNowInUTC, "start": "<start>", "event": "close", "conn": 1.0,
					"bytes_out": 61.0, "bytes_in": 0.0, "duration_ms": 0.0},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 2.0, "target": "own.test:443",
					"reason": "the daily_bytes budget of 63 is spent for 2026-12-08"},
			},
			wantLookups: []string{"allowed.test"},
			wantDials:   []netip.AddrPort{netip.MustParseAddrPort("93.184.217.1:443")},
			wantState:   map[string]any{"day": "2026-12-08", "bytes": map[string]any{"agent": 61.0}},
		},
		{
			name:         "AnUnparsableDailyStateFileRefusesEveryUntrustedTunnel",
			daily:        &proxy.DailyBudget{Key: "agent", Limit: 1000},
			dailyInitial: "{",
			requests:     []string{connectRequest("allowed.test:443"), connectRequest("own.test:443")},
			wantReplies:  []string{forbidden, forbidden},
			wantEvents: []map[string]any{
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 1.0, "target": "allowed.test:443",
					"reason": "the daily state file <state> does not parse: unexpected end of JSON input"},
				{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 2.0, "target": "own.test:443",
					"reason": "the daily state file <state> does not parse: unexpected end of JSON input"},
			},
			wantDials: []netip.AddrPort{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written bytes.Buffer
			events := proxy.NewEventWriter(&written, fakeClock, "")
			state := filepath.Join(t.TempDir(), "daily.json")
			var daily *proxy.DailyCounter
			if tt.daily != nil {
				if tt.dailyInitial != "" {
					if err := os.WriteFile(state, []byte(tt.dailyInitial), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				dailyBudget := *tt.daily
				dailyBudget.State = state
				daily = proxy.NewDailyCounter(dailyBudget, fakeClock)
			}
			budget := proxy.NewBudgetCounter(tt.budgets, daily, events)
			upstream := &fakeUpstream{}
			address, server := serveProxy(t, events, budget, upstream)

			replies := exchangeAll(t, address, tt.requests...)
			server.Shutdown()
			if err := budget.ReturnLease(); err != nil {
				t.Fatalf("ReturnLease() = %v; want nil", err)
			}

			if diff := cmp.Diff(tt.wantReplies, replies); diff != "" {
				t.Errorf("the proxy's replies mismatch (-want +got):\n%s", diff)
			}
			gotEvents := sortByConnection(readEvents(t, strings.ReplaceAll(written.String(), state, "<state>")))
			if diff := cmp.Diff(tt.wantEvents, gotEvents); diff != "" {
				t.Errorf("the events mismatch (-want +got):\n%s", diff)
			}
			if tt.wantLookups != nil {
				if diff := cmp.Diff(tt.wantLookups, upstream.lookups()); diff != "" {
					t.Errorf("the proxy's lookups mismatch (-want +got):\n%s", diff)
				}
			}
			if tt.wantDials != nil {
				if diff := cmp.Diff(tt.wantDials, upstream.dials(),
					cmpopts.EquateComparable(netip.AddrPort{}), cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("the proxy's dials mismatch (-want +got):\n%s", diff)
				}
			}
			if tt.wantState != nil {
				if diff := cmp.Diff(tt.wantState, readDailyState(t, state)); diff != "" {
					t.Errorf("the daily state mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

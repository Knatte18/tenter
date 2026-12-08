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
	"strings"
	"sync"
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
}

// fakeLocalPrefixes is the fake machine's one interface: the address 93.184.216.10 with a /24 on-link prefix.
var fakeLocalPrefixes = []netip.Prefix{netip.MustParsePrefix("93.184.216.10/24")}

// fakeNow is the time the tests' clock answers, in a zone other than UTC.
var fakeNow = time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("CET", 3600))

// fakeNowInUTC is fakeNow as an event writes it.
const fakeNowInUTC = "2026-12-08T09:00:00Z"

// fakeUpstream is the fake network's far side: each dial reaches an upstream that reads ping and answers pong!.
type fakeUpstream struct {
	mu     sync.Mutex
	dialed []netip.AddrPort
}

// network answers the fake network that resolves fakeHosts, lists fakeLocalPrefixes and dials upstream.
func (upstream *fakeUpstream) network() proxy.Network {
	return proxy.Network{
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			addresses, known := fakeHosts[host]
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

// serveProxy serves a proxy for the ports [443] on a new loopback listener, writing events through events.
// It answers the listener's address and the proxy.
func serveProxy(t *testing.T, events *proxy.EventWriter, upstream *fakeUpstream) (string, *proxy.Server) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := proxy.NewServer(listener, proxy.Config{
		Ports: []int{443}, Network: upstream.network(), Events: events, Clock: func() time.Time { return fakeNow },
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
func exchange(t *testing.T, address, request string) string {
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
	events := proxy.NewEventWriter(&written, func() time.Time { return fakeNow })
	upstream := &fakeUpstream{}
	address, server := serveProxy(t, events, upstream)
	if err := events.Start("proxy", []int{443}); err != nil {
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
		{"time": fakeNowInUTC, "start": "<start>", "event": "start", "access": "proxy", "ports": []any{443.0}},
		{"time": fakeNowInUTC, "start": "<start>", "event": "connect", "conn": 1.0,
			"host": "allowed.test", "port": 443.0, "address": "93.184.217.1", "route": "untrusted"},
		{"time": fakeNowInUTC, "start": "<start>", "event": "close", "conn": 1.0,
			"bytes_out": 65.0, "bytes_in": 5.0, "duration_ms": 0.0},
		{"time": fakeNowInUTC, "start": "<start>", "event": "end", "status": 0.0},
	}
	if diff := cmp.Diff(want, readEvents(t, written.String())); diff != "" {
		t.Errorf("the events mismatch (-want +got):\n%s", diff)
	}
}

func TestProxyRefusesARequestItMayNotServe(t *testing.T) {
	t.Parallel()
	const forbidden = "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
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
			"an absolute-form request; the proxy reaches an outside host through CONNECT alone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written bytes.Buffer
			upstream := &fakeUpstream{}
			address, server := serveProxy(t, proxy.NewEventWriter(&written, func() time.Time { return fakeNow }), upstream)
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
	address, server := serveProxy(t, proxy.NewEventWriter(&written, func() time.Time { return fakeNow }), &fakeUpstream{})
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
	events := proxy.NewEventWriter(failingWriter{}, func() time.Time { return fakeNow })
	upstream := &fakeUpstream{}
	address, _ := serveProxy(t, events, upstream)
	const request = "CONNECT allowed.test:443 HTTP/1.1\r\nHost: allowed.test:443\r\n\r\n"

	first := exchange(t, address, request)
	next := exchange(t, address, request)

	if first != "" {
		t.Errorf("the connection whose connect event was lost read %q; want it closed with no answer", first)
	}
	if want := "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"; next != want {
		t.Errorf("the connection after a lost event read %q; want %q", next, want)
	}
	if !events.Failed() {
		t.Errorf("EventWriter.Failed() = false after a failed write; want true")
	}
	if diff := cmp.Diff([]netip.AddrPort{netip.MustParseAddrPort("93.184.217.1:443")}, upstream.dials(),
		cmpopts.EquateComparable(netip.AddrPort{})); diff != "" {
		t.Errorf("the proxy's dials mismatch (-want +got):\n%s", diff)
	}
}

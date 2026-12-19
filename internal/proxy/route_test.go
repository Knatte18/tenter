// route_test.go drives the proxy's trusted routes in process, against a fake TLS upstream reached through a fake network.
// It checks what reaches the upstream, what the client gets back and the event the proxy writes.

package proxy_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/proxy"
)

// trustedHost is the upstream of the tests' route, a name the test server's certificate holds.
const trustedHost = "example.com"

// testRoute is the route the tests serve: the credential and route header it forwards, its patterns and its selectors.
var testRoute = proxy.Route{
	Name: "api", Upstream: trustedHost, CredentialHeader: "Authorization", Credential: "Bearer injected",
	Headers:  []string{"Git-Protocol"},
	Allow:    []string{"GET /repos/**", "POST /v1/messages", "GET /redirect", "GET /stream", "GET /held"},
	DenyBody: []string{"mcp_servers", "tools[].type=web_fetch*"},
}

// rawRoute is a route to the same upstream with no body selectors, whose bodies the proxy streams unread.
var rawRoute = proxy.Route{
	Name: "raw", Upstream: trustedHost, CredentialHeader: "Authorization", Credential: "Bearer injected",
	Allow: []string{"POST /upload"},
}

// privateHost is the upstream of privateRoute, a name the fake network resolves to a private address alone.
const privateHost = "private.example.com"

// privateRoute is a route whose upstream the proxy must never dial.
var privateRoute = proxy.Route{
	Name: "private", Upstream: privateHost, CredentialHeader: "Authorization", Credential: "Bearer injected",
	Allow: []string{"GET /**"},
}

// stalledHost is the upstream of stalledRoute, a name whose lookup the fake network answers only once it is cancelled.
const stalledHost = "stalled.example.com"

// stalledRoute is a route whose request stays in the lookup of its upstream.
var stalledRoute = proxy.Route{Name: "stalled", Upstream: stalledHost, Allow: []string{"GET /**"}}

// echoedHeaders are the request headers the fake upstream echoes back, each value it received on a line of its own.
var echoedHeaders = []string{
	"Accept", "Authorization", "Content-Type", "Cookie", "Git-Protocol", "User-Agent", "X-Leak", "X-Route",
}

// echoUpstream is a fake TLS upstream.
// A request to /redirect gets a redirect elsewhere.
// One to /stream gets its first line at once and its second once the test releases it.
// One to /held gets no answer until the test releases it, and reports its arrival and the proxy's abandoning it.
// Every other request gets its method, request URI, the values of echoedHeaders and its body echoed back.
type echoUpstream struct {
	server      *httptest.Server
	release     chan struct{}
	releaseOnce sync.Once
	requests    atomic.Int64
	// held closes when the request to /held arrives, and abandoned when the proxy drops it unanswered.
	held      chan struct{}
	abandoned chan struct{}
	// resolving closes when the lookup of stalledHost starts, and resolveCancelled when the proxy cancels it.
	resolving        chan struct{}
	resolveCancelled chan struct{}
	// mu guards dialed and arrivals.
	mu sync.Mutex
	// dialed holds the proxy's side of each connection the proxy dialled to the upstream, in order.
	dialed []net.Conn
	// arrivals holds each request the upstream got, in order.
	arrivals []arrival
}

// arrival is a request as the upstream got it: the address it came from and its protocol.
type arrival struct {
	remote   string
	protocol string
}

// newEchoUpstream starts a fake upstream that offers HTTP/1.1 alone, for the rest of t.
func newEchoUpstream(t testing.TB) *echoUpstream {
	t.Helper()
	return startEchoUpstream(t, false)
}

// startEchoUpstream starts a fake upstream for the rest of t, which offers HTTP/2 through ALPN when offerHTTP2 holds.
func startEchoUpstream(t testing.TB, offerHTTP2 bool) *echoUpstream {
	t.Helper()
	upstream := &echoUpstream{
		release: make(chan struct{}), held: make(chan struct{}), abandoned: make(chan struct{}),
		resolving: make(chan struct{}), resolveCancelled: make(chan struct{}),
	}
	upstream.server = httptest.NewUnstartedServer(http.HandlerFunc(upstream.serve))
	upstream.server.EnableHTTP2 = offerHTTP2
	upstream.server.StartTLS()
	t.Cleanup(upstream.server.Close)
	// The release comes first, so the server's close does not wait for a held stream.
	t.Cleanup(upstream.releaseStream)
	return upstream
}

// releaseStream lets the held answer to /stream end.
func (upstream *echoUpstream) releaseStream() {
	upstream.releaseOnce.Do(func() { close(upstream.release) })
}

// serve answers request as the type's doc says.
func (upstream *echoUpstream) serve(writer http.ResponseWriter, request *http.Request) {
	upstream.requests.Add(1)
	upstream.mu.Lock()
	upstream.arrivals = append(upstream.arrivals, arrival{remote: request.RemoteAddr, protocol: request.Proto})
	upstream.mu.Unlock()
	// Without a Date header the answer's bytes are the same on every run.
	writer.Header()["Date"] = nil
	switch request.URL.Path {
	case "/redirect":
		writer.Header().Set("Location", "https://elsewhere.example.com/")
		writer.WriteHeader(http.StatusFound)
	case "/stream":
		_, _ = io.WriteString(writer, "first\n")
		writer.(http.Flusher).Flush()
		<-upstream.release
		_, _ = io.WriteString(writer, "second\n")
	case "/held":
		close(upstream.held)
		select {
		case <-request.Context().Done():
			close(upstream.abandoned)
		case <-upstream.release:
		}
	default:
		body, _ := io.ReadAll(request.Body)
		fmt.Fprintf(writer, "%s %s\n", request.Method, request.RequestURI)
		for _, name := range echoedHeaders {
			for _, value := range request.Header.Values(name) {
				fmt.Fprintf(writer, "%s: %s\n", name, value)
			}
		}
		_, _ = writer.Write(body)
	}
}

// network answers a fake network that resolves trustedHost to a global address and privateHost to a private one.
// A lookup of stalledHost, which only one request may make, waits for its cancel.
// It resolves no other name, and dials the upstream for every address, recording each connection it dials.
// Its TLS roots hold the upstream's certificate alone.
func (upstream *echoUpstream) network() proxy.Network {
	roots := x509.NewCertPool()
	roots.AddCert(upstream.server.Certificate())
	return proxy.Network{
		Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			switch host {
			case stalledHost:
				close(upstream.resolving)
				<-ctx.Done()
				close(upstream.resolveCancelled)
				return nil, ctx.Err()
			case trustedHost:
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			case privateHost:
				return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
			}
			return nil, fmt.Errorf("no such host %s", host)
		},
		Dial: func(ctx context.Context, _ netip.AddrPort) (net.Conn, error) {
			var dialer net.Dialer
			connection, err := dialer.DialContext(ctx, "tcp", upstream.server.Listener.Addr().String())
			if err != nil {
				return nil, err
			}
			upstream.mu.Lock()
			upstream.dialed = append(upstream.dialed, connection)
			upstream.mu.Unlock()
			return connection, nil
		},
		InterfacePrefixes: func() ([]netip.Prefix, error) { return nil, nil },
		RootCAs:           roots,
	}
}

// dialedConnections answers the proxy's side of each connection the proxy has dialled to the upstream, in order.
func (upstream *echoUpstream) dialedConnections() []net.Conn {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	return slices.Clone(upstream.dialed)
}

// arrived answers each request the upstream has got, in order.
func (upstream *echoUpstream) arrived() []arrival {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	return slices.Clone(upstream.arrivals)
}

// serveRoutes serves a proxy with routes, then rawRoute, privateRoute and testRoute, on a new loopback listener.
// On a second listener it routes by Host, where testRoute serves trustedHost.
// It writes events through events and reaches upstream.
// It counts the program's bytes with budget, or against no budget when budget is nil.
// It answers the two listeners' addresses and the proxy.
func serveRoutes(t testing.TB, events *proxy.EventWriter, budget *proxy.BudgetCounter, upstream *echoUpstream,
	routes ...proxy.Route,
) (string, string, *proxy.Server) {
	t.Helper()
	listeners := make([]net.Listener, 2)
	for i := range listeners {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners[i] = listener
	}
	server := proxy.NewServer(listeners[0], proxy.Config{
		Ports: []int{443}, Network: upstream.network(), Events: events, Budget: budget, Clock: fakeClock,
		// Of two routes to one upstream, the later serves it on the listener routed by Host.
		Routes: slices.Concat(routes, []proxy.Route{rawRoute, privateRoute, testRoute}),
	})
	served := make(chan error, 2)
	go func() { served <- server.Serve() }()
	go func() { served <- server.ServeByHost(listeners[1]) }()
	t.Cleanup(func() {
		server.Shutdown()
		for range 2 {
			if err := <-served; err != nil {
				t.Errorf("serving a listener = %v; want nil after Shutdown", err)
			}
		}
	})
	return listeners[0].Addr().String(), listeners[1].Addr().String(), server
}

// postMessages answers the head and body of a POST of body, as JSON, to the route's /v1/messages.
func postMessages(body string) string {
	return "POST /api/v1/messages HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\n" +
		"Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body
}

func TestTrustedRouteForwardsOnlyWhatItsGuardsAllow(t *testing.T) {
	t.Parallel()
	const forwardedBody = `{"model":"m","tools":[{"type":"bash"}]}`
	tests := []struct {
		name string
		// byHost sends the request to the listener routed by Host, where it otherwise goes to the TCP listener.
		byHost     bool
		request    string
		wantStatus int
		// wantBody is the body the client gets back: for a forwarded request, what the upstream echoes.
		wantBody     string
		wantLocation string
		// wantEvent is the request's one event, without bytes_out and bytes_in.
		// A request event carries them as well: the bytes of the request and of the reply.
		wantEvent map[string]any
	}{
		{
			name: "AllowedRequestCarriesTheInjectedCredentialAndTheListedHeadersAlone",
			request: "GET /api/repos/Knatte18/tenter?per_page=1 HTTP/1.1\r\nHost: 127.0.0.1:3128\r\n" +
				"Authorization: Bearer stolen\r\nCookie: session=1\r\nX-Leak: data\r\nAccept: application/json\r\n" +
				"Git-Protocol: version=2\r\nUser-Agent: git/2.53\r\n\r\n",
			wantStatus: http.StatusOK,
			wantBody: "GET /repos/Knatte18/tenter?per_page=1\nAccept: application/json\nAuthorization: Bearer injected\n" +
				"Git-Protocol: version=2\nUser-Agent: git/2.53\n",
			wantEvent: requestEvent("GET", "/repos/Knatte18/tenter", http.StatusOK),
		},
		{
			name:       "DoubledSlashesAreCollapsed",
			request:    "GET /api//repos///Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusOK,
			wantBody:   "GET /repos/Knatte18\nAuthorization: Bearer injected\n",
			wantEvent:  requestEvent("GET", "/repos/Knatte18", http.StatusOK),
		},
		{
			name:       "MethodNoPatternAllowsIsRefused",
			request:    "DELETE /api/repos/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent: refusedEvent("/api/repos/Knatte18",
				"DELETE /repos/Knatte18 matches no allow pattern of the route api"),
		},
		{
			name: "UpgradeRequestIsRefusedBeforeItsAllowPatternMatches",
			request: "GET /api/repos/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: Upgrade\r\n" +
				"Upgrade: websocket\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent: refusedEvent("/api/repos/Knatte18",
				"the request asks for an Upgrade, and the route api forwards plain HTTP alone"),
		},
		{
			name:       "PathNoPatternAllowsIsRefused",
			request:    "GET /api/orgs/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("/api/orgs/Knatte18", "GET /orgs/Knatte18 matches no allow pattern of the route api"),
		},
		{
			name:       "DotSegmentIsRefused",
			request:    "GET /api/repos/../orgs HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("/api/repos/../orgs", "the path /api/repos/../orgs holds a dot segment"),
		},
		{
			name:       "EncodedDotIsRefused",
			request:    "GET /api/repos/%2E%2E/orgs HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("/api/repos/%2E%2E/orgs", "the path /api/repos/%2E%2E/orgs holds an encoded dot"),
		},
		{
			name:       "EncodedSlashIsRefused",
			request:    "GET /api/repos/a%2fb HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("/api/repos/a%2fb", "the path /api/repos/a%2fb holds an encoded slash"),
		},
		{
			name:       "BodyNoSelectorMatchesIsForwarded",
			request:    postMessages(forwardedBody),
			wantStatus: http.StatusOK,
			wantBody:   "POST /v1/messages\nAuthorization: Bearer injected\nContent-Type: application/json\n" + forwardedBody,
			wantEvent:  requestEvent("POST", "/v1/messages", http.StatusOK),
		},
		{
			name:       "BodyAValueSelectorMatchesIsRefused",
			request:    postMessages(`{"model":"m","tools":[{"type":"bash"},{"type":"web_fetch_20250910"}]}`),
			wantStatus: http.StatusForbidden,
			wantEvent: refusedEvent("/api/v1/messages",
				"the request's body matches the deny_body selector tools[].type=web_fetch*"),
		},
		{
			name:       "BodyHoldingADeniedMemberIsRefused",
			request:    postMessages(`{"model":"m","mcp_servers":[]}`),
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("/api/v1/messages", "the request's body matches the deny_body selector mcp_servers"),
		},
		{
			name:       "BodyThatIsNotJSONIsRefused",
			request:    postMessages("model=m"),
			wantStatus: http.StatusForbidden,
			wantEvent: refusedEvent("/api/v1/messages",
				"the request's body is not JSON the proxy can check: invalid character 'm' looking for beginning of value"),
		},
		{
			name:       "BodyNamingAMemberTwiceIsRefused",
			request:    postMessages(`{"tools":[{"type":"web_fetch"}],"tools":[]}`),
			wantStatus: http.StatusForbidden,
			wantEvent: refusedEvent("/api/v1/messages",
				`the request's body is not JSON the proxy can check: an object names the member "tools" twice`),
		},
		{
			name:       "BodyNestedTooDeepIsRefused",
			request:    postMessages(strings.Repeat("[", 10001)),
			wantStatus: http.StatusForbidden,
			wantEvent: refusedEvent("/api/v1/messages",
				"the request's body is not JSON the proxy can check: the body nests deeper than 10000 levels"),
		},
		{
			name:       "BodyOnARouteWithoutSelectorsIsStreamedWhole",
			request:    "POST /raw/upload HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Length: 5\r\n\r\nhello",
			wantStatus: http.StatusOK,
			wantBody:   "POST /upload\nAuthorization: Bearer injected\nhello",
			wantEvent: func() map[string]any {
				event := requestEvent("POST", "/upload", http.StatusOK)
				event["route"] = "raw"
				return event
			}(),
		},
		{
			name:       "UpstreamResolvingToAPrivateAddressIsNeverDialled",
			request:    "GET /private/x HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusBadGateway,
			wantEvent: refusedEvent("/private/x", "forward to private.example.com: "+
				"private.example.com has no address the proxy may dial: 10.0.0.1 is not a global unicast address"),
		},
		{
			name:         "RedirectIsReturnedNotFollowed",
			request:      "GET /api/redirect HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus:   http.StatusFound,
			wantLocation: "https://elsewhere.example.com/",
			wantEvent:    requestEvent("GET", "/redirect", http.StatusFound),
		},
		{
			name:       "PathNamingNoRouteIsRefused",
			request:    "GET /other/repos HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("/other/repos", "no route serves the path /other/repos"),
		},
		{
			name:       "HostListenerRoutesByTheHostHeaderAndKeepsThePath",
			byHost:     true,
			request:    "GET /repos/Knatte18 HTTP/1.1\r\nHost: example.com\r\n\r\n",
			wantStatus: http.StatusOK,
			wantBody:   "GET /repos/Knatte18\nAuthorization: Bearer injected\n",
			wantEvent:  requestEvent("GET", "/repos/Knatte18", http.StatusOK),
		},
		{
			name:       "HostListenerRefusesAHostNoRouteServes",
			byHost:     true,
			request:    "GET /repos/Knatte18 HTTP/1.1\r\nHost: github.com\r\n\r\n",
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("/repos/Knatte18", "no route serves the host github.com"),
		},
		{
			name:       "HostListenerRefusesACONNECT",
			byHost:     true,
			request:    connectRequest("example.com:443"),
			wantStatus: http.StatusForbidden,
			wantEvent:  refusedEvent("example.com:443", "a CONNECT on the unix listener, which serves the trusted routes alone"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written bytes.Buffer
			upstream := newEchoUpstream(t)
			address, hostAddress, server := serveRoutes(t, proxy.NewEventWriter(&written, fakeClock, ""), nil, upstream)
			if tt.byHost {
				address = hostAddress
			}

			reply := exchange(t, address, tt.request)
			server.Shutdown()

			response, err := http.ReadResponse(bufio.NewReader(strings.NewReader(reply)), nil)
			if err != nil {
				t.Fatalf("the proxy's reply %q is no HTTP response: %v", reply, err)
			}
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != tt.wantStatus || string(body) != tt.wantBody {
				t.Errorf("the proxy answered %d with %q; want %d with %q", response.StatusCode, body, tt.wantStatus, tt.wantBody)
			}
			if location := response.Header.Get("Location"); location != tt.wantLocation {
				t.Errorf("the proxy's answer carries the Location %q; want %q", location, tt.wantLocation)
			}
			wantRequests := int64(0)
			wantEvent := tt.wantEvent
			if wantEvent["event"] == "request" {
				wantRequests = 1
				wantEvent["bytes_out"], wantEvent["bytes_in"] = float64(len(tt.request)), float64(len(reply))
			}
			if got := upstream.requests.Load(); got != wantRequests {
				t.Errorf("the upstream got %d requests; want %d", got, wantRequests)
			}
			if diff := cmp.Diff([]map[string]any{wantEvent}, readEvents(t, written.String())); diff != "" {
				t.Errorf("the events mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// requestEvent answers the request event, without its bytes, of the first connection: a request on testRoute to path.
func requestEvent(method, path string, status int) map[string]any {
	return map[string]any{"time": fakeNowInUTC, "start": "<start>", "event": "request", "conn": 1.0, "route": "api",
		"method": method, "path": path, "status": float64(status), "duration_ms": 0.0}
}

// refusedEvent answers the refused event of the first connection, whose request named target.
func refusedEvent(target, reason string) map[string]any {
	return map[string]any{"time": fakeNowInUTC, "start": "<start>", "event": "refused", "conn": 1.0,
		"target": target, "reason": reason}
}

// tokenField is where the JSON token file of pinnedRoute holds its token.
const tokenField = "oauth.accessToken"

// pinnedRoute answers a route named pinned to trustedHost that forwards the program's own Authorization.
// It accepts the token at tokenField of the JSON file jsonFile and the whole of the file plainFile.
func pinnedRoute(jsonFile, plainFile string) proxy.Route {
	return proxy.Route{
		Name: "pinned", Upstream: trustedHost, CredentialHeader: "X-Route", Credential: "marker",
		Headers: []string{"Authorization"}, Allow: []string{"GET /**"},
		AcceptedTokens: []proxy.TokenSource{{File: jsonFile, Field: tokenField}, {File: plainFile}},
	}
}

// getPinned answers a GET of /pinned/x with one Authorization header for each of authorizations, none for no value.
func getPinned(authorizations ...string) string {
	request := "GET /pinned/x HTTP/1.1\r\nHost: 127.0.0.1\r\n"
	for _, authorization := range authorizations {
		request += "Authorization: " + authorization + "\r\n"
	}
	return request + "\r\n"
}

func TestPinnedRouteForwardsOnlyAnAuthorizationItsTokenFilesHold(t *testing.T) {
	t.Parallel()
	const jsonTokens = `{"oauth":{"accessToken":"json-token","refreshToken":"other"}}`
	mismatch := "the request's Authorization matches no token the route pinned accepts"
	tests := []struct {
		name           string
		jsonContent    string
		plainContent   string
		authorizations []string
		wantStatus     int
		// wantBody is the body the client gets back: for a forwarded request, what the upstream echoes.
		wantBody string
		// wantReason is the reason of the refused event, or empty for a forwarded request.
		wantReason string
		// noCredential serves the route without a credential header and value.
		noCredential bool
	}{
		{"TokenAtTheFieldPathIsForwarded", jsonTokens, "plain-token\n", []string{"Bearer json-token"},
			http.StatusOK, "GET /x\nAuthorization: Bearer json-token\nX-Route: marker\n", "", false},
		{"TokenOfTheWholeFileTrimmedIsForwarded", jsonTokens, "  plain-token\n", []string{"Bearer plain-token"},
			http.StatusOK, "GET /x\nAuthorization: Bearer plain-token\nX-Route: marker\n", "", false},
		{"CredentialLessRouteForwardsTheTokenAndAddsNoHeader", jsonTokens, "plain-token\n", []string{"Bearer json-token"},
			http.StatusOK, "GET /x\nAuthorization: Bearer json-token\n", "", true},
		{"ForeignTokenIsRefused", jsonTokens, "plain-token\n", []string{"Bearer stolen"},
			http.StatusForbidden, "", mismatch, false},
		{"TokenOfAnotherMemberIsRefused", jsonTokens, "plain-token\n", []string{"Bearer other"},
			http.StatusForbidden, "", mismatch, false},
		{"HeaderWithoutASchemeIsRefused", jsonTokens, "plain-token\n", []string{"json-token"},
			http.StatusForbidden, "", mismatch, false},
		{"NoAuthorizationIsRefused", jsonTokens, "plain-token\n", nil, http.StatusForbidden, "", mismatch, false},
		{"RepeatedAuthorizationIsRefused", jsonTokens, "plain-token\n", []string{"Bearer json-token", "Bearer stolen"},
			http.StatusForbidden, "", mismatch, false},
		{"MalformedFileRefusesEvenAMatchingToken", `{"oauth":`, "plain-token\n", []string{"Bearer plain-token"},
			http.StatusForbidden, "", "the route pinned cannot read the tokens it accepts: the file {json} is not JSON", false},
		{"FileWithoutTheFieldRefusesEvenAMatchingToken", `{"oauth":{}}`, "plain-token\n", []string{"Bearer plain-token"},
			http.StatusForbidden, "",
			"the route pinned cannot read the tokens it accepts: the file {json} holds no token at the field " + tokenField,
			false},
		{"BlankFileRefusesEvenAMatchingToken", jsonTokens, " \n", []string{"Bearer json-token"}, http.StatusForbidden, "",
			"the route pinned cannot read the tokens it accepts: the file {plain} holds no token", false},
		{"FileWithALineBreakInsideItsTokenRefusesEvenAMatchingToken", jsonTokens, "a\nb\n", []string{"Bearer json-token"},
			http.StatusForbidden, "",
			"the route pinned cannot read the tokens it accepts: the file {plain} holds a line break inside its token", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			jsonFile, plainFile := filepath.Join(dir, "credentials.json"), filepath.Join(dir, "token")
			writeFile(t, jsonFile, tt.jsonContent)
			writeFile(t, plainFile, tt.plainContent)
			var written bytes.Buffer
			upstream := newEchoUpstream(t)
			route := pinnedRoute(jsonFile, plainFile)
			if tt.noCredential {
				route.CredentialHeader, route.Credential = "", ""
			}
			address, _, server := serveRoutes(t, proxy.NewEventWriter(&written, fakeClock, ""), nil, upstream, route)

			reply := exchange(t, address, getPinned(tt.authorizations...))
			server.Shutdown()

			response, err := http.ReadResponse(bufio.NewReader(strings.NewReader(reply)), nil)
			if err != nil {
				t.Fatalf("the proxy's reply %q is no HTTP response: %v", reply, err)
			}
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != tt.wantStatus || string(body) != tt.wantBody {
				t.Errorf("the proxy answered %d with %q; want %d with %q", response.StatusCode, body, tt.wantStatus, tt.wantBody)
			}
			wantEvent := map[string]any{"time": fakeNowInUTC, "start": "<start>", "event": "request", "conn": 1.0,
				"route": "pinned", "method": "GET", "path": "/x", "status": 200.0, "duration_ms": 0.0,
				"bytes_out": float64(len(getPinned(tt.authorizations...))), "bytes_in": float64(len(reply))}
			if tt.wantReason != "" {
				reason := strings.NewReplacer("{json}", jsonFile, "{plain}", plainFile).Replace(tt.wantReason)
				wantEvent = refusedEvent("/pinned/x", reason)
			}
			if diff := cmp.Diff([]map[string]any{wantEvent}, readEvents(t, written.String())); diff != "" {
				t.Errorf("the events mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPinnedRouteAcceptsATokenRewrittenInItsFileAtTheNextRequest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	jsonFile, plainFile := filepath.Join(dir, "credentials.json"), filepath.Join(dir, "token")
	writeFile(t, jsonFile, `{"oauth":{"accessToken":"old-token"}}`)
	writeFile(t, plainFile, "plain-token\n")
	address, _, _ := serveRoutes(t, proxy.NewEventWriter(io.Discard, fakeClock, ""), nil, newEchoUpstream(t),
		pinnedRoute(jsonFile, plainFile))

	before := statusOf(t, exchange(t, address, getPinned("Bearer old-token")))
	writeFile(t, jsonFile, `{"oauth":{"accessToken":"new-token"}}`)
	refreshed := statusOf(t, exchange(t, address, getPinned("Bearer new-token")))
	stale := statusOf(t, exchange(t, address, getPinned("Bearer old-token")))

	want := []int{http.StatusOK, http.StatusOK, http.StatusForbidden}
	if got := []int{before, refreshed, stale}; !slices.Equal(got, want) {
		t.Errorf("the old token before the rewrite, the new and the old after it were answered %v; want %v", got, want)
	}
}

// loginField is where the login file of sourcedRoute holds its access token.
const loginField = "login.accessToken"

// sourcedRoute answers a route named login to trustedHost that sets Authorization from loginFile at each request.
// scheme opens the header's value.
func sourcedRoute(loginFile, scheme string) proxy.Route {
	return proxy.Route{
		Name: "login", Upstream: trustedHost, CredentialHeader: "Authorization",
		CredentialSource: &proxy.CredentialSource{File: loginFile, Field: loginField, Scheme: scheme},
		Allow:            []string{"GET /**"},
	}
}

// getSourced is a GET of /login/x carrying the program's own stand-in Authorization, which the route must replace.
const getSourced = "GET /login/x HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer stand-in\r\n\r\n"

func TestSourcedRouteSetsItsCredentialFromTheFileOrAnswers502(t *testing.T) {
	t.Parallel()
	const login = `{"login":{"accessToken":"live-token","refreshToken":"other"}}`
	tests := []struct {
		name    string
		content string
		scheme  string
		// wantStatus and wantBody are what the client gets back: for a forwarded request, what the upstream echoes.
		wantStatus int
		wantBody   string
		// wantReason is the reason of the refused event, with {file} for the login file, or empty for a forwarded request.
		wantReason string
	}{
		{"FieldOpenedByTheScheme", login, "Bearer", http.StatusOK, "GET /x\nAuthorization: Bearer live-token\n", ""},
		{"FieldAloneWithoutAScheme", login, "", http.StatusOK, "GET /x\nAuthorization: live-token\n", ""},
		{"MissingFieldAnswers502", `{"login":{}}`, "Bearer", http.StatusBadGateway, "",
			"the route login cannot read its credential: the file {file} holds no token at the field " + loginField},
		{"BadJSONAnswers502", `{"login":`, "Bearer", http.StatusBadGateway, "",
			"the route login cannot read its credential: the file {file} is not JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loginFile := filepath.Join(t.TempDir(), "credentials.json")
			writeFile(t, loginFile, tt.content)
			var written bytes.Buffer
			upstream := newEchoUpstream(t)
			address, _, server := serveRoutes(t, proxy.NewEventWriter(&written, fakeClock, ""), nil, upstream,
				sourcedRoute(loginFile, tt.scheme))

			reply := exchange(t, address, getSourced)
			server.Shutdown()

			response, err := http.ReadResponse(bufio.NewReader(strings.NewReader(reply)), nil)
			if err != nil {
				t.Fatalf("the proxy's reply %q is no HTTP response: %v", reply, err)
			}
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != tt.wantStatus || string(body) != tt.wantBody {
				t.Errorf("the proxy answered %d with %q; want %d with %q", response.StatusCode, body, tt.wantStatus, tt.wantBody)
			}
			wantEvent := map[string]any{"time": fakeNowInUTC, "start": "<start>", "event": "request", "conn": 1.0,
				"route": "login", "method": "GET", "path": "/x", "status": 200.0, "duration_ms": 0.0,
				"bytes_out": float64(len(getSourced)), "bytes_in": float64(len(reply))}
			wantRequests := int64(1)
			if tt.wantReason != "" {
				wantEvent = refusedEvent("/login/x", strings.ReplaceAll(tt.wantReason, "{file}", loginFile))
				wantRequests = 0
			}
			if got := upstream.requests.Load(); got != wantRequests {
				t.Errorf("the upstream got %d requests; want %d", got, wantRequests)
			}
			if diff := cmp.Diff([]map[string]any{wantEvent}, readEvents(t, written.String())); diff != "" {
				t.Errorf("the events mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSourcedRouteFollowsAnAtomicReplaceOfItsFileAtTheNextRequest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	loginFile, renewed := filepath.Join(dir, "credentials.json"), filepath.Join(dir, "credentials.json.new")
	writeFile(t, loginFile, `{"login":{"accessToken":"old-token"}}`)
	address, _, _ := serveRoutes(t, proxy.NewEventWriter(io.Discard, fakeClock, ""), nil, newEchoUpstream(t),
		sourcedRoute(loginFile, "Bearer"))
	bodyOf := func(reply string) string {
		t.Helper()
		response, err := http.ReadResponse(bufio.NewReader(strings.NewReader(reply)), nil)
		if err != nil {
			t.Fatalf("the proxy's reply %q is no HTTP response: %v", reply, err)
		}
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	before := bodyOf(exchange(t, address, getSourced))
	writeFile(t, renewed, `{"login":{"accessToken":"new-token"}}`)
	if err := os.Rename(renewed, loginFile); err != nil {
		t.Fatal(err)
	}
	after := bodyOf(exchange(t, address, getSourced))

	want := []string{"GET /x\nAuthorization: Bearer old-token\n", "GET /x\nAuthorization: Bearer new-token\n"}
	if got := []string{before, after}; !slices.Equal(got, want) {
		t.Errorf("the upstream echoed %q before and after the replace; want %q", got, want)
	}
}

// writeFile writes content to the file at path with mode 0600.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// statusOf answers the status of reply, the proxy's answer.
func statusOf(t testing.TB, reply string) int {
	t.Helper()
	response, err := http.ReadResponse(bufio.NewReader(strings.NewReader(reply)), nil)
	if err != nil {
		t.Fatalf("the proxy's reply %q is no HTTP response: %v", reply, err)
	}
	return response.StatusCode
}

func TestTrustedRouteStillForwardsAndRecordsPastASpentSessionBudget(t *testing.T) {
	t.Parallel()
	var written bytes.Buffer
	events := proxy.NewEventWriter(&written, fakeClock, "")
	// The first refused head passes a budget of 0.
	budget := proxy.NewBudgetCounter(proxy.Budgets{Enforce: true, SessionBytes: new(int64(0))}, nil, events)
	address, _, server := serveRoutes(t, events, budget, newEchoUpstream(t))
	const refused = "DELETE /api/repos/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"
	const unreachable = "GET /private/x HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"
	const allowed = "GET /api/repos/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"

	// The allowed request is last: its event follows its answer, and the other events precede theirs.
	replies := exchangeAll(t, address, refused, unreachable, allowed)
	server.Shutdown()

	statuses := []int{statusOf(t, replies[0]), statusOf(t, replies[1]), statusOf(t, replies[2])}
	if want := []int{http.StatusForbidden, http.StatusBadGateway, http.StatusOK}; !slices.Equal(statuses, want) {
		t.Errorf("the refused, the unreachable and the allowed request were answered %v; want %v", statuses, want)
	}
	unreachableEvent := refusedEvent("/private/x", "forward to private.example.com: "+
		"private.example.com has no address the proxy may dial: 10.0.0.1 is not a global unicast address")
	unreachableEvent["conn"] = 2.0
	allowedEvent := requestEvent("GET", "/repos/Knatte18", http.StatusOK)
	allowedEvent["conn"] = 3.0
	allowedEvent["bytes_out"], allowedEvent["bytes_in"] = float64(len(allowed)), float64(len(replies[2]))
	want := []map[string]any{
		{"time": fakeNowInUTC, "start": "<start>", "event": "budget", "conn": 1.0,
			"budget": "session_bytes", "limit": 0.0, "amount": float64(len(refused)), "enforced": true},
		unreachableEvent,
		allowedEvent,
	}
	if diff := cmp.Diff(want, readEvents(t, written.String())); diff != "" {
		t.Errorf("the events mismatch (-want +got):\n%s", diff)
	}
}

func TestTrustedRouteReusesOnlyItsOwnUpstreamConnectionsUntilShutdown(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		offerHTTP2   bool
		wantProtocol string
	}{
		{"UpstreamOfferingHTTP1Alone", false, "HTTP/1.1"},
		{"UpstreamOfferingHTTP2", true, "HTTP/2.0"},
	}
	const onAPI = "GET /api/repos/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"
	const onRaw = "POST /raw/upload HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Length: 5\r\n\r\nhello"
	sent := []struct{ request, route, method, path string }{
		{onAPI, "api", "GET", "/repos/Knatte18"},
		{onAPI, "api", "GET", "/repos/Knatte18"},
		{onRaw, "raw", "POST", "/upload"},
		{onAPI, "api", "GET", "/repos/Knatte18"},
	}
	// The api requests share the first connection; the raw request, on another route to the same upstream, opens its own.
	wantConnections := []int{0, 0, 1, 0}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written bytes.Buffer
			upstream := startEchoUpstream(t, tt.offerHTTP2)
			address, _, server := serveRoutes(t, proxy.NewEventWriter(&written, fakeClock, ""), nil, upstream)
			requests := make([]string, len(sent))
			for i, request := range sent {
				requests[i] = request.request
			}

			replies := exchangeAll(t, address, requests...)
			server.Shutdown()

			numbered := map[string]int{}
			var gotConnections []int
			var gotProtocols []string
			for _, arrived := range upstream.arrived() {
				if _, seen := numbered[arrived.remote]; !seen {
					numbered[arrived.remote] = len(numbered)
				}
				gotConnections = append(gotConnections, numbered[arrived.remote])
				gotProtocols = append(gotProtocols, arrived.protocol)
			}
			if !slices.Equal(gotConnections, wantConnections) {
				t.Errorf("the requests reached the upstream on the connections %v; want %v", gotConnections, wantConnections)
			}
			if want := slices.Repeat([]string{tt.wantProtocol}, len(sent)); !slices.Equal(gotProtocols, want) {
				t.Errorf("the requests reached the upstream over %v; want %v", gotProtocols, want)
			}
			wantEvents := make([]map[string]any, len(sent))
			for i, request := range sent {
				event := requestEvent(request.method, request.path, http.StatusOK)
				event["conn"], event["route"] = float64(i+1), request.route
				event["bytes_out"], event["bytes_in"] = float64(len(request.request)), float64(len(replies[i]))
				wantEvents[i] = event
			}
			if diff := cmp.Diff(wantEvents, sortByConnection(readEvents(t, written.String()))); diff != "" {
				t.Errorf("the events mismatch (-want +got):\n%s", diff)
			}
			for i, connection := range upstream.dialedConnections() {
				// Control fails on a closed connection alone, and neither waits nor disturbs a read the proxy has pending.
				raw, err := connection.(syscall.Conn).SyscallConn()
				if err != nil {
					t.Fatal(err)
				}
				if err := raw.Control(func(uintptr) {}); !errors.Is(err, net.ErrClosed) {
					t.Errorf("a control of upstream connection %d after Shutdown answered %v; want %v", i, err, net.ErrClosed)
				}
			}
		})
	}
}

func TestALostEventCancelsATrustedRouteRequestInFlight(t *testing.T) {
	t.Parallel()
	upstream := newEchoUpstream(t)
	writer := &failableWriter{}
	address, _, _ := serveRoutes(t, proxy.NewEventWriter(writer, fakeClock, ""), nil, upstream, stalledRoute)
	// The upstream holds the first request unanswered, and the second stays in the lookup of its upstream.
	for _, request := range []string{"GET /api/held", "GET /stalled/x"} {
		connection, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		defer connection.Close()
		if _, err := io.WriteString(connection, request+" HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
	}
	for _, started := range []chan struct{}{upstream.held, upstream.resolving} {
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatal("a request did not reach the upstream or its lookup in 10s")
		}
	}
	writer.failing.Store(true)

	// The refused request's event is the write that fails.
	exchange(t, address, "DELETE /api/repos/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n")

	select {
	case <-upstream.abandoned:
	case <-time.After(10 * time.Second):
		t.Error("the upstream still held the forwarded request 10s after the lost event; want it cancelled")
	}
	select {
	case <-upstream.resolveCancelled:
	case <-time.After(10 * time.Second):
		t.Error("the lookup still ran 10s after the lost event; want it cancelled")
	}
}

func TestTrustedRouteStreamsTheResponseAsItArrives(t *testing.T) {
	t.Parallel()
	upstream := newEchoUpstream(t)
	address, _, _ := serveRoutes(t, proxy.NewEventWriter(io.Discard, fakeClock, ""), nil, upstream)
	connection, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(connection, "GET /api/stream HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		t.Fatal(err)
	}
	body := bufio.NewReader(response.Body)

	// The upstream holds its second line until the first has reached the client.
	first, err := body.ReadString('\n')
	upstream.releaseStream()
	rest, restErr := io.ReadAll(body)

	if err != nil || first != "first\n" {
		t.Errorf("the first line read %q (%v) while the upstream held its answer open; want %q", first, err, "first\n")
	}
	if restErr != nil || string(rest) != "second\n" {
		t.Errorf("the rest read %q (%v); want %q", rest, restErr, "second\n")
	}
}

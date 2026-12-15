// route.go forwards a plain-HTTP request on a trusted route over TLS to the route's upstream.
// It adds the caller's credential and forwards the headers the route lets through, once the request passes its guards.

package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// MaxGuardedBodyBytes bounds the body of a request on a route with body selectors, which the proxy reads whole.
const MaxGuardedBodyBytes = 16 << 20

// upstreamPort is the port a trusted route reaches its upstream on.
const upstreamPort = 443

// upstreamIdleTimeout closes an upstream connection left idle this long.
// It keeps a request off a connection the upstream is closing as idle, when the upstream's own idle limit is longer:
// a request whose body the proxy streams cannot be sent again, so it would fail with 502.
const upstreamIdleTimeout = 30 * time.Second

// continueAnswer is the interim answer to a request that waits for it before it sends its body.
const continueAnswer = "HTTP/1.1 100 Continue\r\n\r\n"

// standardHeaders are the request headers every route forwards beside its own list.
// The forwarded request's own framing carries the request's length and transfer encoding.
var standardHeaders = []string{"Content-Type", "Content-Encoding", "Accept", "User-Agent"}

// hopHeaders are the response headers the proxy drops, since they describe the upstream's connection and framing.
var hopHeaders = []string{
	"Connection", "Content-Length", "Keep-Alive", "Proxy-Authenticate", "Proxy-Connection", "Te", "Trailer",
	"Transfer-Encoding", "Upgrade",
}

// Route is a trusted route: the upstream host the proxy forwards to over TLS, the credential it adds and its guards.
type Route struct {
	// Name names the route; on the TCP listener it is the first segment of its requests' paths.
	Name string
	// Upstream is the host name the route forwards to, on port 443.
	Upstream string
	// CredentialHeader is the request header the proxy sets to the credential, or empty for a route that adds no header.
	CredentialHeader string
	// Credential is the value of the credential header when CredentialSource is nil.
	Credential string
	// CredentialSource, when set, is the file the proxy reads the credential header's value from at each request,
	// so a credential renewed in the file counts at the next request.
	CredentialSource *CredentialSource
	// Headers lists the request headers the route forwards beside the standard ones.
	Headers []string
	// Allow lists the method and path patterns, such as `GET /org/**`, of which a request must match one.
	Allow []string
	// DenyBody lists the body selectors, such as `tools[].type=web_fetch*`, that refuse a JSON body one matches.
	DenyBody []string
	// AcceptedTokens lists the sources of the tokens the program's own Authorization header may carry.
	// When it is set, the route refuses a request whose Authorization carries no token of theirs;
	// when it is empty, the route forwards whatever Authorization its headers let through.
	AcceptedTokens []TokenSource
}

// CredentialSource is a JSON file a trusted route reads its credential from at each request, and where it sits there.
type CredentialSource struct {
	// File is the absolute path of the file.
	File string
	// Field is the path of the JSON string member holding the credential, nested member names joined by `.`.
	Field string
	// Scheme, when set, opens the header's value, one space before the credential, as `Bearer` does.
	Scheme string
}

// credentialValue answers the value route sets its credential header to: Credential, or what its source holds now.
// It fails for a source file it cannot read, one that is not JSON and one holding no credential at the field.
// No failure shows the file's content.
func credentialValue(route Route) (string, error) {
	source := route.CredentialSource
	if source == nil {
		return route.Credential, nil
	}
	credential, err := readToken(TokenSource{File: source.File, Field: source.Field})
	if err != nil {
		return "", fmt.Errorf("the route %s cannot read its credential: %v", route.Name, err)
	}
	if source.Scheme != "" {
		credential = source.Scheme + " " + credential
	}
	return credential, nil
}

// compiledRoute is a route with its patterns and selectors parsed, and the transport its requests go through.
type compiledRoute struct {
	route    Route
	allow    []allowPattern
	denyBody []bodySelector
	// transport holds the route's own upstream connections, which no other route's request uses.
	transport *http.Transport
}

// compileRoute parses route's patterns and selectors.
// The grants file's check refuses a malformed one, so one here is a defect of tenter's own.
func compileRoute(route Route) *compiledRoute {
	compiled := &compiledRoute{route: route}
	for _, text := range route.Allow {
		pattern, err := parseAllowPattern(text)
		if err != nil {
			panic(fmt.Sprintf("tenter: the trusted route %s holds the allow pattern %q: %v", route.Name, text, err))
		}
		compiled.allow = append(compiled.allow, pattern)
	}
	for _, text := range route.DenyBody {
		selector, err := parseBodySelector(text)
		if err != nil {
			panic(fmt.Sprintf("tenter: the trusted route %s holds the body selector %q: %v", route.Name, text, err))
		}
		compiled.denyBody = append(compiled.denyBody, selector)
	}
	return compiled
}

// newUpstreamTransport answers a transport for one trusted route's requests.
// It keeps its upstream connections alive for the route's later requests, over HTTP/2 where the upstream offers it.
// It closes a connection left idle for upstreamIdleTimeout.
// It dials each new connection at one address the server has vetted and verifies its certificate against network's roots.
// The server holds each connection it dials, and a dial that ends once Shutdown has begun fails.
// It follows no redirect, asks for no compression of its own and reaches no proxy.
func (server *Server) newUpstreamTransport() *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			vetted, _, err := server.vettedAddress(host)
			if err != nil {
				return nil, err
			}
			connection, err := server.config.Network.Dial(ctx, netip.AddrPortFrom(vetted, upstreamPort))
			if err != nil {
				return nil, err
			}
			if !server.hold(connection) {
				_ = connection.Close()
				return nil, errors.New("the proxy is shutting down")
			}
			return heldConnection{Conn: connection, server: server}, nil
		},
		TLSClientConfig:    &tls.Config{RootCAs: server.config.Network.RootCAs},
		DisableCompression: true,
		IdleConnTimeout:    upstreamIdleTimeout,
		// A transport with a dialer of its own offers HTTP/2 only when asked to.
		ForceAttemptHTTP2: true,
	}
}

// heldConnection is an upstream connection its server holds for Shutdown to close, until the connection is closed.
type heldConnection struct {
	net.Conn
	server *Server
}

// Close closes the connection and stops the server holding it.
func (held heldConnection) Close() error {
	held.server.release(held.Conn)
	return nil
}

// routeOf answers the trusted route request reaches and the escaped path the route forwards it to.
// On the TCP listener the route is the one the path's first segment names, and the forwarded path drops that segment;
// with byHost it is the one whose upstream the Host header names, and the path stays whole.
// It answers no route, with the reason, for a CONNECT, an absolute-form request and a path guardedPath refuses.
func (server *Server) routeOf(request *http.Request, byHost bool) (*compiledRoute, string, string) {
	switch {
	case request.Method == http.MethodConnect:
		return nil, "", "a CONNECT on the unix listener, which serves the trusted routes alone"
	case request.URL.IsAbs():
		return nil, "", "an absolute-form request; the proxy serves CONNECT and the trusted routes' origin-form requests alone"
	}
	rawPath, _, _ := strings.Cut(request.RequestURI, "?")
	path, err := guardedPath(rawPath)
	if err != nil {
		return nil, "", err.Error()
	}
	if byHost {
		host := request.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		route := server.routesByHost[strings.ToLower(host)]
		if route == nil {
			return nil, "", "no route serves the host " + request.Host
		}
		return route, path, ""
	}
	name, rest, found := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	route := server.routesByName[name]
	if !found || route == nil {
		return nil, "", "no route serves the path " + path
	}
	return route, "/" + rest, ""
}

// forward serves the request whose head is head, of the connection numbered connection, on route.
// reader holds the bytes the client sent after the head, and path is the escaped path the route forwards to.
// It refuses with 403 a request carrying an Upgrade header, which the route would forward as a plain request.
// It refuses with 403 a method and path no allow pattern matches,
// and a request whose Authorization the route's accepted tokens do not pass.
// It answers 502 for a credential source it cannot read, forwarding nothing.
// Under body selectors it refuses a body that passes MaxGuardedBodyBytes, is not JSON or that a selector matches.
// It answers 502 for an upstream it cannot reach.
// Otherwise it streams the upstream's answer back unbuffered, closes client and writes the request event.
func (server *Server) forward(client net.Conn, reader *bufio.Reader, connection uint64, head []byte, route *compiledRoute,
	path string,
) {
	headBytes := int64(len(head))
	request, err := http.ReadRequest(bufio.NewReader(io.MultiReader(bytes.NewReader(head), reader)))
	if err != nil {
		panic(fmt.Sprintf("tenter: the request head %q parsed once and then failed to parse: %v", head, err))
	}
	target := request.RequestURI
	if _, upgrade := request.Header["Upgrade"]; upgrade {
		server.refuse(client, connection, target, http.StatusForbidden,
			"the request asks for an Upgrade, and the route "+route.route.Name+" forwards plain HTTP alone", headBytes)
		return
	}
	if !slices.ContainsFunc(route.allow, func(pattern allowPattern) bool { return pattern.matches(request.Method, path) }) {
		server.refuse(client, connection, target, http.StatusForbidden,
			fmt.Sprintf("%s %s matches no allow pattern of the route %s", request.Method, path, route.route.Name), headBytes)
		return
	}
	if reason := authorizationRefusal(request.Header, route.route); reason != "" {
		server.refuse(client, connection, target, http.StatusForbidden, reason, headBytes)
		return
	}
	credential, err := credentialValue(route.route)
	if err != nil {
		server.refuseCounted(client, connection, target, http.StatusBadGateway, err.Error())
		return
	}
	var bytesIn int64
	if strings.EqualFold(request.Header.Get("Expect"), "100-continue") {
		// A client that has gone sends no body, and the read of the body then ends.
		written, _ := io.WriteString(client, continueAnswer)
		bytesIn += int64(written)
	}
	body := &countingReader{reader: request.Body}
	var outboundBody io.Reader = body
	length := request.ContentLength
	if len(route.denyBody) > 0 {
		guarded, err := guardBody(body, route.denyBody)
		if err != nil {
			server.refuse(client, connection, target, http.StatusForbidden, err.Error(), headBytes)
			return
		}
		outboundBody, length = bytes.NewReader(guarded), int64(len(guarded))
	}
	if length == 0 {
		outboundBody = nil
	}
	outbound, err := http.NewRequestWithContext(server.requests, request.Method, "https://"+route.route.Upstream+"/", outboundBody)
	if err != nil {
		panic(fmt.Sprintf("tenter: build the request to the checked upstream %s: %v", route.route.Upstream, err))
	}
	// The opaque form sends the path as matched, byte for byte.
	outbound.URL.Opaque = path
	outbound.URL.RawQuery = request.URL.RawQuery
	outbound.ContentLength = length
	outbound.Header = forwardedHeader(request.Header, route.route, credential)
	opened := server.config.Clock()
	response, err := route.transport.RoundTrip(outbound)
	if err != nil {
		server.refuseCounted(client, connection, target, http.StatusBadGateway,
			fmt.Sprintf("forward to %s: %v", route.route.Upstream, err))
		return
	}
	defer response.Body.Close()
	written, err := writeResponseHead(client, response)
	bytesIn += written
	if err == nil {
		// A client that has gone ends the copy, and the request event still follows.
		copied, _ := io.Copy(client, response.Body)
		bytesIn += copied
	}
	finishAnswer(client)
	// A request event that cannot be written leaves the writer failed, which closes every connection.
	_ = server.config.Events.Request(connection, route.route.Name, request.Method, path, response.StatusCode,
		headBytes+body.count.Load(), bytesIn, server.config.Clock().Sub(opened))
}

// guardBody reads body whole and answers it, refusing a body that passes MaxGuardedBodyBytes or is not JSON.
// It refuses one in which a selector of selectors matches; an empty body passes.
func guardBody(body io.Reader, selectors []bodySelector) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, MaxGuardedBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read the request's body: %v", err)
	}
	if len(data) > MaxGuardedBodyBytes {
		return nil, fmt.Errorf("the request's body passes %d bytes, the most the proxy reads to check it", MaxGuardedBodyBytes)
	}
	if len(data) == 0 {
		return data, nil
	}
	document, err := decodeJSONDocument(data)
	if err != nil {
		return nil, fmt.Errorf("the request's body is not JSON the proxy can check: %v", err)
	}
	for _, selector := range selectors {
		if selector.matches(document) {
			return nil, fmt.Errorf("the request's body matches the deny_body selector %s", selector.text)
		}
	}
	return data, nil
}

// forwardedHeader answers the headers a request with the headers incoming carries to route's upstream.
// They are the standard headers and the route's own list, as incoming holds them.
// The route's credential header, if any, is set to credential.
// A request without a User-Agent gets none, where the transport would add its own.
func forwardedHeader(incoming http.Header, route Route, credential string) http.Header {
	header := http.Header{}
	for _, name := range slices.Concat(standardHeaders, route.Headers) {
		if values := incoming.Values(name); len(values) > 0 {
			header[http.CanonicalHeaderKey(name)] = slices.Clone(values)
		}
	}
	if route.CredentialHeader != "" {
		header.Set(route.CredentialHeader, credential)
	}
	if _, set := header["User-Agent"]; !set {
		header["User-Agent"] = []string{""}
	}
	return header
}

// writeResponseHead writes the status line and headers of response to client, and answers the bytes it wrote.
// It drops the headers of the upstream's connection and framing, and sets Content-Length when the response states one.
// A 204 or 304 gets no Content-Length.
// A 204 may carry none, and on a 304 it would state another length than the upstream's.
// Its Connection header closes the connection after the body: a body of unknown length ends where the connection does.
func writeResponseHead(client io.Writer, response *http.Response) (int64, error) {
	header := response.Header.Clone()
	for _, name := range hopHeaders {
		header.Del(name)
	}
	bodiless := response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusNotModified
	if response.ContentLength >= 0 && !bodiless {
		header.Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	}
	header.Set("Connection", "close")
	var head bytes.Buffer
	fmt.Fprintf(&head, "HTTP/1.1 %s\r\n", response.Status)
	// A write to a buffer does not fail.
	_ = header.Write(&head)
	head.WriteString("\r\n")
	written, err := client.Write(head.Bytes())
	return int64(written), err
}

// countingReader counts the bytes read through it, which the transport may read on a goroutine of its own.
type countingReader struct {
	reader io.Reader
	count  atomic.Int64
}

func (counter *countingReader) Read(buffer []byte) (int, error) {
	read, err := counter.reader.Read(buffer)
	counter.count.Add(int64(read))
	return read, err
}

// Package proxy is the part of the camp's program that carries the network traffic of the tents.
// It judges each request by the finished list of the tent it comes from, and lets it through or refuses it.
// It puts the real key in the requests to an address with a login, and never gives the key to a tent.
// It never connects to this machine or the local network, and it logs what each tent asks for.
package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Knatte18/tenter/internal/carry"
	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
)

// SocketName is the name of the socket for ordinary requests in the socket folder of each tent.
const SocketName = "proxy"

// EntrySocketName returns the name of the socket for the requests to an entry alone.
// The entry must have a port in the tent.
func EntrySocketName(entry place.Entry) string {
	return fmt.Sprintf("via-%d", entry.LocalPort)
}

// The ports of web pages, when the address names none.
const (
	webPort       = 80
	encryptedPort = 443
)

// Proxy is the proxy of one camp. Proxies are made by New, and implement program.Part.
type Proxy struct {
	outside Outside
	report  func(text string)
	// waitForLogin is that of program.Given.
	waitForLogin func(ctx context.Context, login *place.Login) error
	authority    *authority
	log          *netlog.Writer
}

// New returns a proxy that reaches the world through outside.
func New(outside Outside) *Proxy {
	return &Proxy{outside: outside}
}

// SocketNames implements program.Part.
func (*Proxy) SocketNames(list place.List) []string {
	names := []string{SocketName}
	for _, entry := range list.Entries {
		if entry.Trust == "" {
			names = append(names, EntrySocketName(entry))
		}
	}
	return names
}

// Start implements program.Part.
func (proxy *Proxy) Start(given program.Given) error {
	var err error
	if proxy.authority, err = openAuthority(given.CampFolder); err != nil {
		return fmt.Errorf("the camp's own certificate cannot be used: %w", err)
	}
	proxy.report, proxy.waitForLogin = given.Report, given.WaitForLogin
	proxy.log = netlog.NewWriter(given.Records, given.Report, netlog.LongestFile)
	return nil
}

// Stop implements program.Part.
func (proxy *Proxy) Stop() {
	proxy.log.Stop()
}

// Serve implements program.Part.
func (proxy *Proxy) Serve(ended context.Context, served program.Tent, listeners []net.Listener) {
	list := served.List
	log := proxy.log.Tent(seenFrom(list.ProjectFolder, list.StartFolder))
	limit := newConnectionLimit(func() { log.Add(netlog.Request{Outcome: netlog.RefusedTooMany}) })
	tent := &tentHandler{proxy: proxy, ended: ended, list: list, log: log, trusted: map[string]*handedListener{}}
	var serving sync.WaitGroup
	serve := func(listener net.Listener, handler http.Handler) {
		serving.Go(func() { proxy.serveAt(ended, listener, handler) })
	}
	ordinary, others := listeners[0], listeners[1:]
	for _, entry := range list.Entries {
		handler := &entryHandler{proxy: proxy, entry: entry, falseKey: list.FalseKey, log: log}
		if entry.Trust == "" {
			serve(limitedListener{Listener: others[0], limit: limit}, handler)
			others = others[1:]
			continue
		}
		handed := &handedListener{ended: ended, handed: make(chan net.Conn)}
		tent.trusted[addressOf(entry).String()] = handed
		serve(handed, handler)
	}
	serve(limitedListener{Listener: ordinary, limit: limit}, tent)
	serving.Wait()
}

// seenFrom returns folder as seen from project when that is known, and otherwise its full path.
func seenFrom(project, folder string) string {
	seen, err := filepath.Rel(project, folder)
	if err != nil {
		return folder
	}
	return seen
}

// serveAt has handler answer the requests to listener until ended is done, and returns when handler is done with each.
func (proxy *Proxy) serveAt(ended context.Context, listener net.Listener, handler http.Handler) {
	// The library takes this much more than it is told to.
	const slack = 4 << 10
	var calls runningCalls
	server := &http.Server{
		Handler:           calls.count(proxy.reportPanics(handler)),
		BaseContext:       func(net.Listener) context.Context { return ended },
		ReadHeaderTimeout: longestHeaderWait,
		MaxHeaderBytes:    longestHeaders - slack,
		// What the library would write can hold parts of a request.
		ErrorLog: log.New(io.Discard, "", 0),
		// The server would otherwise answer OPTIONS * itself, without handler judging it.
		DisableGeneralOptionsHandler: true,
	}
	stop := context.AfterFunc(ended, func() { server.Close() })
	defer stop()
	_ = server.Serve(listener)
	// Closing the server does not wait for the handlers, which still log their requests.
	calls.wait()
}

// reportPanics returns a handler that does as handler does, and reports a panic before it cuts the request off.
func (proxy *Proxy) reportPanics(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		defer func() {
			if caught := recover(); caught != nil {
				if caught != http.ErrAbortHandler {
					proxy.report("the proxy cut off a request, since tenter has a fault: " + program.DescribePanic(caught))
				}
				panic(http.ErrAbortHandler)
			}
		}()
		handler.ServeHTTP(to, request)
	})
}

// tentHandler answers the ordinary requests of one tent.
type tentHandler struct {
	proxy *Proxy
	// ended is done when the tent has ended.
	ended context.Context
	list  place.List
	log   *netlog.Tent
	// trusted holds what takes the connections to each address whose encryption the proxy ends, by the address with its port.
	trusted map[string]*handedListener
}

// ServeHTTP implements http.Handler.
func (tent *tentHandler) ServeHTTP(to http.ResponseWriter, request *http.Request) {
	switch {
	case request.Method == http.MethodConnect:
		tent.tunnel(to, request)
	case request.URL.Scheme != "http" || request.URL.Host == "":
		tent.log.Add(netlog.Request{Address: loggedAddress(request.URL.Host, encryptedPort), Outcome: netlog.RefusedForm})
		http.Error(to, "tenter's proxy takes CONNECT, and requests for a full address that begins with http://",
			http.StatusBadRequest)
	default:
		tent.forward(to, request)
	}
}

// answerError tells the tent why a request to an address got no answer, and logs it.
func (tent *tentHandler) answerError(to http.ResponseWriter, logged string, err error) {
	tent.log.Add(netlog.Request{Address: logged, Outcome: outcomeOf(err)})
	answerError(to, err)
}

// tunnel connects to the address that a CONNECT request names, and carries whatever the two sides send.
func (tent *tentHandler) tunnel(to http.ResponseWriter, request *http.Request) {
	asked, err := judge(request.RequestURI, 0, tent.list)
	if err != nil {
		tent.answerError(to, loggedAddress(request.RequestURI, 0), err)
		return
	}
	if asked.isTrusted {
		tent.endEncryption(to, asked)
		return
	}
	server, err := tent.proxy.outside.connect(request.Context(), asked)
	if err != nil {
		tent.answerError(to, asked.logged(), fmt.Errorf("the proxy did not reach %s: %w", asked, err))
		return
	}
	defer server.Close()
	tent.log.Add(netlog.Request{Address: asked.logged(), Outcome: netlog.LetThrough})
	connection, err := openTunnel(tent.ended, to)
	if err != nil {
		return
	}
	defer connection.Close()
	stop := context.AfterFunc(tent.ended, func() {
		connection.Close()
		server.Close()
	})
	defer stop()
	carry.Both(connection, server)
}

// openTunnel answers a CONNECT request with a yes, and returns the connection it came on, for whatever comes next.
// It gives up, and closes the connection, when ended is done before the yes is sent.
func openTunnel(ended context.Context, to http.ResponseWriter) (carry.Connection, error) {
	hijacked, buffered, err := http.NewResponseController(to).Hijack()
	if err != nil {
		return nil, err
	}
	// The server no longer closes the connection, and a program that reads nothing can keep the write waiting.
	stop := context.AfterFunc(ended, func() { hijacked.Close() })
	defer stop()
	if _, err := io.WriteString(hijacked, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		hijacked.Close()
		return nil, err
	}
	// The program in the tent can have sent more right after its request, which then lies in the buffer.
	return bufferedConnection{hijacked.(carry.Connection), buffered}, nil
}

// bufferedConnection is a connection of which a part is read already.
type bufferedConnection struct {
	carry.Connection
	buffered io.Reader
}

// Read implements io.Reader.
func (connection bufferedConnection) Read(data []byte) (int, error) {
	return connection.buffered.Read(data)
}

// forward sends a request for a page that is not encrypted to the address it names, and the answer back.
func (tent *tentHandler) forward(to http.ResponseWriter, request *http.Request) {
	asked, err := judge(request.URL.Host, webPort, tent.list)
	switch {
	case request.URL.User != nil:
		err = refuse(netlog.RefusedForm, userNameReason)
	case err == nil && asked.isTrusted:
		err = refuse(netlog.RefusedHasRules, "%s takes only encrypted requests, so ask for https:// and not http://", asked.host)
	}
	if err != nil {
		tent.answerError(to, loggedAddress(request.URL.Host, webPort), err)
		return
	}
	record := func(outcome netlog.Outcome) { tent.log.Add(netlog.Request{Address: asked.logged(), Outcome: outcome}) }
	// A server can answer by changing the protocol, and the connection is then no longer the server's to close.
	tent.proxy.passOn(closedWithRequest{to, request.Context()}, request,
		destination{address: asked, scheme: "http", defaultPort: webPort}, record, func(*http.Request) {})
}

// closedWithRequest is the writer of an answer.
// A connection that is taken over from it is closed as soon as the request's context is done.
type closedWithRequest struct {
	http.ResponseWriter
	request context.Context
}

// Hijack implements http.Hijacker.
func (to closedWithRequest) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	connection, buffered, err := http.NewResponseController(to.ResponseWriter).Hijack()
	if err == nil {
		context.AfterFunc(to.request, func() { connection.Close() })
	}
	return connection, buffered, err
}

// Unwrap returns the writer that http.ResponseController looks for.
func (to closedWithRequest) Unwrap() http.ResponseWriter {
	return to.ResponseWriter
}

// destination is where a request is passed on to.
type destination struct {
	address
	// scheme is http, or https when the proxy encrypts the request itself.
	scheme string
	// defaultPort is the port that the scheme has when an address names none.
	defaultPort uint16
}

// passOn sends a request to its destination, and the answer back.
// It calls record once, as soon as the server is reached or is known not to be.
// It calls change with the request that goes out, right before it does.
func (proxy *Proxy) passOn(to http.ResponseWriter, request *http.Request, asked destination,
	record func(netlog.Outcome), change func(*http.Request)) {
	var recorded sync.Once
	recordOnce := func(outcome netlog.Outcome) { recorded.Do(func() { record(outcome) }) }
	request = request.WithContext(httptrace.WithClientTrace(request.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { recordOnce(netlog.LetThrough) },
	}))
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return proxy.outside.connect(ctx, asked.address)
		},
		// Set like this, the transport speaks only HTTP/1.1, where an unread answer takes little memory.
		TLSClientConfig:        &tls.Config{RootCAs: proxy.outside.Roots},
		TLSHandshakeTimeout:    longestHandshake,
		MaxResponseHeaderBytes: longestHeaders,
		// Each request gets a connection of its own, to a number that was judged for it.
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
	forwarder := httputil.ReverseProxy{
		Rewrite: func(both *httputil.ProxyRequest) {
			both.Out.URL = &url.URL{
				Scheme: asked.scheme, Host: asked.String(),
				Path: both.In.URL.Path, RawPath: both.In.URL.RawPath,
				RawQuery: both.In.URL.RawQuery, ForceQuery: both.In.URL.ForceQuery,
			}
			both.Out.Host = both.Out.URL.Host
			if asked.port == asked.defaultPort {
				both.Out.Host = strings.TrimSuffix(both.Out.Host, fmt.Sprintf(":%d", asked.port))
			}
			change(both.Out)
		},
		Transport: transport,
		// An answer that comes in pieces reaches the tent piece by piece.
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(to http.ResponseWriter, _ *http.Request, err error) {
			recordOnce(outcomeOf(err))
			answerError(to, fmt.Errorf("the proxy did not reach %s: %w", asked, err))
		},
	}
	forwarder.ServeHTTP(to, request)
}

// outcomeOf returns what the log says about a request that err kept from its server.
func outcomeOf(err error) netlog.Outcome {
	var refused *refusal
	if errors.As(err, &refused) {
		return refused.outcome
	}
	return netlog.NotReached
}

// answerError tells the tent why a request got no answer: 403 for a refusal, and 502 for a server that is not reached.
func answerError(to http.ResponseWriter, err error) {
	var refused *refusal
	if errors.As(err, &refused) {
		http.Error(to, "tenter's proxy refuses this address: "+refused.reason, http.StatusForbidden)
		return
	}
	http.Error(to, err.Error(), http.StatusBadGateway)
}

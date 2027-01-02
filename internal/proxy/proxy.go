// Package proxy is the program that carries the network traffic of the tents of one camp.
// It is a helper of the camp's daemon.
// It judges each request by the finished list of the tent it comes from, and lets it through or refuses it.
// It puts the real key in the requests to an address with a login, and never gives the key to a tent.
// It never connects to this machine or the local network, and it logs what each tent asks for.
// It alone reads the private key that vouches for it in the tents, and leaves the certificate for others to read.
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
	"regexp"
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

// campProxy is the proxy of one camp.
type campProxy struct {
	outside   Outside
	daemon    *daemon
	authority *authority
	log       *netlog.Writer
	// tents holds the tents that are served, by name. Only the goroutine that reads the daemon's messages uses it.
	tents map[string]servedTent
	// serving counts the tents whose last requests are not over.
	serving sync.WaitGroup
}

// serveTent serves the tent called name, whose finished list says about the network what list says, until ended is done.
// It returns when each request of the tent is over.
// The first of listeners is for ordinary requests, and each of the others for an entry that has a port in the tent.
func (proxy *campProxy) serveTent(ended context.Context, name string, list place.List, listeners []net.Listener) {
	log := proxy.log.Tent(name, seenFrom(list.ProjectFolder, list.StartFolder))
	limit := newConnectionLimit(func() { log.Add(netlog.Request{Outcome: netlog.RefusedTooMany}) })
	tent := &tentHandler{proxy: proxy, ended: ended, list: list, log: log, trusted: map[string]*handedListener{}}
	var serving sync.WaitGroup
	serve := func(listener net.Listener, handler http.Handler) {
		serving.Go(func() {
			defer proxy.endOnPanic()
			proxy.serveAt(ended, listener, handler)
		})
	}
	ordinary, others := listeners[0], listeners[1:]
	waits := make(chan struct{}, mostWaits)
	for i, entry := range list.Entries {
		handler := &entryHandler{proxy: proxy, entry: entry, falseKey: list.FalseKey, log: log,
			waitForLogin: func(ctx context.Context) program.WaitResult {
				return proxy.daemon.waitForLogin(ctx, name, i, waits)
			}}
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
func (proxy *campProxy) serveAt(ended context.Context, listener net.Listener, handler http.Handler) {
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
func (proxy *campProxy) reportPanics(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		defer func() {
			if caught := recover(); caught != nil {
				if caught != http.ErrAbortHandler {
					proxy.daemon.report("the proxy cut off a request, since tenter has a fault: " + program.DescribePanic(caught))
				}
				panic(http.ErrAbortHandler)
			}
		}()
		handler.ServeHTTP(to, request)
	})
}

// tentHandler answers the ordinary requests of one tent.
type tentHandler struct {
	proxy *campProxy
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

// answerTunnelError tells the tent why a CONNECT request got no tunnel, and logs it. The connection is then closed.
// The status line holds the reason too, since few programs show the body of such an answer.
func (tent *tentHandler) answerTunnelError(to http.ResponseWriter, logged string, err error) {
	tent.log.Add(netlog.Request{Address: logged, Outcome: outcomeOf(err)})
	// The library writes only its own text for a code in the status line.
	hijacked, _, hijackErr := http.NewResponseController(to).Hijack()
	if hijackErr != nil {
		return
	}
	stop := context.AfterFunc(tent.ended, func() { hijacked.Close() })
	defer stop()
	code, text := explain(err)
	// A name that can be looked up has at most 253 signs, and the text can hold it twice.
	const longestReason = 1000
	reason := netlog.OrdinaryText(strings.ReplaceAll(text, "\n", " "), longestReason)
	carry.AnswerAndClose(hijacked.(carry.Connection), fmt.Sprintf("%d %s", code, reason), text+"\n")
}

// tunnel connects to the address that a CONNECT request names, and carries whatever the two sides send.
func (tent *tentHandler) tunnel(to http.ResponseWriter, request *http.Request) {
	asked, err := judge(request.RequestURI, 0, tent.list)
	if err != nil {
		tent.answerTunnelError(to, loggedAddress(request.RequestURI, 0), err)
		return
	}
	if asked.isTrusted {
		tent.endEncryption(to, asked)
		return
	}
	server, err := tent.proxy.outside.connect(request.Context(), asked)
	if err != nil {
		tent.answerTunnelError(to, asked.logged(), fmt.Errorf("the proxy did not reach %s: %w", asked, err))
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
func (proxy *campProxy) passOn(to http.ResponseWriter, request *http.Request, asked destination,
	record func(netlog.Outcome), change func(*http.Request)) {
	isReached := false
	request = request.WithContext(httptrace.WithClientTrace(request.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) {
			if !isReached {
				isReached = true
				record(netlog.LetThrough)
			}
		},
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
			if isReached {
				answerError(to, fmt.Errorf("the proxy reached %s but got no whole answer, "+
					"so the server may have carried out the request: %w", asked, err))
				return
			}
			record(outcomeOf(err))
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

// answerError tells the tent why a request got no answer.
func answerError(to http.ResponseWriter, err error) {
	code, text := explain(err)
	http.Error(to, text, code)
}

// ownAddress matches this machine's end of a connection, as the errors of the library name it before the other end.
var ownAddress = regexp.MustCompile(`\S+:\d+->`)

// explain returns what the tent is told about a request that got no whole answer because of err.
// The code is 403 for a refusal, and 502 for any other error. The text never says which address the proxy connected from.
func explain(err error) (code int, text string) {
	var refused *refusal
	if errors.As(err, &refused) {
		return http.StatusForbidden, "tenter's proxy refuses this address: " + refused.reason
	}
	return http.StatusBadGateway, ownAddress.ReplaceAllString(err.Error(), "")
}

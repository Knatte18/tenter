// Package proxy is the part of the camp's program that carries the network traffic of the tents.
// It judges each request by the finished list of the tent it comes from, and lets it through or refuses it.
// It puts the real key in the requests to an address with a login, and never gives the key to a tent.
// It never connects to this machine or the local network.
package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/tenter/internal/carry"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
)

// SocketName is the name of the socket for ordinary requests in the socket folder of each tent.
const SocketName = "proxy"

// EntrySocketName returns the name of the socket for the requests to an entry alone.
func EntrySocketName(entry place.Entry) string {
	return fmt.Sprintf("via-%d", entry.LocalPort)
}

// The ports of web pages, when the address names none.
const (
	webPort       = 80
	encryptedPort = 443
)

// longestHandshake is how long a server may take to begin the encryption.
const longestHandshake = 10 * time.Second

// Proxy is the proxy of one camp. Proxies are made by New, and implement program.Part.
type Proxy struct {
	outside Outside
	report  func(text string)
}

// New returns a proxy that reaches the world through outside.
func New(outside Outside) *Proxy {
	return &Proxy{outside: outside}
}

// SocketNames implements program.Part.
func (*Proxy) SocketNames(list place.List) []string {
	names := []string{SocketName}
	for _, entry := range list.Entries {
		names = append(names, EntrySocketName(entry))
	}
	return names
}

// Start implements program.Part.
func (proxy *Proxy) Start(given program.Given) error {
	proxy.report = given.Report
	return nil
}

// Stop implements program.Part. The connections of a tent are closed with the tent, so nothing is left to stop.
func (*Proxy) Stop() {}

// Serve implements program.Part.
func (proxy *Proxy) Serve(ended context.Context, list place.List, listeners []net.Listener) {
	handlers := []http.Handler{&tentHandler{proxy: proxy, ended: ended, list: list}}
	for _, entry := range list.Entries {
		handlers = append(handlers, &entryHandler{proxy: proxy, entry: entry, falseKey: list.FalseKey})
	}
	var serving sync.WaitGroup
	for i, handler := range handlers {
		serving.Go(func() { proxy.serveAt(ended, listeners[i], handler) })
	}
	serving.Wait()
}

// serveAt has handler answer the requests to listener until ended is done.
func (proxy *Proxy) serveAt(ended context.Context, listener net.Listener, handler http.Handler) {
	server := &http.Server{
		Handler:     proxy.reportPanics(handler),
		BaseContext: func(net.Listener) context.Context { return ended },
		// What the library would write can hold parts of a request.
		ErrorLog: log.New(io.Discard, "", 0),
		// The server would otherwise answer OPTIONS * itself, without handler judging it.
		DisableGeneralOptionsHandler: true,
	}
	stop := context.AfterFunc(ended, func() { server.Close() })
	defer stop()
	_ = server.Serve(listener)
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
}

// ServeHTTP implements http.Handler.
func (tent *tentHandler) ServeHTTP(to http.ResponseWriter, request *http.Request) {
	switch {
	case request.Method == http.MethodConnect:
		tent.tunnel(to, request)
	case request.URL.Scheme != "http" || request.URL.Host == "":
		http.Error(to, "tenter's proxy takes CONNECT, and requests for a full address that begins with http://",
			http.StatusBadRequest)
	default:
		tent.forward(to, request)
	}
}

// tunnel connects to the address that a CONNECT request names, and carries whatever the two sides send.
func (tent *tentHandler) tunnel(to http.ResponseWriter, request *http.Request) {
	asked, err := judge(request.RequestURI, 0, tent.list)
	if err != nil {
		answerError(to, err)
		return
	}
	server, err := tent.proxy.outside.connect(request.Context(), asked)
	if err != nil {
		answerError(to, fmt.Errorf("the proxy did not reach %s: %w", asked, err))
		return
	}
	defer server.Close()
	connection, buffered, err := http.NewResponseController(to).Hijack()
	if err != nil {
		return
	}
	defer connection.Close()
	stop := context.AfterFunc(tent.ended, func() {
		connection.Close()
		server.Close()
	})
	defer stop()
	if _, err := io.WriteString(connection, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	// The program in the tent can have sent more right after its request, which then lies in the buffer.
	carry.Both(bufferedConnection{connection.(carry.Connection), buffered}, server)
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
	if request.URL.User != nil {
		answerError(to, refuse(userNameReason))
		return
	}
	asked, err := judge(request.URL.Host, webPort, tent.list)
	if err != nil {
		answerError(to, err)
		return
	}
	tent.proxy.passOn(to, request, destination{address: asked, scheme: "http", defaultPort: webPort}, func(*http.Request) {})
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
// It calls change with the request that goes out, right before it does.
func (proxy *Proxy) passOn(to http.ResponseWriter, request *http.Request, asked destination, change func(*http.Request)) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return proxy.outside.connect(ctx, asked.address)
		},
		// Set like this, the transport speaks only HTTP/1.1, where an unread answer takes little memory.
		TLSClientConfig:     &tls.Config{RootCAs: proxy.outside.Roots},
		TLSHandshakeTimeout: longestHandshake,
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
			answerError(to, fmt.Errorf("the proxy did not reach %s: %w", asked, err))
		},
	}
	forwarder.ServeHTTP(to, request)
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

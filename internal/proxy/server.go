// server.go serves the proxy's listeners: it reads each request's head and tunnels a CONNECT to a vetted address.
// It hands an origin-form request to the trusted route it reaches, and refuses every other request.

package proxy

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
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// maxHeadBytes bounds a request's line and headers; the proxy refuses a longer head.
const maxHeadBytes = 64 << 10

// dialTimeout bounds the system dialer's connect to an upstream address.
const dialTimeout = 30 * time.Second

// drainTimeout bounds how long the proxy discards a refused client's further bytes before closing its connection.
const drainTimeout = time.Second

// copyBufferBytes bounds each read the proxy forwards into a tunnel, and so each amount it counts against the budgets.
const copyBufferBytes = 32 << 10

// tunnelEstablished is the proxy's answer to a CONNECT whose upstream it has reached.
const tunnelEstablished = "HTTP/1.1 200 Connection established\r\n\r\n"

// errHeadTooLong is the failure of a request whose line and headers pass maxHeadBytes.
var errHeadTooLong = fmt.Errorf("the request's line and headers pass %d bytes", maxHeadBytes)

// Network is how the proxy reaches the machine's network.
// A test replaces each part, so it reaches no outside host.
type Network struct {
	// Resolve answers the addresses of host, a name or an address literal.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// Dial connects to address over TCP.
	Dial func(ctx context.Context, address netip.AddrPort) (net.Conn, error)
	// InterfacePrefixes answers each address of the machine's interfaces with the length of its on-link prefix.
	InterfacePrefixes func() ([]netip.Prefix, error)
	// RootCAs verifies a trusted route's upstream certificate; nil verifies it against the system roots.
	RootCAs *x509.CertPool
}

// SystemNetwork answers the machine's own network: the system resolver, a TCP dialer, the interfaces' addresses,
// and the system roots.
func SystemNetwork() Network {
	dialer := &net.Dialer{Timeout: dialTimeout}
	return Network{
		Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		Dial: func(ctx context.Context, address netip.AddrPort) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", address.String())
		},
		InterfacePrefixes: interfacePrefixes,
	}
}

// interfacePrefixes answers each address of the machine's interfaces with the length of its on-link prefix.
func interfacePrefixes() ([]netip.Prefix, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	found := make([]netip.Prefix, 0, len(addresses))
	for _, address := range addresses {
		// The interface addresses of every platform Go lists them on are networks.
		network := address.(*net.IPNet)
		ip, _ := netip.AddrFromSlice(network.IP)
		length, _ := network.Mask.Size()
		found = append(found, netip.PrefixFrom(ip.Unmap(), length))
	}
	return found, nil
}

// Config is what a proxy serves by.
type Config struct {
	// Ports lists the ports a CONNECT may name.
	Ports []int
	// Hosts is the hosts a CONNECT may name, or nil to let a CONNECT name any host.
	Hosts *HostList
	// Routes lists the trusted routes, each with a name of its own.
	Routes []Route
	// Network is how the proxy reaches the machine's network.
	Network Network
	// Events takes the proxy's events.
	Events *EventWriter
	// Budget counts the bytes the program sends against the start's upload budgets.
	// A nil Budget counts against no budget.
	Budget *BudgetCounter
	// Clock answers the current time, by which a tunnel's duration is measured.
	Clock func() time.Time
}

// Server serves the proxy's TCP listener, and a listener routed by Host beside it.
type Server struct {
	listener net.Listener
	config   Config
	// routesByName and routesByHost find a trusted route by its name and by its upstream, case-folded.
	routesByName map[string]*compiledRoute
	routesByHost map[string]*compiledRoute
	// ctx ends once Shutdown is called.
	ctx    context.Context
	cancel context.CancelFunc
	// requests ends the lookups, tunnel dials and forwarded requests in flight, at Shutdown or once an event is lost.
	requests       context.Context
	cancelRequests context.CancelFunc
	// lastConnection numbers the connections the listeners accept, for their events to name.
	lastConnection atomic.Uint64
	// mu guards closed, hostListener and open.
	mu     sync.Mutex
	closed bool
	// hostListener is the listener ServeByHost serves, for Shutdown to close.
	hostListener net.Listener
	// open holds the client connections being served and the upstream connections not yet released, for Shutdown to close.
	// Each is mapped to whether it was held before any event was lost.
	open map[net.Conn]bool
	// handlers counts the connections being served, for Shutdown to wait for.
	handlers sync.WaitGroup
}

// NewServer answers a proxy that serves listener by config once Serve is called.
// Once an event cannot be written, the proxy closes every connection it held at the loss and refuses each later client.
// It cancels the lookups, tunnel dials and forwarded requests in flight too.
// So neither an open tunnel nor a request in flight goes on unrecorded.
// It panics on a route holding a malformed allow pattern or body selector.
func NewServer(listener net.Listener, config Config) *Server {
	if config.Budget == nil {
		config.Budget = NewBudgetCounter(Budgets{}, nil, config.Events)
	}
	ctx, cancel := context.WithCancel(context.Background())
	requests, cancelRequests := context.WithCancel(ctx)
	server := &Server{
		listener: listener, config: config, ctx: ctx, cancel: cancel, open: map[net.Conn]bool{},
		requests: requests, cancelRequests: cancelRequests,
		routesByName: map[string]*compiledRoute{}, routesByHost: map[string]*compiledRoute{},
	}
	for _, route := range config.Routes {
		compiled := compileRoute(route)
		compiled.transport = server.newUpstreamTransport()
		server.routesByName[route.Name] = compiled
		server.routesByHost[strings.ToLower(route.Upstream)] = compiled
	}
	go server.closeOnLostEvent()
	return server
}

// closeOnLostEvent ends what is in flight once an event cannot be written, or returns at Shutdown.
// It cancels the lookups, tunnel dials and forwarded requests, and closes every connection held before the loss.
// It may run after the server has admitted a later client, which it leaves open for that client to get its answer.
// A client's or a tunnel's connection the server holds later is refused, or ends at its own failed event.
// A trusted route's upstream connection dialled later serves no request, and Shutdown closes it.
func (server *Server) closeOnLostEvent() {
	select {
	case <-server.config.Events.Lost():
	case <-server.ctx.Done():
		return
	}
	server.cancelRequests()
	server.mu.Lock()
	defer server.mu.Unlock()
	// Each connection closes again at its release, and a second close changes nothing.
	for connection, heldBeforeLoss := range server.open {
		if heldBeforeLoss {
			_ = connection.Close()
		}
	}
}

// eventLost reports whether an event could not be written.
func (server *Server) eventLost() bool {
	select {
	case <-server.config.Events.Lost():
		return true
	default:
		return false
	}
}

// Serve accepts connections on the server's listener and serves each in a goroutine of its own until Shutdown.
// A CONNECT there reaches an untrusted host, and an origin-form request the route its path's first segment names.
// It answers nil once Shutdown has closed the listener, and the accept's error when the listener fails otherwise.
func (server *Server) Serve() error {
	return server.acceptOn(server.listener, false)
}

// ServeByHost accepts connections on listener, such as the unix listener, and serves each until Shutdown.
// An origin-form request there reaches the trusted route whose upstream its Host header names, and a CONNECT is refused.
// It answers nil once Shutdown has closed listener, and the accept's error when listener fails otherwise.
func (server *Server) ServeByHost(listener net.Listener) error {
	server.mu.Lock()
	closed := server.closed
	if !closed {
		server.hostListener = listener
	}
	server.mu.Unlock()
	if closed {
		// A listener closes once; a second close changes nothing.
		_ = listener.Close()
		return nil
	}
	return server.acceptOn(listener, true)
}

// acceptOn accepts connections on listener and serves each in a goroutine of its own, routed by Host when byHost holds.
// It answers nil once Shutdown has closed listener, and the accept's error when listener fails otherwise.
func (server *Server) acceptOn(listener net.Listener, byHost bool) error {
	for {
		client, err := listener.Accept()
		if err != nil {
			if server.ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept on the proxy's listener: %w", err)
		}
		if !server.admit(client) {
			client.Close()
			return nil
		}
		go server.serveConnection(client, byHost)
	}
}

// Shutdown stops the server: it closes the listeners and every connection the server holds.
// It ends the lookups, dials and forwarded requests in flight.
// It returns once each connection being served has written its last event.
func (server *Server) Shutdown() {
	server.cancel()
	server.mu.Lock()
	server.closed = true
	// The listeners and the connections close once, here; a later close of each changes nothing.
	_ = server.listener.Close()
	if server.hostListener != nil {
		_ = server.hostListener.Close()
	}
	for connection := range server.open {
		_ = connection.Close()
	}
	server.mu.Unlock()
	server.handlers.Wait()
	// The upstream connections are closed above.
	// This ends the transports' dials still running and drops their idle pool entries.
	for _, route := range server.routesByName {
		route.transport.CloseIdleConnections()
	}
}

// admit holds client for Shutdown to close and counts it as served, and answers false once Shutdown has begun.
func (server *Server) admit(client net.Conn) bool {
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.closed {
		return false
	}
	server.open[client] = !server.eventLost()
	server.handlers.Add(1)
	return true
}

// hold holds upstream for Shutdown to close, and answers false once Shutdown has begun.
func (server *Server) hold(upstream net.Conn) bool {
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.closed {
		return false
	}
	server.open[upstream] = !server.eventLost()
	return true
}

// release closes connection and stops holding it.
func (server *Server) release(connection net.Conn) {
	server.mu.Lock()
	delete(server.open, connection)
	server.mu.Unlock()
	_ = connection.Close()
}

// serveConnection serves client, accepted on the TCP listener or, when byHost holds, on a listener routed by Host.
// It reads the request's head and tunnels a CONNECT on the TCP listener.
// It forwards a request a trusted route serves and refuses every other request.
// Once an event cannot be written, it refuses client with 403 and no event.
func (server *Server) serveConnection(client net.Conn, byHost bool) {
	defer server.handlers.Done()
	defer server.release(client)
	connection := server.lastConnection.Add(1)
	reader := bufio.NewReaderSize(client, maxHeadBytes)
	head, err := readHead(reader)
	headBytes := int64(len(head))
	if err != nil {
		// A client that ends before its first byte sent no request to refuse.
		if len(head) > 0 {
			server.refuse(client, connection, "", http.StatusBadRequest, "unreadable request: "+err.Error(), headBytes)
		}
		return
	}
	// The head is read first: closing a connection with unread bytes resets it, and the client loses the answer.
	if server.config.Events.Failure() != nil {
		answerStatus(client, http.StatusForbidden)
		return
	}
	request, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(head)))
	if err != nil {
		server.refuse(client, connection, "", http.StatusBadRequest, "malformed request: "+err.Error(), headBytes)
		return
	}
	if request.Method == http.MethodConnect && !byHost {
		server.tunnel(client, reader, connection, request.RequestURI, headBytes)
		return
	}
	route, path, reason := server.routeOf(request, byHost)
	if route == nil {
		server.refuse(client, connection, request.RequestURI, http.StatusForbidden, reason, headBytes)
		return
	}
	server.forward(client, reader, connection, head, route, path)
}

// readHead reads a request's line and headers from reader through the blank line that ends them, and answers their bytes.
// It fails for a head that passes maxHeadBytes, and for a connection that ends inside the head.
func readHead(reader *bufio.Reader) ([]byte, error) {
	var head []byte
	for {
		line, err := reader.ReadSlice('\n')
		head = append(head, line...)
		switch {
		case errors.Is(err, bufio.ErrBufferFull) || len(head) > maxHeadBytes:
			return head, errHeadTooLong
		case err != nil:
			return head, err
		case len(bytes.TrimRight(line, "\r\n")) == 0:
			return head, nil
		}
	}
}

// refuse counts headBytes, the head of the connection numbered connection, against session_bytes, and refuses it.
// It refuses as refuseCounted does, or answers status with no event once the budget's counter says so.
func (server *Server) refuse(client net.Conn, connection uint64, target string, status int, reason string, headBytes int64) {
	if server.config.Budget.chargeRefusal(connection, headBytes) {
		answerStatus(client, status)
		return
	}
	server.refuseCounted(client, connection, target, status, reason)
}

// refuseCounted writes the refused event, with reason, of the connection numbered connection, whose request named target.
// It then answers status on client, unless the event cannot be written, when client gets no answer.
func (server *Server) refuseCounted(client net.Conn, connection uint64, target string, status int, reason string) {
	if err := server.config.Events.Refused(connection, target, reason); err != nil {
		return
	}
	answerStatus(client, status)
}

// answerStatus answers status, with no body, on client, and then finishes the answer as finishAnswer does.
func answerStatus(client net.Conn, status int) {
	// A client that has gone takes no answer, and its connection closes either way.
	_, _ = fmt.Fprintf(client, "HTTP/1.1 %d %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		status, http.StatusText(status))
	finishAnswer(client)
}

// finishAnswer closes client for writing and discards what client still sends for at most drainTimeout.
// Closing a connection with unread bytes resets it, and the reset can discard an answer the client has not read.
func finishAnswer(client net.Conn) {
	closeWrite(client)
	// A connection whose deadline cannot be set has gone, and the read below ends at once.
	_ = client.SetReadDeadline(time.Now().Add(drainTimeout))
	// The discard ends at the client's close, at the deadline or at Shutdown's close, and each is an end.
	_, _ = io.Copy(io.Discard, client)
}

// tunnel serves the CONNECT to target, the request of the connection numbered connection.
// The request's head took headBytes, and reader holds the bytes the client sent after it.
// It refuses a target port outside the config's ports, and a tunnel the budgets refuse.
// Before any lookup it checks the host against the config's host list.
// Under enforce it refuses a host the list does not match; under log it marks the tunnel's connect event instead.
// It refuses a host with no address VetAddress accepts, and a failed dial.
// Otherwise it carries bytes both ways until both directions end or a budget closes the tunnel.
// It then writes the close event.
func (server *Server) tunnel(client net.Conn, reader *bufio.Reader, connection uint64, target string, headBytes int64) {
	host, port, err := splitTarget(target)
	if err != nil {
		server.refuse(client, connection, target, http.StatusBadRequest, err.Error(), headBytes)
		return
	}
	if !slices.Contains(server.config.Ports, port) {
		server.refuse(client, connection, target, http.StatusForbidden,
			fmt.Sprintf("port %d is not among the untrusted ports %v", port, server.config.Ports), headBytes)
		return
	}
	wouldRefuse := false
	if hosts := server.config.Hosts; hosts != nil && !hosts.matches(host) {
		if hosts.enforce {
			server.refuse(client, connection, target, http.StatusForbidden, host+" is not among the untrusted hosts", headBytes)
			return
		}
		wouldRefuse = true
	}
	if err := server.config.Budget.admitTunnel(connection, host, headBytes); err != nil {
		if errors.Is(err, errSessionSpent) {
			answerStatus(client, http.StatusForbidden)
			return
		}
		server.refuseCounted(client, connection, target, http.StatusForbidden, err.Error())
		return
	}
	address, status, err := server.vettedAddress(host)
	if err != nil {
		server.refuseCounted(client, connection, target, status, err.Error())
		return
	}
	upstream, err := server.config.Network.Dial(server.requests, netip.AddrPortFrom(address, uint16(port)))
	if err != nil {
		server.refuseCounted(client, connection, target, http.StatusBadGateway, fmt.Sprintf("dial %s: %v", address, err))
		return
	}
	if !server.hold(upstream) {
		upstream.Close()
		return
	}
	defer server.release(upstream)
	if err := server.config.Events.Connect(connection, host, port, address.String(), wouldRefuse); err != nil {
		return
	}
	// A client that has gone fails the tunnel's first copy at once, and the close event still follows.
	_, _ = io.WriteString(client, tunnelEstablished)
	opened := server.config.Clock()
	bytesOut, bytesIn := carry(client, reader, upstream, func(amount int64) bool {
		return server.config.Budget.chargeTunnel(connection, host, amount)
	})
	// A close event that cannot be written leaves the writer failed, which closes every connection.
	_ = server.config.Events.Close(connection, headBytes+bytesOut, bytesIn, server.config.Clock().Sub(opened))
}

// splitTarget answers the host and port of target, a CONNECT's authority-form request target.
func splitTarget(target string) (string, int, error) {
	host, portText, err := net.SplitHostPort(target)
	port, portErr := strconv.Atoi(portText)
	if err != nil || portErr != nil || host == "" || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("the CONNECT target %q names no host and TCP port", target)
	}
	return host, port, nil
}

// vettedAddress resolves host and answers the first of its addresses VetAddress accepts.
// A failure answers the status its refusal takes, with the reason.
func (server *Server) vettedAddress(host string) (netip.Addr, int, error) {
	addresses, err := server.config.Network.Resolve(server.requests, host)
	if err != nil {
		return netip.Addr{}, http.StatusBadGateway, fmt.Errorf("resolve %s: %w", host, err)
	}
	local, err := server.config.Network.InterfacePrefixes()
	if err != nil {
		return netip.Addr{}, http.StatusBadGateway, fmt.Errorf("list the machine's interface addresses: %w", err)
	}
	refusals := make([]string, 0, len(addresses))
	for _, address := range addresses {
		err := VetAddress(address, local)
		if err == nil {
			return address, 0, nil
		}
		refusals = append(refusals, err.Error())
	}
	return netip.Addr{}, http.StatusForbidden,
		fmt.Errorf("%s has no address the proxy may dial: %s", host, strings.Join(refusals, "; "))
}

// carry copies fromClient to upstream and upstream to client until both directions end.
// Each read from fromClient reaches upstream only once admit accepts its size;
// a size admit refuses closes both connections whole, which ends the tunnel.
// It answers the bytes it carried out to upstream and in to client.
// Once a direction ends, the side it wrote to is closed for writing, or closed whole where it cannot be half-closed.
func carry(client net.Conn, fromClient io.Reader, upstream net.Conn, admit func(int64) bool) (int64, int64) {
	var bytesIn int64
	inDone := make(chan struct{})
	go func() {
		defer close(inDone)
		// A failed copy ends the direction as its end does.
		bytesIn, _ = io.Copy(client, upstream)
		closeWrite(client)
	}()
	bytesOut, refused := copyAdmitted(upstream, fromClient, admit)
	if refused {
		// Each connection closes again at its release, and a second close changes nothing.
		_ = upstream.Close()
		_ = client.Close()
	} else {
		closeWrite(upstream)
	}
	<-inDone
	return bytesOut, bytesIn
}

// copyAdmitted copies source to destination until source ends, a write fails, or admit refuses the size of a read.
// It answers the bytes it wrote, and whether admit refused.
func copyAdmitted(destination io.Writer, source io.Reader, admit func(int64) bool) (int64, bool) {
	buffer := make([]byte, copyBufferBytes)
	var written int64
	for {
		read, err := source.Read(buffer)
		if read > 0 {
			if !admit(int64(read)) {
				return written, true
			}
			wrote, writeErr := destination.Write(buffer[:read])
			written += int64(wrote)
			if writeErr != nil {
				return written, false
			}
		}
		// A failed read ends the direction as its end does.
		if err != nil {
			return written, false
		}
	}
}

// closeWrite closes connection for writing, or closes it whole when it cannot be half-closed.
func closeWrite(connection net.Conn) {
	if halfCloser, ok := connection.(interface{ CloseWrite() error }); ok {
		// A connection that has gone needs no close.
		_ = halfCloser.CloseWrite()
		return
	}
	_ = connection.Close()
}

//go:build linux

// proxy_linux.go serves the proxy of a start under network.access proxy.
// The child listens on the proxy's port on 127.0.0.1 and passes the socket to the parent:
// on lo inside its network namespace, or on the host's loopback in a start without namespaces.
// The parent serves it, and the unix listener it bound itself, until the child exits.

package cli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

// proxyPlan is the proxy a start under network.access proxy serves.
type proxyPlan struct {
	// policy is the network section's proxy.
	policy tenter.ProxyPolicy
	// events writes the start's events to the events file.
	events *tenter.EventWriter
	// budget counts the program's bytes to untrusted hosts against the policy's budgets.
	budget *tenter.BudgetCounter
	// hosts is the hosts an untrusted tunnel may name, or nil when the policy lists none.
	hosts *tenter.ProxyHostList
	// routes are the trusted routes, each with its credential.
	routes []tenter.ProxyRoute
	// unixListener is the listener at network.proxy.unix_socket, or nil without one.
	unixListener net.Listener
	// at is where the proxy's failures are printed.
	at mountPoint
	// printing is held while a serving goroutine prints, since at's writer may be unsafe for concurrent use.
	printing sync.Mutex
	// serving counts the goroutines serving the proxy's listeners.
	serving sync.WaitGroup
}

// newProxyPlan answers the plan of policy's proxy as start prepared it, writing its events to start's events file.
// Each event carries start's label.
// Under a daily budget its counter spends from start's state file.
// The plan prints its failures at at.
func newProxyPlan(policy tenter.ProxyPolicy, start preparedStart, at mountPoint) *proxyPlan {
	events := tenter.NewEventWriter(start.events, time.Now, start.label)
	untrusted := policy.Untrusted
	enforce := untrusted.Mode == tenter.UntrustedModeEnforce
	var daily *tenter.DailyCounter
	if untrusted.Daily != nil {
		daily = tenter.NewDailyCounter(tenter.DailyBudget{
			State: start.dailyState, Key: untrusted.Daily.Key, Limit: *untrusted.Budgets.DailyBytes, Enforce: enforce,
		}, time.Now)
	}
	budgets := tenter.ProxyBudgets{
		Enforce:      enforce,
		HostBytes:    untrusted.Budgets.HostBytes,
		SessionBytes: untrusted.Budgets.SessionBytes,
		NewHosts:     untrusted.Budgets.NewHosts,
	}
	var hosts *tenter.ProxyHostList
	if untrusted.Hosts != nil {
		hosts = tenter.NewProxyHostList(untrusted.Hosts, enforce)
	}
	return &proxyPlan{
		policy: policy, events: events, budget: tenter.NewBudgetCounter(budgets, daily, events), hosts: hosts,
		routes: start.routes, unixListener: start.unixListener, at: at,
	}
}

// errNoProxyListener is the failure of a message from the child that carries no single descriptor.
var errNoProxyListener = errors.New("tenter: the confined child passed no proxy listener")

// passProxyListener listens on 127.0.0.1 at the port portText names, in the calling process's network namespace.
// It passes the listening socket to the parent over listenerDescriptor.
// It closes the child's copies of the socket and of listenerDescriptor, so the parent holds the only copy.
// Connections an ended start left in TIME_WAIT do not block the port, while a socket listening on it does.
// Without namespaces, where another start can hold the port, a refused listen names the way past it.
func passProxyListener(portText string, namespaces bool) error {
	defer unix.Close(listenerDescriptor)
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return fmt.Errorf("tenter: the proxy port %q is no TCP port", portText)
	}
	listener, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("tenter: open the proxy's listening socket: %w", err)
	}
	defer unix.Close(listener)
	// The connections the proxy accepts inherit the option.
	if err := unix.SetsockoptInt(listener, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
		return fmt.Errorf("tenter: set the proxy's listening socket to reuse its address: %w", err)
	}
	refusedListen := func(err error) error {
		refusal := fmt.Errorf("tenter: listen on the proxy's port 127.0.0.1:%d: %w", port, err)
		if namespaces {
			return refusal
		}
		return fmt.Errorf("%w; way forward: set another network.proxy.port and approve again, "+
			"or end the start that holds it", refusal)
	}
	if err := unix.Bind(listener, &unix.SockaddrInet4{Port: int(port), Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		return refusedListen(err)
	}
	if err := unix.Listen(listener, unix.SOMAXCONN); err != nil {
		return refusedListen(err)
	}
	if err := unix.Sendmsg(listenerDescriptor, []byte{0}, unix.UnixRights(listener), nil, 0); err != nil {
		return fmt.Errorf("tenter: pass the proxy's listener to tenter's parent: %w", err)
	}
	return nil
}

// serveProxy receives the proxy's listener from the child on socket and closes socket.
// It serves the listener as plan's proxy, through network, in a goroutine of its own.
// It serves plan's unix listener, routed by Host, in another.
// It answers no server and no error when the child ended before it passed the listener; the child's report says why.
// A listener that stops accepting before the child exits is reported at plan's mount point.
func serveProxy(socket *os.File, plan *proxyPlan, network tenter.ProxyNetwork) (*tenter.ProxyServer, error) {
	listener, err := receiveListener(socket)
	socket.Close()
	if err != nil || listener == nil {
		return nil, err
	}
	server := tenter.NewProxyServer(listener, tenter.ProxyConfig{
		Ports: plan.policy.Untrusted.Ports, Hosts: plan.hosts, Routes: plan.routes, Network: network, Events: plan.events,
		Budget: plan.budget, Clock: time.Now,
	})
	serves := []func() error{server.Serve}
	if plan.unixListener != nil {
		serves = append(serves, func() error { return server.ServeByHost(plan.unixListener) })
	}
	for _, serve := range serves {
		plan.serving.Add(1)
		go func() {
			defer plan.serving.Done()
			if err := serve(); err != nil {
				plan.printing.Lock()
				defer plan.printing.Unlock()
				plan.at.printLine(fmt.Errorf("tenter: %w", err))
			}
		}()
	}
	return server, nil
}

// receiveListener receives the listening socket the child passes on socket, and answers it as a listener.
// It answers no listener and no error when the child ended without passing one.
func receiveListener(socket *os.File) (net.Listener, error) {
	payload := make([]byte, 1)
	control := make([]byte, unix.CmsgSpace(4))
	received, controlLength, _, _, err := unix.Recvmsg(int(socket.Fd()), payload, control, unix.MSG_CMSG_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("tenter: receive the proxy's listener from the confined child: %w", err)
	}
	if received == 0 {
		return nil, nil
	}
	messages, err := unix.ParseSocketControlMessage(control[:controlLength])
	if err != nil {
		return nil, fmt.Errorf("tenter: read the control message the confined child passed: %w", err)
	}
	if len(messages) != 1 {
		return nil, errNoProxyListener
	}
	descriptors, err := unix.ParseUnixRights(&messages[0])
	if err != nil {
		return nil, fmt.Errorf("tenter: read the descriptors the confined child passed: %w", err)
	}
	if len(descriptors) != 1 {
		for _, descriptor := range descriptors {
			unix.Close(descriptor)
		}
		return nil, errNoProxyListener
	}
	file := os.NewFile(uintptr(descriptors[0]), "proxy listener")
	defer file.Close()
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, fmt.Errorf("tenter: serve the proxy's listener: %w", err)
	}
	return listener, nil
}

// stopProxy shuts server down when the proxy served, and closes plan's unix listener in every case.
// It waits for the serving goroutines, so none of them prints once it has returned.
// It then gives plan's daily lease back.
// A lease it cannot give back stays counted as spent, and is reported at plan's mount point.
func stopProxy(server *tenter.ProxyServer, plan *proxyPlan) {
	if server != nil {
		server.Shutdown()
	}
	if plan.unixListener != nil {
		// The server may not have taken the listener yet, and a second close changes nothing.
		// Closing the listener removes its socket file, and a failed close leaves a stale one the next start replaces.
		_ = plan.unixListener.Close()
	}
	plan.serving.Wait()
	if err := plan.budget.ReturnLease(); err != nil {
		plan.at.printLine(fmt.Errorf("tenter: give the unspent daily lease back: %w", err))
	}
}

//go:build linux

// proxy_linux.go serves the proxy of a start under network.access proxy.
// The child listens on the proxy's port on lo inside its network namespace and passes the socket to the parent.
// The parent serves it from outside the namespace until the child exits.

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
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
}

// newProxyPlan answers the plan of policy's proxy, writing its events to eventsFile.
// Under a daily budget its counter spends from the state file at dailyState.
func newProxyPlan(policy tenter.ProxyPolicy, eventsFile *os.File, dailyState string) *proxyPlan {
	events := tenter.NewEventWriter(eventsFile, time.Now)
	untrusted := policy.Untrusted
	enforce := untrusted.Mode == tenter.UntrustedModeEnforce
	var daily *tenter.DailyCounter
	if untrusted.Daily != nil {
		daily = tenter.NewDailyCounter(tenter.DailyBudget{
			State: dailyState, Key: untrusted.Daily.Key, Limit: *untrusted.Budgets.DailyBytes, Enforce: enforce,
		}, time.Now)
	}
	budgets := tenter.ProxyBudgets{
		Enforce:      enforce,
		HostBytes:    untrusted.Budgets.HostBytes,
		SessionBytes: untrusted.Budgets.SessionBytes,
		NewHosts:     untrusted.Budgets.NewHosts,
	}
	return &proxyPlan{policy: policy, events: events, budget: tenter.NewBudgetCounter(budgets, daily, events)}
}

// errNoProxyListener is the failure of a message from the child that carries no single descriptor.
var errNoProxyListener = errors.New("tenter: the confined child passed no proxy listener")

// passProxyListener listens on 127.0.0.1 at the port portText names, in the child's network namespace.
// It passes the listening socket to the parent over listenerDescriptor.
// It closes the child's copies of the socket and of listenerDescriptor, so the parent holds the only copy.
func passProxyListener(portText string) error {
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
	if err := unix.Bind(listener, &unix.SockaddrInet4{Port: int(port), Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		return fmt.Errorf("tenter: listen on the proxy's port 127.0.0.1:%d in the program's network namespace: %w", port, err)
	}
	if err := unix.Listen(listener, unix.SOMAXCONN); err != nil {
		return fmt.Errorf("tenter: listen on the proxy's port 127.0.0.1:%d in the program's network namespace: %w", port, err)
	}
	if err := unix.Sendmsg(listenerDescriptor, []byte{0}, unix.UnixRights(listener), nil, 0); err != nil {
		return fmt.Errorf("tenter: pass the proxy's listener to tenter's parent: %w", err)
	}
	return nil
}

// serveProxy receives the proxy's listener from the child on socket and closes socket.
// It serves the listener as plan's proxy, through network, in a goroutine of its own.
// It answers no server and no error when the child ended before it passed the listener; the child's report says why.
// A listener that stops accepting before the child exits is reported on standard error.
func serveProxy(socket *os.File, plan *proxyPlan, network tenter.ProxyNetwork) (*tenter.ProxyServer, error) {
	listener, err := receiveListener(socket)
	socket.Close()
	if err != nil || listener == nil {
		return nil, err
	}
	server := tenter.NewProxyServer(listener, tenter.ProxyConfig{
		Ports: plan.policy.Untrusted.Ports, Network: network, Events: plan.events, Budget: plan.budget, Clock: time.Now,
	})
	go func() {
		if err := server.Serve(); err != nil {
			fmt.Fprintln(os.Stderr, oneLine(fmt.Errorf("tenter: %w", err)))
		}
	}()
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

// stopProxy shuts server down when the proxy served, and gives plan's daily lease back.
// It then writes the end event with status, tenter's exit status.
// A lease it cannot give back stays counted as spent, and is reported on standard error.
func stopProxy(server *tenter.ProxyServer, plan *proxyPlan, status int) {
	if server != nil {
		server.Shutdown()
	}
	if err := plan.budget.ReturnLease(); err != nil {
		fmt.Fprintln(os.Stderr, oneLine(fmt.Errorf("tenter: give the unspent daily lease back: %w", err)))
	}
	// tenter exits with the program's status whether or not the event records it.
	_ = plan.events.End(status)
}

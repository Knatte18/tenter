// serve.go serves the tents that the camp daemon names, until the daemon closes its socket.

package proxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
)

// The exit codes of the proxy.
const (
	exitAsked  = 0
	exitFailed = 1
)

// servedTent is a tent that the proxy serves.
type servedTent struct {
	// end ends the serving of the tent, and listeners are then to be closed.
	end       context.CancelFunc
	listeners []net.Listener
}

// Run is the proxy of the camp at place, which reaches the world through outside.
// commit is the one that the program was built from, and empty when that is not known.
// socket leads to the camp's daemon. Run returns the exit code of the process once the daemon has closed it,
// and every tent is served no longer.
func Run(socket net.Conn, at program.Place, outside Outside, commit string) int {
	defer socket.Close()
	proxy := &campProxy{outside: outside, daemon: &daemon{socket: socket, waiting: map[int]loginWait{}},
		tents: map[string]servedTent{}}
	defer proxy.endOnPanic()
	lines := bufio.NewReader(socket)
	first, err := lines.ReadBytes('\n')
	if err != nil {
		// The daemon is gone.
		return exitFailed
	}
	if err := proxy.start(first, at); err != nil {
		proxy.daemon.answerFirst(commit, err)
		return exitFailed
	}
	proxy.daemon.answerFirst(commit, nil)
	failure := proxy.follow(lines)
	for name := range proxy.tents {
		proxy.forget(name)
	}
	proxy.serving.Wait()
	proxy.log.Stop()
	if failure != nil {
		proxy.daemon.report("the proxy ended, since it cannot read what the camp daemon says: " + failure.Error())
		return exitFailed
	}
	return exitAsked
}

// start reads the first message of the daemon, and makes ready to serve the tents of the camp at place.
func (proxy *campProxy) start(first []byte, at program.Place) error {
	var said struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(first, &said); err != nil {
		return fmt.Errorf("the first message of the camp daemon cannot be read: %w", err)
	}
	if said.Version != program.HelperVersion {
		return errors.New("the camp daemon is of another version of tenter than the program that helps it")
	}
	if err := program.ReadMessage(first, &program.FirstMessage{}); err != nil {
		return fmt.Errorf("the first message of the camp daemon cannot be read: %w", err)
	}
	var err error
	if proxy.authority, err = openAuthority(at.CampFolder); err != nil {
		return fmt.Errorf("the camp's own certificate cannot be used: %w", err)
	}
	proxy.log = netlog.NewWriter(program.RecordsFolder{Path: at.Records}, proxy.daemon.report, netlog.LongestFile)
	return nil
}

// follow does what the daemon asks in lines, and returns once the daemon has closed its socket.
// An error means that something in lines is no message.
func (proxy *campProxy) follow(lines *bufio.Reader) error {
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return nil
		}
		if err := proxy.take(line); err != nil {
			return err
		}
	}
}

// take does what one line of the daemon asks.
func (proxy *campProxy) take(line []byte) error {
	var said struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(line, &said); err != nil {
		return err
	}
	switch said.Message {
	case program.ServeKind:
		var message program.ProxyServeMessage
		if err := program.ReadMessage(line, &message); err != nil {
			return err
		}
		proxy.daemon.answerServe(message.Tent, proxy.serve(message))
	case program.ForgetKind:
		var message program.ForgetMessage
		if err := program.ReadMessage(line, &message); err != nil {
			return err
		}
		proxy.forget(string(message.Tent))
	case program.WaitedKind:
		var message program.WaitedMessage
		if err := program.ReadMessage(line, &message); err != nil {
			return err
		}
		proxy.daemon.takeAnswer(message)
	default:
		return errors.New("a message is of an unknown kind")
	}
	return nil
}

// serve listens for the tent that the message is about, and begins to serve it.
func (proxy *campProxy) serve(message program.ProxyServeMessage) error {
	name := string(message.Tent)
	proxy.forget(name)
	list, err := place.DecodeNetwork(message.Network)
	if err != nil {
		return err
	}
	folder := string(message.SocketFolder)
	if !filepath.IsAbs(folder) {
		return fmt.Errorf("the socket folder %q is not a full path", folder)
	}
	listeners, err := listenFor(list, folder)
	if err != nil {
		return err
	}
	ended, end := context.WithCancel(context.Background())
	proxy.tents[name] = servedTent{end: end, listeners: listeners}
	proxy.serving.Go(func() {
		defer proxy.endOnPanic()
		proxy.serveTent(ended, name, list, listeners)
	})
	return nil
}

// forget stops serving the tent called name, when it is served. It does not wait for the last requests.
func (proxy *campProxy) forget(name string) {
	tent, isServed := proxy.tents[name]
	if !isServed {
		return
	}
	delete(proxy.tents, name)
	tent.end()
	closeAll(tent.listeners)
}

// listenFor listens in folder on the sockets of the tent with the list given.
// The first is for ordinary requests.
// The others are for the entries that have a port in the tent, in the order of the list.
func listenFor(list place.List, folder string) ([]net.Listener, error) {
	names := []string{SocketName}
	for _, entry := range list.Entries {
		if entry.Trust == "" {
			names = append(names, EntrySocketName(entry))
		}
	}
	var listeners []net.Listener
	for _, name := range names {
		listener, err := program.ListenAt(filepath.Join(folder, name))
		if err != nil {
			closeAll(listeners)
			return nil, err
		}
		listeners = append(listeners, listener)
	}
	return listeners, nil
}

// closeAll closes the listeners.
func closeAll(listeners []net.Listener) {
	for _, listener := range listeners {
		listener.Close()
	}
}

// endOnPanic reports a panic of the goroutine that is about to return, and ends the process then.
// It must be deferred.
func (proxy *campProxy) endOnPanic() {
	if caught := recover(); caught != nil {
		proxy.daemon.report("the proxy ended, since tenter has a fault: " + program.DescribePanic(caught))
		os.Exit(exitFailed)
	}
}

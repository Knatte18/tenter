// Command example-door-server runs outside the tents, and answers the agents that ask through their sockets, as in
//
//	example-door-server /run/user/1000/example-door alice=/home/me/Code/webshop/alice
//
// It makes a folder with a socket for each agent named, and lets that agent ask about files in the folder given for it.
// It runs until it gets TERM or INT.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/examples/door"
)

// connectionsPerAgent is how many connections of one agent are served at once. Its next ones wait.
const connectionsPerAgent = 4

// agentName matches the names an agent can have. Each becomes the name of a folder.
var agentName = regexp.MustCompile(`^[a-z0-9-]+$`)

func main() {
	patience := flag.Duration("patience", 10*time.Second, "the time that a message, and then a command, may take")
	flag.Parse()
	if flag.NArg() < 2 {
		log.Fatal("usage: example-door-server [-patience 10s] <socket folder> <agent>=<its folder>...")
	}
	if err := serve(flag.Arg(0), flag.Args()[1:], *patience); err != nil {
		log.Fatal(err)
	}
}

// serve answers the agents, each given as its name, a = and its folder, until this process is asked to end.
func serve(top string, agents []string, patience time.Duration) error {
	ending, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	lock, err := lockFolder(top)
	if err != nil {
		return err
	}
	defer lock.Close()

	var working sync.WaitGroup
	defer working.Wait()
	for _, one := range agents {
		name, folder, hasFolder := strings.Cut(one, "=")
		if !hasFolder || !agentName.MatchString(name) {
			return fmt.Errorf("%q does not begin with the name of an agent and a =", one)
		}
		files, err := os.OpenRoot(folder)
		if err != nil {
			return err
		}
		listener, err := listen(filepath.Join(top, name))
		if err != nil {
			return err
		}
		defer listener.Close()
		// Each agent has its own few workers, so one that keeps them all busy holds up only itself.
		for range connectionsPerAgent {
			working.Go(func() { answerAll(listener, caller{name, files}, patience) })
		}
	}
	fmt.Println("ready")
	<-ending.Done()
	return nil
}

// lockFolder makes the folder when it is missing, and locks it for this process until the file returned is closed.
func lockFolder(path string) (*os.File, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	folder, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(folder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.Join(fmt.Errorf("lock %s, which another server may use: %w", path, err), folder.Close())
	}
	return folder, nil
}

// listen returns a listener at the socket in the folder, which is made when it is missing.
// The folder must be used by no other server.
func listen(folder string) (net.Listener, error) {
	// A tent holds the folder itself, so one that is there must stay for the tents that run to reach the new socket.
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	socket := filepath.Join(folder, door.SocketName)
	// A server that was killed leaves its socket behind.
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", socket)
}

// answerAll answers the connections of one agent, one at a time, until the listener is closed.
func answerAll(listener net.Listener, from caller, patience time.Duration) {
	for {
		connection, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// An error that passes, such as too many open files, must not end the door for the other agents.
			log.Printf("accept a connection of %s: %v", from.name, err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		answer(connection, from, patience)
	}
}

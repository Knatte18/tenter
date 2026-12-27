// turns.go has the commands in one git folder wait for each other, and stops waiting when nobody asks any longer.

package door

import (
	"context"
	"net"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// turns lets one command at a time work in each git folder. It is safe for use by several goroutines at once.
type turns struct {
	mutex sync.Mutex
	// byFolder holds a turn for each git folder that a command works in or waits for.
	byFolder map[string]*turn
}

// turn is what the commands in one git folder take one after the other.
type turn struct {
	// taken holds an element while a command works.
	taken chan struct{}
	// users is how many commands work or wait.
	users int
}

// take waits until no other command works in gitFolder, and returns a function that lets the next one do so.
func (all *turns) take(ctx context.Context, gitFolder string) (end func(), err error) {
	all.mutex.Lock()
	one := all.byFolder[gitFolder]
	if one == nil {
		one = &turn{taken: make(chan struct{}, 1)}
		all.byFolder[gitFolder] = one
	}
	one.users++
	all.mutex.Unlock()
	leave := func() {
		all.mutex.Lock()
		defer all.mutex.Unlock()
		if one.users--; one.users == 0 {
			delete(all.byFolder, gitFolder)
		}
	}
	select {
	case one.taken <- struct{}{}:
		return func() { <-one.taken; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

// whileAsked returns a context that is done with ended, and also when the one who asks on connection is gone.
// The whole request must have been read. stop ends the watching, and must be called.
func whileAsked(ended context.Context, connection net.Conn) (asked context.Context, stop func()) {
	asked, cancel := context.WithCancel(ended)
	raw, err := connection.(syscall.Conn).SyscallConn()
	if err != nil {
		// The connection is closed already.
		cancel()
		return asked, cancel
	}
	_ = connection.SetReadDeadline(time.Time{})
	var watching sync.WaitGroup
	watching.Go(func() {
		// This returns without an error only when isGone has reported true.
		if raw.Read(isGone) == nil {
			cancel()
		}
	})
	return asked, func() {
		_ = connection.SetReadDeadline(time.Now())
		watching.Wait()
		cancel()
	}
}

// isGone reports whether the other end of the socket with the number given is closed for both reading and writing.
func isGone(socket uintptr) bool {
	polled := []unix.PollFd{{Fd: int32(socket)}}
	count, err := unix.Poll(polled, 0)
	return err == nil && count > 0 && polled[0].Revents&(unix.POLLHUP|unix.POLLERR) != 0
}

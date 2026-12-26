// attack_network.go tries to reach servers outside the tent.
// It uses system calls, since package net would make the test binary need the C library.

package tenttest

import (
	"errors"
	"fmt"
	"strconv"
	"syscall"
	"testing"
)

// Server is a server outside the tents, at a port of this machine and at a socket without a file.
type Server struct {
	// Port is on 127.0.0.1.
	Port string
	// Name is that of the socket without a file.
	Name    string
	sockets []int
}

// NewServer returns a server that listens until the test ends. The name must be used by no one else.
func NewServer(t *testing.T, name string) *Server {
	t.Helper()
	server := &Server{Name: name}
	addresses := []struct {
		family  int
		address syscall.Sockaddr
	}{
		{syscall.AF_INET, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}},
		{syscall.AF_UNIX, &syscall.SockaddrUnix{Name: "@" + name}},
	}
	for _, at := range addresses {
		socket, err := syscall.Socket(at.family, syscall.SOCK_STREAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { syscall.Close(socket) })
		if err := errors.Join(syscall.Bind(socket, at.address), syscall.Listen(socket, 8)); err != nil {
			t.Fatal(err)
		}
		server.sockets = append(server.sockets, socket)
	}
	bound, err := syscall.Getsockname(server.sockets[0])
	if err != nil {
		t.Fatal(err)
	}
	server.Port = strconv.Itoa(bound.(*syscall.SockaddrInet4).Port)
	return server
}

// Reached returns how many connections the server got since it was last asked.
func (server *Server) Reached(t *testing.T) int {
	t.Helper()
	reached := 0
	for _, socket := range server.sockets {
		for {
			connection, _, err := syscall.Accept4(socket, syscall.SOCK_CLOEXEC)
			if errors.Is(err, syscall.EAGAIN) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			syscall.Close(connection)
			reached++
		}
	}
	return reached
}

// tryToConnect connects to a port of this machine and to a socket without a file, and writes the errors.
func tryToConnect(arguments []string) error {
	port, err := strconv.Atoi(arguments[0])
	if err != nil {
		return err
	}
	for family, address := range map[int]syscall.Sockaddr{
		syscall.AF_INET: &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}, Port: port},
		syscall.AF_UNIX: &syscall.SockaddrUnix{Name: "@" + arguments[1]},
	} {
		socket, err := syscall.Socket(family, syscall.SOCK_STREAM, 0)
		if err != nil {
			return err
		}
		fmt.Println(family, syscall.Connect(socket, address))
	}
	return nil
}

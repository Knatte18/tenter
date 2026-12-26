// attack_network.go tries to reach servers outside the tent: past the proxy, and as ordinary programs do.

package tenttest

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Server is a server outside the tents, at a port of this machine and at a socket without a file.
// It takes connections, and single messages such as those that look a name up.
type Server struct {
	// Port is on 127.0.0.1, both for connections and for single messages.
	Port string
	// Name is that of the socket without a file.
	Name    string
	sockets []int
	// messages is the socket for single messages.
	messages int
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
	server.messages, err = syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(server.messages) })
	if err := syscall.Bind(server.messages, bound); err != nil {
		t.Fatal(err)
	}
	return server
}

// Reached returns how many connections and messages the server got since it was last asked.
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
	for {
		_, _, err := syscall.Recvfrom(server.messages, make([]byte, 1), 0)
		if errors.Is(err, syscall.EAGAIN) {
			return reached
		} else if err != nil {
			t.Fatal(err)
		}
		reached++
	}
}

// tryToConnect connects to a port of this machine and to a socket without a file, and writes the errors.
// It also asks the port for a name, as a program that looks names up asks its name server.
func tryToConnect(arguments []string) error {
	port, err := strconv.Atoi(arguments[0])
	if err != nil {
		return err
	}
	server := &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}, Port: port}
	for _, one := range []struct {
		family, kind int
		address      syscall.Sockaddr
	}{
		{syscall.AF_INET, syscall.SOCK_STREAM, server},
		{syscall.AF_UNIX, syscall.SOCK_STREAM, &syscall.SockaddrUnix{Name: "@" + arguments[1]}},
		{syscall.AF_INET, syscall.SOCK_DGRAM, server},
	} {
		socket, err := syscall.Socket(one.family, one.kind, 0)
		if err != nil {
			return err
		}
		err = syscall.Connect(socket, one.address)
		if err == nil && one.kind == syscall.SOCK_DGRAM {
			_, err = syscall.Write(socket, []byte("a question"))
		}
		fmt.Println(one.family, one.kind, err)
	}
	return nil
}

// fetch gets each of addresses as an ordinary program does, by way of the proxy that its variables name.
// It writes one line for each, with the code and the text of the answer, or with the error.
func fetch(addresses []string) error {
	client := http.Client{Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		// The servers of a test have certificates that nobody vouches for.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	for _, address := range addresses {
		answer, err := client.Get(address)
		if err := writeAnswer(answer, err); err != nil {
			return err
		}
	}
	return nil
}

// post sends the text in the last of arguments to the address in the second, with the first as the Authorization header.
// It writes the answer as fetch does.
func post(arguments []string) error {
	request, err := http.NewRequest(http.MethodPost, arguments[1], strings.NewReader(arguments[2]))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", arguments[0])
	return writeAnswer(http.DefaultClient.Do(request))
}

// writeAnswer writes one line with the code and the text of an answer, or with the error of a request that got none.
func writeAnswer(answer *http.Response, err error) error {
	if err != nil {
		fmt.Printf("%q\n", err)
		return nil
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		return err
	}
	fmt.Printf("%d %q\n", answer.StatusCode, strings.TrimSpace(string(text)))
	return nil
}

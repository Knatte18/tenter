// attack_network.go tries to reach servers outside the tent: past the proxy, and as ordinary programs do.

package tenttest

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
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
		reached += acceptAll(t, socket)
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

// findLeastRefusedPadding writes how many bytes in a header of its own make a request get the code 431.
// It asks for the address in the last of arguments, with the first as the Authorization header.
// Any other code than 200 and 431 is an error, and so is an address that takes 10000 bytes.
func findLeastRefusedPadding(arguments []string) error {
	// The servers of a test have certificates that nobody vouches for.
	client := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
	isRefused := func(padding int) (bool, error) {
		request, err := http.NewRequest(http.MethodGet, arguments[1], nil)
		if err != nil {
			return false, err
		}
		request.Header.Set("Authorization", arguments[0])
		request.Header.Set("X-Pad", strings.Repeat("a", padding))
		answer, err := client.Do(request)
		if err != nil {
			return false, err
		}
		answer.Body.Close()
		if answer.StatusCode != http.StatusOK && answer.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
			return false, fmt.Errorf("a padding of %d gave the code %d", padding, answer.StatusCode)
		}
		return answer.StatusCode != http.StatusOK, nil
	}
	const most = 10000
	taken, refused := 0, most
	for _, end := range []struct {
		padding int
		want    bool
	}{{taken, false}, {refused, true}} {
		if got, err := isRefused(end.padding); err != nil {
			return err
		} else if got != end.want {
			return fmt.Errorf("a padding of %d is refused: %v", end.padding, got)
		}
	}
	for refused-taken > 1 {
		middle := (taken + refused) / 2
		got, err := isRefused(middle)
		if err != nil {
			return err
		}
		if got {
			refused = middle
		} else {
			taken = middle
		}
	}
	fmt.Println(refused)
	return nil
}

// showIssuer writes who has signed the certificate that the server at each of addresses shows, one line for each.
func showIssuer(addresses []string) error {
	client := http.Client{Transport: &http.Transport{
		Proxy:           http.ProxyFromEnvironment,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	for _, address := range addresses {
		answer, err := client.Get(address)
		if err != nil {
			return err
		}
		answer.Body.Close()
		fmt.Println(answer.TLS.PeerCertificates[0].Issuer)
	}
	return nil
}

// The connections that holdConnections opens. Together they are as many as a tent can have.
const (
	// UnreadAnswers is how many of them ask for the page, and read almost nothing of the answer.
	UnreadAnswers  = 200
	cutOffRequests = 56
)

// holdConnections takes every connection that the proxy gives a tent, and asks for the page in arguments with them.
// It writes "held" when it has them, with the code for one connection more.
// It then writes what came of the requests that it never finished, and the codes for headers of 60 and 80 KiB.
// It keeps the unread answers until its input ends.
func holdConnections(arguments []string) error {
	proxy, err := url.Parse(os.Getenv("HTTP_PROXY"))
	if err != nil {
		return err
	}
	request := "GET " + arguments[0] + " HTTP/1.1\r\nHost: a.test\r\n"
	open := func(text string) (net.Conn, error) {
		connection, err := net.Dial("tcp", proxy.Host)
		if err == nil {
			_, err = io.WriteString(connection, text)
		}
		return connection, err
	}
	var held, cutOff []net.Conn
	// Each connection gets an answer before the next is opened, since the proxy need not take them in order.
	for range UnreadAnswers {
		connection, err := open(request + "\r\n")
		if err == nil {
			_, err = io.ReadFull(connection, make([]byte, 1))
		}
		if err != nil {
			return err
		}
		held = append(held, connection)
	}
	for range cutOffRequests {
		connection, err := open("GET http://closed.test/ HTTP/1.1\r\nHost: closed.test\r\n\r\n")
		if err != nil {
			return err
		}
		answer, err := http.ReadResponse(bufio.NewReader(connection), nil)
		if err == nil {
			_, err = io.Copy(io.Discard, answer.Body)
		}
		if err == nil {
			_, err = io.WriteString(connection, request+"X-Cut: ")
		}
		if err != nil {
			return err
		}
		cutOff = append(cutOff, connection)
	}
	codeOf := func(text string) (int, error) {
		connection, err := open(text)
		if err != nil {
			return 0, err
		}
		defer connection.Close()
		answer, err := http.ReadResponse(bufio.NewReader(connection), nil)
		if err != nil {
			return 0, err
		}
		return answer.StatusCode, nil
	}
	code, err := codeOf(request + "\r\n")
	if err != nil {
		return err
	}
	fmt.Println("held", code)
	for _, connection := range cutOff {
		if answer, err := io.ReadAll(connection); err != nil || len(answer) > 0 {
			return fmt.Errorf("a request that was cut off got %q, %v", answer, err)
		}
		connection.Close()
	}
	fmt.Println("the cut-off requests are closed")
	for _, size := range []int{60 << 10, 80 << 10} {
		code, err := codeOf(request + "X-Long: " + strings.Repeat("a", size) + "\r\n\r\n")
		if err != nil {
			return err
		}
		fmt.Println(size, code)
	}
	_, err = io.Copy(io.Discard, os.Stdin)
	for _, connection := range held {
		connection.Close()
	}
	return err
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

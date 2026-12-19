//go:build linux

// escape_network_linux_test.go drives the known ways out of the program's network namespace, through tenter run.
// It covers UDP, DNS, raw and packet sockets and a host unix socket the grants do not let the program connect to.
// Through the proxy it covers refused addresses and ports and an upload past the session budget.
// It also covers a trusted route's refused path and its unreadable credential file, and the start's label in its events.

package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

// The probes the test binary runs as the confined program to leave the network namespace.
const (
	// networkProbe tries UDP over IPv4 and IPv6, a DNS lookup, and raw, packet and ping sockets, one line each.
	networkProbe = "probe-network"
	// proxyStatusProbe sends each request line after its first argument, the proxy's address, to the proxy.
	// It prints the status line each answers.
	proxyStatusProbe = "probe-proxy-status"
	// uploadProbe opens a tunnel through the proxy at its first argument to its second and sends as many bytes as its third.
	// It prints the tunnel's status line, whether the tunnel closed, and the status line of a second CONNECT.
	uploadProbe = "probe-upload"
)

func init() {
	probes[networkProbe] = tryLeavingTheNamespace
	probes[proxyStatusProbe] = printProxyStatuses
	probes[uploadProbe] = uploadThroughTunnel
}

// closedNetwork is what networkProbe prints in a network namespace that holds no way out.
const closedNetwork = "udp4 ENETUNREACH\nudp6 ENETUNREACH\ndns failed\nraw EPERM\npacket EPERM\nping EACCES\n"

// refusedStatus is the status line the proxy answers a refused request with.
const refusedStatus = "HTTP/1.1 403 Forbidden"

// trustedRouteProxy is the part of a proxy section, beside its port and events, that serves the trusted route api.
// It opens no tunnel, and the route allows GET /allowed alone.
// Its credential file is token in the directory fixtureToken stands for.
const trustedRouteProxy = "    untrusted:\n      mode: log\n" +
	"    trusted:\n      api:\n        upstream: api.example.com\n" +
	"        credential: {header: Authorization, file: " + fixtureToken + "/token}\n" +
	"        allow: [\"GET /allowed\"]\n"

func TestConfinedProgramLeavesItsNetworkNamespaceByNoOtherWay(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A unix socket's path holds at most 107 bytes, more than a test's own temp directory leaves room for.
	socketDir, err := os.MkdirTemp("", "tenter")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(socketDir) })
	socket := listenUnixSocket(t, filepath.Join(socketDir, "host.sock"))
	tests := []struct {
		name     string
		localTCP string
		// grants are the grant lines beside the probe's own.
		grants  string
		command []string
		want    string
	}{
		{"UDPDNSAndRawSocketsFindNoWayOutUnderDeny", tenter.LocalTCPDeny, "",
			[]string{self, networkProbe}, closedNetwork},
		{"UDPDNSAndRawSocketsFindNoWayOutUnderAllow", tenter.LocalTCPAllow, "",
			[]string{self, networkProbe}, closedNetwork},
		{"HostUnixSocketUnderAWriteGrantWithoutConnectIsRefused", tenter.LocalTCPDeny,
			pathGrant("sockets", socketDir, "read, write"),
			[]string{self, connectClientArg, socket}, "refused\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+tt.grants+
				policySections(tt.localTCP, "PATH", "GOCOVERDIR"))
			args := append([]string{"run", "--"}, tt.command...)
			if got, want := runTenterChild(t, withConfigDir(os.Environ(), config), args...), (tenterResult{stdout: tt.want}); got != want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, want)
			}
		})
	}
}

// tryLeavingTheNamespace sends UDP over IPv4 and IPv6 to documentation addresses and looks up a public name.
// It then opens raw, packet and ping sockets.
// It prints one line each with done or the errno's name, or with failed or resolved for the lookup.
func tryLeavingTheNamespace([]string) int {
	fmt.Println("udp4", outcome(sendDatagram(unix.AF_INET, &unix.SockaddrInet4{Port: 53, Addr: [4]byte{192, 0, 2, 1}})))
	ipv6 := &unix.SockaddrInet6{Port: 53, Addr: [16]byte{0x20, 0x01, 0x0d, 0xb8, 15: 1}}
	fmt.Println("udp6", outcome(sendDatagram(unix.AF_INET6, ipv6)))
	ctx, cancel := context.WithTimeout(context.Background(), confinedDeadline)
	defer cancel()
	resolver := net.Resolver{PreferGo: true}
	if _, err := resolver.LookupHost(ctx, "example.com"); err != nil {
		fmt.Println("dns failed")
	} else {
		fmt.Println("dns resolved")
	}
	fmt.Println("raw", outcome(openSocket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_ICMP)))
	// The protocol of a packet socket is in network byte order.
	fmt.Println("packet", outcome(openSocket(unix.AF_PACKET, unix.SOCK_RAW, int(htons(unix.ETH_P_ALL)))))
	fmt.Println("ping", outcome(openSocket(unix.AF_INET, unix.SOCK_DGRAM, unix.IPPROTO_ICMP)))
	return 0
}

// sendDatagram sends one byte over UDP of the address family to address.
func sendDatagram(family int, address unix.Sockaddr) error {
	socket, err := unix.Socket(family, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(socket)
	return unix.Sendto(socket, []byte{0}, 0, address)
}

// openSocket opens a socket of the family, type and protocol, and closes it.
func openSocket(family, socketType, protocol int) error {
	socket, err := unix.Socket(family, socketType|unix.SOCK_CLOEXEC, protocol)
	if err != nil {
		return err
	}
	return unix.Close(socket)
}

// htons answers value in network byte order on a little-endian machine, the order amd64 and arm64 run in.
func htons(value uint16) uint16 {
	return value<<8 | value>>8
}

func TestProxyKeepsTheProgramToWhatItsPolicyAllows(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proxyAddress := "127.0.0.1:" + strconv.Itoa(proxyPort)
	upstream := serveFakeUpstream(t)
	tests := []struct {
		name string
		// proxy are the lines of the proxy section beside its port and events.
		proxy string
		// credential, when set, is the content of the file token in the fixture, which no grant covers.
		credential string
		// fakeUpstream makes the proxy reach the fake upstream for every address instead of the machine's network.
		fakeUpstream bool
		// label, when set, is the start's --label, which every event carries; without it no event has a label.
		label string
		// command is the probe's command line, with fixtureToken standing for the fixture directory.
		command    []string
		want       string
		wantEvents []string
	}{
		{
			name:  "RefusedAddressesAndPortsAreNeverDialled",
			proxy: "    untrusted:\n      ports: [443]\n      mode: log\n",
			command: []string{self, proxyStatusProbe, proxyAddress,
				"CONNECT 127.0.0.1:443 HTTP/1.1", "CONNECT [::1]:443 HTTP/1.1", "CONNECT localhost:443 HTTP/1.1",
				"CONNECT 10.0.0.1:443 HTTP/1.1", "CONNECT 169.254.169.254:443 HTTP/1.1",
				"CONNECT [fd00::1]:443 HTTP/1.1", "CONNECT 192.0.2.1:22 HTTP/1.1", "GET http://192.0.2.1/ HTTP/1.1"},
			want: strings.Repeat(refusedStatus+"\n", 8),
			wantEvents: []string{"start", "refused", "refused", "refused", "refused", "refused", "refused", "refused",
				"refused", "end"},
		},
		{
			name:       "TrustedRouteRefusesAPathItsPatternsKeepOutUnderTheStartsLabel",
			proxy:      trustedRouteProxy,
			credential: "caller-secret\n",
			label:      "hub/run-7",
			command:    []string{self, proxyStatusProbe, proxyAddress, "GET /api/refused HTTP/1.1"},
			want:       refusedStatus + "\n",
			wantEvents: []string{"start", "refused", "end"},
		},
		{
			name:       "TrustedRoutesCredentialFileIsUnreadable",
			proxy:      trustedRouteProxy,
			credential: "caller-secret\n",
			command:    []string{self, fileOperationProbe, openOperation, fixtureToken + "/token"},
			want:       "EACCES\n",
			wantEvents: []string{"start", "end"},
		},
		{
			name: "UploadPastTheSessionBudgetClosesItsTunnelAndRefusesTheNext",
			proxy: "    untrusted:\n      ports: [443]\n      mode: enforce\n" +
				"      budgets: {session_bytes: 1024}\n",
			fakeUpstream: true,
			command:      []string{self, uploadProbe, proxyAddress, "example.test:443", "4096"},
			want:         "HTTP/1.1 200 Connection established\ntunnel closed\n" + refusedStatus + "\n",
			wantEvents:   []string{"start", "connect", "budget", "close", "end"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fixture := t.TempDir()
			if tt.credential != "" {
				writeTestFile(t, fixture, "token", tt.credential, 0o600)
			}
			events := filepath.Join(fixture, "events.jsonl")
			config := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+
				"env:\n  keep: [PATH, GOCOVERDIR]\n"+
				"network:\n  access: proxy\n  local_tcp: "+tenter.LocalTCPDeny+"\n"+
				"  proxy:\n    port: "+strconv.Itoa(proxyPort)+"\n    events: "+events+"\n"+
				strings.ReplaceAll(tt.proxy, fixtureToken, fixture))
			args := []string{"run"}
			if tt.label != "" {
				args = append(args, "--label", tt.label)
			}
			args = append(args, "--")
			for _, arg := range tt.command {
				args = append(args, strings.ReplaceAll(arg, fixtureToken, fixture))
			}
			env := withConfigDir(os.Environ(), config)
			if tt.fakeUpstream {
				env = append(env, upstreamEnv+"="+upstream)
			}
			if got, want := runTenterChild(t, env, args...), (tenterResult{stdout: tt.want}); got != want {
				t.Errorf("tenter %q left %+v; want %+v", args, got, want)
			}
			if diff := cmp.Diff(tt.wantEvents, eventNames(t, events)); diff != "" {
				t.Errorf("the events file's events mismatch (-want +got):\n%s", diff)
			}
			wantLabel := tt.label
			if wantLabel == "" {
				wantLabel = noLabel
			}
			if diff := cmp.Diff(slices.Repeat([]string{wantLabel}, len(tt.wantEvents)), eventLabels(t, events)); diff != "" {
				t.Errorf("the events file's labels mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// noLabel stands for an event that has no `label` field.
const noLabel = "(no label)"

// eventLabels answers the `label` of each event in the events file at path, in file order, or noLabel for one without.
func eventLabels(t *testing.T, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		var event struct {
			Label *string `json:"label"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("the events file holds the line %q, which is no event: %v", line, err)
		}
		label := noLabel
		if event.Label != nil {
			label = *event.Label
		}
		labels = append(labels, label)
	}
	return labels
}

// printProxyStatuses sends each request line of args[1:] to the proxy at args[0], each on a connection of its own.
// It prints the status line each answers.
func printProxyStatuses(args []string) int {
	for _, requestLine := range args[1:] {
		status, err := proxyStatus(args[0], requestLine)
		if err != nil {
			fmt.Println(err)
			return 1
		}
		fmt.Println(status)
	}
	return 0
}

// proxyStatus sends requestLine with an empty head to the proxy at proxyAddress, and answers the status line it answers.
func proxyStatus(proxyAddress, requestLine string) (string, error) {
	connection, err := net.DialTimeout("tcp", proxyAddress, confinedDeadline)
	if err != nil {
		return "", err
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintf(connection, "%s\r\nHost: probe\r\n\r\n", requestLine); err != nil {
		return "", err
	}
	status, err := bufio.NewReader(connection).ReadString('\n')
	return strings.TrimSuffix(status, "\r\n"), err
}

// uploadThroughTunnel asks the proxy at args[0] for a CONNECT to args[1] and writes args[2] bytes into the tunnel.
// It prints the status line, and then tunnel closed once the tunnel ends without a reply.
// It then prints the status line the proxy answers a second CONNECT to args[1] with.
func uploadThroughTunnel(args []string) int {
	size, err := strconv.Atoi(args[2])
	if err != nil {
		fmt.Println(err)
		return 1
	}
	connection, err := net.DialTimeout("tcp", args[0], confinedDeadline)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(confinedDeadline)); err != nil {
		fmt.Println(err)
		return 1
	}
	if _, err := fmt.Fprintf(connection, "CONNECT %[1]s HTTP/1.1\r\nHost: %[1]s\r\n\r\n", args[1]); err != nil {
		fmt.Println(err)
		return 1
	}
	reader := bufio.NewReader(connection)
	status, err := reader.ReadString('\n')
	for line := status; err == nil && line != "\r\n"; {
		line, err = reader.ReadString('\n')
	}
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println(strings.TrimSuffix(status, "\r\n"))
	// A write past the budget may fail once the proxy has closed the tunnel; the read below tells what happened.
	_, _ = connection.Write([]byte(strings.Repeat("x", size)))
	if reply, _ := io.ReadAll(reader); len(reply) == 0 {
		fmt.Println("tunnel closed")
	} else {
		fmt.Printf("upstream replied %q\n", reply)
	}
	second, err := proxyStatus(args[0], "CONNECT "+args[1]+" HTTP/1.1")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println(second)
	return 0
}

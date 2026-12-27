// network.go gives the camps of a project a network of the test's own, where names lead to servers that the test runs.
// Only the lookup, the connecting and the trusted certificates are replaced, and the proxy judges as it always does.
// A project can ask for the real network instead.

package tenttest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/carry"
	"github.com/Knatte18/tenter/internal/proxy"
)

// namesFile is the file in the folder Machine that holds the names of the test's network.
const namesFile = "names.json"

// rootFile is the file in the folder Machine that holds the certificate of a server for a host.
const rootFile = "root.pem"

// realNetworkFile is the file in the folder Machine that is there when the project's camps use the real network.
const realNetworkFile = "real-network"

// UseRealNetwork gives the camps that the project starts from now on the internet.
// It takes the place of the test's own network.
func (project *Project) UseRealNetwork(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project.Machine, realNetworkFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// destination is where a name leads in the test's network.
type destination struct {
	// Number is what the name is looked up as.
	Number netip.Addr
	// Server is the address that a connection to Number goes to instead. It is empty when nothing is replaced.
	Server string
}

// Route makes host lead to number in the project's camps, and a connection to number go to server.
// server is an address of this machine with a port. When it is empty, the connection goes to number itself.
func (project *Project) Route(t *testing.T, host, number, server string) {
	t.Helper()
	names, err := readNames(project.Machine)
	if err != nil {
		t.Fatal(err)
	}
	names[host] = destination{Number: netip.MustParseAddr(number), Server: server}
	content, err := json.Marshal(names)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project.Machine, namesFile), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// readNames returns the names of the network whose folder Machine is given.
func readNames(machine string) (map[string]destination, error) {
	names := map[string]destination{}
	content, err := os.ReadFile(filepath.Join(machine, namesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return names, nil
	} else if err != nil {
		return nil, err
	}
	return names, json.Unmarshal(content, &names)
}

// ServeAs runs handler as an encrypting server for host until the test ends, and makes host lead there.
// number is what host is looked up as. A camp's program trusts the server when it is started after this.
func (project *Project) ServeAs(t *testing.T, host, number string, handler http.Handler) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	about := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true}
	certificate, err := x509.CreateCertificate(rand.Reader, about, about, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{certificate}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	content := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate})
	if err := os.WriteFile(filepath.Join(project.Machine, rootFile), content, 0o600); err != nil {
		t.Fatal(err)
	}
	project.Route(t, host, number, server.Listener.Addr().String())
}

// testRoots returns the certificate of every httptest server that encrypts, and that of the last server for a host.
// The first holds for example.com and the names right below it.
func testRoots(machine string) *x509.CertPool {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	// Without the file, the test has no server for a host of its own.
	if content, err := os.ReadFile(filepath.Join(machine, rootFile)); err == nil {
		roots.AppendCertsFromPEM(content)
	}
	return roots
}

// outside returns the test's network for the program of a camp, when arguments are those that such a program has.
// It returns the real one for a project that uses it.
func outside(arguments []string) proxy.Outside {
	real := proxy.Real()
	machine, isKnown := machineOf(arguments)
	if !isKnown {
		return real
	}
	if _, err := os.Stat(filepath.Join(machine, realNetworkFile)); err == nil {
		return real
	}
	return proxy.Outside{
		LookUp: func(_ context.Context, host string) ([]netip.Addr, error) {
			names, err := readNames(machine)
			if err != nil {
				return nil, err
			}
			found, isKnown := names[host]
			if !isKnown {
				return nil, fmt.Errorf("the test has no name %s", host)
			}
			return []netip.Addr{found.Number}, nil
		},
		Roots:    testRoots(machine),
		Networks: real.Networks,
		Connect: func(ctx context.Context, to netip.AddrPort) (carry.Connection, error) {
			names, err := readNames(machine)
			if err != nil {
				return nil, err
			}
			for _, one := range names {
				if one.Number == to.Addr() && one.Server != "" {
					connection, err := net.Dial("tcp", one.Server)
					if err != nil {
						return nil, err
					}
					return connection.(*net.TCPConn), nil
				}
			}
			return real.Connect(ctx, to)
		},
	}
}

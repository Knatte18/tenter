// network.go gives the camps of a project a network of the test's own, where names lead to servers that the test runs.
// Only the lookup and the connecting are replaced, and the proxy judges as it always does.

package tenttest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/tenter/internal/carry"
	"github.com/Knatte18/tenter/internal/proxy"
)

// namesFile is the file in the folder Machine that holds the names of the test's network.
const namesFile = "names.json"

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

// outside returns the test's network for the program of a camp, when arguments are those that such a program has.
func outside(arguments []string) proxy.Outside {
	real := proxy.Real()
	if len(arguments) < 3 {
		return real
	}
	// The folder of a camp lies in Machine, in run/tenter.
	machine := filepath.Dir(filepath.Dir(filepath.Dir(arguments[2])))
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

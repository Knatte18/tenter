// route_benchmark_test.go measures sequential requests through a trusted route to a local TLS upstream.

package proxy_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/Knatte18/tenter/internal/proxy"
)

// BenchmarkTrustedRouteSequentialRequests times one request through a trusted route, from connect to close.
// Each request follows the answer to the one before, as one program's calls do.
// The upstream offers HTTP/2 through ALPN.
// The dials/op metric is the share of requests for which the proxy opened a new upstream connection.
func BenchmarkTrustedRouteSequentialRequests(b *testing.B) {
	upstream := startEchoUpstream(b, true)
	address, _, _ := serveRoutes(b, proxy.NewEventWriter(io.Discard, fakeClock, ""), nil, upstream)
	const request = "GET /api/repos/Knatte18 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"

	for b.Loop() {
		if status := statusOf(b, exchange(b, address, request)); status != http.StatusOK {
			b.Fatalf("the proxy answered %d; want %d", status, http.StatusOK)
		}
	}

	b.ReportMetric(float64(len(upstream.dialedConnections()))/float64(b.N), "dials/op")
}

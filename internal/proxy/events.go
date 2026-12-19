// events.go writes the proxy's events: one JSON object per line, each in one write, under one random id per start.

package proxy

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// errEventsLost is the failure of every write after one that failed.
var errEventsLost = errors.New("tenter: an earlier event could not be written, so no later one is")

// EventWriter writes one start's events.
// Each event is one JSON object on one line, written in one write.
// It holds `time` in RFC 3339 and UTC, `start`, the start's random id, `event`, the event's name, and its own fields.
// It also holds `label`, the label the caller set for the start, where the start has one.
// Once a write fails, every later write fails without writing, Failure answers the failed write's error,
// and the channel Lost answers closes.
// It is safe for concurrent use.
type EventWriter struct {
	out   io.Writer
	start string
	// label is the start's label, or empty for a start without one.
	label string
	clock func() time.Time
	// lost closes once a write fails.
	lost chan struct{}
	// mu guards failure and keeps the events in the order of their times.
	mu      sync.Mutex
	failure error
}

// NewEventWriter answers a writer of events to out, stamped with clock's time and a new random id for the start.
// Each event carries label as its `label`, and an empty label leaves the field out.
func NewEventWriter(out io.Writer, clock func() time.Time, label string) *EventWriter {
	return &EventWriter{out: out, start: rand.Text(), label: label, clock: clock, lost: make(chan struct{})}
}

// Failure answers the error of the write that failed, after which the writer writes nothing, or nil while none has.
func (writer *EventWriter) Failure() error {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.failure
}

// Lost answers a channel that closes once a write fails.
func (writer *EventWriter) Lost() <-chan struct{} {
	return writer.lost
}

// Start writes the `start` event, with the policy's network access, its budget mode and the ports a CONNECT may name.
func (writer *EventWriter) Start(access, mode string, ports []int) error {
	return writer.write("start", map[string]any{"access": access, "mode": mode, "ports": append([]int{}, ports...)})
}

// Budget writes the `budget` event of the connection numbered connection, whose amount passes the budget named budget.
// The event carries the budget's limit, the amount it would reach and whether the proxy enforced it.
// It carries host for a budget per host, and an empty host leaves the field out.
func (writer *EventWriter) Budget(connection uint64, host, budget string, limit, amount int64, enforced bool) error {
	fields := map[string]any{"conn": connection, "budget": budget, "limit": limit, "amount": amount, "enforced": enforced}
	if host != "" {
		fields["host"] = host
	}
	return writer.write("budget", fields)
}

// Connect writes the `connect` event of the connection numbered connection, a tunnel to host and port.
// The tunnel reaches the vetted address, on the untrusted route.
// wouldRefuse adds `would_refuse: true` for a host the host list does not match under log; false leaves the field out.
func (writer *EventWriter) Connect(connection uint64, host string, port int, address string, wouldRefuse bool) error {
	fields := map[string]any{"conn": connection, "host": host, "port": port, "address": address, "route": "untrusted"}
	if wouldRefuse {
		fields["would_refuse"] = true
	}
	return writer.write("connect", fields)
}

// Close writes the `close` event of the connection numbered connection.
// The event carries the bytes the program sent and received, and the tunnel's duration.
func (writer *EventWriter) Close(connection uint64, bytesOut, bytesIn int64, duration time.Duration) error {
	return writer.write("close", map[string]any{
		"conn": connection, "bytes_out": bytesOut, "bytes_in": bytesIn, "duration_ms": duration.Milliseconds(),
	})
}

// Request writes the `request` event of the connection numbered connection, a request forwarded on the route route.
// The event carries the request's method, the path it was forwarded to and the upstream's status.
// It also carries the bytes the program sent and received, and the request's duration.
func (writer *EventWriter) Request(connection uint64, route, method, path string, status int, bytesOut, bytesIn int64,
	duration time.Duration,
) error {
	return writer.write("request", map[string]any{
		"conn": connection, "route": route, "method": method, "path": path, "status": status,
		"bytes_out": bytesOut, "bytes_in": bytesIn, "duration_ms": duration.Milliseconds(),
	})
}

// Refused writes the `refused` event of the connection numbered connection, whose request named target.
// The event carries the reason the proxy refused the request.
func (writer *EventWriter) Refused(connection uint64, target, reason string) error {
	return writer.write("refused", map[string]any{"conn": connection, "target": target, "reason": reason})
}

// End writes the `end` event, with the exit status tenter exits with.
func (writer *EventWriter) End(status int) error {
	return writer.write("end", map[string]any{"status": status})
}

// write writes the event named event with fields as one line.
func (writer *EventWriter) write(event string, fields map[string]any) error {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.failure != nil {
		return errEventsLost
	}
	fields["time"] = writer.clock().UTC().Format(time.RFC3339Nano)
	fields["start"] = writer.start
	if writer.label != "" {
		fields["label"] = writer.label
	}
	fields["event"] = event
	line, err := json.Marshal(fields)
	if err != nil {
		panic(fmt.Sprintf("tenter: encode the %s event, whose fields are all plain values: %v", event, err))
	}
	if _, err := writer.out.Write(append(line, '\n')); err != nil {
		writer.failure = fmt.Errorf("tenter: write the %s event: %w", event, err)
		close(writer.lost)
		return writer.failure
	}
	return nil
}

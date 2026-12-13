// events.go holds `tenter events`, which reads a proxy events file and prints its events.
// It filters them by kind, host and time, or prints one row per host summing what the program moved to it.

package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"
)

// eventsVerb is the verb that prints a proxy events file readably.
const eventsVerb = "events"

// eventKind is a kind of event the proxy writes, with its own fields in the order a printed line shows them.
type eventKind struct {
	name   string
	fields []string
}

// eventKinds are the kinds of event the proxy writes, in the order the events format lists them.
var eventKinds = []eventKind{
	{"start", []string{"access", "mode", "ports"}},
	{"connect", []string{"conn", "host", "port", "address", "route", "would_refuse"}},
	{"close", []string{"conn", "bytes_out", "bytes_in", "duration_ms"}},
	{"request", []string{"conn", "route", "method", "path", "status", "bytes_out", "bytes_in", "duration_ms"}},
	{"budget", []string{"conn", "budget", "limit", "amount", "enforced", "host"}},
	{"refused", []string{"conn", "target", "reason"}},
	{"end", []string{"status"}},
}

// lookUpEventKind answers the event kind named name, and whether the proxy writes one of that name.
func lookUpEventKind(name string) (eventKind, bool) {
	index := slices.IndexFunc(eventKinds, func(kind eventKind) bool { return kind.name == name })
	if index < 0 {
		return eventKind{}, false
	}
	return eventKinds[index], true
}

// eventKindNames answers the names of every event kind, comma-separated.
func eventKindNames() string {
	names := make([]string, 0, len(eventKinds))
	for _, kind := range eventKinds {
		names = append(names, kind.name)
	}
	return strings.Join(names, ", ")
}

// eventLine is one line of an events file: an event, or a line that holds none.
type eventLine struct {
	// number is the line's number in the file, from 1.
	number int
	// text is the line as read, without its line end.
	text string
	// notEvent says why the line holds no event, and is empty for a line that holds one.
	notEvent string
	// time, start and kind are the event's `time`, `start` and `event`.
	time  time.Time
	start string
	kind  string
	// fields are the event's own fields, every one but `time`, `start` and `event`, numbers kept as written.
	fields map[string]any
}

// known reports whether the line holds an event of a kind the proxy writes.
func (line eventLine) known() bool {
	_, found := lookUpEventKind(line.kind)
	return line.notEvent == "" && found
}

// connectionKey names one connection of one start.
type connectionKey struct {
	start string
	conn  string
}

// connection answers the key of the connection the event's `conn` numbers, and whether it has a numeric `conn`.
func (line eventLine) connection() (connectionKey, bool) {
	conn, numeric := line.fields["conn"].(json.Number)
	return connectionKey{start: line.start, conn: conn.String()}, numeric
}

// host answers the host the event names, lower-cased, or empty for an event that names none.
// A `connect` and a `budget` name their `host`.
// A `refused` names the host of its `target`, a CONNECT's authority or an absolute-form request's URL.
func (line eventLine) host() string {
	switch line.kind {
	case "connect", "budget":
		host, _ := line.fields["host"].(string)
		return strings.ToLower(host)
	case "refused":
		target, _ := line.fields["target"].(string)
		return strings.ToLower(targetHost(target))
	}
	return ""
}

// targetHost answers the host of target, a refused request's target: an absolute URL's host or an authority's host.
// It answers empty for a target that names no host, such as a path.
func targetHost(target string) string {
	// The parsers below read a host out of some paths: what stands before a last colon, or after an opening `//`.
	if strings.HasPrefix(target, "/") {
		return ""
	}
	if parsed, err := url.Parse(target); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		return parsed.Hostname()
	}
	if host, _, err := net.SplitHostPort(target); err == nil {
		return host
	}
	return ""
}

// integerField answers the event's field name as an integer, or 0 where it holds none.
func (line eventLine) integerField(name string) int64 {
	number, _ := line.fields[name].(json.Number)
	value, _ := number.Int64()
	return value
}

// readEventLines reads every line of an events file from reader, an event or not.
// A last line without a line end counts, and an empty file holds no line.
func readEventLines(reader io.Reader) ([]eventLine, error) {
	buffered := bufio.NewReader(reader)
	var lines []eventLine
	for number := 1; ; number++ {
		text, err := buffered.ReadString('\n')
		if text != "" {
			lines = append(lines, parseEventLine(number, strings.TrimSuffix(text, "\n")))
		}
		if errors.Is(err, io.EOF) {
			return lines, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// parseEventLine answers the line numbered number whose text is text.
// It holds an event when it is one JSON object with a string `start` and `event` and a `time` in RFC 3339.
func parseEventLine(number int, text string) eventLine {
	line := eventLine{number: number, text: text}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		line.notEvent = "not a JSON object"
		return line
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		line.notEvent = "more than one JSON value"
		return line
	}
	stamp, _ := fields["time"].(string)
	parsed, err := time.Parse(time.RFC3339Nano, stamp)
	start, startIsText := fields["start"].(string)
	kind, kindIsText := fields["event"].(string)
	switch {
	case err != nil:
		line.notEvent = "no RFC 3339 time"
	case !startIsText:
		line.notEvent = "no start"
	case !kindIsText:
		line.notEvent = "no event kind"
	default:
		delete(fields, "time")
		delete(fields, "start")
		delete(fields, "event")
		line.time, line.start, line.kind, line.fields = parsed, start, kind, fields
	}
	return line
}

// eventFilter is what selects the lines `tenter events` prints.
// Each set filter must pass a line, and a filter left empty passes every event.
type eventFilter struct {
	// kinds are the event kinds that pass, or empty for every kind.
	kinds []string
	// hosts are the host names that pass, lower-cased, each exact or `*.<suffix>`, or empty for every host.
	hosts []string
	// from and to bound the events' times, each bound included, and the zero time leaves its side open.
	from, to time.Time
}

// newEventFilter answers the filter the verb's flags give.
// kinds must each name an event kind the proxy writes, and hosts must each be a host name or `*.<suffix>`.
// from and to are each empty, an RFC 3339 time, or a duration back from now.
func newEventFilter(kinds, hosts []string, from, to string, now time.Time) (eventFilter, error) {
	filter := eventFilter{kinds: kinds}
	for _, kind := range kinds {
		if _, found := lookUpEventKind(kind); !found {
			return eventFilter{}, fmt.Errorf("--kind %q names no event kind; name one of %s", kind, eventKindNames())
		}
	}
	for _, host := range hosts {
		if host == "" || host == "*." || strings.Contains(strings.TrimPrefix(host, "*."), "*") {
			return eventFilter{}, fmt.Errorf("--host %q is neither a host name nor *.<suffix>", host)
		}
		filter.hosts = append(filter.hosts, strings.ToLower(host))
	}
	var err error
	if filter.from, err = parseEventsBound("--from", from, now); err != nil {
		return eventFilter{}, err
	}
	if filter.to, err = parseEventsBound("--to", to, now); err != nil {
		return eventFilter{}, err
	}
	return filter, nil
}

// parseEventsBound answers the time the flag named flag gives with value.
// It is the zero time for an empty value, the time an RFC 3339 value names, or now less a duration such as 2h.
func parseEventsBound(flag, value string, now time.Time) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	if bound, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return bound, nil
	}
	if back, err := time.ParseDuration(value); err == nil && back >= 0 {
		return now.Add(-back), nil
	}
	return time.Time{}, fmt.Errorf("%s %q is neither an RFC 3339 time nor a duration back from now, such as 2h", flag, value)
}

// isEmpty reports whether the filter sets no filter.
func (filter eventFilter) isEmpty() bool {
	return len(filter.kinds) == 0 && len(filter.hosts) == 0 && filter.from.IsZero() && filter.to.IsZero()
}

// selectLines answers the lines of lines the filter passes, in file order.
// A host passes an event that names it, and every event of the same start sharing the `conn` of such an event.
// A line that holds no event passes only an empty filter.
func (filter eventFilter) selectLines(lines []eventLine) []eventLine {
	matched := map[connectionKey]bool{}
	for _, line := range lines {
		if line.notEvent != "" || !filter.matchesHost(line.host()) {
			continue
		}
		if key, found := line.connection(); found {
			matched[key] = true
		}
	}
	var selected []eventLine
	for _, line := range lines {
		if line.notEvent != "" {
			if filter.isEmpty() {
				selected = append(selected, line)
			}
			continue
		}
		if filter.passes(line, matched) {
			selected = append(selected, line)
		}
	}
	return selected
}

// passes reports whether the filter passes the event line, given the connections the host filter matched.
func (filter eventFilter) passes(line eventLine, matched map[connectionKey]bool) bool {
	if len(filter.kinds) > 0 && !slices.Contains(filter.kinds, line.kind) {
		return false
	}
	if len(filter.hosts) > 0 {
		key, found := line.connection()
		if !filter.matchesHost(line.host()) && !(found && matched[key]) {
			return false
		}
	}
	if !filter.from.IsZero() && line.time.Before(filter.from) {
		return false
	}
	return filter.to.IsZero() || !line.time.After(filter.to)
}

// matchesHost reports whether host, lower-cased, is one of the filter's hosts or below one of its `*.<suffix>` ones.
// An empty host matches none.
func (filter eventFilter) matchesHost(host string) bool {
	if host == "" {
		return false
	}
	return slices.ContainsFunc(filter.hosts, func(pattern string) bool {
		suffix, isSuffix := strings.CutPrefix(pattern, "*")
		if isSuffix {
			return strings.HasSuffix(host, suffix) && len(host) > len(suffix)
		}
		return host == pattern
	})
}

// noHostLabel is the summary's row of the events that name no host, such as a refused request for a path.
const noHostLabel = "(no host)"

// trustedRouteLabel answers the summary's row of the trusted route named route.
func trustedRouteLabel(route string) string {
	return "route " + route
}

// hostSummary is one row of the summary: what the selected events show of one host.
type hostSummary struct {
	host string
	// connections counts the tunnels to the host, or a trusted route's requests.
	connections int
	// bytesUp and bytesDown sum the bytes the program sent and received on those connections.
	bytesUp, bytesDown int64
	// refusals counts the refused requests naming the host.
	refusals int
}

// summarizeByHost answers one row per host of the selected lines, in the order of the hosts' names.
// A `connect` counts a connection of its host.
// A `close` adds its bytes to the host its connection's `connect` names among all, the file's every line.
// A `close` whose connection has no `connect` there adds them to noHostLabel.
// A trusted route's `request` counts as a connection under the route's row, its bytes included.
// A `refused` counts under the host it names, or noHostLabel; other events count nowhere.
func summarizeByHost(selected, all []eventLine) []hostSummary {
	hostOf := map[connectionKey]string{}
	for _, line := range all {
		if key, found := line.connection(); found && line.notEvent == "" && line.kind == "connect" {
			hostOf[key] = line.host()
		}
	}
	rows := map[string]*hostSummary{}
	rowOf := func(host string) *hostSummary {
		if host == "" {
			host = noHostLabel
		}
		if rows[host] == nil {
			rows[host] = &hostSummary{host: host}
		}
		return rows[host]
	}
	for _, line := range selected {
		if line.notEvent != "" {
			continue
		}
		switch line.kind {
		case "connect":
			rowOf(line.host()).connections++
		case "close":
			key, _ := line.connection()
			row := rowOf(hostOf[key])
			row.bytesUp += line.integerField("bytes_out")
			row.bytesDown += line.integerField("bytes_in")
		case "request":
			route, _ := line.fields["route"].(string)
			row := rowOf(trustedRouteLabel(route))
			row.connections++
			row.bytesUp += line.integerField("bytes_out")
			row.bytesDown += line.integerField("bytes_in")
		case "refused":
			rowOf(line.host()).refusals++
		}
	}
	summary := make([]hostSummary, 0, len(rows))
	for _, row := range rows {
		summary = append(summary, *row)
	}
	slices.SortFunc(summary, func(a, b hostSummary) int { return strings.Compare(a.host, b.host) })
	return summary
}

// countUnreadLines answers how many of lines hold no event.
// It also answers how many hold an event of a kind the proxy does not write.
func countUnreadLines(lines []eventLine) (notEvents, unknownKinds int) {
	for _, line := range lines {
		switch {
		case line.notEvent != "":
			notEvents++
		case !line.known():
			unknownKinds++
		}
	}
	return notEvents, unknownKinds
}

// runEvents prints the lines filter selects from the events file at path to stdout, one per line.
// With summary set it prints one row per host of them instead.
// Either ends with a line counting the file's lines that hold no event or an event of an unknown kind, where it has any.
// A file it cannot read prints its line at at.
// It answers the exit status tenter takes.
func runEvents(path string, filter eventFilter, summary bool, at mountPoint, stdout io.Writer) int {
	file, err := os.Open(path)
	if err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: read the events file: %w", err))
	}
	defer file.Close()
	lines, err := readEventLines(file)
	if err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: read the events file %s: %w", path, err))
	}
	selected := filter.selectLines(lines)
	if summary {
		writeSummary(stdout, summarizeByHost(selected, lines))
	} else {
		for _, line := range selected {
			fmt.Fprintln(stdout, formatEventLine(line))
		}
	}
	if notEvents, unknownKinds := countUnreadLines(lines); notEvents+unknownKinds > 0 {
		fmt.Fprintf(stdout, "lines that hold no event: %d; events of an unknown kind: %d\n", notEvents, unknownKinds)
	}
	return 0
}

// formatEventLine answers line as one printed line: its time, start, kind and own fields as name=value.
// The kind's fields come in their order, and any others after them by name.
// An event of an unknown kind is marked so, and a line that holds no event shows its number, why and its text.
// The line's own strings are quoted where they hold a character that does not print.
func formatEventLine(line eventLine) string {
	if line.notEvent != "" {
		return fmt.Sprintf("line %d holds no event (%s): %s", line.number, line.notEvent, quoteUnprintable(line.text))
	}
	var printed strings.Builder
	printed.WriteString(line.time.UTC().Format(time.RFC3339Nano) + " " +
		quoteUnprintable(line.start) + " " + quoteUnprintable(line.kind))
	kind, known := lookUpEventKind(line.kind)
	if !known {
		printed.WriteString(" (unknown kind)")
	}
	others := slices.DeleteFunc(slices.Sorted(maps.Keys(line.fields)),
		func(name string) bool { return slices.Contains(kind.fields, name) })
	for _, name := range append(slices.Clone(kind.fields), others...) {
		value, present := line.fields[name]
		if present {
			printed.WriteString(" " + quoteUnprintable(name) + "=" + formatEventValue(value))
		}
	}
	return printed.String()
}

// holdsUnprintable reports whether text holds a character that does not print, a byte that is no UTF-8 included.
func holdsUnprintable(text string) bool {
	return !utf8.ValidString(text) || strings.IndexFunc(text, func(r rune) bool { return !strconv.IsPrint(r) }) >= 0
}

// quoteUnprintable answers text, quoted when it holds a character that does not print.
func quoteUnprintable(text string) string {
	if holdsUnprintable(text) {
		return strconv.Quote(text)
	}
	return text
}

// formatEventValue answers value, one decoded JSON value, as printed after its field's name.
// A string is bare unless it is empty or holds a space, a quote, an `=` or a character that does not print.
func formatEventValue(value any) string {
	switch typed := value.(type) {
	case string:
		if typed != "" && !strings.ContainsAny(typed, " \"=") && !holdsUnprintable(typed) {
			return typed
		}
		return strconv.Quote(typed)
	case json.Number:
		return typed.String()
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("tenter: encode a value decoded from JSON: %v", err))
	}
	// The encoding leaves some characters that do not print as they are, in an array's or object's strings.
	return quoteUnprintable(string(encoded))
}

// writeSummary writes summary to stdout as a table with a header row.
func writeSummary(stdout io.Writer, summary []hostSummary) {
	table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "host\tconnections\tbytes up\tbytes down\trefusals")
	for _, row := range summary {
		fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%d\n",
			quoteUnprintable(row.host), row.connections, row.bytesUp, row.bytesDown, row.refusals)
	}
	table.Flush()
}

// events_test.go reads the fixture events file through tenter events' filter and per-host summary.
// It also runs the verb in process for its exit statuses and lines.

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// eventsFixture is an events file of two starts holding every event kind, a tunnel and a trusted request.
// It also holds a line that is not JSON and an event of an unknown kind.
var eventsFixture = filepath.Join("testdata", "events", "two-starts.jsonl")

// eventsUsageLine closes the line of a usage error of tenter events.
const eventsUsageLine = "; usage: tenter events [--kind <kind>]... [--host <host>]... [--from <time>] [--to <time>] " +
	"[--summary] <file>\n"

// readEventsFixture answers the lines of eventsFixture.
func readEventsFixture(t *testing.T) []eventLine {
	t.Helper()
	file, err := os.Open(eventsFixture)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lines, err := readEventLines(file)
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

// eventFilterFor answers the filter of the flags given, failing t when they are refused.
func eventFilterFor(t *testing.T, kinds, hosts []string, from, to string) eventFilter {
	t.Helper()
	now := time.Date(2026, 12, 2, 9, 0, 12, 0, time.UTC)
	filter, err := newEventFilter(kinds, hosts, from, to, now)
	if err != nil {
		t.Fatal(err)
	}
	return filter
}

func TestEventFilterSelectsTheFixturesLines(t *testing.T) {
	t.Parallel()
	lines := readEventsFixture(t)
	if notEvents, unknownKinds := countUnreadLines(lines); notEvents != 1 || unknownKinds != 1 {
		t.Errorf("the fixture counts %d lines holding no event and %d events of an unknown kind; want 1 and 1",
			notEvents, unknownKinds)
	}
	tests := []struct {
		name     string
		kinds    []string
		hosts    []string
		from, to string
		// want are the numbers of the lines selected.
		want []int
	}{
		{name: "NoFilterSelectsEveryLine", want: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}},
		{name: "KindsAreRepeatable", kinds: []string{"refused", "budget"}, want: []int{4, 5, 11, 15, 16, 17}},
		{
			name: "ExactHostTakesEveryEventOfItsConnectionsInTheirOwnStart", hosts: []string{"api.example.com"},
			want: []int{2, 5, 6, 11, 12, 14, 16},
		},
		{name: "SuffixHostTakesTheNamesBelowIt", hosts: []string{"*.EXAMPLE.org"}, want: []int{10, 13, 15}},
		{name: "SuffixHostLeavesItsOwnName", hosts: []string{"*.cdn.example.org"}, want: nil},
		{name: "HostsAreRepeatable", hosts: []string{"127.0.0.1", "*.example.org"}, want: []int{4, 10, 13, 15}},
		{
			name: "WindowOfRFC3339TimesIncludesBothBounds", from: "2026-12-02T09:00:02Z", to: "2026-12-02T09:00:05Z",
			want: []int{11, 12, 13, 14},
		},
		{name: "WindowOfADurationBackFromNow", from: "4s", want: []int{17, 18, 19}},
		{
			name: "FiltersCombine", kinds: []string{"close"}, hosts: []string{"api.example.com"},
			from: "2026-12-02T00:00:00Z", want: []int{14},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			filter := eventFilterFor(t, tt.kinds, tt.hosts, tt.from, tt.to)

			var got []int
			for _, line := range filter.selectLines(lines) {
				got = append(got, line.number)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("the filter selected other lines (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSummarizeByHostSumsTheSelectedEventsOfEachHost(t *testing.T) {
	t.Parallel()
	lines := readEventsFixture(t)
	tests := []struct {
		name  string
		hosts []string
		from  string
		want  []hostSummary
	}{
		{
			name: "WholeFile",
			want: []hostSummary{
				{host: "(no host)", refusals: 1},
				{host: "127.0.0.1", refusals: 1},
				{host: "api.example.com", connections: 2, bytesUp: 1050, bytesDown: 5060, refusals: 1},
				{host: "cdn.example.org", connections: 1, bytesUp: 300, bytesDown: 700},
				{host: "evil.example.org", refusals: 1},
				{host: "route gh", connections: 1, bytesUp: 180, bytesDown: 2048},
			},
		},
		{
			name: "SuffixHost", hosts: []string{"*.example.org"},
			want: []hostSummary{
				{host: "cdn.example.org", connections: 1, bytesUp: 300, bytesDown: 700},
				{host: "evil.example.org", refusals: 1},
			},
		},
		{
			name: "WindowCombinedWithAHost", hosts: []string{"api.example.com"}, from: "2026-12-02T09:00:04Z",
			want: []hostSummary{{host: "api.example.com", bytesUp: 50, bytesDown: 60, refusals: 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			filter := eventFilterFor(t, nil, tt.hosts, tt.from, "")

			got := summarizeByHost(filter.selectLines(lines), lines)

			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(hostSummary{})); diff != "" {
				t.Errorf("the summary differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestEventsVerbPrintsALinePerEventOrExits125WithOneLine(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing.jsonl")
	tests := []struct {
		name string
		args []string
		// wantStdoutLines is the number of lines the run prints, each event's and the closing count's.
		wantStdoutLines int
		// wantStderr is the line of a failure, or empty for a run that prints the file.
		wantStderr string
	}{
		{name: "WholeFile", args: []string{"events", eventsFixture}, wantStdoutLines: 20},
		{
			name: "MissingFile", args: []string{"events", missing},
			wantStderr: "tenter: read the events file: open " + missing + ": no such file or directory\n",
		},
		{name: "NoFile", args: []string{"events"}, wantStderr: "tenter: no events file given" + eventsUsageLine},
		{
			name: "TwoFiles", args: []string{"events", eventsFixture, eventsFixture},
			wantStderr: "tenter: 2 events files given; give one" + eventsUsageLine,
		},
		{
			name: "UnknownKind", args: []string{"events", "--kind", "tunnel", eventsFixture},
			wantStderr: `tenter: --kind "tunnel" names no event kind; ` +
				"name one of start, connect, close, request, budget, refused, end" + eventsUsageLine,
		},
		{
			name: "StarInsideAHost", args: []string{"events", "--host", "api.*.com", eventsFixture},
			wantStderr: `tenter: --host "api.*.com" is neither a host name nor *.<suffix>` + eventsUsageLine,
		},
		{
			name: "FromThatIsNoTime", args: []string{"events", "--from", "yesterday", eventsFixture},
			wantStderr: `tenter: --from "yesterday" is neither an RFC 3339 time nor a duration back from now, ` +
				"such as 2h" + eventsUsageLine,
		},
		{
			name: "UnknownFlag", args: []string{"events", "--all", eventsFixture},
			wantStderr: "tenter: unknown flag: --all" + eventsUsageLine,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := Command()
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs(tt.args)

			err := root.Execute()

			if tt.wantStderr == "" {
				if err != nil || stderr.String() != "" {
					t.Errorf("tenter %q returned %v and wrote %q as its error; want nil and nothing", tt.args, err, stderr.String())
				}
				if got := strings.Count(stdout.String(), "\n"); got != tt.wantStdoutLines {
					t.Errorf("tenter %q wrote %d lines:\n%s\nwant %d", tt.args, got, stdout.String(), tt.wantStdoutLines)
				}
				return
			}
			var exit *ExitError
			if !errors.As(err, &exit) || exit.Status != exitRefused {
				t.Errorf("tenter %q returned %v; want an *ExitError with status 125", tt.args, err)
			}
			if got := stderr.String(); got != tt.wantStderr {
				t.Errorf("tenter %q wrote %q as its error; want %q", tt.args, got, tt.wantStderr)
			}
			if got := stdout.String(); got != "" {
				t.Errorf("tenter %q wrote %q as its output; want nothing", tt.args, got)
			}
		})
	}
}

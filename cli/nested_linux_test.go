//go:build linux

// nested_linux_test.go covers a start nested in another tenter start:
// the read of the outer proxy's port, and a nested start's approval, line, environment and TCP fence.
// It also covers the temporary directory a nested start makes for private.tmp.

package cli

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/approval"
	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/tenter"
)

func TestOuterProxyPortTakesHTTPOn127001Alone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value string
		// want is the port answered, or 0 for a refused value.
		want int
	}{
		{"PortOnLoopbackIsTaken", "http://127.0.0.1:3128", 3128},
		{"HighestPortIsTaken", "http://127.0.0.1:65535", 65535},
		{"EmptyValueIsRefused", "", 0},
		{"HostNameIsRefused", "http://localhost:3128", 0},
		{"HTTPSIsRefused", "https://127.0.0.1:3128", 0},
		{"TrailingSlashIsRefused", "http://127.0.0.1:3128/", 0},
		{"LeadingZeroIsRefused", "http://127.0.0.1:03128", 0},
		{"PortZeroIsRefused", "http://127.0.0.1:0", 0},
		{"PortPastTheLastIsRefused", "http://127.0.0.1:65536", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := outerProxyPort(tt.value)
			if got != tt.want {
				t.Errorf("outerProxyPort(%q) = %d; want %d", tt.value, got, tt.want)
			}
			if refused := err != nil; refused != (tt.want == 0) {
				t.Errorf("outerProxyPort(%q) error = %v; want refused %t", tt.value, err, tt.want == 0)
			}
		})
	}
}

// nestedProxyRefusal answers the lines of a nested start under network.access: proxy that refuses its HTTPS_PROXY.
// The variable holds value, which is no http://127.0.0.1:<port>.
func nestedProxyRefusal(value string) string {
	return nestedLine + "\ntenter: this start is nested and sets network.access: proxy, so it reaches the outer " +
		"start's proxy through HTTPS_PROXY, which is " + strconv.Quote(value) + ", not http://127.0.0.1:<port>; " +
		"way forward: run it under an outer start with network.access: proxy, " +
		"or set network.access: none and approve again\n"
}

func TestNestedStartStacksUnderTheOuterStart(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The listeners stand in for the outer start's proxy and another loopback port; the kernel accepts each connect.
	outer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// The rows run in parallel after this function returns, so the listeners close in cleanups.
	t.Cleanup(func() { outer.Close() })
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	outerAddress, otherAddress := outer.Addr().String(), other.Addr().String()
	outerProxy := "http://" + outerAddress
	namedProxy := "http://localhost:" + strconv.Itoa(outer.Addr().(*net.TCPAddr).Port)
	// A connect to a port no listener holds would fail with no fence as well, so each row connects to a listener.
	connect := func(address string) string { return self + " " + connectTCPProbe + " " + address }
	const keep = "PATH, GOCOVERDIR"
	proxied := func(events string) string {
		return "required: true\n" + systemGrants + pathGrant("probe", self, "exec") +
			proxyPolicySections(tenter.LocalTCPDeny, events, strings.Split(keep, ", ")...)
	}
	closed := func(string) string {
		return "required: true\n" + systemGrants + pathGrant("probe", self, "exec") +
			policySections(tenter.LocalTCPDeny, strings.Split(keep, ", ")...)
	}
	tests := []struct {
		name string
		// grants answers the grants file's body, given the file a proxy would write its events to.
		grants func(events string) string
		// httpsProxy is the HTTPS_PROXY tenter is given, or empty for none.
		httpsProxy string
		script     string
		want       tenterResult
	}{
		{
			name: "ProxyStartPassesTheOuterProxyAndConnectsToItsPortAlone", grants: proxied, httpsProxy: outerProxy,
			script: `echo "$HTTP_PROXY $HTTPS_PROXY $http_proxy $https_proxy"; ` +
				connect(outerAddress) + "; " + connect(otherAddress),
			want: tenterResult{
				stdout: strings.Repeat(outerProxy+" ", 3) + outerProxy + "\nconnected\nEACCES\n", stderr: nestedLine + "\n",
			},
		},
		{
			name: "ProxyStartWithoutHTTPSProxyExits125", grants: proxied, script: "true",
			want: tenterResult{stderr: nestedProxyRefusal(""), status: exitRefused},
		},
		{
			name: "ProxyStartWithAnotherHTTPSProxyExits125", grants: proxied, httpsProxy: namedProxy, script: "true",
			want: tenterResult{stderr: nestedProxyRefusal(namedProxy), status: exitRefused},
		},
		{
			name: "AccessNoneConnectsToNoPortAndGetsNoTMPDIRWithoutPrivateTmp", grants: closed, httpsProxy: outerProxy,
			script: `echo "TMPDIR=${TMPDIR-unset}"; ` + connect(outerAddress),
			want:   tenterResult{stdout: "TMPDIR=unset\nEACCES\n", stderr: nestedLine + "\n"},
		},
	}
	// The caller's proxy variables are dropped, so each row's HTTPS_PROXY alone reaches tenter.
	base := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(name, "HTTP_PROXY") || strings.EqualFold(name, "HTTPS_PROXY")
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			events := filepath.Join(dir, "events.jsonl")
			writeTestFile(t, config, configdir.GrantsFileName, tt.grants(events), 0o600)
			// The approval had every layer, and the nested start's own probe finds namespaces and proc missing.
			approveConfigDir(t, approvalStoreForTests, config, "", injectedReport(""))
			env := append(base[:len(base):len(base)],
				reportEnv+"="+approval.LayerNamespaces+","+approval.LayerProc, nestedEnv+"=1")
			if tt.httpsProxy != "" {
				env = append(env, "HTTPS_PROXY="+tt.httpsProxy)
			}

			got := runTenterChild(t, withConfigDir(env, config), "run", "--", "sh", "-c", tt.script)

			if got != tt.want {
				t.Errorf("tenter run left %+v; want %+v", got, tt.want)
			}
			if _, err := os.Lstat(events); err == nil {
				t.Errorf("the events file %s exists after the run; want it absent", events)
			}
		})
	}
	// The row runs a real outer start, which the table's injected layers cannot stand for.
	t.Run("TwoNestedStartsGetTemporaryDirectoriesNeitherReachesInTheOuterPrivateTmp", func(t *testing.T) {
		t.Parallel()
		const shared = "/tmp/nested-shared"
		inner := writeConfigDir(t, systemGrants+pathGrant("shared", shared, "read, write")+
			policySections(tenter.LocalTCPDeny, "PATH")+"private:\n  tmp: {access: [read, write]}\n")
		outer := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+pathGrant("proc", "/proc", "read")+
			pathGrant("inner", inner, "read")+policySections(tenter.LocalTCPDeny, "PATH", "HOME", "GOCOVERDIR", "TENTER_COMMAND_*")+
			"private:\n  tmp: {access: [read, write, exec]}\n  home: {access: [read, write, exec]}\n")
		// The outer start runs from the test's directory, which lies in neither place under this HOME.
		home := filepath.Join(resolvedTempDir(t), "home")
		makeDirectories(t, home)
		// Each nested program hands its TMPDIR over in the outer private /tmp and tries the other's directory.
		// Both run until the first has tried, so neither directory is removed before the other program tries it.
		// Each wait gives up after 30 seconds.
		await := func(name string) string {
			return `i=0; until [ -e ` + shared + `/` + name + ` ]; do [ $i -lt 300 ] || exit 1; i=$((i+1)); sleep 0.1; done`
		}
		// try answers the script by which the program own reads and creates in the directory $other of the program other.
		try := func(own, other string) string {
			return `if cat "$other/file" >/dev/null 2>&1; then echo "` + own + `: read the file of the ` + other + `"; ` +
				`else echo "` + own + `: cannot read the file of the ` + other + `"; fi; ` +
				`if true >"$other/planted" 2>/dev/null; then echo "` + own + `: created in the directory of the ` + other + `"; ` +
				`else echo "` + own + `: cannot create in the directory of the ` + other + `"; fi`
		}
		first := `echo made >"$TMPDIR/file" && echo "$TMPDIR" >` + shared + `/first && ` +
			`{ ` + await("second-done") + `; } && other=$(cat ` + shared + `/second) && ` +
			`{ ` + try("first", "second") + `; } >` + shared + `/first-tried && touch ` + shared + `/first-done`
		second := `other=$(cat ` + shared + `/first); [ "$other" != "$TMPDIR" ] && echo "second: another directory"; ` +
			`echo own >"$TMPDIR/file" && cat "$TMPDIR/file"; ` + try("second", "first") + `; ` +
			`echo "$TMPDIR" >` + shared + `/second && touch ` + shared + `/second-done; ` + await("first-done")
		// $1 is the nested config directory and $2 the test binary, which runs as the nested tenter.
		// Each nested line names a directory of its own, so the nested starts' lines are discarded.
		script := `mkdir ` + shared + ` || exit 1; ` +
			`TENTER_CONFIG_DIR="$1" "$2" run -- sh -c '` + first + `' 2>/dev/null & ` +
			`i=0; until [ -s ` + shared + `/first ]; do [ $i -lt 300 ] || exit 1; i=$((i+1)); sleep 0.1; done; ` +
			`TENTER_CONFIG_DIR="$1" "$2" run -- sh -c '` + second + `' 2>/dev/null; echo "second: $?"; ` +
			`wait $!; echo "first: $?"; cat ` + shared + `/first-tried; ` +
			`if [ -e "$(cat ` + shared + `/first)" ]; then echo "first's directory: left"; ` +
			`else echo "first's directory: gone"; fi`
		env := append(base[:len(base):len(base)], "HOME="+home)

		got := runTenterChild(t, withConfigDir(env, outer), "run", "--", "sh", "-c", script, "sh", inner, self)

		want := tenterResult{
			stdout: "second: another directory\nown\nsecond: cannot read the file of the first\n" +
				"second: cannot create in the directory of the first\nsecond: 0\nfirst: 0\n" +
				"first: cannot read the file of the second\nfirst: cannot create in the directory of the second\n" +
				"first's directory: gone\n",
		}
		if got != want {
			t.Errorf("the outer start left %+v; want %+v", got, want)
		}
	})
}

func TestNestedStartWithItsApprovalMissingOrOutOfReachIsRefusedAsNotApproved(t *testing.T) {
	requireRestriction(t)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		// outOfReach approves the nested config in a store of the row's own, which the outer start grants no read on.
		// Otherwise the nested start checks the outer start's store, which holds no approval of the nested config.
		outOfReach bool
	}{
		{name: "MissingFromTheOuterStartsStore"},
		{name: "InAStoreTheOuterStartDoesNotGrant", outOfReach: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			nested, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, nested, configdir.GrantsFileName,
				systemGrants+policySections(tenter.LocalTCPDeny, "PATH"), 0o600)
			store := approvalStoreForTests
			if tt.outOfReach {
				store = filepath.Join(t.TempDir(), "approved")
				approveConfigDir(t, store, nested, "", everyLayerMissing())
			}
			// The outer start runs the copy of the test binary as the nested tenter, which reads uid_map under /proc.
			outer := writeConfigDir(t, systemGrants+pathGrant("probe", self, "exec")+pathGrant("proc", "/proc", "read")+
				pathGrant("nested-config", nested, "read")+policySections(tenter.LocalTCPDeny, "PATH", "GOCOVERDIR"))
			script := childEnv + "=1 " + approvalStoreEnv + "=" + shellQuote(store) + " " +
				configdir.Variable + "=" + shellQuote(nested) + " " + shellQuote(self) + ` run -- true; echo "nested: $?"`

			got := runTenterChild(t, withConfigDir(os.Environ(), outer), "run", "--", "sh", "-c", script)

			want := tenterResult{
				stdout: "nested: 125\n",
				stderr: "tenter: config " + nested + " is not approved; run tenter approve from a terminal outside tenter\n",
			}
			if got != want {
				t.Errorf("the nested start left %+v; want %+v", got, want)
			}
		})
	}
}

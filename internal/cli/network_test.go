// network_test.go tests the way out of real tents: which addresses each one reaches.
// It also tests what happens to that when the camp's program ends.

package cli_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// serveText answers every request with the text "served".
var serveText = http.HandlerFunc(func(to http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(to, "served") })

// routeToServer makes host lead to number in the project's camps, where a server answers that the test runs.
func routeToServer(t *testing.T, project *tenttest.Project, host, number string) {
	t.Helper()
	server := httptest.NewServer(serveText)
	t.Cleanup(server.Close)
	project.Route(t, host, number, server.Listener.Addr().String())
}

// startFetcher starts a tent that fetches addresses for as long as the test wants.
// fetch returns the line that the tent writes about one address.
func startFetcher(t *testing.T, project *tenttest.Project) (tent *exec.Cmd, fetch func(address string) string) {
	t.Helper()
	const script = `while read -r address; do "$@" "$address"; done`
	tent = project.Command(append([]string{"run", "sh", "-c", script, "sh"}, tenttest.Attack(t, "fetch")...)...)
	input, err := tent.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := tent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := tent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if tent.ProcessState == nil {
			_ = tent.Process.Kill()
			_ = tent.Wait()
		}
	})
	lines := bufio.NewReader(output)
	return tent, func(address string) string {
		t.Helper()
		if _, err := fmt.Fprintln(input, address); err != nil {
			t.Fatal(err)
		}
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatalf("the tent wrote %q, %v about %s; want a line", line, err, address)
		}
		return line
	}
}

// recordOf returns the path of the record of a live tent, and what the record holds.
func recordOf(t *testing.T, project *tenttest.Project, tent *exec.Cmd) (string, map[string]any) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(project.CampFolder(t), "tents", "*", "tent.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		record := map[string]any{}
		if err := json.Unmarshal(content, &record); err != nil {
			t.Fatal(err)
		}
		if record["process_id"] == float64(tent.Process.Pid) {
			return file, record
		}
	}
	t.Fatalf("none of %q is the record of the tent of process %d", files, tent.Process.Pid)
	return "", nil
}

func TestEachTentReachesOnlyWhatItsOwnPolicyOpens(t *testing.T) {
	t.Parallel()
	const plain, encrypted, other = "http://www.open.test/", "https://safe.open.test/", "http://other.test/"
	const served, hasEnded = `200 "served"`, "must run tenter up"
	project := newCamp(t, "write: [.]\nnetwork: [open.test, 'open.test:80']")
	routeToServer(t, project, "www.open.test", "23.1.2.3")
	routeToServer(t, project, "other.test", "23.1.2.4")
	safe := httptest.NewTLSServer(serveText)
	t.Cleanup(safe.Close)
	project.Route(t, "safe.open.test", "23.1.2.5", safe.Listener.Addr().String())
	mustGive := func(when string, fetch func(string) string, want map[string]string) {
		t.Helper()
		for address, part := range want {
			if got := fetch(address); !strings.Contains(got, part) {
				t.Errorf("%s, %s gave %s; want %q in it", when, address, got, part)
			}
		}
	}
	first, fetchFirst := startFetcher(t, project)
	firstGets := map[string]string{plain: served, encrypted: served, other: "network: [other.test:80]"}
	mustGive("in the first tent", fetchFirst, firstGets)
	policy, err := os.ReadFile(filepath.Join(project.Folder, "_tenter", "policy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/policy.yaml", strings.Replace(string(policy), "[open.test, 'open.test:80']", "['other.test:80']", 1))
	_, fetchSecond := startFetcher(t, project)
	secondGets := map[string]string{plain: "network: [www.open.test:80]", encrypted: "Forbidden", other: served}
	mustGive("in the second tent", fetchSecond, secondGets)
	oldForm, fetchOldForm := startFetcher(t, project)
	mustGive("in the third tent", fetchOldForm, secondGets)

	look := run(t, project.Command("run", "sh", "-c", `
		find / -path /proc -prune -o -type s -print 2> /dev/null
		# Read at once: the kernel gives nothing to a second read of the file, and a shell may read byte by byte.
		set -- $(cat /proc/sys/net/ipv4/ip_local_port_range)
		test "${HTTPS_PROXY##*:}" -lt "$1" && echo below`))
	if look.output != "/run/tenter/sockets/proxy\nbelow\n" {
		t.Errorf("the tent has %q; want only its own socket, and a port below the kernel's range\n%s", look.output, look.errors)
	}

	record, holds := recordOf(t, project, oldForm)
	holds["version"], holds["program"] = 99, 1
	content, err := json.Marshal(holds)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, content, 0o600); err != nil {
		t.Fatal(err)
	}
	killProgram(t, project)
	nothing := map[string]string{plain: hasEnded, encrypted: "Service Unavailable", other: hasEnded}
	mustGive("without the camp's program, in the first tent", fetchFirst, nothing)
	mustGive("without the camp's program, in the second tent", fetchSecond, nothing)
	for range 2 {
		// The second time replaces a program that lives.
		said := mustRun(t, project, "up")
		if want := fmt.Sprintf("a tent, which process %d runs, was made by another version", oldForm.Process.Pid); !strings.Contains(said, want) {
			t.Errorf("tenter up said %q; want %q in it", said, want)
		}
		mustGive("after tenter up, in the first tent", fetchFirst, firstGets)
		mustGive("after tenter up, in the second tent", fetchSecond, secondGets)
		mustGive("after tenter up, in the tent of another version", fetchOldForm, nothing)
	}
	mustRun(t, project, "run", "true")

	record, _ = recordOf(t, project, first)
	socket := filepath.Join(filepath.Dir(record), "sockets", "proxy")
	connection, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatalf("the socket of a live tent: %v", err)
	}
	connection.Close()
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.Wait()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		connection, err := net.Dial("unix", socket)
		if err != nil {
			break
		}
		connection.Close()
		if time.Now().After(deadline) {
			t.Fatal("the program still serves a tent whose tenter run was killed")
		}
	}
	mustRun(t, project, "down", "--yes")
}

func TestManyTentsReachTheProxyAtOnce(t *testing.T) {
	t.Parallel()
	const count = 120
	project := newCamp(t, "write: [.]\nnetwork: ['open.test:80']")
	routeToServer(t, project, "open.test", "23.1.2.3")
	begun := time.Now()
	type liveTent struct {
		command *exec.Cmd
		input   io.Closer
		output  *bufio.Reader
		errors  *strings.Builder
	}
	var tents []liveTent
	for range count {
		fetch := tenttest.Attack(t, "fetch", "http://open.test/")
		command := project.Command(append([]string{"run", "sh", "-c", `"$@" && cat`, "sh"}, fetch...)...)
		input, err := command.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := command.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		said := &strings.Builder{}
		command.Stderr = said
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if command.ProcessState == nil {
				_ = command.Process.Kill()
				_ = command.Wait()
			}
		})
		tents = append(tents, liveTent{command, input, bufio.NewReader(output), said})
	}
	for _, tent := range tents {
		if line, err := tent.output.ReadString('\n'); err != nil || line != "200 \"served\"\n" {
			t.Errorf("a tent wrote %q, %v; want the answer of the server", line, err)
		}
	}
	for _, tent := range tents {
		tent.input.Close()
	}
	for _, tent := range tents {
		if err := tent.command.Wait(); err != nil {
			t.Errorf("a tent ended with %v: %s", err, tent.errors)
		}
	}
	took := time.Since(begun)
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", project.ProgramID(t)))
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(string(status), "VmHWM:")
	memory, _, _ := strings.Cut(after, "\n")
	t.Logf("%d tents took %v, and the camp's program at most %s of memory", count, took, strings.TrimSpace(memory))
	if left, err := filepath.Glob(filepath.Join(project.CampFolder(t), "tents", "*")); err != nil || len(left) > 0 {
		t.Errorf("the tents left %v, %v; want nothing", left, err)
	}
}

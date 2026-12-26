// network_test.go tests the way out of real tents: which addresses each one reaches.
// It also tests what happens to that when the camp's program ends.

package cli_test

import (
	"bufio"
	"crypto/rand"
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
	return startAsker(t, project, `while read -r address; do "$@" "$address"; done`, "fetch")
}

// startAsker starts a tent with a shell script that reads lines for as long as the test wants, and writes one for each.
// The script has the command line of the attack called name as its arguments.
// ask gives the script a line, and returns the one it writes.
func startAsker(t *testing.T, project *tenttest.Project, script, name string) (tent *exec.Cmd, ask func(line string) string) {
	t.Helper()
	tent = project.Command(append([]string{"run", "sh", "-c", script, "sh"}, tenttest.Attack(t, name)...)...)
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
	return tent, func(asked string) string {
		t.Helper()
		if _, err := fmt.Fprintln(input, asked); err != nil {
			t.Fatal(err)
		}
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatalf("the tent wrote %q, %v about %s; want a line", line, err, asked)
		}
		return line
	}
}

func TestRealLoginIsUsedAndNeverSeen(t *testing.T) {
	t.Parallel()
	project := newCamp(t, `write: [.]
network:
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [POST /v1/run]
    login: {file: ~/.example/login.json, key: token}
  - {address: other.example.com, via: OTHER_URL, allow: [POST /]}
files: {~/.example/login.json: login}`)
	project.Write(t, "_tenter/files/login", "${false-key} ${via:EXAMPLE_URL}\n")
	arrived := make(chan string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		arrived <- request.Host + " " + request.Header.Get("Authorization")
		_, _ = io.Copy(to, request.Body)
	}))
	t.Cleanup(server.Close)
	project.Route(t, "api.example.com", "23.1.2.3", server.Listener.Addr().String())
	project.Route(t, "other.example.com", "23.1.2.4", server.Listener.Addr().String())

	loginFile := filepath.Join(project.Home, ".example", "login.json")
	const isMissing = "the login file %s is missing"
	if got := run(t, project.Command("run", "true")); got.code != 0 || !strings.Contains(got.errors, fmt.Sprintf(isMissing, loginFile)) {
		t.Errorf("without a login, tenter run ended with %d and said %q; want the login file named", got.code, got.errors)
	}
	const script = `read -r key address < ~/.example/login.json
test "$address" = "$EXAMPLE_URL" || exit 1
while read -r asked; do
	case $asked in
	look) printf '%s ' $(env; cat ~/.example/* /etc/tenter); echo;;
	other) "$@" mine "$OTHER_URL/" sent;;
	*) "$@" "Bearer $key" "$address$asked" sent;;
	esac
done`
	_, ask := startAsker(t, project, script, "post")
	if got := ask("/v1/run"); !strings.HasPrefix(got, "401 ") || !strings.Contains(got, fmt.Sprintf(isMissing, loginFile)) {
		t.Errorf("without a login, a request gave %s; want 401 with the login file named", got)
	}
	if err := os.Mkdir(filepath.Dir(loginFile), 0o700); err != nil {
		t.Fatal(err)
	}
	first, second := rand.Text(), rand.Text()
	for _, secret := range []string{first, second} {
		if err := os.WriteFile(loginFile, []byte(`{"token": "`+secret+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ask("/v1/run"); got != "200 \"sent\"\n" {
			t.Fatalf("a listed request gave %s; want the answer of the server", got)
		}
		if got, want := <-arrived, "api.example.com Bearer "+secret; got != want {
			t.Errorf("the server got %q; want %q", got, want)
		}
		// The tent keeps its false key when the camp gets another program.
		mustRun(t, project, "up")
	}
	if got := ask("/v1/other"); !strings.HasPrefix(got, "403 ") {
		t.Errorf("a request that is not listed gave %s; want 403", got)
	}
	if got := ask("look"); strings.Contains(got, first) || strings.Contains(got, second) || !strings.Contains(got, "a false one") {
		t.Errorf("the tent sees %s; want no real key, and the text about the false one", got)
	}
	if got := ask("other"); got != "200 \"sent\"\n" {
		t.Fatalf("a request to the address without a login gave %s; want the answer of the server", got)
	}
	if got, want := <-arrived, "other.example.com mine"; got != want {
		t.Errorf("the server got %q; want %q", got, want)
	}
	shown, code := project.Tenter(t, "show")
	if want := "  api.example.com:443  through EXAMPLE_URL  ("; code != 0 || !strings.Contains(shown, want) || strings.Contains(shown, second) {
		t.Errorf("tenter show ended with %d and printed\n%s; want it to hold %q and no real key", code, shown, want)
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

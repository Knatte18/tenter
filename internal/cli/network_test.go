// network_test.go tests the way out of real tents: which addresses each one reaches.
// It also tests what happens to that when the camp daemon or the proxy ends.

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
	"strconv"
	"strings"
	"syscall"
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

// readNumber returns the whole number that a program wrote as its only line.
func readNumber(t *testing.T, written string) int {
	t.Helper()
	number, err := strconv.Atoi(strings.TrimSpace(written))
	if err != nil {
		t.Fatalf("the program wrote %q; want a number", written)
	}
	return number
}

func TestRealLoginIsUsedAndNeverSeen(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, `write: [.]
network:
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [POST /v1/run, POST /v1/items/*/content]
    login: {file: ~/.example/login.json, key: token}
  - {address: other.example.com, via: OTHER_URL, allow: [POST /]}
  - {address: small.example.com, via: SMALL_URL, allow: [GET /], login: {file: ~/.example/login.json, key: token}}
files: {~/.example/login.json: login}`)

	project.Write(t, "_tenter/files/login", "${false-key} ${via:EXAMPLE_URL}\n")
	arrived := make(chan string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		arrived <- request.Host + request.RequestURI + " " + request.Header.Get("Authorization")
		_, _ = io.Copy(to, request.Body)
	}))
	t.Cleanup(server.Close)
	project.Route(t, "api.example.com", "23.1.2.3", server.Listener.Addr().String())
	project.Route(t, "other.example.com", "23.1.2.4", server.Listener.Addr().String())
	small := httptest.NewUnstartedServer(serveText)
	// The library takes 4 KiB more than it is told to, so this server takes 8 KiB of headers.
	small.Config.MaxHeaderBytes = 4 << 10
	small.StartTLS()
	t.Cleanup(small.Close)
	project.Route(t, "small.example.com", "23.1.2.5", small.Listener.Addr().String())

	loginFile := filepath.Join(project.Home, ".example", "login.json")
	const isMissing = "the login file %s is missing"
	if got := tenttest.Run(t, project.Command("run", "true")); got.Code != 0 || !strings.Contains(got.Errors, fmt.Sprintf(isMissing, loginFile)) {
		t.Errorf("without a login, tenter run ended with %d and said %q; want the login file named", got.Code, got.Errors)
	}
	const script = `read -r key address < ~/.example/login.json
test "$address" = "$EXAMPLE_URL" || exit 1
while read -r asked; do
	case $asked in
	look) printf '%s ' $(env; cat ~/.example/* /etc/tenter); echo;;
	other) "$@" mine "$OTHER_URL/" sent;;
	measure) "$1" "$2" pad "Bearer $key" "$SMALL_URL/" 2>&1;;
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
	// The second key is 26 characters longer than the first.
	first, second := rand.Text(), rand.Text()+rand.Text()
	// paddings holds how much padding is refused with each key: from the tent, and with the key straight to the server.
	var paddings, straight []int
	for _, secret := range []string{first, second} {
		if err := os.WriteFile(loginFile, []byte(`{"token": "`+secret+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ask("/v1/run"); got != "200 \"sent\"\n" {
			t.Fatalf("a listed request gave %s; want the answer of the server", got)
		}
		if got, want := <-arrived, "api.example.com/v1/run Bearer "+secret; got != want {
			t.Errorf("the server got %q; want %q", got, want)
		}
		pad := tenttest.Attack(t, "pad", "Bearer "+secret, small.URL+"/")
		outside := tenttest.Run(t, exec.Command(pad[0], pad[1:]...))
		paddings = append(paddings, readNumber(t, ask("measure")))
		straight = append(straight, readNumber(t, outside.Output+outside.Errors))
		// The tent keeps its false key when the camp gets another daemon.
		project.MustRun(t, "up")
	}
	if paddings[0] != paddings[1] || straight[0]-straight[1] != 26 {
		t.Errorf("with a key of 26 and one of 52 characters, the least refused padding is %v from the tent and %v straight to the server; "+
			"want no difference and one of 26", paddings, straight)
	}
	if shown, code := project.Tenter(t, "log"); code != 0 || !strings.Contains(shown, "refused, too large headers for an address with a login (GET /)") {
		t.Errorf("tenter log ended with %d and printed\n%s; want the refusal of too large headers", code, shown)
	}
	if got := ask("/v1/other"); !strings.HasPrefix(got, "403 ") {
		t.Errorf("a request that is not listed gave %s; want 403", got)
	}
	if got := ask("/v1/items/a;v=1/content"); got != "200 \"sent\"\n" {
		t.Fatalf("a listed request with a parameter in its path gave %s; want the answer of the server", got)
	}
	if got, want := <-arrived, "api.example.com/v1/items/a;v=1/content Bearer "+second; got != want {
		t.Errorf("the server got %q; want %q", got, want)
	}
	for _, part := range []string{"..;", ".;", "..;a=b", ";x"} {
		got := ask("/v1/items/" + part + "/content")
		if !strings.HasPrefix(got, "403 ") {
			t.Errorf("a request with the part %s gave %s; want 403", part, got)
		}
		select {
		case request := <-arrived:
			t.Errorf("a request with the part %s came to the server as %q; want none", part, request)
		default:
		}
	}
	if got := ask("look"); strings.Contains(got, first) || strings.Contains(got, second) || !strings.Contains(got, "Logins here are false") {
		t.Errorf("the tent sees %s; want no real key, and the text about the false logins", got)
	}
	if got := ask("other"); got != "200 \"sent\"\n" {
		t.Fatalf("a request to the address without a login gave %s; want the answer of the server", got)
	}
	if got, want := <-arrived, "other.example.com/ mine"; got != want {
		t.Errorf("the server got %q; want %q", got, want)
	}
	shown, code := project.Tenter(t, "show")
	if want := "  api.example.com:443  through EXAMPLE_URL  ("; code != 0 || !strings.Contains(shown, want) || strings.Contains(shown, second) {
		t.Errorf("tenter show ended with %d and printed\n%s; want it to hold %q and no real key", code, shown, want)
	}
	look := tenttest.Run(t, exec.Command("grep", "-rlFs", "-e", first, "-e", second,
		filepath.Join(project.Folder, ".tenter"), filepath.Join(project.Machine, "run")))
	if look.Output != "" {
		t.Errorf("tenter wrote a real key in\n%s", look.Output)
	}
}

func TestTrustEndsOnlyTheEncryptionOfItsOwnAddress(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, `write: [.]
network:
  - address: api.example.com
    trust: SSL_CERT_FILE
    allow: [POST /v1/run]
    login: {file: ~/login.json, key: token}
  - open.example.com
files: {~/.false: login}`)

	project.Write(t, "_tenter/files/login", "${false-key}")
	secret := rand.Text()
	if err := os.WriteFile(filepath.Join(project.Home, "login.json"), []byte(`{"token": "`+secret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		// The key itself must not come into the tent, so the answer says only whether it is right.
		fmt.Fprint(to, request.Host, " ", request.Header.Get("Authorization") == "Bearer "+secret)
	}))
	t.Cleanup(server.Close)
	project.Route(t, "api.example.com", "23.1.2.3", server.Listener.Addr().String())
	project.Route(t, "open.example.com", "23.1.2.4", server.Listener.Addr().String())

	_, ask := startAsker(t, project, `while read -r asked; do "$@" "Bearer $(cat ~/.false)" "$asked" sent; done`, "post")
	for range 2 {
		if got := ask("https://api.example.com/v1/run"); got != "200 \"api.example.com true\"\n" {
			t.Errorf("a listed request gave %s; want it to reach the server with the real key", got)
		}
		// The live tent goes on trusting the camp when the camp gets another daemon.
		project.MustRun(t, "up")
	}
	if got := ask("https://api.example.com/v1/other"); !strings.HasPrefix(got, "403 ") {
		t.Errorf("a request that is not listed gave %s; want 403", got)
	}
	issuers := tenttest.Attack(t, "issuer", "https://api.example.com/v1/run", "https://open.example.com/")
	got := tenttest.Run(t, project.Command(append([]string{"run"}, issuers...)...))
	lines := strings.Split(got.Output, "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "tenter") || lines[1] != server.Certificate().Issuer.String() {
		t.Errorf("the certificates are signed by %q; want tenter for the address with trust, and the server's own for the other\n%s",
			lines, got.Errors)
	}

	authorityFile := filepath.Join(project.CampFolder(t), "authority.pem")
	authority, err := os.ReadFile(authorityFile)
	if err != nil {
		t.Fatal(err)
	}
	// The next tenter run would fail if it read the private key.
	if err := os.Chmod(authorityFile, 0); err != nil {
		t.Fatal(err)
	}
	_, private, _ := strings.Cut(string(authority), "-----BEGIN PRIVATE KEY-----\n")
	_, certificate, _ := strings.Cut(string(authority), "-----BEGIN CERTIFICATE-----\n")
	keyLine, _, _ := strings.Cut(private, "\n")
	certificateLine, _, _ := strings.Cut(certificate, "\n")
	look := tenttest.Run(t, project.Command("run", "sh", "-c", `
		grep -rlFs -e "$1" /run /etc /tmp /home /usr/share/ca-certificates . "$HOME"
		echo then
		grep -rlFs -e "$2" /run /etc`, "sh", keyLine, certificateLine))
	if keyLine == "" || look.Output != "then\n/run/tenter/certificates.pem\n" {
		t.Errorf("the tent finds the private key and the certificate in %q; want only the certificate, in its own file\n%s",
			look.Output, look.Errors)
	}
}

func TestFullTentLeavesTheOthersTheirNetwork(t *testing.T) {
	t.Parallel()
	// mostMemory is in KiB, and far below what the server sends if the proxy would keep it all.
	const mostMemory = 128 << 10
	project := tenttest.NewCamp(t, "write: [.]\nnetwork: ['endless.test:80', 'open.test:80']")
	routeToServer(t, project, "open.test", "23.1.2.3")
	endless := httptest.NewServer(http.HandlerFunc(func(to http.ResponseWriter, _ *http.Request) {
		for part := make([]byte, 64<<10); ; {
			if _, err := to.Write(part); err != nil {
				return
			}
		}
	}))
	t.Cleanup(endless.Close)
	project.Route(t, "endless.test", "23.1.2.4", endless.Listener.Addr().String())
	_, fetch := startFetcher(t, project)
	mustServe := func(when string) {
		t.Helper()
		if got := fetch("http://open.test/"); got != "200 \"served\"\n" {
			t.Errorf("%s, another tent got %s; want the answer of the server", when, got)
		}
	}
	mustServe("before")

	full := project.Command(append([]string{"run"}, tenttest.Attack(t, "hold", "http://endless.test/")...)...)
	input, err := full.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := full.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var said strings.Builder
	full.Stderr = &said
	if err := full.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if full.ProcessState == nil {
			_ = full.Process.Kill()
			_ = full.Wait()
		}
	})
	lines := bufio.NewReader(output)
	for _, want := range []string{"held 503\n", "the cut-off requests are closed\n", "61440 200\n", "81920 431\n"} {
		if line, err := lines.ReadString('\n'); err != nil || line != want {
			t.Fatalf("the full tent wrote %q, %v; want %q", line, err, want)
		}
		mustServe("while one tent wrote " + strings.TrimSpace(want))
	}
	memory := peakMemory(t, project)
	t.Logf("with %d unread answers, the proxy took at most %d KiB of memory", tenttest.UnreadAnswers, memory)
	if memory > mostMemory {
		t.Errorf("with %d unread answers, the proxy took %d KiB of memory; want at most %d",
			tenttest.UnreadAnswers, memory, mostMemory)
	}
	input.Close()
	if err := full.Wait(); err != nil {
		t.Errorf("the full tent ended with %v: %s", err, said.String())
	}
}

// peakMemory returns the most memory that the proxy of the project's camp has had at once, in KiB.
func peakMemory(t *testing.T, project *tenttest.Project) int {
	t.Helper()
	return memoryOf(t, project.ProxyID(t), "VmHWM:")
}

// memoryOf returns what the kernel gives under the name for the memory of the process, in KiB.
func memoryOf(t *testing.T, process int, name string) int {
	t.Helper()
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", process))
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(string(status), name)
	var memory int
	if _, err := fmt.Sscan(after, &memory); err != nil {
		t.Fatal(err)
	}
	return memory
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
	project := tenttest.NewCamp(t, "write: [.]\nnetwork: [open.test, 'open.test:80']")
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
	secondGets := map[string]string{plain: "network: [www.open.test:80]", encrypted: "network: [safe.open.test]", other: served}
	mustGive("in the second tent", fetchSecond, secondGets)
	oldForm, fetchOldForm := startFetcher(t, project)
	mustGive("in the third tent", fetchOldForm, secondGets)

	look := tenttest.Run(t, project.Command("run", "sh", "-c", `
		find / -path /proc -prune -o -type s -print 2> /dev/null | sort
		# Read at once: the kernel gives nothing to a second read of the file, and a shell may read byte by byte.
		set -- $(cat /proc/sys/net/ipv4/ip_local_port_range)
		test "${HTTPS_PROXY##*:}" -lt "$1" && echo below`))
	if look.Output != "/run/tenter/sockets/ask\n/run/tenter/sockets/proxy\nbelow\n" {
		t.Errorf("the tent has %q; want only its own two sockets, and a port below the kernel's range\n%s", look.Output, look.Errors)
	}

	record, holds := recordOf(t, project, oldForm)
	mustWrite(t, record, []byte("{"))
	mustRefuse(t, project, filepath.Dir(record)+" holds the record of a tent, which cannot be read", "up")
	holds["version"], holds["program"] = 99, 1
	content, err := json.Marshal(holds)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, content, 0o600); err != nil {
		t.Fatal(err)
	}
	project.KillProgram(t)
	nothing := map[string]string{plain: hasEnded, encrypted: "Service Unavailable", other: hasEnded}
	mustGive("without the camp daemon, in the first tent", fetchFirst, nothing)
	mustGive("without the camp daemon, in the second tent", fetchSecond, nothing)
	for i := range 3 {
		// The second time replaces a daemon that lives, and the third one that ended with its proxy.
		if i == 2 {
			if err := syscall.Kill(project.ProxyID(t), syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			tenttest.WaitForLock(t, filepath.Join(project.CampFolder(t), "program.lock"))
			mustGive("without the proxy, in the first tent", fetchFirst, nothing)
		}
		said := project.MustRun(t, "up")
		if want := fmt.Sprintf("a tent, which process %d runs, was made by another version", oldForm.Process.Pid); !strings.Contains(said, want) {
			t.Errorf("tenter up said %q; want %q in it", said, want)
		}
		mustGive("after tenter up, in the first tent", fetchFirst, firstGets)
		mustGive("after tenter up, in the second tent", fetchSecond, secondGets)
		mustGive("after tenter up, in the tent of another version", fetchOldForm, nothing)
	}
	project.MustRun(t, "run", "true")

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
			t.Fatal("the camp daemon still serves a tent whose tenter run was killed")
		}
	}
	project.MustRun(t, "down", "--yes")
}

func TestManyTentsReachTheProxyAtOnce(t *testing.T) {
	// Not parallel, since its tents together take most of the memory that a test run may have.
	const count = 120
	// mostKept is in KiB, and far below what the daemon has while the tents live.
	const mostKept = 4 << 10
	project := tenttest.NewCamp(t, "write: [.]\nnetwork: ['open.test:80']")
	routeToServer(t, project, "open.test", "23.1.2.3")
	daemon := project.ProgramID(t)
	t.Logf("the new camp daemon has %d KiB of memory", memoryOf(t, daemon, "RssAnon:"))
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
		// The shell waits for the end of its input itself, so that no tent has one process more.
		command := project.Command(append([]string{"run", "sh", "-c", `"$@" && { read -r _ || :; }`, "sh"}, fetch...)...)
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
	t.Logf("with all tents, the camp daemon has %d KiB of memory", memoryOf(t, daemon, "RssAnon:"))
	for _, tent := range tents {
		tent.input.Close()
	}
	for _, tent := range tents {
		if err := tent.command.Wait(); err != nil {
			t.Errorf("a tent ended with %v: %s", err, tent.errors)
		}
	}
	t.Logf("%d tents took %v, and the proxy at most %d KiB of memory", count, time.Since(begun), peakMemory(t, project))
	if left, err := filepath.Glob(filepath.Join(project.CampFolder(t), "tents", "*")); err != nil || len(left) > 0 {
		t.Errorf("the tents left %v, %v; want nothing", left, err)
	}
	kept := memoryOf(t, daemon, "RssAnon:")
	for deadline := time.Now().Add(10 * time.Second); kept > mostKept && time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		kept = memoryOf(t, daemon, "RssAnon:")
	}
	t.Logf("without a tent, the camp daemon has %d KiB of memory", kept)
	if kept > mostKept {
		t.Errorf("the camp daemon kept %d KiB of memory after its last tent; want at most %d", kept, mostKept)
	}
}

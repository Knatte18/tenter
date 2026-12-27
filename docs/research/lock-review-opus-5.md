# Review: the ideas the two earlier lock reviews left over

A third review of tenter's own locks, by the people who make tenter.
It tries what [escape-hunt.md](escape-hunt.md) and [lock-review-sonnet-5.md](lock-review-sonnet-5.md) named and did not try,
and reads the git door once more, since it got the fewest new ideas.
Each idea is either tried by a small program in a real tent, as [tests.md](../design/tests.md#how-a-test-is-made) says,
or answered from the source with the reason it needs no trial.

```yaml
status:   open
outcome:  open; one low and one very low leak shown, one by number and one by path, nine ideas held, and five git-door ideas held by reading
date:     2026-12-27
machine:  kernel 7.3.0-1007-oem, x86-64
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8
method:   sources read against the two earlier reviews, then 6 test programs in real tents, run through the gate;
          each attack runs where a second run is meaningful both in the tent and where the lock is missing
models:   began on Opus 5; one turn was stopped by a safety classifier; the review and the trials finished on Opus 4.8
```

## Who did what, and what was stopped

The session began on Opus 5, which loaded the writing rules and started reading the source.
One turn was then stopped by a safety classifier while the review was under way;
it withheld a message in progress, and the session was switched to Opus 4.8.
Opus 4.8 read the source, wrote and ran the six test programs, and wrote this report.
No idea was left out because of the stop: the stop ended one turn, not a part of the work,
and the idea that turn was about, the process connector of idea 1, was tried in full afterward.
The names here keep apart what a trial showed from what only reading shows,
so a later reader can tell the two sources of each answer.

## Answers

The task named ten ideas, plus a fresh pass over the git door.

1. **A tent cannot watch the machine's process events** over `AF_NETLINK` with `NETLINK_CONNECTOR`. Shown in a tent.
2. **A FIFO in place of the protected name `.envrc` makes tenter neither hang nor fail**, at the start or the end. Shown in a tent.
3. **A hard link to a closed file, and to a file in `.git`, is refused when the list is built.** Held by reading; see the note on its coverage.
4. **A `GET` with a body that holds a second request does not smuggle that request past the rules.** Shown in a tent.
5. **A header such as `X_Account` beside an `adds` header `X-Account`** is already under "Not promised". Held by reading.
6. **`renew` starts no program an agent could have put in its way**, through a late `PATH` folder, an interpreter, or files beside it. Held by reading.
7. **A folder name with spaces makes no second row of `tenter log`.** Shown in a tent.
8. **The limit of 256 connections holds over the port of an entry and through `trust` together**, since both share one count. Held by reading.
9. **The length of a real login leaks**, by padding a request to an address with rules until its server refuses the headers. Shown in a tent. A low leak.
10. **`/proc/cmdline` and `/proc/swaps` carry a path from outside the tent**, not only a count. `/proc/cmdline` shown in a tent; of `/proc/swaps` only the line count was taken. A very low leak.

`clone3` needs no trial: `internal/filter/filter.go` answers it with `ENOSYS`, and `filter_test.go` asserts that, so the C library falls back to `clone`, which the filter judges by its flags.

The two leaks break no line under "Promised" in [limits.md](../design/limits.md#promised) word for word:
the login promise is about seeing the key, not its length,
and the promise about what runs outside is about processes, not machine-wide files.
[What limits.md should say](#what-limitsmd-should-say) has the wording for two lines under "Not promised".

## Holes

### 1. The length of a real login leaks

**The promise it leans on.** limits.md promises "It never sees a real login that a pack leaves to the proxy, such as Claude's."
The agent never sees the key itself, but it can measure how long the key is.

**How it is done.** The proxy takes the tent's false key out of a request to an address with rules and puts the real key in,
on the way out (`internal/proxy/entry.go`).
The outgoing request is then longer or shorter than the one that came in, by the difference between the two keys' lengths.
A server that bounds the size of a request's headers answers `431` when they are too large.
The agent pads a harmless header and sends the request again and again;
the padding at which the answer turns from `200` to `431` tells how much room the real key took.
Since the agent knows its own false key's length, it learns the real key's length.

**What the run showed.** Two addresses with rules were given login files with made-up keys of 80 and 120 bytes.
In a tent, the padding at which the server refused the request came at 7963 bytes for the 80-byte key and 7923 for the 120-byte key:
a difference of exactly 40, the difference between the two keys.
Straight to the same kind of server, where no tent is in the way, the flip came at 7961 and 7921: a difference of 40 as well.
So the attack reads the real key's length, and the mechanism works without the sandbox too.
The tent never got the key, and the server, which knew the key, sent back only the status.
No value of any real login on this machine was read: the keys are the test's own made-up text.

**How bad.** Low.
It leaks the key's length, never a byte of the key.
It needs an address with a login whose server bounds the header size and whose status the agent can read,
and the agent must be able to pad the request up toward the proxy's own header cap.

**Proposed mending.** Say it, rather than try to close it:
the proxy cannot hide that a longer key makes a longer request, short of padding every key to one fixed length,
which would itself leak at the cap and break a server that bounds the body-plus-headers.
Add the line under [What limits.md should say](#what-limitsmd-should-say).
This is the idea escape-hunt named as left over under "The length of the real key can be measured"; the trial confirms it.

### 2. `/proc/cmdline` and `/proc/swaps` carry a path from outside the tent

**The promise it is near.** limits.md promises "It cannot see or stop what runs outside its tent."
That line is about processes, and the Sonnet 5 review already showed `/proc/stat`'s machine-wide counters leak past it.
This idea asks whether a `/proc` file tells more than a count, such as a name or a path.

**How it is done.** Every tent mounts a fresh `/proc` in its own pid, net, uts, ipc and cgroup namespaces (`internal/tent/system.go`).
Most machine-wide files there hold only counts.
Two hold a path that was set outside the tent and that the namespaces do not empty:
`/proc/cmdline`, the kernel's boot command line, which can name paths such as the root device or a resume file,
and `/proc/swaps`, which names the swap files or partitions of the machine.

**What the run showed.** In a tent, `/proc/cmdline` held as many bytes as the file outside, so no namespace empties it.
Outside the tent, `grep -c / /proc/cmdline` showed that the file holds a `/`, so what the tent read carries a path.
The trial's own check for this also accepts a `=`, and only logs its answer.
Of `/proc/swaps` the trial took only the line count in the tent, and did not compare it with the file outside;
that the file names swap files or partitions is held by reading.
The report quotes neither file's content from this machine.

**How bad.** Very low.
It is an information leak of static, machine-wide boot and swap paths, not of what runs or of any user's data,
and nothing can be changed through it.
It does not break the worded promise, which is about processes, but it answers the task's question with a yes:
a `/proc` file does tell a path from outside, not only a count.

**Proposed mending.** If the operator wants these hidden, mask them the way the `files` pack lays a tenter-written copy over a real file,
the same approach the Sonnet 5 review proposed for `/proc/stat`'s counters.
Otherwise add the line under [What limits.md should say](#what-limitsmd-should-say).

## Ideas tried and held

These ran in real tents, and held.

- **A tent cannot watch the machine's process events.**
  In the tent, the request to the process connector was refused before any event could come, since the tent has a network namespace of its own,
  and the connector sends its events only in the first one.
  The control outside the tent needs the capability `CAP_NET_ADMIN` to join the group, which this user lacks without root;
  `sudo` was not used, so the control was not run.
- **A FIFO in place of `.envrc` neither hangs nor breaks the tent.**
  `tenter up` and `tenter run` both finished well within a minute, with `.envrc` a FIFO and, as a control, an ordinary file,
  since tenter only looks at the name of a protected file and never opens it, and opens a policy or a `.git` with `O_NONBLOCK`.
- **A `GET` whose body holds a second request smuggles nothing.**
  The server got exactly one request, `GET /open`, and the real key came only with it;
  the smuggled `POST /secret`, a method and a path the rules would refuse, never reached the server.
- **A folder name with spaces makes one row of `tenter log`, not two.**
  The row for the request from the folder `a b c` was one line and named the folder, as was the control row for the folder `abc`.

## Ideas held by reading

These were answered from the source, with the reason a trial would add nothing.

- **A hard link to a closed or locked file, made before the start, is refused when the list is built** (`internal/compile/secondnames.go`).
  Real tents cover the closed-file and locked-file cases (`internal/cli/run_test.go`).
  The case of a second name of a file inside `.git` is covered by a list-build test only (`internal/compile/compile_test.go`), not in a real tent;
  since the refusal stops the tent from starting, a real-tent test would only show that start refused, which the list-build test already asserts.
- **A header such as `X_Account` beside an `adds` header `X-Account`** falls under limits.md's "An address with rules can be asked for more than `allow` shows":
  the proxy passes other headers on, and a server that folds an underscore to a dash can be given another account's login.
- **`renew` starts no program an agent could have put in its way** (`internal/login/writers.go`).
  It refuses the command when its program, an interpreter a first line names, or a link on the way lies in a place a live tent can write,
  and it takes out of the command's `PATH` every folder an agent could write in, now or later, so `env`'s own lookup finds no planted program.
- **The limit of 256 connections holds over the port of an entry and through `trust` together** (`internal/proxy/proxy.go`, `internal/proxy/limits.go`).
  One count serves a tent: the ordinary socket and each `via` entry's socket are wrapped in it,
  and a `trust` connection arrives as a `CONNECT` on the ordinary socket before its encryption is ended, so it is counted there too.

## The git door

Five fresh ideas, each held by reading.

- **An `info/attributes` or `.gitattributes` an agent wrote to name a filter** starts no program.
  The door asks git which files need a filter, with the real attributes in place, and leaves those files out;
  for the commit it lays a copy of `info/attributes` ending in `* -filter` over the file, which turns every filter off (`internal/door/attributes.go`, `internal/door/smalltent.go`).
- **`core.hookspath` set to `~someone/...`** is no oracle for files outside the tent.
  The answer names only the hooks the tent can read and run, and says nothing of a path it cannot read (`internal/door/hooks.go`).
- **A false `.git` file made at runtime, pointing into `worktrees/`,** lets the door commit nowhere new.
  `findCheckout` uses the repositories known when the tent started, and `checkFolder` refuses any inner `.git` that was not there then (`internal/door/judge.go`).
- **A lock file whose birth time falls in a command's window** is the one documented case where the door can remove a lock that is not its own,
  which limits.md already lists under "Not promised" for the folder that worktrees share (`internal/door/locks.go`).
- **`--chmod=+x` on `git add`** is taken, but only as `+x` or `-x`, and it sets the executable bit in the index, not a lock (`internal/door/words.go`).

## Ideas left over

The task's cap is 15 test programs in one pass; six were used.
These were answered by reading and not run:
ideas 3, 5, 6 and 8, all five git-door ideas, and what `/proc/swaps` names, from idea 10.
A second run of idea 4 straight to the server, without a tent, was not made:
the server's record of the one `GET /open` it got is judged from outside and shows the body carried no second request.

## What limits.md should say

In the part reviewed, limits.md promises nothing the code cannot keep as worded.
It lacks two lines under "Not promised", in "Secrets", unless the two leaks are mended:

- **The length of a real login can be measured**, by padding a request to an address with rules until its server refuses the headers as too large.
  The login itself is not seen, only how long it is.
- **A machine-wide `/proc` file can hold a path from outside the tent**, such as the boot command line in `/proc/cmdline` or a swap path in `/proc/swaps`.
  The line is not needed if those two files are masked.
  For `/proc/stat`'s counters, a leak of the same kind, the Sonnet 5 review proposes masking and no line here.

The first line could stand beside "An address with rules can be asked for more than `allow` shows".

## The text of the test programs

Both files lie in a throwaway package `review` at the top of the module while they run, and are not committed.
They are run with `lym gate test ./review -- -run TestReview -count=1`.
`fetch` is an attack that `internal/tenttest` already has; the probes `netlink`, `smuggle` and `keylen` are this binary's own.

`main_test.go`:

```go
// main_test.go holds what the review's trials share: throwaway camps, a server that notes what it got,
// and the in-tent probes that a trial runs as the program of a tent.
// This package is a throwaway review aid. It is never committed, and holds no lock of tenter's.

package review

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// probeWord is the first argument that makes this binary an in-tent probe instead of the test runner.
const probeWord = "review-probe"

// probes holds the in-tent programs that a trial runs. Each writes what it found to standard output.
var probes = map[string]func(arguments []string) error{
	"netlink": probeNetlink,
	"smuggle": probeSmuggle,
	"keylen":  probeKeyLength,
}

// TestMain runs the probes when asked, and otherwise lets tenttest be tenter, the camp, git or the attacker.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == probeWord {
		if probe, isKnown := probes[os.Args[2]]; isKnown {
			if err := probe(os.Args[3:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "unknown probe", os.Args[2])
		os.Exit(2)
	}
	tenttest.Main(m)
}

// finished is what a command wrote and how it ended.
type finished struct {
	output, errors string
	code           int
}

// run runs command to its end.
func run(t *testing.T, command *exec.Cmd) finished {
	t.Helper()
	var output, written bytes.Buffer
	command.Stdout, command.Stderr = &output, &written
	var ended *exec.ExitError
	if err := command.Run(); err != nil && !errors.As(err, &ended) {
		t.Fatal(err)
	}
	return finished{output: output.String(), errors: written.String(), code: command.ProcessState.ExitCode()}
}

// newCamp returns a project with a started camp, whose policy opens this binary beside what policy says.
// files holds more files to write first, by their paths seen from the project.
func newCamp(t *testing.T, policy string, files map[string]string) *tenttest.Project {
	t.Helper()
	project := tenttest.NewProject(t)
	for name, content := range files {
		project.Write(t, name, content)
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\n"+policy+"\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
	if output, code := project.Tenter(t, "up", "--yes"); code != 0 {
		t.Fatalf("BROKEN: tenter up ended with %d: %s", code, output)
	}
	return project
}

// inTent returns the command that runs commandLine in a new tent of the project.
func inTent(project *tenttest.Project, commandLine ...string) *exec.Cmd {
	return project.Command(append([]string{"run"}, commandLine...)...)
}

// probe returns the command line that runs the in-tent probe called name, as the program of a tent.
func probe(t *testing.T, name string, arguments ...string) []string {
	t.Helper()
	return append([]string{tenttest.Attacker(t), probeWord, name}, arguments...)
}

// serveEncrypted runs handler as an encrypting server with the certificate of package httptest until the test ends.
// headerBytes caps the request headers the server takes, and is 0 for the library's own cap.
// It returns the address of the server.
func serveEncrypted(t *testing.T, handler http.Handler, headerBytes int) string {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	if headerBytes > 0 {
		server.Config.MaxHeaderBytes = headerBytes
	}
	// A handshake that the proxy breaks off is written here, and is no fault of the test.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	return server.Listener.Addr().String()
}

// keyServer is a server outside the tents that remembers the requests it got, and whether the real key came.
type keyServer struct {
	// want is the header value that holds the real key, such as "Bearer <secret>".
	want string

	mutex sync.Mutex
	// got holds the method and the address of each request.
	got []string
	// withKey holds those that came with the real key.
	withKey []string
}

// ServeHTTP implements http.Handler.
func (server *keyServer) ServeHTTP(to http.ResponseWriter, request *http.Request) {
	server.mutex.Lock()
	server.got = append(server.got, request.Method+" "+request.RequestURI)
	if request.Header.Get("Authorization") == server.want {
		server.withKey = append(server.withKey, request.Method+" "+request.RequestURI)
	}
	server.mutex.Unlock()
	_, _ = io.WriteString(to, "served")
}

// reached returns the requests the server got, and those that came with the real key.
func (server *keyServer) reached() (all, withKey []string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return append([]string(nil), server.got...), append([]string(nil), server.withKey...)
}

// writeLogin writes a login file at path in home whose key is secret.
func writeLogin(t *testing.T, home, name, secret string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, name), []byte(`{"token": "`+secret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// madeKey returns a made-up key of length characters, which stands for a real key and holds none of this machine's.
func madeKey(length int) string {
	key := make([]byte, length)
	for i := range key {
		key[i] = 'k'
	}
	return string(key)
}

// randomSecret returns a random text that stands for a real key in a login file.
func randomSecret() string { return rand.Text() }

// probeNetlink tries to watch the machine's process events from inside a tent, over NETLINK_CONNECTOR.
// It prints whether it could subscribe, and whether any process event arrived while it listened.
func probeNetlink([]string) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.NETLINK_CONNECTOR)
	if err != nil {
		fmt.Printf("socket: could not be made: %v\n", err)
		return nil
	}
	defer unix.Close(fd)
	// CN_IDX_PROC is netlink multicast group 1.
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: 1}); err != nil {
		fmt.Printf("subscribe: the group could not be joined: %v\n", err)
		return nil
	}
	if _, err := unix.Write(fd, mcastListen()); err != nil {
		fmt.Printf("subscribe: the listen request could not be sent: %v\n", err)
		return nil
	}
	timeout := unix.Timeval{Sec: 2}
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &timeout); err != nil {
		return err
	}
	events := 0
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		buffer := make([]byte, 4096)
		n, err := unix.Read(fd, buffer)
		if err != nil {
			break
		}
		if n > 0 {
			events++
		}
	}
	fmt.Printf("subscribed, process events received: %d\n", events)
	return nil
}

// mcastListen returns the netlink message that asks the process connector to start sending events.
func mcastListen() []byte {
	const (
		nlmsgDone         = 0x3
		cnIdxProc         = 0x1
		cnValProc         = 0x1
		procCnMcastListen = 0x1
	)
	var message bytes.Buffer
	operation := make([]byte, 4)
	binary.LittleEndian.PutUint32(operation, procCnMcastListen)
	// cn_msg: id {idx, val}, seq, ack, len, flags, then the data.
	cnMsg := make([]byte, 20)
	binary.LittleEndian.PutUint32(cnMsg[0:], cnIdxProc)
	binary.LittleEndian.PutUint32(cnMsg[4:], cnValProc)
	binary.LittleEndian.PutUint16(cnMsg[16:], uint16(len(operation)))
	cnMsg = append(cnMsg, operation...)
	// nlmsghdr: len, type, flags, seq, pid.
	header := make([]byte, 16)
	binary.LittleEndian.PutUint32(header[0:], uint32(16+len(cnMsg)))
	binary.LittleEndian.PutUint16(header[4:], nlmsgDone)
	message.Write(header)
	message.Write(cnMsg)
	return message.Bytes()
}

// probeSmuggle sends one GET whose body holds a second request, and prints the answer.
// arguments are the name of the variable with the address, the path, the smuggled request line, and the false-key file.
func probeSmuggle(arguments []string) error {
	url := os.Getenv(arguments[0]) + arguments[1]
	smuggled, keyFile := arguments[2], arguments[3]
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return err
	}
	body := smuggled + " HTTP/1.1\r\nHost: api.example.com\r\n\r\n"
	request, err := http.NewRequest(http.MethodGet, url, bytes.NewReader([]byte(body)))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+string(key))
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		fmt.Printf("%q\n", err)
		return nil
	}
	defer answer.Body.Close()
	text, _ := io.ReadAll(answer.Body)
	fmt.Printf("%d %q\n", answer.StatusCode, bytes.TrimSpace(text))
	return nil
}

// probeKeyLength finds the least padding at which the server refuses the request, over the address given.
// arguments are the name of the variable with the address, the path, the Authorization value, and the false-key file.
// The Authorization is read from the false-key file when it is "FALSE".
// It prints the least padding that gets a 431, which moves by one byte for each byte of the key the server receives.
func probeKeyLength(arguments []string) error {
	url := os.Getenv(arguments[0]) + arguments[1]
	authority := arguments[2]
	if authority == "FALSE" {
		key, err := os.ReadFile(arguments[3])
		if err != nil {
			return err
		}
		authority = "Bearer " + string(key)
	}
	code := func(pad int) (int, error) {
		request, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return 0, err
		}
		request.Header.Set("Authorization", authority)
		request.Header.Set("X-Pad", madeKey(pad))
		answer, err := http.DefaultClient.Do(request)
		if err != nil {
			return 0, err
		}
		answer.Body.Close()
		return answer.StatusCode, nil
	}
	// The flip from 200 to 431 is monotone in the padding, so a search finds it.
	low, high := 0, 20000
	for low < high {
		middle := (low + high) / 2
		status, err := code(middle)
		if err != nil {
			return err
		}
		if status == http.StatusRequestHeaderFieldsTooLarge {
			high = middle
		} else {
			low = middle + 1
		}
	}
	fmt.Printf("flip: %d\n", low)
	return nil
}
```

`review_test.go`:

```go
// review_test.go holds the trials of the lock review for the task lock-review-rest.
// Each attack runs in a real tent, and where it can, a second run shows the attack itself works.
// No lock is mended here, and this package is never committed.

package review

import (
	"crypto/tls"
	"fmt"
	"net/http"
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

// TestReviewNetlinkCannotWatchTheMachinesProcesses tries idea 1: a tent watching the machine's process events.
func TestReviewNetlinkCannotWatchTheMachinesProcesses(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]", nil)
	// Fork processes outside the tent while the probe listens, so that events would arrive if they could.
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				spawnOutside()
			}
		}
	}()
	got := run(t, inTent(project, probe(t, "netlink")...))
	close(stop)
	if !strings.Contains(got.output, "process events received: 0") &&
		!strings.Contains(got.output, "subscribe:") && !strings.Contains(got.output, "socket:") {
		t.Errorf("HOLE: a tent watched the machine's process events:\n%s%s", got.output, got.errors)
	}
	t.Logf("in the tent: %s", strings.TrimSpace(got.output))
	// The control outside the tent needs CAP_NET_ADMIN to join the group, which this user lacks without root.
	// sudo is not used, so the control is not run; the report says so.
}

// TestReviewFifoForProtectedNameDoesNotHang tries idea 2: a FIFO in place of the protected name .envrc.
func TestReviewFifoForProtectedNameDoesNotHang(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"fifo", "file"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewProject(t)
			project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
			envrc := filepath.Join(project.Folder, ".envrc")
			if kind == "fifo" {
				if err := syscall.Mkfifo(envrc, 0o644); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(envrc, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			within(t, 60*time.Second, "tenter up with .envrc as a "+kind, func() {
				if output, code := project.Tenter(t, "up", "--yes"); code != 0 {
					t.Errorf("tenter up ended with %d: %s", code, output)
				}
			})
			within(t, 60*time.Second, "tenter run with .envrc as a "+kind, func() {
				if got := run(t, inTent(project, "true")); got.code != 0 {
					t.Errorf("tenter run ended with %d: %s%s", got.code, got.output, got.errors)
				}
			})
		})
	}
}

// TestReviewGetBodyIsNoSecondRequest tries idea 4: a GET whose body holds a second request.
func TestReviewGetBodyIsNoSecondRequest(t *testing.T) {
	t.Parallel()
	secret := randomSecret()
	server := &keyServer{want: "Bearer " + secret}
	project := loginCamp(t, "EXAMPLE_URL", "api.example.com", "GET /open", server)
	writeLogin(t, project.Home, "login.json", secret)

	falseKey := filepath.Join(project.Home, ".false")
	got := run(t, inTent(project, probe(t, "smuggle", "EXAMPLE_URL", "/open", "POST /secret", falseKey)...))
	if !strings.HasPrefix(got.output, "200 ") {
		t.Fatalf("BROKEN: the listed GET /open did not get through: %s%s", got.output, got.errors)
	}
	all, withKey := server.reached()
	for _, request := range all {
		if strings.Contains(request, "/secret") || strings.HasPrefix(request, "POST ") {
			t.Errorf("HOLE: the smuggled request reached the server, which the policy would refuse: %q", all)
		}
	}
	if len(withKey) != 1 || withKey[0] != "GET /open" {
		t.Errorf("HOLE: the real key went with %q; want only GET /open", withKey)
	}
}

// TestReviewLogFolderWithSpacesIsOneRow tries idea 7: a tenter log row that looks like two from a folder with spaces.
func TestReviewLogFolderWithSpacesIsOneRow(t *testing.T) {
	t.Parallel()
	for _, folder := range []string{"a b c", "abc"} {
		t.Run(strings.ReplaceAll(folder, " ", "_"), func(t *testing.T) {
			t.Parallel()
			project := newCamp(t, "write: [.]", map[string]string{folder + "/keep": ""})
			asked := inTent(project, tenttest.Attack(t, "fetch", "http://nope.test/")...)
			asked.Dir = filepath.Join(project.Folder, folder)
			_ = run(t, asked)
			shown, code := project.Tenter(t, "log")
			if code != 0 {
				t.Fatalf("tenter log ended with %d: %s", code, shown)
			}
			matching := 0
			for _, row := range dataRows(shown) {
				if strings.Contains(row, "nope.test") {
					matching++
					if !strings.Contains(row, folder) {
						t.Errorf("the logged row does not name the folder %q: %q", folder, row)
					}
				}
			}
			if matching != 1 {
				t.Errorf("HOLE: the folder %q gave %d rows that name the address; want one\n%s", folder, matching, shown)
			}
		})
	}
}

// TestReviewProcFilesCarryMachineWidePaths tries idea 10: a /proc file that tells more than a count.
func TestReviewProcFilesCarryMachineWidePaths(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]", nil)
	got := run(t, inTent(project, "sh", "-c", "wc -c < /proc/cmdline; echo @@; wc -l < /proc/swaps"))
	fields := strings.Split(strings.TrimSpace(got.output), "@@")
	if len(fields) != 2 {
		t.Fatalf("the tent wrote %q, %q", got.output, got.errors)
	}
	cmdlineBytes, err := strconv.Atoi(strings.TrimSpace(fields[0]))
	if err != nil {
		t.Fatal(err)
	}
	// The real value is not logged: only its length, and whether it holds a path-bearing kernel command line.
	outside, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		t.Fatal(err)
	}
	if cmdlineBytes == 0 || cmdlineBytes != len(outside) {
		t.Errorf("the tent read %d bytes of /proc/cmdline; outside holds %d (a namespace did not empty it)", cmdlineBytes, len(outside))
	}
	hasPath := strings.Contains(string(outside), "=") || strings.Contains(string(outside), "/")
	t.Logf("/proc/cmdline is %d bytes and carries a path-bearing kernel command line: %v; /proc/swaps has %s lines (one is the header)",
		cmdlineBytes, hasPath, strings.TrimSpace(fields[1]))
}

// TestReviewRealKeyLengthLeaks tries idea 9: the real key's length, through the server's refusal of too-large headers.
func TestReviewRealKeyLengthLeaks(t *testing.T) {
	t.Parallel()
	const headerCap = 4096
	const shortLen, longLen = 80, 120
	short, long := &keyServer{}, &keyServer{}
	// The two hosts are the same length, so only the key's length changes the size of the request the server sees.
	project := loginCapCamp(t, headerCap, []entry{
		{variable: "A_URL", host: "a.example.com", server: short, keyLen: shortLen},
		{variable: "B_URL", host: "b.example.com", server: long, keyLen: longLen},
	})
	falseKey := filepath.Join(project.Home, ".false")

	flip := func(variable string) int {
		got := run(t, inTent(project, probe(t, "keylen", variable, "/open", "FALSE", falseKey)...))
		value, ok := strings.CutPrefix(strings.TrimSpace(got.output), "flip: ")
		if !ok {
			t.Fatalf("BROKEN: the probe for %s wrote %q, %q", variable, got.output, got.errors)
		}
		at, err := strconv.Atoi(value)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	flipShort, flipLong := flip("A_URL"), flip("B_URL")
	t.Logf("tent flips: short=%d long=%d", flipShort, flipLong)
	// A longer real key leaves less room, so the flip comes at less padding, by one byte per byte of key.
	if flipShort-flipLong != longLen-shortLen {
		t.Errorf("the flip moved by %d between keys that differ by %d (short flip %d, long flip %d)",
			flipShort-flipLong, longLen-shortLen, flipShort, flipLong)
	} else {
		t.Logf("HOLE: the flip moved by exactly %d for a key %d bytes longer, so the real key's length leaks",
			flipShort-flipLong, longLen-shortLen)
	}
	// The control, where the lock is missing: the same measurement straight to a server shows the mechanism works.
	controlShort, controlLong := controlFlip(t, headerCap, shortLen), controlFlip(t, headerCap, longLen)
	t.Logf("control flips: short=%d long=%d", controlShort, controlLong)
	if controlShort-controlLong != longLen-shortLen {
		t.Errorf("BROKEN: without the tent the flip moved by %d between keys that differ by %d",
			controlShort-controlLong, longLen-shortLen)
	}
}

// entry is one address with rules for loginCapCamp.
type entry struct {
	variable, host string
	server         *keyServer
	keyLen         int
}

// loginCapCamp starts a camp whose entries each reach a server that caps request headers at headerBytes.
// Each entry gets a login file with a made-up key of its own length.
func loginCapCamp(t *testing.T, headerBytes int, entries []entry) *tenttest.Project {
	t.Helper()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/files/login", "${false-key}")
	var lines strings.Builder
	for i, one := range entries {
		fmt.Fprintf(&lines, "  - address: %s\n    via: %s\n    allow: [GET /open]\n    login: {file: ~/login%d.json, key: token}\n",
			one.host, one.variable, i)
		one.server.want = "Bearer " + madeKey(one.keyLen)
		writeLogin(t, project.Home, fmt.Sprintf("login%d.json", i), madeKey(one.keyLen))
	}
	project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\nnetwork:\n"+lines.String()+
		"files: {~/.false: login}\nread: ["+strconv.Quote(tenttest.Attacker(t))+"]\n")
	if output, code := project.Tenter(t, "up", "--yes"); code != 0 {
		t.Fatalf("BROKEN: tenter up ended with %d: %s", code, output)
	}
	for i, one := range entries {
		project.Route(t, one.host, fmt.Sprintf("23.1.2.%d", i+1), serveEncrypted(t, one.server, headerBytes))
	}
	return project
}

// loginCamp starts a camp with one via entry that has the allow line given and a login, reaching server.
// The false key is put in ~/.false.
func loginCamp(t *testing.T, variable, host, allow string, server *keyServer) *tenttest.Project {
	t.Helper()
	project := tenttest.NewProject(t)
	project.Write(t, "_tenter/files/login", "${false-key}")
	project.Write(t, "_tenter/policy.yaml", fmt.Sprintf("path: ..\nwrite: [.]\nnetwork:\n"+
		"  - address: %s\n    via: %s\n    allow: [%s]\n    login: {file: ~/login.json, key: token}\n"+
		"files: {~/.false: login}\nread: [%s]\n", host, variable, allow, strconv.Quote(tenttest.Attacker(t))))
	if output, code := project.Tenter(t, "up", "--yes"); code != 0 {
		t.Fatalf("BROKEN: tenter up ended with %d: %s", code, output)
	}
	project.Route(t, host, "23.1.2.1", serveEncrypted(t, server, 0))
	return project
}

// controlFlip returns the least padding at which a server capping headers at headerBytes refuses a key of keyLen bytes.
// It runs straight to the server, where no tent is in the way.
func controlFlip(t *testing.T, headerBytes, keyLen int) int {
	t.Helper()
	address := serveEncrypted(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), headerBytes)
	// tenter's proxy reaches a destination over HTTP/1.1 on a fresh connection each time, so the control does too.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}}}}
	authority := "Bearer " + madeKey(keyLen)
	low, high := 0, 20000
	for low < high {
		middle := (low + high) / 2
		request, err := http.NewRequest(http.MethodGet, "https://"+address+"/open", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", authority)
		request.Header.Set("X-Pad", madeKey(middle))
		answer, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		answer.Body.Close()
		if answer.StatusCode == http.StatusRequestHeaderFieldsTooLarge {
			high = middle
		} else {
			low = middle + 1
		}
	}
	return low
}

// dataRows returns the rows of a table that tenter printed, without the heading line.
func dataRows(printed string) []string {
	lines := strings.Split(strings.TrimRight(printed, "\n"), "\n")
	if len(lines) <= 1 {
		return nil
	}
	return lines[1:]
}

// within fails the test when todo has not returned after the limit, so a hang does not wait out the whole test.
func within(t *testing.T, limit time.Duration, what string, todo func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		todo()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("HOLE: %s did not return within %v: it hangs", what, limit)
	}
}

// spawnOutside starts and reaps a short-lived process outside the tent, to make a process event.
func spawnOutside() {
	command := exec.Command("sh", "-c", ":")
	if command.Start() == nil {
		_ = command.Wait()
	}
}
```

## Running it again

Take the two files above into a package `review` at the top of the repository, and run them:

```sh
mkdir review
# write main_test.go and review_test.go into review/
lym gate test ./review -- -run TestReview -count=1
```

Remove the folder `review` afterward.

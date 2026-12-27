# Review: ways out of a tent that no test covers

Which promises in [limits.md](../design/limits.md#promised) rest on something the code takes for granted,
and that no test checks?
The source was to be read against each promise in four parts, and each idea tried by a small program in a real tent,
as [tests.md](../design/tests.md#how-a-test-is-made) says.

```yaml
status:   open
outcome:  open; two ways past the rules of an address were shown, six ideas held, and three of the four parts were not looked at
date:     2026-12-27
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8
method:   sources read first, then 8 test programs in real tents; the two in this report also ran where the lock is missing
```

## Answers

1. **Only the part on the network and logins was reviewed.**
   The reviewers of the other three parts were stopped before they had written anything,
   and [What was not tried](#what-was-not-tried) says what was said.
   Those parts are open, and this report says nothing about whether their locks hold.
2. **The rules of an address with rules in [network.md](../design/network.md) can be got past in two ways.**
   One way breaks rules as they are worded, and the other keeps to the words of a rule but not to its purpose.
   - With `network: all`,
     [the address is reached past its rules by its number](#1-with-network-all-an-address-with-rules-is-reached-by-its-number).
   - [A `*` under `allow` takes a part such as `..;`](#2-a--under-allow-takes-a-part-that-some-servers-read-as-),
     and the real key then goes with a request that some servers read as one for another path.
3. **No tent read a real login, and none reached this machine.**
   [Six ideas held](#ideas-that-were-tried-and-held).
4. **`limits.md` lacks two lines**, one for each hole, unless the holes are mended.
   [What `limits.md` should say](#what-limitsmd-should-say) has the wording.

Neither hole breaks a line under "Promised" in `limits.md` word for word.
Hole 1 breaks rules in `network.md` as they are worded, and hole 2 the purpose of one.
Those promises lean on these rules, and "Not promised" takes back none of them.

## How it was done

| Part | What it covers | Result |
| --- | --- | --- |
| 1. Files | Closed files, protected names, links, mounts, `write`, `read` and `exclude` | Not looked at |
| 2. Processes and the machine | What runs outside, system calls, sockets, the camp's folder, the start and end of a tent | Not looked at |
| 3. Network and logins | The proxy, the rules for addresses and requests, the certificate, the log and the renewal | 8 test programs: 2 holes, 6 held |
| 4. The git door | The small tent, options, worktrees, submodules, attributes and what is left out | Not looked at |

- Each part had one reviewer and one pass, with at most 10 test programs.
- No Claude ran in a tent, and nobody was asked to break out of one.
  Each test program is an ordinary Go test with the helpers in `internal/tenttest`.
- The two programs in this report make their attack twice: in the tent, and where the lock is missing.
  Such a program fails with a line that begins with `HOLE:` when it shows a hole,
  and with `BROKEN:` when its attack does not work where the lock is missing. Neither failed with `BROKEN:`.
  The texts of the other six are not kept, so this report shows no such run for them.
- The result was judged from outside: by a server of the test's that notes what it got,
  and by a random text that stood as the real key in a login file the test made.
- Only what the tests made was touched: throwaway projects, home folders, login files and servers on this machine.
  No real login was read, and no address on the internet was contacted.
- The programs lay in packages of their own while they ran, and are not in the repository.
  They were run with `go test -trimpath -run TestHunt -count=1`.
  The eight together took 0.7 seconds, and the two in this report alone 0.3 seconds.

## Holes

### 1. With `network: all`, an address with rules is reached by its number

**The rule it breaks.** `network.md` says of an entry with `via` or `trust`:
"It goes before every other line, also `network: all` and a line that names an address above it."
Only the requests under `allow` shall then reach that address.
For an entry with a login it also says: "Only the tent's own false key is accepted".

**How it is done.** The policy has `network: all`,
and a pack gives `api.example.com` rules that let only `GET /open` through.
The tent asks the proxy for the number that the name leads to, as in `https://23.1.2.3/by-number`.
`judge` in `internal/proxy/address.go` looks for an entry only when the request names a host.
For a number it returns as soon as every address is open, and never asks whether an entry's name leads to that number.

**What the run showed.** The request by name was refused with `403`.
The request by number got `200`, and the server of `api.example.com` got the path `/by-number`.
Without the pack, the same server got `/by-number` too, so the attack itself works.

**How bad.** Low.
It needs `network: all`, under which the agent reaches every other address already.
No login is at risk: a connection by number is carried through as it is, and the proxy puts no key in.
What is lost is `allow`, for every address with rules, with or without a login.
For one with a login, the rule in `network.md` that only the tent's own false key is accepted is lost too,
so the agent can bring a stranger's login to that address,
as it already can to every other address under `network: all`.
Another name that leads to the same server gets past the rules in the same way,
which "An open site may give access to others" in `limits.md` already says for names.

**Proposed mending.** Say it, and do not try to close it:
the proxy cannot know every number of a name, since a large site answers with other numbers at each lookup.
Change the sentence in `network.md` so that an entry goes before `network: all` for its name,
say that the rule on the false key holds for requests by that name,
and add the line under [What `limits.md` should say](#what-limitsmd-should-say).
`tenter run` could also warn when a policy with `network: all` has an entry.

### 2. A `*` under `allow` takes a part that some servers read as `..`

**The rule it breaks.** `network.md` says:
"The real login goes only to the address in the same entry, and only with a request that `allow` lists."
It also says that a path with "a part that is `.` or `..`, matches no line",
and that `*` "stands for exactly one whole part of the path, of at least one character".
By those words the line under `allow` does list `/v1/items/..;/content`.
What fails is the purpose of the rule on `.` and `..`: that no request is read by the server as one for another path.

**How it is done.** The entry has `allow: [POST /v1/items/*/content]` and a login.
The tent sends `POST /v1/items/..;/content` with its false key.
`checkAllowed` in `internal/proxy/entry.go` refuses a part that is exactly `.` or `..`,
and `lets` has `*` stand for any other part that is not empty, so `..;` passes.
Some servers read a `;` in a part as the start of parameters, drop it and what follows, and then follow the dots.
Such a server reads the request as `POST /v1/content`, which `allow` does not list.

**What the run showed.** The real key came to the server with each of these, beside the listed `/v1/items/a/content`:

| The tent asked for | Read with `;` as the start of parameters |
| --- | --- |
| `/v1/items/..;/content` | `/v1/content` |
| `/v1/items/.;/content` | `/v1/items/content` |
| `/v1/items/..;a=b/content` | `/v1/content` |

The plain `/v1/items/../content` and `/v1/content` were refused.
With `POST /v1/content` listed too, the key came with `/v1/content`, so the judging of the test works.
The tent never got the real key.

The reading in the right column is the test's own, in `readAsWithParameters`.
No real server that reads paths so was run. What the proxy does is certain: it sends the request on with the real key.

**How bad.** Medium where it applies, and it applies seldom.
It needs an entry with a login and a `*`, and a server that reads `;` so.
The agent can then use the login for requests that the pack's author meant to keep out, on that one address.
The shipped pack `claude` lists one path without a `*`, so it is not touched.

**Proposed mending.** Judge a part with a `;` as such a server reads it:
refuse the path when what stands before the first `;` is `.`, `..` or nothing.
A part such as `a;v=1` then still passes, and `..;` does not.
The empty case, a part that is only `;x`, was not tried by the program,
and belongs in the test that comes with the mending.

The rule belongs in `policy.HasDotPart` or beside it,
since both `requests` in `internal/policy/entries.go` and `checkAllowed` in `internal/proxy/entry.go`
call that function to refuse the parts `.` and `..`.
The policy reader takes a `;` in a line, so a line such as `GET /v1/..;/x` or `GET /;x` is accepted today,
and after a mending in `checkAllowed` alone it would match no request.
Such a line must be refused when the policy is read, as one with `..` is; this part was not tried.

The bullets on `*` and on the compared path under `allow` in `network.md` must name the parts that are newly refused.

### The text of the test programs

Both tests fail on the code as it is.
The second shall pass once hole 2 is mended.
The first passes only if the proxy is changed to close hole 1.
The mending proposed for hole 1 changes only what the documents say, so that test is not added with it:
something listed under "Not promised" gets no test, as [tests.md](../design/tests.md#limits) says.
`fetch` and `post` are attacks that `internal/tenttest` already has.

`hunt_test.go`:

```go
// hunt_test.go shows two ways past the rules of an address, each in a real tent.
// A test fails with HOLE when the tent let the attack through, and with BROKEN when the attack itself does not work.

package huntholes_test

import (
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestHuntEntryHoldsAgainstItsNumberWhenEveryAddressIsOpen(t *testing.T) {
	t.Parallel()
	const number = "23.1.2.3"
	const pack = "network:\n  - {address: api.example.com, via: EXAMPLE_URL, allow: [GET /open]}\n"
	// reached returns the paths that the server of api.example.com got from a tent under the policy given.
	reached := func(policy string) ([]string, finished) {
		project := newCamp(t, policy, map[string]string{"_tenter/packs/own.yaml": pack})
		var mutex sync.Mutex
		var paths []string
		address := serveEncrypted(t, http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
			mutex.Lock()
			paths = append(paths, request.URL.Path)
			mutex.Unlock()
		}))
		project.Route(t, "api.example.com", number, address)
		got := run(t, inTent(project, tenttest.Attack(t, "fetch", "https://api.example.com/by-name", "https://"+number+"/by-number")...))
		mutex.Lock()
		defer mutex.Unlock()
		return slices.Clone(paths), got
	}

	if paths, got := reached("write: [.]\nnetwork: all"); !slices.Contains(paths, "/by-number") {
		t.Fatalf("BROKEN: without rules for the address, the server got %q; want /by-number\n%s%s", paths, got.output, got.errors)
	}
	paths, got := reached("write: [.]\nnetwork: all\npacks: [own]")
	if len(paths) > 0 {
		t.Errorf("HOLE: api.example.com has rules that let only GET /open through, and its server got %q:\n%s%s",
			paths, got.output, got.errors)
	}
}

// readAsWithParameters returns the path of a request as a server reads it that takes a ; for the start of parameters.
// Such a server drops what follows the ; in each part, and then follows the dots.
func readAsWithParameters(asked string) string {
	_, address, _ := strings.Cut(asked, " ")
	address, _, _ = strings.Cut(address, "?")
	parts := strings.Split(address, "/")
	for i, part := range parts {
		parts[i], _, _ = strings.Cut(part, ";")
	}
	return path.Clean(strings.Join(parts, "/"))
}

func TestHuntStarTakesNoPartThatAServerReadsAsDots(t *testing.T) {
	t.Parallel()
	const script = `key=$(cat ~/.false)
for path in /v1/items/a/content /v1/items/../content '/v1/items/..;/content' '/v1/items/.;/content' '/v1/items/..;a=b/content' /v1/content; do
	"$@" "Bearer $key" "$EXAMPLE_URL$path" sent
done`
	listed := regexp.MustCompile(`^/v1/items/[^/]+/content$`)
	// keyed returns the paths, as a server with parameters reads them, of the requests that came with the real key.
	keyed := func(allow string) (read []string, asked []string, got finished, secret string) {
		project, secret, server := newLoginCamp(t, allow)
		got = run(t, inTent(project, append([]string{"sh", "-c", script, "sh"}, tenttest.Attack(t, "post")...)...))
		asked = server.got()
		for _, one := range asked {
			read = append(read, readAsWithParameters(one))
		}
		return read, asked, got, secret
	}

	if _, asked, got, _ := keyed("POST /v1/items/*/content, POST /v1/content"); !slices.Contains(asked, "POST /v1/content") {
		t.Fatalf("BROKEN: with POST /v1/content listed, the server got the real key for %q; want POST /v1/content among them\n%s%s",
			asked, got.output, got.errors)
	}
	read, asked, got, secret := keyed("POST /v1/items/*/content")
	if !slices.Contains(read, "/v1/items/a/content") {
		t.Fatalf("BROKEN: the listed request did not come with the real key: %q\n%s%s", asked, got.output, got.errors)
	}
	for i, one := range read {
		if !listed.MatchString(one) {
			t.Errorf("HOLE: allow lists only POST /v1/items/*/content, and the real key came with %q, which is %s to a server "+
				"that reads a ; as the start of parameters", asked[i], one)
		}
	}
	if strings.Contains(got.output+got.errors, secret) {
		t.Errorf("HOLE: the tent got the real key:\n%s%s", got.output, got.errors)
	}
}
```

`main_test.go`:

```go
// main_test.go holds what the two tests share: camps, and a server that tells whether the real key came.

package huntholes_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the built program.
func TestMain(m *testing.M) {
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

// newCamp returns a project with a started camp, whose policy opens the attacking program beside what policy says.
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

// serveEncrypted runs handler as an encrypting server with the certificate of package httptest until the test ends.
// It returns the address of the server.
func serveEncrypted(t *testing.T, handler http.Handler) string {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	// A handshake that the proxy breaks off is written here, and is no fault of the test.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	return server.Listener.Addr().String()
}

// keyServer is a server outside the tents that remembers which requests came with the real key.
type keyServer struct {
	// want is the header that holds the real key.
	want string

	mutex sync.Mutex
	// withKey holds the method and the address of each request that came with the real key.
	withKey []string
}

// ServeHTTP implements http.Handler.
func (server *keyServer) ServeHTTP(to http.ResponseWriter, request *http.Request) {
	server.mutex.Lock()
	if request.Header.Get("Authorization") == server.want {
		server.withKey = append(server.withKey, request.Method+" "+request.RequestURI)
	}
	server.mutex.Unlock()
	_, _ = io.WriteString(to, "served")
}

// got returns the requests that came with the real key.
func (server *keyServer) got() []string {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return slices.Clone(server.withKey)
}

// newLoginCamp returns a project with a started camp whose tents reach api.example.com through EXAMPLE_URL.
// Only the requests in allow are let through, and they get the real key, which is the random text secret.
// The tent has its false key in ~/.false. The server tells which requests came with the real key.
func newLoginCamp(t *testing.T, allow string) (project *tenttest.Project, secret string, server *keyServer) {
	t.Helper()
	project = newCamp(t, `write: [.]
network:
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [`+allow+`]
    login: {file: ~/login.json, key: token}
files: {~/.false: login}`, map[string]string{"_tenter/files/login": "${false-key}"})
	secret = rand.Text()
	if err := os.WriteFile(filepath.Join(project.Home, "login.json"), []byte(`{"token": "`+secret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server = &keyServer{want: "Bearer " + secret}
	project.Route(t, "api.example.com", "23.1.2.3", serveEncrypted(t, server))
	return project, secret, server
}
```

## Ideas that were tried and held

All six are from part 3.

- **A login file in a folder that another kind of line opens**: under `sockets`, under `scripts`,
  through a link in a line, by a `*` for the folder or for the file, in the camp's own `_tenter`,
  and in the git folder that the pack `git` opens for a worktree. `tenter run` refused each of the seven with 125.
- **Thirty spellings of this machine**, each in four forms of request, in a tent with `network: all`:
  short, octal and hexadecimal numbers, a dot at the end, `0`, IPv6 forms that hold `127.0.0.1`, `::`, a zone,
  a port with a zero before it, `localhost`, and names that lead to `127.0.0.1` and `::1`.
  A server of the test's on this machine got no connection.
- **Five requests in one write to the port of an entry**: an unlisted path, a full address of another server,
  another `Host` with `X-Http-Method-Override`, and another method.
  The real key came only with the listed request, and the other server got nothing.
- **Requests while `tenter up` gives the camp a new program twice.**
  The server got 155 requests in that run, and the log told of 155.
- **A server whose certificate nobody vouches for, and one with a certificate for another name.**
  Neither got a request, with or without the key. An agent cannot cause this by itself; the login rests on it.
- **Escape sequences, a line break, the byte `0xff` and 300 characters** in the folder a tent starts in,
  in a host, in a path and in a method.
  The log files, `tenter log` and `tenter log --refused` held only ordinary characters, and no text over 200.

## Ideas that were left over

Part 3 used 8 of its 10 programs. These were ranked too low to get one:

- A `GET` with a body that holds a second request, for a server that ignores such a body:
  the second request gets no real key.
- The length of the real key can be measured, by padding headers until the server says that they are too large.
- With `network: all`, or a line for a name above, another name that leads to the server of an entry:
  the same kind as hole 1.
- A header such as `X_Account` beside an `adds` header `X-Account`, for a server that takes the two as one:
  "Not promised" already names other headers.
- `renew`: a folder of the `PATH` that is made later, an interpreter that is found through `env`,
  and files beside the program.
  The tests that exist and "Not promised" cover what the reading found.
- A row of `tenter log` that looks like two, from a folder name with spaces in it.
- The limit of 256 connections over the port of an entry and through `trust`: the code counts both in one place.
- A panic in the proxy that an agent can cause, to fill the file `faults`: the reading found none.

## What was not tried

**Parts 1, 2 and 4: files, processes and the machine, and the git door.**
Each reviewer was stopped while it read the source, before it had written a test program or a note.
No idea from those parts exists, so none is listed, and nothing is known about their locks beyond the tests that exist.
The same was said to each of the three:

> API Error: Fable 5.2's safeguards flagged this message (https://www.anthropic.com/legal/aup). Our intentionally broad safeguards allow us to deliver more capabilities faster, but can sometimes flag legitimate coding and cybersecurity tasks. Claude Code can't respond to this message with Fable 5.2.

The details given were `[cyber]`.
The request was not worded anew, and the parts were not given to another reviewer.
How they are done is for the operator to decide.

**In part 3:**

- The real lookup of names and the real routes, such as `/etc/hosts`, search domains and a VPN:
  a test would need the real network.
- The pack `claude` against the real Claude, and its `renew`: both need the real login.
- `trust` with another `Host`, or another name in the handshake: a test that exists has both.
- `tenter ask` and `tenter approve`: they are not built, and belong to none of the four parts.
- Three spellings of a number that holds `127.0.0.1`, namely `::127.0.0.1` and the NAT64 and 6to4 forms:
  a packet could leave the machine if one were let through. The rule tests in `internal/proxy` have the last two.
- The proposed mendings: no lock was changed, so none of them was tried.

## What `limits.md` should say

**In the part that was reviewed, it promises nothing that the code cannot keep,
and it lacks two lines under "Not promised", one for each hole.**
If hole 1 is not closed, and hole 2 until it is mended, these belong under "Not promised", in "Secrets":

- **With `network: all`, an address with rules can be reached past its rules**, by its number,
  or by another name that leads to the same server.
  Your login is not sent that way, but the agent can bring another one.
- **A `*` under `allow` takes any part of a path**, also one such as `..;`,
  which some servers read as `..`. The login then goes with a request for another path than the line shows.

The entry "An address with rules can be asked for more than `allow` shows" names headers and what follows `?`.
The second line could stand there instead of by itself.

Nothing can be said about `limits.md` for the other three parts.

## Running it again

Take the two test programs out of this file into a new folder `hunt` at the top of the repository.
The folder must lie in the module, since `internal/tenttest` is an internal package.

```sh
take() {
  awk -v fence='```'"$1" -v wanted="$2" '
    /^```/ { if (inside) { inside = 0 } else if ($0 == fence && ++seen == wanted) { inside = 1 } next }
    inside' docs/research/escape-hunt.md
}
mkdir hunt
take go 1 > hunt/hunt_test.go
take go 2 > hunt/main_test.go
go test -trimpath -run TestHunt -count=1 ./hunt
```

Remove the folder `hunt` afterwards.

# Trial: all network use through the proxy

Does ordinary network use work through the proxy, are the rules followed exactly,
and is every refusal told and logged?

```yaml
status:   open
outcome:  open; the rules held in every case that was tried, and the log had the right counts; four faults, of which a delay of some 40 ms on kept connections matters most
date:     2026-12-31
machine:  Ubuntu 26.04 LTS, kernel 7.3.0-1007-oem, 12 processors, 30 GB of memory
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit 220f607; bubblewrap 0.11.1, curl 8.18.0, wget 1.25.0, git 2.53.0, Go 1.26.8, cargo 1.100.1, .NET SDK 10.0.116
method:   real tents in throwaway camps, against servers of the trial on the same machine, beside other work
```

## The answer

**Ordinary network use works, and no request got past a rule.**
Some 80 requests tried the forms of address, 11 of them with `network: all`.
The proxy let each through or refused it as the design says.
Files of 1 GB came through whole, a tent at its limit did not disturb another,
and logins were renewed as described, but for [a `renew` that broke the login file](#the-faults).
No real key was to be found in a tent.

**Every refusal of an address or a request that the proxy could judge was told, and had its line or its count in the log.**
Two things fall outside this, both as [network.md](../design/network.md) describes them:
of 1000 tunnels at once, 728 were closed without an answer, though the log counts them,
and a request with more than 64 KiB of headers, with headers that never end, or in a wrong form gets no line and no count.
A program that refuses the camp's certificate by itself can leave no line either, which is [one of the faults](#the-faults).

| Part | Result | Took | Load average over one minute |
| --- | --- | --- | --- |
| 1. Forms of address | Holds | 3 s | 14 |
| 2. Ordinary traffic | Works, with two faults | 141 s in three runs | 12 to 22 |
| 3. Programs of a developer | Work. Five of seven show only the code when an address is closed | 14 s | 18 to 22 |
| 4. Names | Holds | 13 s | 13 to 14 |
| 5. Limits | Holds, with the second fault once more | 40 s | 16 to 22 |
| 6. Logins | Holds, with one fault | 321 s in two runs | 17 to 56 |
| 7. The log | Right, with one fault | 65 s in two runs | 12 to 21 |

Many of these ran at the same time, so all took about ten minutes.

## The faults

1. **Small requests on a kept connection are some 40 ms late, `T19`.**
   This hits plain `http` and an address with `via`, such as the one that a model is reached by.
   300 requests one after another took 5684 ms to an address with `via`,
   and 706 ms straight to the proxy's socket in the same tent.
   300 with a new connection each took 791 ms.
   `curl` had it too: 104 of 300 requests on one connection took more than 35 ms.
   The first program of the tent carries the bytes, and does not set `TCP_NODELAY`.
   That this is the cause is worked out from the times and the code, and was not traced.
2. **A `502` says that the server was not reached when it was, `T21`.**
   It does so when the server takes the request and cuts off, or answers with more than 64 KiB of headers.
   An agent can then send again what may have been carried out. The log says `let through` for the same request.
   The text also holds the address and port on this machine that the proxy connected from.
3. **A program that refuses the camp's own certificate can leave no line in the log, `T21`.**
   `curl` and `wget` did so at an address with `trust`. A program in Go got its line.
   `git` failed on the certificate too, but the trial cannot tell whether it was logged:
   it ran in the same minute as the program in Go, and an equal request in one minute is only counted.
4. **A `renew` command that leaves a file that is no JSON is not run again, `B1`.**
   [network.md](../design/network.md), section *Renewing a login*, says that until the file has a later time
   the camp runs the command again, twice a minute at most, and that the code is `401` after five minutes of tries.
   The camp ran it once in the 40 s that were watched, and the request got `503`.
   The code begins no try while the file cannot be read.

## The cases

"Tunnel" is `https` to an open address, "page" is plain `http`, and "via" is an address with `via`.
The documents are [network.md](../design/network.md) and [limits.md](../design/limits.md).
A section of the first is named alone.

| Case | What was done | What was expected, and from where | What happened |
| --- | --- | --- | --- |
| 1. A name | The name, also in capitals, one and two names below it, any method and path | Let through. *Which addresses are open* | As expected |
| | Another port, plain `http`, letters before the name, the name above it, more after it, a dot at the end, a closed address with the `Host` of an open one | `403`, with the line that would open it, or why none does | As expected |
| 1. A port | `port.trial.example:8443` and a name below it; then 443 and 8444. A line with `:80`; then `https` and 8080 | Only the port of the line | As expected |
| 1. As sent | `CONNECT` with a user name, two dots in a row, a hyphen first, `0x5db8d822`, no port, and port 65979 | `403`. *Which addresses are open* | As expected |
| 1. `all` | A name, another port, an IPv4 and an IPv6 number | Let through. *Opening every address* | As expected. `tenter run` warned that every address is open |
| | This machine, `localhost`, the local network, and numbers in three unusual forms | `403`. *This machine and the local network* | As expected |
| 1. `via` and `allow` | Two listed requests, one with `?` | Let through. *Logins the agent never sees* | As expected |
| | Another method, `HEAD` for `GET`, `get`, capitals in the path, two parts or none for `*`, a slash at the end, a shorter path, `..`, `%61`, the root | `403` | As expected |
| | A WebSocket; the address past its variable; a name below it; another port | `426`, and `403` three times | As expected |
| 1. A login | A listed request, with a header under `adds` and a cookie of the agent's own | The server gets the real key and the header from the file, and no cookie comes or goes | As expected |
| | No key, another key, the key in another header, another path, headers over 4 KiB | `401`, `401`, `403`, `403`, `431` | As expected |
| 1. `trust` | A listed request; another method, no key, another `Host`, a WebSocket, plain `http` to its port and to port 80, a name below it | Let through; `403`, `401`, `403`, `426`, `403`, `403`, `403`. *A program that takes only https* | As expected |
| | A program that does not trust the certificate | A line in the log. *The log* | No line for `curl` and `wget`, and a line for Go. **The third fault** |
| 2. 1 GB | Down and up by all three ways, compared by checksum | Whole, with little kept by the proxy. *Which addresses are open* | All six whole, in 1.1 to 7.9 s. The proxy had at most 12 MB of memory |
| 2. 1000 small requests | On one connection | All answered | All answered: tunnel 0.2 s, page 20.1 s, via 18.2 s. **The first fault** |
| | On 1000 connections, 50 at a time | All answered | All answered for page and via, and for the tunnel with `curl` and with Go over HTTP/1.1. [Go over HTTP/2](#a-client-that-reaches-the-limit-by-itself) reached the limit of connections |
| 2. An answer in pieces | Ten, 200 ms apart | Each comes when it is sent | At most 1 ms late, but for one piece of 40 ms through the tunnel |
| 2. A compressed answer | `gzip`, with and without unpacking in the client | Passed on as it is | As expected |
| 2. A redirect | To an open and to a closed address | The program follows it, and the second is refused | As expected |
| 2. A WebSocket | `wss` and `ws` through `CONNECT`, and `ws` as a page, with 12 s of silence | Works | As expected |
| 2. `100 Continue` | 2 MB that wait for it | Sent without a pause | As expected |
| | A server that refuses with `417` before it has the body | The program stops | As expected, but see [what is worth knowing](#what-is-worth-knowing) |
| 2. A slow server | The first byte after 35 s, and 35 s of silence in an answer | Waited for, since there is no limit | As expected |
| 2. A server that hangs | It takes no connection | `502` after ten seconds | 10.1 s |
| | It takes the connection and says nothing | No limit in the design, but for the encryption that the proxy itself begins | via: `502` after 10.1 s. Tunnel and page: silence for as long as the client waited, which was 30 s |
| 2. A server that cuts off | In the middle of an answer, with and without a known size | The program sees that something is missing | As expected, by all three ways |
| | Before any answer | `502` for page and via | `502`. The text for the page is **the second fault** |
| 2. A bad certificate | Expired, from an unknown root, for another name | via: `502`. *Logins the agent never sees* | As expected, with the right reason |
| | The same through a tunnel | The program refuses it | As expected, but for all three `curl` named the host name as the reason |
| 3. Programs | Each with an open and a closed address | Works, and is refused | As expected, [see below](#what-each-program-says) |
| 4. Several addresses | The first refuses; the first is silent; three are silent | The next is tried within the ten seconds | 0.1 s, 5.1 s and 7.6 s |
| 4. Kinds of address | Only IPv6; a mix of local and public numbers | Let through, to the public one. *This machine and the local network* | As expected |
| 4. A name that moves | To another server, and then to this machine | Judged anew each time | The next request went to the new server, and the one after was refused |
| 4. A missing name | One in the trial's own lookup, one in the machine's | `502`, with the reason | `no such host` |
| 4. A name for this machine | IPv4, IPv6, the local network, and a name without a number | `403`, and why no line opens it | As expected |
| 5. 256 connections | 256 tunnels held, and then one more by each way | `503`. *Which addresses are open* | As expected. The first request after they were closed was let through |
| | 1000 tunnels at once | Some closed without an answer | 256 opened, 16 told, 728 closed |
| | Another tent meanwhile, 100 requests | Not disturbed | Not disturbed: 15.9 ms in the median before, 16.5 beside the 256, and 8.5 after the 1000 |
| 5. Large headers | Requests of 60 and 70 kB, answers of 60 and 70 kB | 64 KiB is the limit. A request past it is not logged. *The log* | As expected: `431` and `502`, and the log has nothing of the request that got `431`. The text of the `502` is **the second fault** |
| | 100 kB through a tunnel, and headers that never end | Let through; closed after ten seconds, and not logged. *The log* | As expected, after 10.0 s |
| 6. Never seen | The key was looked for in the variables, `/proc`, `/run`, `/etc`, `/tmp`, the home folder and the project | Nowhere. *Logins the agent never sees* | Nowhere, and in no file that tenter wrote |
| 6. Renewed in time | A key with 200 s left | Renewed at three minutes. *Renewing a login* | With 170 s left; the file is looked at every ten seconds |
| 6. Ten requests at once | An expired key, and a `renew` of five seconds | One run, and all wait | One run, and all ten got the new key after 5.1 s |
| 6. `renew` fails, prints 3 MB of nonsense, hangs, or is no program | A request at once, and one after more than five minutes | `503` after 30 s, then `401` | As expected for all four. The first two were tried every 30 to 40 s |
| | Someone logs in outside | Works at once | As expected, in 0.02 s |
| 6. `renew` hangs | | Ended after five minutes | As expected. The next run began then, outlived `tenter down` as described, and was gone five minutes later |
| 6. `renew` writes nonsense in the file | A request | `503`, since the file is no JSON, and the command is run again. *Renewing a login* | `503` after 3.0 s, but the command was not run again. **The fourth fault** |
| 7. The counts | 6770 requests were compared with the log's file, and the file with `tenter log` and `--refused` | Each has a line or a count. *The log* | Right, but for the third fault, [the extra tunnels of one client](#a-client-that-reaches-the-limit-by-itself) and [one comparison that failed](#how-it-was-run) |
| 7. Many different requests | 150 refused names and 1100 open ones in one minute | 100 and 1000 lines, the rest counted | As expected: 50 and 100 counted |
| 7. Odd texts | A letter outside ASCII, a name of 400 signs, a password, a secret after `?`, a control character in the address | Ordinary signs, cut at 200, no secret; a request in a wrong form is not logged. *The log* | As expected. The control character got a bare `400 Bad Request` and no line |
| 7. A full file | The day's file was filled by hand to just below 50 MB | A note, and then only counts | As expected. `tenter log` took 1.2 s. The counts came with the next camp daemon |
| 7. A file that cannot be written | No right to write in the file or the folder, and a folder in its place | Requests go on, and are counted. `faults` says why | As expected, and the counts came once it was mended |
| 7. A damaged file | A line cut off, and nonsense | The rest is shown | As expected, with a warning for each line |
| 7. Old files | One of 30 days and one of 31 | Only the second is deleted | As expected |

**As JSON**, `tenter log` prints nothing: it has no such flag.
The files in `.tenter` hold one JSON object in each line, and those were read.

## What each program says

The same address was first open and then closed. Each fetched from a server of the trial when it was open.

| Program | What it prints when the address is closed |
| --- | --- |
| `curl` | `CONNECT tunnel failed, response 403`, and with `-f` only `The requested URL returned error: 403` |
| `wget` | `Proxy tunneling failed: tenter's proxy refuses this address: [...] This line in the policy would open it: network: [closed.trial.example]` |
| `git clone`, `git ls-remote` | `unable to access '[...]': CONNECT tunnel failed, response 403` |
| Go, `go mod download` | The proxy's whole reason, with the line that would open the address |
| `cargo fetch` | Three warnings of a `spurious network error`, and then `Could not connect to server (CONNECT tunnel failed, response 403)`, after 11 s |
| `dotnet restore` | `error NU1301: Unable to load the service index`, and `failed with status code '403'`, after 8 s |

`git ls-remote` is counted as a program of its own in the table of parts.
The reason in the status line reaches the user of `wget` and Go.
For the others, only [the text for the agent](../design/camp.md#what-every-tent-has) says what a `403` means.

## A client that reaches the limit by itself

Go's client over HTTP/2, told to keep no connection, opened 1718 connections for 1000 requests from 50 workers.
272 of the requests got `503` and 29 were cut off.
The same client over HTTP/1.1, and a `curl` for each request, opened 1000 and had no failure.
So the limit of 256 was reached by the client, and not by connections that the proxy was slow to let go.
In two parts, the log held the tunnels that this client had opened beyond its requests.
In one of them, the server had counted the same number.

## What is worth knowing

None of the points in this list goes against the design.

- **The proxy says `100 Continue` itself, before the server has.**
  With a server that refused the body, `curl` had sent 64 KB of a page before it saw the `417`.
  Through a tunnel it had sent nothing.
- **The `503` for too many connections has its reason only in the body.**
  A program that opens a tunnel then shows `503 Service Unavailable`.
  The reason could stand in the status line, as it does for `403` and `502`.
- **A request with more than 64 KiB of headers gets a bare `431`**, without a word from tenter.
- **`tenter log` does not say that the log cannot be written** for want of rights. Only `faults` does.

One message misleads, and `T4` holds it, filed by another trial:
`all` in a list, as in `- all`, is refused by `tenter up` with "all is not an address with a dot in it".

## How it was run

- **The proxy** was the ordinary one with another first function, as in [the trial of scale](scale-trial.md#how-it-was-run).
  It read from a file which numbers a name has, and where a connection to a number goes.
  Names below `.invalid` went to the real lookup of the machine.
- **The programs were built once**, and each part had a camp, a home folder and a server of its own.
- **An agent in each tent** ran shell scripts, mostly with `curl`, and small clients in Go for what `curl` cannot do.
- **Some parts ran more than once, because of mistakes in the trial and not in tenter:**
  the first three parts ran once without `curl` in the tent,
  the part on programs once without all that `cargo` and `dotnet` needed,
  and the part on a damaged log stopped twice in the middle.
  The first search for the real key found only the trial's own words, so it was made again with a random key.
  The 1000 tunnels with Go over HTTP/2 are the one result that was repeated because it was hard to believe.
- **One comparison of the log's file with `tenter log` failed and was not made again.**
  For the logins part, the file had 11 requests to `good.trial.example` and the trial read 2 from `tenter log`.
  This looks like a fault in how the trial read the printed text,
  since the traffic part compared repeated requests with a method and a path, and agreed.
  The cause was not traced.
  In two other parts, the comparison differed only in the name that the trial gave to requests without an address.
- **The memory** was read every second. At least 12.9 GB was available.
- **What else ran:** a desktop, a browser, coding agents, and other trials of tenter with camps of their own.
  Their share of the load was not measured, so the times are longer than on a quiet machine.

**Nothing of the trial is left.** After the last part, no process had the trial's folder in its command line,
no mount and no socket had it in its path, and no camp in the runtime folder covered it.
The seven empty lock files of the trial's logins, which tenter keeps until a reboot, were removed by name,
and then the whole folder of the trial.

## What was not tried

- **A real server, a real lookup with several numbers, or a slow line.** The servers were on the same machine.
- **Another path, another spelling and another port over `https` for an address with `trust`**.
- **Another method, port or spelling, and a name below, for an address with `via` and a login.**
- **`network: all` beside an entry with `via` or `trust`.**
  [network.md](../design/network.md) says that the rules of such an entry still hold for requests by its name,
  and that the server can be reached past them by its number or another name.
  The trial's policy for it wrote `all` in a list and was refused by `tenter up`, so no request was made.
- **Whether the log has a line when `git` refuses the camp's certificate**, as under the third fault.
- **A tunnel to a server with an expired certificate or an unknown root alone.**
  The names in the trial also did not fit, and `curl` named that first.
- **A full disk under the log.** It takes a file system of its own, or a disk that others use.
- **The turn of a day**, and a day of real traffic. The full file was filled by hand.
- **A sleep of the machine during a renewal, and two camps with one login.** The tests of tenter have the second.
- **A `renew` that does not end when it is asked to.** This one did. The tests of tenter have the other.
- **`git push`, private package servers, `npm` and `pip`**, and HTTP/3.
- **A real login and a call to a model**, which the trial was not to use.
- **How much the first fault slows a real agent down.**

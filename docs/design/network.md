# Network

Part of [the design](README.md).

A tent has a network of its own that leads nowhere.
The only way out is the proxy, `tenter-proxy`, a program of its own that runs outside the tent.
[The camp daemon](camp.md#the-camp-daemon) starts one for the camp,
and it [ends with the daemon](rust.md#the-proxy-as-a-helper).
The proxy lets traffic through to the addresses that are opened, and refuses the rest.

## Which addresses are open

Those listed under `network`, in the policy or in one of its packs:

```yaml
network: [learn.microsoft.com, nrk.no]
```

- `nrk.no` covers the addresses below it too, such as `www.nrk.no`.
  An address must have a dot in it, so `com` is refused, and so is a number, such as `127.0.0.1`.
- An address is open on port 443, the one for encrypted web pages,
  unless the line names another, as in `example.com:8443`.
- An address that is not listed is refused with the code `403`, and the answer holds the line that would open it.
  For an encrypted address the reason stands in the status line too, right after the code,
  since few programs show the rest of an answer to `CONNECT`.
  There a line break becomes a space, each other sign that is not visible ASCII or a space becomes a question mark,
  and the reason is cut at 1000 signs.
  The same holds for the code `502`, when the server of an encrypted address without `trust` is not reached.
  Some programs, such as `curl` without `-v`, still show only the code,
  so [the text for the agent](camp.md#what-every-tent-has) says what a `403` means.
- Some addresses can be opened by no line, and the answer then says why and holds no line:
  a number, a name that leads to this machine or the local network, and a name in a form that `network` does not take,
  such as one with a dot at the end.
  The same goes for an address with [`via`](#logins-the-agent-never-sees), and the answer names its variable.
  A request over plain `http` to the port of an address with `trust` is refused,
  with a text that says to use `https`.
- Each request is judged by itself, by the address it asks for, and never by its `Host`.
- When the proxy cannot finish a check, or does not reach the server, it lets nothing through.
- When the proxy reaches the server but gets no whole headers of an answer to a request that it reads itself,
  the code is `502`, and the text says that the server may have carried out the request.
  The log says `let through`.
  A server with which the proxy agrees on no encryption counts as not reached, since no request was sent to it.
- A text with the code `502` never holds the address that the proxy connected from.
- **One tent cannot use up the proxy for the others:**
  - Each tent can have 256 connections open at once, over all its ways out, and gets the code `503` for the next one.
    When many more come at once, some are closed without an answer.
  - The headers of a request can take 64 KiB and ten seconds to send, and those of an answer 64 KiB.
    To an address with a login they can take only [4 KiB](#logins-the-agent-never-sees).
  - The proxy tries for ten seconds to connect to a server.
  - It keeps only a small part of a body or an answer that is not read.
    There is no limit on how long either is, or on how long a connection lives.

### Opening every address

```yaml
network: all
```

- Only the policy can say this, never a pack.
- Tenter says at the start of each tent that every address is open.
- Numbers are open too, in their ordinary form: `93.184.216.34`, but not `0x5db8d822`.
- The rules for [this machine](#this-machine-and-the-local-network)
  still hold, and those for [an address with rules](#logins-the-agent-never-sees) hold for requests by its name.

The agent can then send what it has read anywhere, and the log shows it only afterwards.

[`tenter learn`](packs.md#making-a-pack-with-tenter-learn) opens every address in its one tent too, whatever the policy says.
That tent has no login, and an address with rules is an ordinary one there.
The tents beside it reach no more than before.

### Reading is also sending

No setting lets the agent read a site without being able to send to it.
To read a page, it sends the address of the page,
and the address can hold data, as in `https://example.com/?d=<a file>`.
What decides is therefore which addresses are open.

### This machine and the local network

The proxy runs outside the tent, so it could reach a database on your machine, or the router at home.
It refuses every address that is not on the public internet,
and every address of this machine or of a network it is directly connected to, since those can be public too.
This holds also for `network: all` and `tenter learn`.

It checks a name against the list first, since looking up a name can itself send data.
Then it looks the name up, checks each number it gets, and connects only to one that passed.
An IPv6 number that holds an IPv4 number is judged by that one.
[limits.md](limits.md#secrets) names the local networks that it cannot know.

## How a program finds the proxy

Tenter's own first program in the tent listens on localhost, the tent's address for itself,
and carries the traffic to the proxy through [the tent's own socket](camp.md#what-every-tent-has).
Its port is fixed, and lies below those that Linux gives out by itself.
When the proxy does not answer, it gives the code `503`, with a text that says to try again in a few seconds,
and to run `tenter up` outside when that does not help.
When it cannot reach the proxy for another reason, such as a lack of open files,
the code is `503` too, and the text says that the tent has too many connections open.

Tenter sets `HTTPS_PROXY`, `HTTP_PROXY` and their lowercase forms to that local address,
and `NO_PROXY` and `no_proxy` to `localhost,127.0.0.1,::1`.
Most programs follow these variables. One that does not has no network.

## The log

The proxy logs what the tents ask for, both what it lets through and what it refuses. `tenter log` prints it, oldest first:

```text
TIME                 FOLDER        ADDRESS          RESULT
2026-12-25 09:41:07  webshop/cart  api.nuget.org    let through
2026-12-25 09:42:10  webshop/cart  example.com      refused, not listed
2026-12-25 09:42:31  webshop/cart  api.example.com  refused, not listed under allow (POST /v1/other)
2026-12-25 09:43:00  webshop/cart  example.com      refused, not listed (12 more in that minute)
```

- The folder is the one the program was started in, written from the name of the folder that the policy's `path` leads to.
- The address has its port when that is not 443.
- For an address with [rules](#logins-the-agent-never-sees) the method and the path stand there too, without what follows `?`.
  Other traffic is encrypted, so the log shows the site, but not the page or what was sent.
- A connection to an address with [`trust`](#a-program-that-takes-only-https) that ends before anything has come on it
  is logged as `refused, the connection ended before any request`.
  The program has then often refused the camp's certificate, as `curl` does without the file that the variable names.
- No header, body or key is ever in it.
  What the agent chose is written with ordinary characters only, and cut at 200.
- `tenter log --refused` shows each refused address once, with the reasons.
  For one that is not listed, it also shows the line of the policy that would open it, such as `network: [example.com]`.
- The log lies in `.tenter`, in one file for each day. A file older than 30 days is deleted.
- When something else than an ordinary file has the name of the day's file, the requests are only counted until it is gone.
  `tenter log` and the file `faults` in `.tenter` then say what to remove.

An agent could otherwise fill the disk, so not every request has a line of its own:

- Equal requests in the same minute get one line, and one more with their number when the minute is over.
- After 100 different refusals in a minute, or 1000 other requests, the rest from that tent are only counted, by outcome.
- When the file of a day holds 50 MB, the rest of the day is only counted.
- A request whose headers take more than 64 KiB, are cut off or have the wrong form
  names no address that the proxy can judge, and is not logged.
  Nothing of it is sent on.

[limits.md](limits.md#other) says what the log can then lack.

## Logins the agent never sees

A program that needs a login to work gets a false one, and the proxy puts in the real one on the way out.

![The agent sends a request with a false key. The proxy outside the tent reads the real login file, puts the real key in and sends the request to the server. A request that is not listed is refused, and the login file is closed to the tent](figures/login.svg)

A pack says how, as in [the pack `claude`](claude.md):

```yaml
network:
  - address: api.example.com
    via:     EXAMPLE_BASE_URL            # tells the program where to send its requests
    allow:   [POST /v1/run]              # the only requests let through
    login:
      file:    ~/.example/login.json     # your real login
      key:     token                     # where in the file the key stands
      header:  X-Example-Key             # the header the key goes in, when it is not Authorization
      adds:    {X-Account: account.id}   # more headers that are filled from the file
      expires: expiresAt                 # where it says when the key expires
      renew:   example renew             # what renews the file
```

- **An entry covers its exact address and port**, and not the names below it.
  For its name it goes before every other line, also `network: all` and a line that names an address above it.
  With `network: all`, the same server can be reached [past the entry](limits.md#secrets),
  by its number or by another name that leads to it.
  A plain line for the same address and port, or an entry for it that differs, stops the start. Equal entries count as one.
- **`via`** names a variable. Tenter sets it so that the program talks to the proxy, and the proxy to the address.
  The proxy always encrypts what it sends there, and checks the server's certificate against those of your machine.
  Each entry with `via` has a port of its own in the tent, and two addresses cannot name one variable.
  The variable cannot be one that tenter sets itself, or that stands under `env`.
- **`trust`** stands in place of `via`, for [a program that takes only an `https` address](#a-program-that-takes-only-https).
- **`allow`** lists requests, each as a method and a path.
  - `*` stands for exactly one whole part of the path, of at least one character, as in `GET /v1/items/*/content`.
    It takes a part such as `a;v=1`, but none that is `.` or `..`, or that has `.`, `..` or nothing before its first `;`.
  - The path is compared as it was sent. One with `%`, `//`, `\`, or a part that is `.` or `..`, matches no line.
    The same goes for a part with `.`, `..` or nothing before its first `;`, such as `..;`, `.;a=b` or `;x`,
    since some servers drop the `;` and what follows it, and then read another path.
    A line under `allow` with `//` or such a part is refused when the policy is read.
    What follows `?` is not compared, and is sent on.
  - `CONNECT` and `TRACE` cannot be listed. A request that is not listed gets the code `403`.
  - A request that asks for another protocol, such as a websocket, gets the code `426`, whatever its path.
    Programs such as Codex then go over to ordinary requests.
  - An answer that leads elsewhere is passed on, and never followed.
- **`login`** names a file in JSON. In `key`, `adds` and `expires`, a dot goes one level down.
  The proxy reads the file at each request, so a login renewed outside counts at once.
  It must be an ordinary file of at most 1 MiB.
  One that is not whole JSON is read again for up to a second, and then the code is `503`,
  or `401` once [tries to renew it](#renewing-a-login) have not helped.
  The text of that `503` says to try again, and that someone must log in outside the tent when that does not help.
  When the file is missing, `tenter run` says so, and requests get the code `401` until it is there.
- **`adds`** fills more headers with texts from the login file, so that they stay out of the tent.
  What the agent sent under such a name is dropped. When the file has no such text, the code is `503`.
  It cannot name `Host`, a header that frames or routes the message, or the key's own.
- **`renew`** is a command that is run outside the tents [when the key is about to expire](#renewing-a-login).
- **`expires`** points to seconds or milliseconds since 1970, to a date with a time zone such as `2026-12-25T09:41:00Z`,
  or to a key that is a JWT, a form of key that holds its own end.
  An end that cannot be read counts as passed.
  The end is compared with the clock of the machine at each request, and every ten seconds while a tent uses the file.
- `renew` needs `expires`. Both may be left out.
- An entry has `via` with `allow`, `via` with `allow` and `login`, or `trust` with `allow` and `login`.
  With any other combination no tent is made.

The false key is a random text of its own for each tent, of capital letters and digits.
The pack puts it where the program looks for the real one, with [`files`](packs.md#files-a-pack-puts-in-the-tent).

These rules protect the login:

- No line may open the real file, or a folder it lies in, however far up, also when `--write` or another line closes it.
  Otherwise no tent is made, and the line is named.
  Closing the file alone would not hold, since a renewal can put a new file in its place.
  Only a file under `files` may stand there.
- The real file must be your own, and be neither a link nor a file with a second name.
  Links in the folders above it are followed when the tent is made, and the proxy reads the path they led to.
- In requests by the entry's name, only the tent's own false key is accepted.
  One without it, or with its header given twice, gets the code `401`.
  The agent could otherwise bring a stranger's login, and store what it has read in the stranger's account.
- The real key goes into one header: `Authorization`, or the one that `header` names.
  The header holds one word, with at most one word before it, such as `Bearer`.
  The proxy replaces the whole word that the false key stands in,
  so a pack can give the false key another form, such as `<header>.<payload>.${false-key}`.
  A request with the false key in any other header gets the code `403`.
  A server that rejects such a header often repeats it in its answer, and would then give the agent the real key.
- A request whose first line and headers take more than 4 KiB gets the code `431`,
  before the login file is read. What follows `?` counts too.
  Some bytes that the proxy never sends on, such as spaces around a value, do not.
  The agent could otherwise pad a request until the server refused it for its size,
  and so measure how long the real key is.
  Many servers take at least 8 KiB, which leaves 4 KiB for the real key and the headers under `adds`.
- The proxy removes `Authorization`, `Proxy-Authorization`, `X-Api-Key` and `Cookie` from the request,
  but for the header that got the real key, and `Set-Cookie` from the answer, since a cookie can be a login.
- A real key that holds a space, a control character or anything outside ASCII is not sent, and the code is `503`.
- The real login goes only to the address in the same entry, and only with a request that `allow` lists.
- An encrypted connection to the entry's name would go past `allow`.
  The proxy refuses it for an entry with `via`, and ends the encryption itself for one with `trust`.

**Never list a request under `allow` whose answer holds a login**, such as one that fetches a new key: the agent reads the answer.
An address that sends back what stands in the key's own header gives the login to the agent too.
[limits.md](limits.md#secrets) names what else the proxy cannot hold back.

An entry with only `via` and `allow` puts nothing in, and passes the agent's headers on as they are.

### A program that takes only https

Some programs refuse the plain address on localhost that `via` gives them. Their entry has `trust` in place of `via`:

```yaml
network:
  - address: api.example.com
    trust:   SSL_CERT_FILE               # the variable that tells the program which certificates to trust
    allow:   [POST /v1/run]
    login:   {file: ~/.example/login.json, key: token}
```

The program then connects to the ordinary `https` address, and the proxy ends the encryption and judges each request inside.
The program accepts that, since the variable leads to a file in the tent
that holds the certificates your machine trusts and one of the camp's own.

- **The proxy ends the encryption only for the exact address and port of such an entry**, in the list of that tent.
  Traffic to every other address, also to names below it, is encrypted all the way, and the proxy cannot read it.
- The camp's private key lies in the camp's folder, never comes into a tent, and is gone with the camp.
  Only the proxy opens that file. It writes the certificate in another, which `tenter run` reads.
  Tenter installs the certificate nowhere outside the tents.
- The proxy checks the real server's certificate as for `via`.
- It speaks only HTTP/1.1, and refuses a connection or a `Host` that names another address than the entry.
- Several entries may name the same variable, since they all lead to the same file.
- `trust` needs a `login`: without one there is no reason to read the traffic.

### Renewing a login

The camp runs the command under `renew` when the key has three minutes left.
Claude renews nothing when it is asked much earlier.
Only a later time in the file shows that it helped, not its exit code.
Until then the camp runs it again, twice a minute at most,
also when the command has left a file that cannot be read, such as one that is not whole JSON.
A request for such a file waits as for an expired key.

The camp runs nothing for a file that is missing, or that could not be read before the camp's first try:
someone has logged out, or is writing the file.
A try counts only until the file is found missing or holds a renewed key,
and once no tent uses the file, only when it can have left the file unreadable.
A camp daemon that takes the place of another knows nothing of the tries before it.

**A request that comes after the key has expired** waits up to 30 seconds for a new one, and then gets the code `503`,
which makes a program such as Claude try again by itself.
The proxy asks the camp daemon to say when the file is renewed, and then reads the key itself.
When five minutes of tries have not helped, or there is no `renew`, the code is `401`,
with a text that says that someone must log in outside.
The camp then tries once every five minutes. A login renewed outside works at once.
The five minutes count only time in which the machine was awake.
The proxy keeps no idle connection to a server, so none is left over from before a sleep.

**A small process of tenter's own runs the command**, in a session of its own.
The camp daemon starts it, from [its own file](rust.md#the-renewal-of-a-login).

- It lives on when the camp daemon ends or is replaced, and when the camp is stopped.
  A command that is killed between fetching a new login and writing it loses the login.
- It holds a lock for each login file, which all your camps share, and reads the file again once it has the lock.
  Two camps therefore never renew one file at once.
- After five minutes in which the machine was awake, it asks the command and all that it started to end,
  and kills them ten seconds later. It holds the lock until the last of them has ended.

**What the command gets**

- The line is split at spaces and run without a shell. It gets no input, and what it writes is thrown away.
- It runs in an empty folder in `/run/user/<your number>/tenter`,
  so that it finds no file an agent wrote in the folders above it.
- It gets `HOME`, `PATH` and the variables under `env` of the file its entry stands in, and nothing else.
  For an entry in a pack, the values are those of the pack, also when the policy gives the tent others.
  When equal entries stand in several files, the first counts:
  the policy, and then the packs in the order the policy has them.
- All of this comes from the newest live tent of the camp that uses the file and has [the settled login](#settling-a-login).
  The command therefore renews the login of that tent's account, whichever terminal the camp was started in.
  Without such a tent, the camp does not renew the file.

**No agent decides what runs.** The command runs beside your real login,
so nothing it is started by, or finds by name, may lie where an agent can write.
That is every place which the policy or a pack of any live tent opens for writing, in all your camps,
also when `--write` leaves it out.

- The program is looked up in the whole `PATH` of the tent, before each tent is made and before each run.
  It is refused when it lies in such a place, or a link on the way to it does, or the program its first line names.
  `tenter run` then makes no tent, and names the place and the line or the tent that opens it.
- Before each run, folders are taken out of the `PATH` that the command gets:
  one that lies in such a place or is reached through one, one that is no full path,
  and one that holds a file open for writing, or a link that leads into such a place.
  So is one that holds a link that cannot be followed:
  one in a ring, one that leads to a name inside a file, one with too long a path,
  or one with a `..` after a missing name.
  A link to a name that is only missing does not take its folder out.
- A live tent of another version of tenter, or one whose record is damaged, may not tell where its agent can write.
  A tent that `v1.1.0` or an older version made counts as one that does not.
  While one lives, no login is renewed and nothing is [pushed](git.md#pushing).
  `tenter up` names it, and says to start it again.
  When it is a tent of the camp of that `up` and its `tent.json` is damaged,
  `up` fails and names the folder of the tent instead.
- A program that is not on the machine stops no tent. Tenter names it, and the login is not renewed.

The file `faults` in `.tenter` says why a login was not renewed.
Of a command that ran, it says that the login file did not get a later end, and which folders were taken out of `PATH`.
It also says when the empty folder of the command could not be removed, whether or not the file was renewed.
[limits.md](limits.md#what-runs-outside-later) says what this does not cover.

### Settling a login

A pack with a `login` line decides where your login goes, and `renew` runs a program outside the tents.
An entry with a `login` is therefore settled by `tenter up`, together with the `env` lines of the file it stands in.
`tenter up` shows each one that is new or changed, and asks. `tenter up --yes` shows it and goes on.
Where there is no terminal to ask in, it ends with [an exit code of its own](camp.md#the-commands).

- **A yes lasts over a reboot**, for the entry and the `env` lines beside it as they were when you said it.
  `tenter up` then asks only about an entry that is new or changed.
  - `tenter up` keeps [the lines you agreed to](rust.md#the-finished-list-in-its-file) in `.tenter`,
    and a checksum of them in `~/.tenter`. It keeps no login and no key.
  - What lies in `.tenter` counts only with that checksum.
    An agent can make a `.tenter` in a new folder, and a repository from someone else can hold one,
    but neither can say yes for you. [limits.md](limits.md#what-runs-outside-later) says what is left.
  - A project that is moved or copied has another path, so `tenter up` asks there.
- **`tenter down` takes every yes in the camp back**, and is the one way to do so.
  When no camp covers the folder you stand in, as after a reboot, it takes back what is kept for a project:
  the nearest one, in that folder or above it, whose `_tenter` has a kept yes and no camp.
  When the `_tenter` lies elsewhere, run `tenter up` first. It starts no tent, so no login is used meanwhile.
  When `tenter up` asks about a new or changed entry, only a yes starts the camp,
  and the `tenter down` after it takes that yes back together with the older ones.
- `tenter run` stops when an entry or an `env` line beside it is not as it was settled, and says to run `tenter up`.
  An entry that is gone stops nothing.
- [A command that runs outside](packs.md#commands-that-run-outside) is settled in the same question and kept in the same place:
  its line, and the full path of its program.
- So is [the address that a repository pushes to](git.md#pushing), when the policy lists `push`.
  `tenter up` shows the git folder of the repository and the address. Each push asks whether that address is settled,
  so a changed one stops only the pushes from that repository.
  A repository without an address is passed over, and `tenter up` warns about one whose address the door does not send to.
- When the files change while `tenter up` waits for the answer, it shows what is new and asks again.
- `tenter up` writes down anew what is settled each time.
  When what was written before cannot be read, nothing counts as settled, and it asks about every entry again.
  It says why once, before it asks, and tells a file from another version of tenter from a damaged one.
- A live tent keeps the entry it was started with.
  Before it asks, `tenter up` names each one whose entry, or an `env` line beside it, has been changed or removed.
  Its login is not renewed until a tent with the new entry runs.
  A command that has been changed or removed is refused to a live tent until it is started again.

Read such a pack before you use it when it comes from someone else. `tenter up` shows the login lines before it asks,
and `tenter show` prints them right after the packs once the camp is started, with `renew` and `trust`.

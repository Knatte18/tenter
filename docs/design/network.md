# Network

Part of [the design](README.md).

A tent has a network of its own that leads nowhere.
The only way out is the proxy, a program of tenter's that runs outside the tent.
It lets traffic through to the addresses that are opened, and refuses the rest.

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
  Many programs show only the code, so [the text for the agent](camp.md#what-every-tent-has) says what it means.
- Some addresses can be opened by no line, and the answer then says why and holds no line:
  a number, a name that leads to this machine or the local network, and a name in a form that `network` does not take,
  such as one with a dot at the end.
- Each request is judged by itself, by the address it asks for, and never by its `Host`.
- When the proxy cannot finish a check, or does not reach the server, it lets nothing through.
- Each tent can have 256 connections open at once, and gets the code `503` for the next one.
  The proxy also keeps only a small part of an answer the tent does not read.
  One tent can therefore not use up the proxy for the others.

### Opening every address

```yaml
network: all
```

- Only the policy can say this, never a pack.
- Tenter says at the start of each tent that every address is open.
- Numbers are open too, in their ordinary form: `93.184.216.34`, but not `0x5db8d822`.
- The rules for [this machine](#this-machine-and-the-local-network)
  and for [logins](#logins-the-agent-never-sees) still hold.

The agent can then send what it has read anywhere, and the log shows it only afterwards.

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
When the camp's program does not answer, it gives the code `503`, with a text that says to run `tenter up` outside.
When it cannot reach the program for another reason, such as a lack of open files,
the code is `503` too, and the text says that the tent has too many connections open.

Tenter sets `HTTPS_PROXY`, `HTTP_PROXY` and their lowercase forms to that local address,
and `NO_PROXY` and `no_proxy` to `localhost,127.0.0.1,::1`.
Most programs follow these variables. One that does not has no network.

## The log

The proxy logs each address, both those let through and those refused:

```text
2026-12-25 09:41  cart  api.nuget.org   let through
2026-12-25 09:42  cart  example.com     refused, not listed
```

- The third column is the folder the program was started in, seen from the policy's `path`.
- `tenter log --refused` shows each refused address once.
- Traffic is encrypted, so the log shows the site, but not the page or what was sent.
- The log lies in `.tenter`. Lines older than 30 days are deleted.

## Logins the agent never sees

A program that needs a login to work gets a false one, and the proxy puts in the real one on the way out.
A pack says how, as in [the pack `claude`](claude.md):

```yaml
network:
  - address: api.example.com
    via:     EXAMPLE_BASE_URL            # tells the program where to send its requests
    allow:   [POST /v1/run]              # the only requests let through
    login:
      file:    ~/.example/login.json     # your real login
      key:     token                     # where in the file the key stands
      expires: expiresAt                 # where it says when the key expires
      renew:   example renew             # what renews the file
```

- **`via`** names a variable. Tenter sets it so that the program talks to the proxy, and the proxy to the address.
  Traffic to other addresses is encrypted all the way, so only here can the proxy see each request.
- **`allow`** lists requests. Method and path must match a line exactly; what follows `?` is not compared.
- **`login`** names a file in JSON. In `key` and `expires`, a dot goes one level down.
  The proxy reads the file at each request, so a login renewed outside counts at once.
- **`renew`** is a command the camp runs outside the tents when the key has three minutes left.
  Claude renews nothing when it is asked much earlier.
  - Only a later time in the file shows that it helped, not its exit code.
    Until then the camp runs it again, twice a minute at most.
  - It runs in an empty folder in `/run/user/<your number>/tenter`,
    so that it finds no file an agent wrote in the folders above it.
  - It gets `HOME`, and the `PATH` and the pack's `env` variables from a tent that uses the file.
    It therefore renews the login of that tent's account, whichever terminal the camp was started in.
  - The line is split at spaces and run without a shell,
    and the program is [looked up as every program tenter starts outside](packs.md#programs).

  It runs once for each file, however many tents use it, and only while a tent does.
  A request that comes after the key has expired waits up to 30 seconds for it, and then gets the code `503`,
  which makes a program such as Claude try again by itself.
  When five minutes of tries have not helped, or there is no such line, the code is `401`,
  with a text that says that the login must be renewed outside. A login renewed there works at once.
- **`expires`** points to seconds or milliseconds since 1970, or to a date such as `2026-12-25T09:41:00Z`.
- `expires` and `renew` may be left out.
  `allow` without `via`, or `login` without both, is refused, and no tent is made.

The false key is a random text of its own for each tent.
The pack puts it where the program looks for the real one, with [`files`](packs.md#files-a-pack-puts-in-the-tent).

These rules protect the login:

- No line may open the real file, or a folder it lies in, however far up.
  Otherwise no tent is made, and the line is named.
  Closing the file alone would not hold, since a renewal can put a new file in its place.
- Only the tent's own false key is accepted, and a request without it is refused.
  The agent could otherwise bring a stranger's login, and store what it has read in the stranger's account.
- The proxy puts the real key where the false one stands, in whichever header that is.
  It removes `Authorization`, `Proxy-Authorization`, `X-Api-Key` and `Cookie` when they do not hold the false key.
- The real login goes only to the address in the same entry, and only with a request that `allow` lists.
- The proxy refuses an ordinary encrypted connection to that address, since it would go past `allow`.

A pack with a `login` line decides where your login goes, and `renew` runs a program outside the tents.
An entry with a `login` is therefore settled by `tenter up`.
When one is new or changed since then, `tenter run` stops and says to run `tenter up`, which shows it and asks.
`tenter up --yes` shows it and goes on.
Read such a pack before you use it when it comes from someone else. `tenter show` prints these lines first.

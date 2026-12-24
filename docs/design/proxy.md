# The proxy

Part of [the v3 design](OVERVIEW.md).

The proxy is the firewall for network traffic from the tent, where the agent itself chooses the address.
It is the tent's only way to the network, and it is closed until a pack opens an address.
What a [door](doors.md) does runs outside the tent, and does not go through it.

![Four requests: two are listed and go through, two are refused](figures/proxy.svg)

## Which addresses are open

Only those a pack lists under `network`. Tenter gathers them from all the policy's packs when the tent is made:

| Pack | When | Example |
| --- | --- | --- |
| A tool's ready-made pack | The tool always needs it | `api.nuget.org` in `dotnet.yaml` |
| A collection | Several projects want the same sites | `nrk.no` in `news.yaml` |
| `network`, right in the policy | Only this project needs it | `- network: [learn.microsoft.com]` |

`nrk.no` also covers the addresses below it, such as `www.nrk.no`.
When the proxy refuses an address, tenter prints the line that would open it.

Every open address is also a way out: the agent can send there what it has read.
A policy for a project with customer data should therefore list few of them.

A policy can ask for an open mode, where every address is let through and logged.
The agent can then send what it has read anywhere, and the log shows it only afterwards.

### Reading is also sending

There is no setting that lets the agent read a site but not send to it.
To read a page, the agent sends its address, and the address can hold data, as in `https://example.com/?d=<a file>`.
The traffic is also encrypted, so the proxy cannot tell the two apart.
What decides is therefore which addresses are open.

Anthropic's own web tools run on Anthropic's servers, so the proxy does not see which sites they reach.
They stay open, as a known limit:

- A search sends the search words to Anthropic, which already gets what the agent reads.
- Anthropic's `web_fetch` refuses an address that Claude made up.
  It accepts one that a command in the tent printed, so an agent can get around that.

Claude Code's own `WebFetch` seems to fetch the page from your machine, and so through the proxy.
The agent can then search the whole web, but open only the sites that are listed. This is not yet tried.

### The machine itself and the local network

The proxy runs outside the tent, so it could reach a database on your machine, or the router at home.
It therefore refuses every address that leads there, such as `127.0.0.1` or `192.168.1.1`, also in the open mode.
It looks up a name first and checks the number it gets, since a listed name can lead there too.
It then connects to that same number.

## The log

The proxy always logs each address, both those let through and those refused:

```text
09:41  api.nuget.org   let through
09:42  example.com     refused, not listed
```

Traffic is encrypted, so the log shows the site, but not the page or what was sent.
For an address with `allow`, it also shows the request, such as `POST /v1/messages`.

## Claude

The pack for Claude is an ordinary one, whose address has three settings:

```yaml
# claude.yaml
commands: [claude]
env:      [CLAUDE_CONFIG_DIR]    # which account folder Claude uses
write:    [~/.claude/projects, ~/.claude-account*/projects]    # transcripts
network:
  - address: api.anthropic.com
    via:     ANTHROPIC_BASE_URL
    allow:   [POST /v1/messages]
    login:   [~/.claude/.credentials.json, ~/.claude-account*/.credentials.json]
```

- `via`: the variable that tells the program where to send its requests.
  Tenter sets it in the room to the proxy's address, so Claude talks to the proxy, and the proxy to Anthropic.
- `allow`: [the only requests](#how-a-request-matches-allow) let through to that address.
- `login`: where the real logins lie, outside the tent.
  The agent gets a false login, and the proxy swaps in the real one.
- `*` covers every account on the machine, so the same pack works where the accounts have other numbers.

These are values, never code from a pack, because the proxy sees the real logins.

Three rules protect the login:

- **Only a false login is accepted.** A request without one, or with another login beside it, is refused.
  The agent could otherwise bring a stranger's login, and store what it has read in the stranger's account.
- **The real login goes only to the address in the pack**, on port 443, and never to one taken from the request.
  The proxy checks the request against `allow` before it touches the login.
- **A policy that opens the login file is refused**, and no tent is made.
  `read: [~/.claude]` would otherwise show the real login to the agent.

v1 swapped a login in this way, with answers from Anthropic through its proxy as late as 2026-12-19:

- The false login expires far ahead, so Claude never tries to renew it.
- The proxy reads the real login at each request, so one renewed outside counts at once.
  The renewal happens outside, through lym or an ordinary use of Claude.

### Where `allow` works

Traffic to an ordinary address is encrypted all the way, so the proxy sees the address but not the request.
`allow` and `login` therefore work only when the program can be pointed at the proxy with `via`, as Claude can.
On an address without `via`, tenter refuses them, makes no tent, and says why.

An address with `via` is reached in that way only.
The proxy refuses an ordinary encrypted connection to it, since that would go past both `allow` and `login`.

### How a request matches `allow`

The method and path must equal a line in `allow`, character for character:

| Request | With `allow: [POST /v1/messages]` |
| --- | --- |
| `POST /v1/messages` | let through |
| `POST /v1/messages?beta=true` | let through, since what follows `?` is not compared |
| `GET /v1/messages` | refused |
| `POST /v1/messages/../files` | refused |

There is no `*`, and the proxy never tidies a path before it compares.

### Many Claude accounts at once

Lym runs agents on several accounts at the same time in one tent.
Each account therefore has a false login of its own,
and the proxy sees from it which account a request belongs to:

| Agent | Account folder | False login | The proxy swaps in |
| --- | --- | --- | --- |
| A | `~/.claude-account1` | `false-1` | the real login of account 1 |
| B | `~/.claude-account2` | `false-2` | the real login of account 2 |
| C | `~/.claude-account1` | `false-1` | the real login of account 1 |

- Lym chooses the account for each agent, and moves an agent at a usage limit, as it does today.
  Tenter has no command for it.
- An agent's [room](OVERVIEW.md#one-tent-many-agents) holds only the folder of its own account,
  so it cannot spend another account's usage.

This is not yet tried.

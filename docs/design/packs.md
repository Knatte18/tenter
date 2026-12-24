# Policy and packs

Part of [the v3 design](OVERVIEW.md).

A policy is about one project or hub, and has two parts:

1. The files and folders the tent can reach, under [`write`, `read` and `exclude`](paths.md).
2. The packs, which say what the agent can do there.

![A policy holds files and folders, and a list of packs; a door is one type of pack](figures/packs-and-doors.svg)

Everything the agent can do comes from a pack: a program, an address on the network, or git.
A [door](doors.md) is one type of pack, and a policy lists it like any other.

## Where the files lie

```text
~/Code/webshop-hub/_bolt/_tenter/
  webshopT.yaml         policy
  packs/                packs made for this project
```

The folder is always named `_tenter` and is checked in where it lies.
It may lie anywhere, also inside the tent, where it is [hidden](paths.md).
In a lym hub it is `<hub>/_bolt/_tenter`; elsewhere, for example, at the top of the project.

Packs that many projects need come with tenter: `default`, `dotnet`, `claude`, `git`, and collections such as `news`.
One that is missing is added in tenter's own repository, so it reaches every project and machine.
A pack in the project's `packs` replaces the one from tenter with the same name.

## General packs

You fill these in right in the policy, for what only this project needs:

```yaml
packs:
  - commands: [jq]                    # single programs
  - scripts:  [./_bolt/scripts]       # folders with your own scripts
  - network:  [learn.microsoft.com]   # single addresses
  - env:      [EDITOR]                # single environment variables
```

When such a list grows long, or several projects need the same one, it becomes a ready-made pack.

### Environment variables

A run starts with only `HOME`, `USER`, `PATH`, `TERM` and `LANG`, which tenter sets,
and those a pack names under [`via`](proxy.md#claude).
Others come in through `env`, by name or with a value:

```yaml
- env: [EDITOR, DOTNET_CLI_TELEMETRY_OPTOUT=1]
```

- `EDITOR` gets the value it has where `tenter run` is started, so it can differ between runs in the same tent.
  When it is not set there, it is not set in the tent either.
- `DOTNET_CLI_TELEMETRY_OPTOUT` gets the value written here.
- The agent can read every variable that comes in, so never list one that holds a login.

## Ready-made packs

A ready-made pack is about one tool or one collection, is written once, and can serve many policies.
It is a file with as many of these lines as it needs:
`commands`, `write`, `read`, `exclude`, `network` and `env`.

```yaml
# dotnet.yaml
commands: [dotnet]
read:
  - /usr/lib/dotnet         # the SDK
write:
  - ~/.nuget/packages       # fetched packages
  - ~/.local/share/NuGet    # NuGet's cache
  - ~/.dotnet               # small files from the first use
network: [api.nuget.org]
```

These are the folders `dotnet` uses on one machine, but for `~/.nuget/NuGet`.
That one is left out because its `NuGet.Config` can hold passwords to private package sources.
The list is not yet tried in a tent.

A pack can also be only a collection of sites:

```yaml
# news.yaml
network: [nrk.no, bbc.com, reuters.com]
```

A site added there reaches every project that lists `news`.

- A pack cannot use another pack.
- It has no `path`, so its files and folders are full paths or bare names.
- One with a `type` is a [door](doors.md).
- The one for Claude is in [proxy.md](proxy.md#claude).

### Making one with `tenter learn`

`tenter learn` runs a tool once, sees what it uses, and proposes a pack:

```sh
tenter learn dotnet -- dotnet test
```

- The tool runs without the tent's limits, so use it only on a tool you trust, and never on an agent.
- `strace` shows the files it opens and the programs it starts.
  It is an ordinary Linux program that writes down what another program asks the kernel for, and it must be installed.
- It also lists files the tool looked for, such as `global.json`, and whether they were there.
  In a tent, a file that is not listed is missing, and the tool may then act in another way.
- The proxy lets every address through and writes it down.
- The result is only a proposal. You read it, remove what does not belong, and put it in `packs/` yourself.
  One run shows only what that run needed.
- It never proposes the whole of `/`, `~` or `~/.ssh`, and it warns about a file that looks like a login.

## Settings

Any pack in the list can have settings under it.
On a ready-made pack, each replaces the same line in its file, for this policy only:

```yaml
packs:
  - dotnet
  - claude
  - git:
      allow: [status, diff, log, show]    # may look, but not commit
```

`allow` says what may pass at one door or one address, and all else is refused there.
An address without it is open for everything.
Only [some addresses](proxy.md#where-allow-works) can have one.

## The `default` pack

`default` is always in, without being listed.
It holds what nearly every program needs, so that no other pack repeats it:

```yaml
# default.yaml
commands: [bash, ls, cat, rg, sed]
read:
  - /usr/lib/x86_64-linux-gnu    # shared libraries, such as libc and openssl
  - /etc/ssl/certs               # certificates
  - /usr/share/zoneinfo          # time zones
```

It stays narrow. All of `/usr/lib`, for example, would bring in the real git, from `/usr/lib/git-core`.

## Seeing it all together

`tenter show webshopT` prints the policy with every pack filled in, `default` included, and which file each line comes from.

## Commands

A command runs in the tent as in an ordinary terminal.
One that is not listed, such as `curl`, does not exist there.
A tool that needs nothing but itself is a name in the `commands` pack.

The agent runs as much code as it likes, all in the same tent.
A program it writes can do what `curl` does, but reaches only what the tent holds.
The list guides normal use; the tent is the wall.

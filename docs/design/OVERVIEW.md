# Tenter v3

A tent is a closed area on a Linux machine where a coding agent runs.
It starts empty: no files, no network, no commands.
A policy lists what comes in: files and folders, and packs that say what the agent can do there.
It works like a container, but with the real folders at their real paths.

| File | What it holds |
| --- | --- |
| [glossary.md](glossary.md) | What each word means |
| [paths.md](paths.md) | What the agent can read and change, and how names such as `.git` are protected |
| [packs.md](packs.md) | Policy and packs: the files in `_tenter`, the `default` pack, and what a command is |
| [doors.md](doors.md) | The packs where the work is done outside the tent: `git` and `socket` |
| [proxy.md](proxy.md) | The firewall for network traffic: addresses, the log, and Claude's login |
| [plan.md](plan.md) | What is built first, and what is not settled |

## Two ways out

![The agent in the tent, with two ways out: network traffic through the proxy, and doors that do work outside](figures/architecture.svg)

1. **Network.** The agent, or a program it starts, chooses an address.
   The [proxy](proxy.md) lets the traffic through or stops it.
2. **Doors.** The agent asks for something, and the work is done outside the tent.
   It gives no address and has no login, and nothing here goes through the proxy.
   There are [two classes of doors](doors.md).

## An example

The agent works in `webshop`, whose worktrees lie in the hub `~/Code/webshop-hub`, and reads `shared-lib`.

```yaml
# ~/Code/webshop-hub/_bolt/_tenter/webshopT.yaml
path:    ../..                         # seen from this file, so ~/Code/webshop-hub

write:   [.]                           # read and change
read:    [~/Code/shared-lib, ./_bolt]  # see, not change
exclude: [./webshop/private, .env]     # not available

packs:
  - claude
  - dotnet
  - git
  - news
  - commands: [jq]
  - scripts:  [./_bolt/scripts]
  - network:  [learn.microsoft.com]
```

```sh
tenter up webshopT --name M              # makes tent M from the policy
tenter run M cart                        # the script _bolt/scripts/cart, in M
tenter run M --in ./fix-cart -- claude   # any program, in the same tent
tenter down M                            # stops all that runs in M, and removes it
```

The agent can commit in every worktree in the hub, also ones made later,
and it can read the log of `shared-lib` but not commit there.

There is one policy for the whole hub, not one per worktree.
It lies in `_bolt`, which is a git repository of its own, so it is checked in and follows the hub to a new machine.

A name such as `dotnet` is a [ready-made pack](packs.md#ready-made-packs), a file written once.
The last three are [general packs](packs.md#general-packs), filled in right here.
Ordinary commands, such as `bash` and `ls`, come with the [`default` pack](packs.md#the-default-pack).

## Setting up a tent on a machine

Tenter needs Linux with AppArmor turned on.
Without it, tenter refuses to start and says what is missing; there is no weaker mode.

```sh
sudo tenter add ~/Code/webshop-hub/_bolt/_tenter
```

This is done once per machine and points tenter to the folder.
Tenter remembers where it lies, and loads the [name rules](paths.md#how-the-names-are-enforced), which is what takes `sudo`.
Nothing about the tent itself is stored outside the folder.

The policy decides what the tent opens, so read one from others with `tenter show` first.

## One tent, many agents

A policy is the recipe, and a tent is made from it.
A hub usually has one tent per machine, and all its agents run there, each in a room of its own.
`tenter run` makes the room, and it is gone when the program ends.

![Three rooms in one tent, which share folders, localhost and one proxy](figures/rooms.svg)

| Shared by the whole tent | Own for each room |
| --- | --- |
| The policy and the folders it lists | Processes |
| Localhost: one agent can start a server, and another can test against it | `/tmp` |
| The proxy and the doors | The environment |
| | The [Claude account](proxy.md#many-claude-accounts-at-once) |

- **When the program ends, all it started ends too.**
  An agent cannot see or stop what runs in another room.
- **Two rooms cannot use the same port**, since localhost is shared.
  A run that must be alone gets a tent of its own.
- **One policy can give several tents**, each with a name of its own.
  A tent cannot have the same name as a policy.
- **The policy is read once, when the tent is made.**
  To use a changed policy, make a new tent from it, start new agents there, and take the old one down when it is empty.
- **One background process per tent** holds the proxy and the doors, from `up` to `down`, however many rooms there are.
  It can start again while the tent lives, since every agent is without network until it does.
- **`tenter run` starts the program itself**, and never asks the background process to do it.
  The terminal, signals and exit code then work as without tenter,
  and whoever started the run can see, stop and limit it as an ordinary process.
- **The first process in a room is a small one of tenter's.** It starts the program and cleans up after it.
  The room also ends when `tenter run` is stopped.

### A room with less

The tent is the most any room can have. `--write` gives a room less:

```sh
tenter run M --write ./fix-cart --in ./fix-cart -- claude
```

- The agent can change `fix-cart`, and only read the rest of what the policy has under `write`.
- `--write` can be given several times. Each is relative to `path`, and must lie in something the policy lets the tent change.
- Lines under `read` and `exclude` count as before, and so do the folders the packs need, such as NuGet's.
- The [git door](doors.md#git) follows it too: the agent can commit in `fix-cart`, but not in the other worktrees.

### A tent for one run

For a single run, name the policy in place of a tent.
Tenter then makes a tent for that run, and removes it at the end:

```sh
tenter run webshopT -- claude
```

## A run

A run names a tent or a policy, and a script or a program.

**The policy** is the name of a policy file in a folder that has been added. Tenter never searches for one.

**A script** is an ordinary executable file in a folder the `scripts` pack lists:

```bash
#!/bin/bash
# ~/Code/webshop-hub/_bolt/scripts/cart
cd ~/Code/webshop-hub/fix-cart
exec claude
```

- A new script needs no change in the policy.
- The agent can run it too, as a command in the tent. A listed command wins over a script of the same name.
- It gives no new rights, since it runs in the tent.
- `scripts` does not open the folder. Under `read`, as here, the agent cannot change what `cart` does at the next run.

**A program** comes after `--`, and one of the policy's packs must list it.

**The folder** is the one given with `--in`, relative to `path`, or else the current one.
When the tent does not cover the current folder, it is `path`.

Code an agent wrote also runs in a tent when something else starts it, such as a gate.

## What every tent has

No policy can turn these off:

- **An empty environment.** Variables from your terminal do not come in, since they often hold logins.
  The [`env` pack](packs.md#environment-variables) lets single ones in.
- **No open files from outside.** Tenter closes the files that are open at the start, apart from the terminal itself.
  An open file would otherwise go past every rule for paths.
- **A fixed filter on system calls.** A system call is what a program uses to ask the kernel for something.
  The filter refuses dangerous ones that ordinary programs should not need, such as mounting a disk,
  or typing a command into the terminal the tent was started from.
- **No when in doubt.** When the proxy or a door cannot finish a check, such as after an error or a time limit,
  it refuses the request.

## Without lym

Tenter needs nothing from lym. In an ordinary repository, `_tenter` lies at the top and is checked in:

```yaml
# ~/Code/webshop/_tenter/webshopT.yaml
path:    ..
write:   [.]
read:    []
exclude: [.env]
packs:   [claude, dotnet, git]
```

One person makes it. Each colleague clones the repository, installs tenter, and uses their own Claude login:

```sh
sudo tenter add ~/Code/webshop/_tenter     # once
cd ~/Code/webshop
tenter run webshopT -- claude
```

They push from an ordinary terminal, outside the tent.

## With lym

Tenter is a general tool, and lym is one of its users.
Tenter gets a feature lym needs only when it is useful without lym too; for the rest, lym changes.

Lym runs outside the tent.
It makes one tent for the hub on the machine with `tenter up`, and starts each agent and each gate in it with `tenter run`.
Tests that need more than the agents may have, such as `git init`, run in a tent from a policy of their own.

It makes worktrees, merges, pushes and renews the login; inside, all of that would have to be open to the agents too.
Files it writes in the hub are seen in the tent at once, since the folders are the real ones.
An agent reaches lym through a [`socket` door](doors.md#socket).
Agents on [different Claude accounts](proxy.md#many-claude-accounts-at-once) can run at the same time.

## Promised

- The agent reads, changes and connects to only what the policy and its packs list.
- It never sees the real login.
- It changes a `.git` only through the git door, unless the policy puts `.git` under `write`.

## Not promised

A container with a mounted folder has these limits too.

- Agents can overwrite each other's files and delete uncommitted work, in the folders [both can change](#a-room-with-less).
- Agents in the same tent can reach each other's servers on localhost.
- What they read can be sent to Anthropic, or to any other listed address.
  Anthropic's own web tools can [carry some of it further](proxy.md#reading-is-also-sending).
- They can read a secret that was once committed, from `.git`, also when its file is under `exclude`.
  Secrets never belong in git, and whoever commits one must clean it out.
- They can change a build script or a shared package that later runs outside.
- They can disguise a repository as a folder `docs`, where plain git outside can run a command from it.
  `git config --global safe.bareRepository explicit` stops that, tried on 2026-12-22.
- A `socket` door is no safer than the program behind it.

A new special case becomes a line in a policy or a pack, or a known limit, never new code.
The yardstick: would that container have it too?

# The design of tenter

A tent is a closed area on a Linux machine where a coding agent works.
It starts with a few ordinary programs, none of your files and no network.
A file you write, the policy, lists what is opened.

The agent works with your real folders, at their real paths, and with your real package folders.
It should notice as little of the tent as possible, while the tent keeps the rest of the machine out of its reach.

| File | What it holds |
| --- | --- |
| [camp.md](camp.md) | Starting and stopping, and what every tent has |
| [paths.md](paths.md) | Which files the agent can read and change, and the names tenter protects |
| [packs.md](packs.md) | The policy, the packs, programs, scripts and variables, and how an agent asks for more |
| [doors.md](doors.md) | How to write a program that judges what an agent has run outside, with a whole one to begin with |
| [git.md](git.md) | How the agent commits and pushes |
| [network.md](network.md) | Which addresses the agent reaches, the log, and logins the agent never sees |
| [claude.md](claude.md) | The pack `claude`, which holds all that is special for Claude |
| [limits.md](limits.md) | What tenter promises, and what it does not |
| [plan.md](plan.md) | What is built first, what must be tried, and what is not settled |
| [rust.md](rust.md) | The program in Rust, which is all of tenter but the proxy: its modules, the forms of its files and messages, its libraries and its tests, and what Go and Rust both know |
| [tests.md](tests.md) | How each promise is tested |
| [glossary.md](glossary.md) | What each word means |

## An example

The agent works in the repository `webshop`, and reads the folder `shared-lib` beside it.
The policy lies in the repository, in a folder named `_tenter`:

```yaml
# ~/Code/webshop/_tenter/policy.yaml
path:    ..                    # seen from this folder, so ~/Code/webshop

write:   [.]                   # read and change
read:    [~/Code/shared-lib]   # see, not change
exclude: [.env, ./private]     # closed

packs:   [claude, dotnet, git]
git:     [add, commit]         # what the agent may change with git
network: [learn.microsoft.com]
```

```sh
tenter init ~/Code/webshop          # makes a first policy, which you then change to the one above
tenter up ~/Code/webshop/_tenter    # starts the camp: from now on, work here happens in tents
cd ~/Code/webshop
tenter run claude                   # makes a tent, and starts Claude in it
tenter down                         # stops every tent and the camp, and takes back every yes
```

- A **camp** is what the tents of one project share: the policy, the way to the network, and the way to commit.
- A **tent** is made for one agent when it starts, and is gone when it ends.
  A second `tenter run` makes a second tent in the same camp.
- A **pack** is a file that opens what one tool needs.
  `dotnet` opens the program, its package folders and the address the packages come from.

## How it is put together

![A camp with one tent: the agent reads and writes real folders, reaches the network through the proxy, and commits through the git door](figures/tent.svg)

Tenter is two programs: [`tenter`](rust.md), which you run, and `tenter-proxy`, which carries the network traffic of the tents.
`tenter` decides what a tent holds and makes it, and is also the camp daemon, which runs in the background for each camp.
It makes a tent with `bwrap`, a small program that most Linux systems have a package for.
`bwrap` gives the agent a file system that holds only what the policy opens, and a network that leads nowhere.

The agent has two ways out of the tent, and a third when the policy lists commands under `outside`:

1. **The proxy** lets network traffic through to the addresses the policy lists, and stops the rest.
   It is `tenter-proxy`, which runs outside the tent. The camp daemon starts it.
2. **The git door** takes `git add`, `git commit` and what else the policy lists to the git doorman outside,
   which runs them, since the agent itself cannot write in `.git`.
   The doorman is a part of the camp daemon. [One of your own](git.md#a-doorman-of-your-own) can take its place.
3. **The door process** runs [the listed commands](packs.md#commands-that-run-outside) outside, with all your rights,
   when the agent calls them by their names.

## What the machine needs

- Linux on the processor `amd64`. The filter on system calls has been tried on no other.
- A `bwrap` that has the option `--bind-fd`, as version 0.10 and newer do.
  Ubuntu 24.04 has it in its updated `bwrap` 0.9.0, but not in the one it was first released with.
- Leave for `bwrap` to make tents without `sudo`.
  Ubuntu gives it from version 25.04.
  On 2026-12-26, a tent of `bwrap` alone started without `sudo` on Ubuntu 26.04, with Ubuntu's limit on such tents turned on.
  On 24.04 an administrator turns on Ubuntu's own profile for `bwrap`, once per machine.
  The package `apparmor-profiles` holds it, from its updated version on, and `tenter up` prints the commands.
- Only for a policy with [the line `memory`](packs.md#a-limit-on-memory):
  `systemd-run` of version 253 or newer, a systemd of your user that may limit memory, and cgroup v2.
- `strace`, for [`tenter learn`](packs.md#making-a-pack-with-tenter-learn) alone.

`tenter up` makes a small tent first, and says what is missing when that fails.
There is no weaker mode for a machine that cannot make tents.

Tenter itself is installed in a folder you own, such as `~/.local/bin`, so an update takes no `sudo`.
Its two files, `tenter` and `tenter-proxy`, are built from the same commit and lie side by side there.
Without `tenter-proxy`, `tenter up` and `tenter run` say so.
`tenter up` also says when the two files do not fit together, or are built from different commits.

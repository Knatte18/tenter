# Policy and packs

Part of [the design](README.md).

A **pack** is a file that opens what one tool, or one purpose, needs.
The **policy** is written with the same lines but `cache` and `lock-files`, for what only this project needs,
and has four more: `path`, `packs`, `git` and `memory`.

| Line | What it opens | In a policy | In a pack |
| --- | --- | --- | --- |
| `path` | Nothing. Says where relative paths start | Yes | |
| `packs` | What the packs named there open | Yes | |
| `git` | [Commands of git](git.md#the-commands-of-the-door) that change a locked `.git` through the git door | Yes, with the pack `git` | |
| `memory` | Nothing. [Limits how much memory each tent may use](#a-limit-on-memory) | Yes | |
| `write`, `read`, `exclude` | [Files and folders](paths.md) | Yes | Yes, as full paths, and bare names under `exclude` |
| `cache` | [Folders with what a tool fetched or built](#caches), for writing | | Yes, as full paths |
| `lock-files` | [Lock files beside those folders](#lock-files), for writing. Makes those that are missing | | Yes, as full paths |
| `sockets` | [Folders with the sockets of programs outside](#a-program-outside-the-tent) | Yes | Yes, as full paths |
| `outside` | Nothing in the tent but the names. [Lists commands that the agent can have run outside it](#commands-that-run-outside) | Yes | Yes |
| `commands` | [Programs](#programs) | Yes | Yes |
| `scripts` | [Folders with scripts of your own](#scripts) | Yes | Yes |
| `network` | [Addresses](network.md), and [logins](network.md#logins-the-agent-never-sees) for them | Yes | Yes, but not `all` |
| `env` | [Environment variables](#environment-variables) | Yes | Yes |
| `files` | Nothing. [Puts ready-made files in the tent](#files-a-pack-puts-in-the-tent) | Yes | Yes |

- A line with nothing to list may be left out.
- The policy names its packs, and nothing more. To add something, write the line in the policy.
  To close a file or folder a pack opens, list it under `exclude` in the policy.
  To give a variable another value than a pack does, write it [under `env` in the policy](#environment-variables).
  To change or remove anything else, edit the pack.
  To leave a pack out of one tent, start it with [`--without`](camp.md#fewer-packs-for-one-run).
- A pack cannot name another pack.
- A key tenter does not know, a key given twice, and an anchor or alias, YAML's `&` and `*`, stop the start.
- A policy is saved as UTF-8.
  `tenter up` refuses [signs that readers of YAML take in different ways](rust.md#what-yaml-may-hold),
  and names the line and the sign, since an editor may not show it.
- Addresses and programs from all the files are added together, so several packs may name the same program, such as `jq`.
  A value under `env` in the policy wins over those of the packs.
  Two packs that give one variable different values stop the start, unless the policy gives it one.
  So do two different sets of rules for one address.
  So does a plain line for an address that has rules.
  So does a line that sets a variable tenter sets itself, and a name under `outside` that two files list.

## What belongs where

- **In [`default`](#the-default-pack)**, which is in every tent:
  small, ordinary programs that suit any project and need no network, such as `patch` and `unzip`.
- **In a pack of its own:** a tool that needs more than its program, such as folders, addresses or variables.
  `go`, `dotnet`, `rust`, `python`, `node` and `git` are such packs.
- **In a pack for a purpose**, such as `claude`: what the purpose needs, the ordinary programs included.
- **Under `commands` in the policy:** a single program that only some projects need, such as `make` or `jq`.
  Tenter ships no pack `dev` for these, since the name would not say what it opens.

Bundles, packs that hold what projects mostly take together, come later, once use shows which belong together.

## Where the files lie

```text
~/Code/webshop/_tenter/
  policy.yaml
  packs/
    default.yaml     shipped with tenter
    claude.yaml      shipped with tenter
    claude/          the files claude.yaml puts in the tent
    dotnet.yaml      shipped with tenter
    git.yaml         shipped with tenter
    news.yaml        your own
```

The folder is in git, so it follows the project to other people and machines.
Under someone else's policy, read the files in `_tenter`
before you say yes to the logins and [the commands](#commands-that-run-outside) that `tenter up` shows,
and look at the whole with `tenter show` before you start an agent.

### The first policy

`tenter init` makes `_tenter/policy.yaml` in a project that has no `_tenter`:

```yaml
# There are more keys, such as commands for programs and network for addresses. This page explains them all:
# https://github.com/Knatte18/tenter/blob/main/docs/design/packs.md
path:    ..
# An agent can change the git worktree that its tent is started in, or outside git the folder it is started in:
write:   ["${worktree}"]
# It can read the rest of the project:
read:    [.]
exclude: [.env]
# tenter add <pack> puts a pack in this list: claude, dotnet, git, go, node, python, rust
packs:   []
# What an agent may change with git, which needs the pack git. tenter add git writes both. The line can also list:
# rm, mv, restore, reset, checkout, switch, branch, tag, revert, cherry-pick, clean, merge, push, push-main
# git: [add, commit]
```

In a project that is one repository, an agent can change all of it.
In one that holds several worktrees, it can change [its own](paths.md#the-tents-own-worktree) and read the others.
A tent started outside git, such as at the top of a folder that holds the worktrees,
can change all of the folder it is started in.

The command asks nothing, and guesses nothing about the project, since you know which tools it needs.
It never changes a file that is there. Read the policy, change it, and run `tenter up`.

### Adding a pack

`tenter add` puts packs into the policy that is there:

```text
$ tenter add git
+ packs: [git]
+ git: [add, commit]
tenter: the lines above are now in /home/me/Code/webshop/_tenter/policy.yaml: read it before tenter up or the next tent, since a change holds from the next tent
```

- It takes the packs that tenter ships and your own in `packs/`.
  It refuses any other name, names those it knows, and then changes nothing.
- `git` also gets the line [`git: [add, commit]`](git.md#the-commands-of-the-door) when the policy has no line `git`.
  Every other pack only goes into `packs`.
- It changes the policy of the camp that covers the folder you stand in.
  Without such a camp, it finds the policy as [`tenter up` without an argument](camp.md#the-camp) does.
- **It overwrites nothing.** A pack or a line `git` that is there stays as it is, also `git: []`, and tenter says so.
  Comments and every other line stay too, [as with `tenter approve`](#when-an-agent-needs-more).
  When tenter cannot be sure of that, it changes nothing and prints the lines for you to write.
- No agent can use it, since a tent cannot change the policy.

### Packs shipped with tenter

`tenter up` copies `default` and those the policy names to `packs/`, where you can read them and change them.
`tenter run` copies one that is missing, such as `go` when you have just added it to the policy.
Tenter knows the checksum of every pack it has shipped, a number that shows whether the content was changed.
`tenter show` marks each pack that is not one of them.
What a tent holds is [worked out](rust.md#the-making-of-the-finished-list) from the policy and these packs.
A pack and the folder beside it, such as `claude.yaml` and `claude/`, count as one:
a change in either is a change of the pack.
`tenter up` compares each copy with the packs this tenter has shipped:

- A copy of an earlier version, which nobody has changed, is replaced.
- Any other copy is kept: you have changed it, or it comes from a newer tenter.
  `tenter up` puts its own version in `.tenter/packs/` and names both files, so that you can compare them with `diff`.
  It cannot tell which of the two is newer.

A pack is a file and a folder, so replacing it takes two moves.
When tenter is stopped between them, the next `tenter up` or `tenter run` finishes the move before it reads the packs.
`tenter show` changes nothing, so it stops and says to run `tenter up`.

## Examples

```yaml
# go.yaml
commands: [go, gofmt]
read:     [/usr/lib/go-*, /usr/share/go-*]
cache:    [~/go/pkg/mod, ~/.cache/go-build]
network:  [proxy.golang.org, sum.golang.org]
```

Some large modules, and newer versions of Go itself, come from `storage.googleapis.com`.
The pack leaves it out, since anyone can store files there.
Run `go mod download` once outside the tent for these, and the tents find them in the shared folder.

```yaml
# dotnet.yaml
commands: [dotnet]
read:     [/usr/lib/dotnet, ~/.dotnet/tools]
cache:    [~/.nuget/packages, ~/.local/share/NuGet]
network:  [api.nuget.org]
env:      [NUGET_SCRATCH=~/.local/share/NuGet/scratch]   # where NuGet keeps its locks
```

NuGet otherwise keeps its locks in `/tmp`, which each tent has for itself.
Two tents that fetch the same package at once could then break it.

```yaml
# rust.yaml
commands: [cargo, cargo-clippy, cargo-fmt, clippy-driver, rustc, rustdoc, rustfmt, cc, c++, as, ld, ar]
read:     [~/.rustup, /usr/lib/rust-*, /usr/lib/rustlib, /usr/include, /usr/lib/gcc, /usr/libexec/gcc]
cache:    [~/.cargo/registry]
lock-files: [~/.cargo/.package-cache, ~/.cargo/.package-cache-mutate]   # made, empty, when they are missing
network:  [index.crates.io, static.crates.io]
```

- All tents and the cargos outside share cargo's two lock files, so they wait for each other when they fetch at once.
- Nothing else in `~/.cargo` is in the tent but the listed programs.
  Cargo there reads neither your `config.toml` nor your login.
  What the project needs can stand in a `.cargo/config.toml` of its own.
- A `rust-toolchain.toml` works when its toolchain is installed.
  Install toolchains and their parts outside, since `~/.rustup` is read-only.
- A dependency from a git repository needs a `network` line in the policy, and each tent fetches it anew.
- A crate that looks for a library of the system may need more lines, such as `commands: [pkg-config]`.
- `/usr/lib/rust-*` is where Ubuntu's own packages put Rust, and `/usr/lib/rustlib` is where others do.
  The pack has been tried only with Rust from `rustup`.

```yaml
# python.yaml
commands: [python3, python, uv]
read:     [/usr/lib/python3*, /usr/lib/ssl, ~/.local/share/uv/python]
cache:    [~/.cache/uv-tents]   # never ~/.cache/uv, whose files are also those of your own tools
network:  [pypi.org, files.pythonhosted.org]
env:      [UV_CACHE_DIR=~/.cache/uv-tents, UV_LINK_MODE=copy, UV_PYTHON_DOWNLOADS=never]
```

- The pack is for `uv`. Whoever wants `pip` adds it to the policy or to a pack of their own.
- **The tents have a cache of uv for themselves**, which they all share.
  uv links the files of its cache into the tools it installs, and `uvx` runs programs from there,
  so an agent that could write in `~/.cache/uv` could change programs that you run.
  A uv outside shares the tents' cache when you set `UV_CACHE_DIR` to it there, with the same risk.
- Tools such as `ruff` and `pytest` come from the project, as with `uv add --dev ruff` and `uv run ruff check`.
  Those you have installed for yourself are not in the tent.
- Install Pythons outside, with `uv python install`, since their folder is read-only.
- A `.venv` holds full paths, and works both in the tent and outside.
  [limits.md](limits.md#what-runs-outside-later) says what an agent can do through one that uv made outside.
- **Many worktrees can share one copy of each package**, with [links in place of copies](#links-in-place-of-copies-for-uv).
- `uv.toml` and `.pypirc` in your home folder are not in the tent. What the project needs can stand in its `pyproject.toml`.
- A package that is built from C needs a compiler too, such as `commands: [cc, as, ld]`, and the headers under `read`.

```yaml
# node.yaml
commands: [node, npm, npx]
read:
  # npm as fnm and nvm install it. The file etc/npmrc beside lib can hold a login, and stays closed.
  - ~/.local/share/fnm/node-versions/*/installation/lib
  - ~/.nvm/versions/node/*/lib
  # npm from the system's packages, and where the system's Node looks for certificates
  - /usr/lib/node_modules
  - /usr/share/nodejs
  - /usr/lib/ssl
cache:   [~/.npm/_cacache]   # never ~/.npm/_npx, which npx runs programs from
network: [registry.npmjs.org]
```

- It serves TypeScript too: `tsc`, `vitest` and the like come from the project's `node_modules`, as with `npx tsc`.
- The tent has the Node that your shell finds where `tenter run` is started.
  Choose another version outside, as with `fnm use`. `npm install -g` is refused in the tent.
- A version manager that keeps npm elsewhere needs a `read` line in the policy for that folder.
- `.npmrc` in your home folder is not in the tent. What the project needs can stand in an `.npmrc` of its own, without a login.
- A package that fetches more while it is installed, such as a browser for tests or the headers of Node from `nodejs.org`,
  needs a `network` line in the policy.
- **Other package managers are left out.** Each needs a pack of your own with its program, its folders and its addresses:
  - `pnpm` links the files of its store, `~/.local/share/pnpm/store`, into every project.
    Give the tents a store of their own, as the pack `python` does for uv. It uses the same address as npm.
  - `yarn` keeps its cache in `~/.cache/yarn` or `~/.yarn/berry/cache`, and its older versions use `registry.yarnpkg.com`.
  - `corepack` keeps the managers it has fetched in `~/.cache/node/corepack`. Open that folder only under `read`, since it holds programs.

```yaml
# news.yaml
network: [nrk.no, bbc.com, reuters.com]
```

The package folders are your real ones, so nothing is fetched twice, and a build outside finds what the agent fetched.
The cache of uv is the exception:
the tents have one of their own, so a package is fetched once for them and once outside.
[limits.md](limits.md) names the cost.
A shipped pack never opens a folder your shell finds programs in, such as `~/.dotnet/tools`, for writing.
The agent could otherwise replace a program you run yourself.

### Links in place of copies for uv

The pack `python` has uv copy each package into every `.venv`.
With this line in the policy, each `.venv` holds links to the files in `~/.cache/uv-tents` instead:

```yaml
env: [UV_LINK_MODE=symlink]
```

Remove each `.venv` from before, and run `uv sync` in a tent to make it anew.
A `uv sync` outside does not get the line of the policy, so it gives no such links.

- A large `.venv` then takes about a twentieth of the space.
- **What an agent changes in a package in its own `.venv` changes at once in every project that shares the cache**,
  also in those you run outside a tent.
  Choose links only where you trust all the agents alike.
- **`uv cache clean` breaks every such `.venv`**, and so does removing the cache.
  `uv sync` does not notice, and `uv sync --reinstall` in a tent, in each project, mends it.
- A tent can take longer to start when the project holds many links.

[The trial](../research/uv-link-mode-trial.md) has the measurements.

## A limit on memory

```yaml
memory: 8G
```

Each tent may then use 8 GiB of memory at most. Without the line there is no limit, and `tenter init` writes none.

- **The value is a whole number above 0 and a unit**, `M` or `G`, such as `500M` or `8G`. `1G` is `1024M`.
- **Each tent has the whole limit for itself.** It is not shared by the tents of the camp.
- **All programs in the tent count**,
  and so does what they write in `/tmp` and in the home folder outside the opened folders, since that lies in memory. The tent gets no swap, so that swap gives no way round the limit.
- **At the limit, the kernel ends a program in the tent**, most often the one that uses the most, and the others go on.
  A file in `/tmp` is not removed by that, so a full `/tmp` stays full until a program in the tent removes the file.
- **`tenter run` says at the end** that the limit was met, how many programs were ended, and which line to change.
  `tenter show` names the limit, or says that there is none.
- **A tent never gets more memory than the program that started it.**
  When `tenter run` is itself under a lower limit, such as that of a service, the tent gets that one.
  The two are then counted apart, so the tent and what else the service runs can each use as much.
  Only a hard limit of the starter counts, `memory.max`, and not one that slows it down, `memory.high`.
- **The user's systemd sets the limit**, and no `sudo` is needed.
  When it cannot, `tenter up` and `tenter run` refuse with the reason:
  a tent never runs without the limit that the policy asks for.
  Take the line out to start tents without a limit. In a container such as Docker, set the limit on the container.
- **A tent with the line ends when the user's systemd does**, as at the last logout without `enable-linger`.
- **The line adds a little to the time a start takes, and more when many tents start at once.**
- No line may then open `/sys` or the groups in `/sys/fs/cgroup` for writing, since an agent could leave its group there.
- A changed line holds from the next tent, like every change of the policy.

[limits.md](limits.md#other) says what is not counted.

## Caches

A `cache` line in a pack opens a folder for writing, by the same rules as `write`,
and tenter does not search the folder for [the names it protects](paths.md#names-tenter-protects).
Full Go caches hold over a million names,
and [searching them](../research/tent-start-time-rust.md) took nearly all the time of a start.

- **A `.git`, `_tenter` or `.tenter` in a cache is neither locked nor closed**, and a new one is not named when the tent ends.
  [limits.md](limits.md#what-runs-outside-later) says what that means.
  Only the camp's own `_tenter` and `.tenter` stay locked and closed there,
  and those in what the policy, or a pack under `write` or `read`, opens there.
- **List only a folder that holds nothing but what a tool fetched or built**, and never one where you keep code.
- **The policy wins.** What a line of the policy opens is searched,
  also when it lies in a cache, when a cache lies in it, and when it is the same folder.
- What a pack opens under `write` or `read` inside a cache is searched too.
- What a line closes in a cache stays closed.
- `tenter show` lists the caches that are not searched, and `tenter show <path>` says when a path lies in one.
- A policy with a `cache` line is refused. `write` opens a folder there.

`tenter up` keeps a shipped pack that you have changed, so such a copy gets no `cache` line by itself.
Move its folders from `write` to `cache` to make its tents start faster.

### Lock files

Some tools keep a lock file beside a cache, and two that fetch at once wait for each other by it.
A tent shares such a file only when it is there at the start, so a `lock-files` line in a pack has it made:

- **A missing file is made, empty, before the tent starts.** It stays when the tent ends.
- **A file that is there is left as it is**, and is open for writing.
- **No folder is ever made in its place.**
  When something other than an ordinary file lies there, such as a link,
  or another line makes a folder there, the start is refused.
- Each line names one file, without a `*`.
  It must lie directly beside a folder that the same pack lists under `cache` without a `*`,
  and the part before the last name must be written the same way in both.
- A policy can close the file with `exclude`, as anything else a pack opens. A missing one is still made.
- A policy with a `lock-files` line is refused.

[limits.md](limits.md#other) says what this lets a pack make outside.

## Programs

A program is in the tent when a `commands` line names it, or when it lies in a folder that another line opens.

- The name is looked up as your shell does it, in the folders of the `PATH` that `tenter run` is started with,
  but in those that an `exclude` line covers after the others, and in those under [`scripts`](#scripts) last.
  A stand-in for a program therefore never takes the place of the real one when an `exclude` line covers its folder.
  This holds for every folder below an excluded one, also one that a more precise line opens again.
  A program that lies only in an excluded folder is still found.
  The tent holds the program at the same path, and at every link on the way to it.
- `PATH` in the tent has the folders where a listed program was found first, in the order they were looked in.
  The other folders of your `PATH` that the tent has come next, then those under `scripts`,
  and last a folder of tenter's own that holds only `tenter`, for [`tenter ask`](#when-an-agent-needs-more).
  Before them all comes the folder with the names of [the commands that run outside](#commands-that-run-outside),
  when there are any.
- A name with a `/` in `tenter run` is a path, and the tent must open it.
  Only `git` [lies elsewhere](git.md#what-happens-to-a-command).
- Files beside the program, such as Go's standard library, are listed under `read` in its pack.
- A listed program that is not on the machine [is skipped](camp.md#the-check-before-the-start).
- When `tenter run` is given a program that is on the machine but not in the tent,
  it names the policy file and the line to add, such as `commands: [make]`,
  or `packs: [go]` for a program with a shipped pack of its name.
  When that pack was left out of the tent with `--without`, it says so instead.
- `bwrap`, `git` and the program in [`renew`](network.md#logins-the-agent-never-sees),
  which tenter starts outside the tents, are never taken from a folder the policy or a pack opens for writing,
  since an agent could have put them there.
  No tent is made while one of these programs, or `tenter` or `tenter-proxy`, lies in such a folder,
  also when `--write` leaves the folder out.
  For `git`, this holds also when the policy does not list it.
  For a policy with the line [`memory`](#a-limit-on-memory), it holds for `systemd-run` too.
  For a program of `renew`, the program that its first line names counts too,
  and so do the folders that other live tents have open for writing.

The list guides ordinary work, and is not the wall.
The agent can write a program that does what `curl` does, but that program too reaches only what the tent opens.

### The `default` pack

`default` is always in, without being listed.
It holds the ordinary programs, so that no project lists them:
those of coreutils, such as `ls`, `cat`, `cp` and `mkdir`, and those of findutils, grep and diffutils,
and `bash`, `sh`, `env`, `sed`, `awk`, `tar`, `gzip`, `unzip`, `patch`, `ps` and `rg`.
Under `read` it has what nearly every program needs: shared libraries, languages, terminals, certificates and time zones,
and never all of `/usr` or `/etc`.
It also has the folder `/usr/lib/cargo/bin/coreutils`, where Ubuntu 26.04 keeps the programs of coreutils as names of one file.
Opened as a whole it is one mount and not one for each name, so [a tent starts faster](../research/tent-start-time-rust.md).
This opens every name in the folder, also those not listed under `commands` and those the system puts there later.
Only `root` can put anything there. On a system without the folder, the line is skipped.
Network tools such as `curl` are left out.

### The pack `git`

`git` opens the program and the two folders it needs, `/usr/lib/git-core` and `/usr/share/git-core`.
When a worktree belongs to a repository outside the open folders,
it also opens [that repository's git folder](git.md#worktrees) for reading.

With the pack alone, the agent can only read where `.git` is locked.
The line `git` in the policy lists the commands that change it, as in `git: [add, commit, restore, switch]`.
[git.md](git.md#the-commands-of-the-door) says what each word lets in.

`push` lets the agent [push the branch that is checked out](git.md#pushing). No pack and no `tenter add` writes it.
The pack does not hold `gh`, since `gh` has a login that an agent could use for anything on GitHub.

## Scripts

`scripts` names folders with executable files of your own:

```bash
#!/bin/bash
# ~/Code/webshop/scripts/cart
cd ~/Code/webshop/cart
exec claude
```

With `scripts: [./scripts]`, `tenter run cart` runs it in a tent.

- The line also opens the folder for reading. A new script needs no change in the policy.
- The agent can change the scripts when `write` covers the folder. `tenter run` starts them only in a tent.
- The agent can run the scripts too.
- A program under `commands` wins over a script of the same name, both in the tent and for `tenter run`.

## Environment variables

Tenter sets `HOME`, `USER`, `PATH`, `TERM` and `LANG`,
and those that [lead to the proxy](network.md#how-a-program-finds-the-proxy).
`env` lets in others, by name or with a value:

```yaml
env: [EDITOR, DOTNET_CLI_TELEMETRY_OPTOUT=1]
```

- `EDITOR` gets the value it has where `tenter run` is started. When it is not set there, it is not set in the tent.
- A `~` at the start of a value stands for your home folder.
- **A value in the policy wins over the one a pack gives the same variable.**
  `tenter show` prints the value that holds, with the line of the policy and the line of the pack that it takes the place of.
  A name without a value wins only when the variable is set where `tenter run` is started.
- Neither the policy nor a pack can set a variable that tenter sets itself.
- The agent can read every variable that comes in, so never list one that holds a login.

## Files a pack puts in the tent

Some programs look for a file that the tent should not have, or should have in another form.
`files` puts one in, made beforehand:

```yaml
# example.yaml
files:
  ~/.example/login.json: false-login.json    # place in the tent: file in packs/example/
```

- Each tent gets a copy of its own. It is gone with the tent, and nothing outside changes.
- The agent can change its copy in the home folder, in `/tmp` and in an open folder.
  A copy elsewhere, such as in `/etc` or a closed folder, is read-only.
- The copy wins over every other line for that place, but cannot lie in a `_tenter` or `.tenter`.
- A place in a folder that a line opens must already hold a file outside, which the copy then covers.
  Otherwise no tent is made, and the line is named, since the copy would leave an empty file in your real folder.
- Two lines that put different files in one place stop the start.
- The real [login file](network.md#logins-the-agent-never-sees) can never be the file that is put in.
- Three words are filled in when the tent is made. The first two work nowhere but in such files:
  - `${false-key}` is the tent's own [false key](network.md#logins-the-agent-never-sees).
    In a tent without a `login` it stops the start.
  - `${via:NAME}` is the address that the variable `NAME` gets, for a program that reads its address from a file.
    When no entry in the tent has that name under `via`, it stops the start.
  - `${repository}` is the top folder of the repository `tenter run` is started in.
    In a worktree it is that of the repository's main checkout, or the bare repository's own folder.
    Outside a repository it is the folder itself.
- For a policy, the files lie in `_tenter/files/`.

## Commands that run outside

An agent can have a command run outside its tent when the policy or a pack lists it under `outside`:

```yaml
outside:
  start-db: docker start testdb    # a fixed command: what the agent adds is refused
  queue: {doorman: my-queue}       # the doorman gets the agent's words, and says yes or no
```

In the tent, the agent runs `start-db`, or `queue add nightly`. `tenter outside start-db` does the same.
Output, errors and the exit code pass as if the command ran in the tent, and so does input, with one difference:
a call takes all the input it can get, also when the command reads none.
In a loop that reads a list, the agent must therefore put `< /dev/null` after the call,
or the loop ends after its first round:

```sh
while read -r word; do start-db < /dev/null; echo "$word"; done < words
```

[doors.md](doors.md#what-a-command-gets) says what a command gets, and when it ends.

**The command runs with all your rights.
When it runs a file that the agent can change, such as a test script in the project,
the agent can in practice do anything outside.**
The entry `tests: make -C /home/me/Code/shop test` is such a mistake:
the agent changes the `Makefile` in `shop`, calls `tests`, and its own lines run as you.
For such a file, list a command that starts a tent of its own,
such as a script of yours that goes to the project and runs `tenter run make test`.

- The name is what the agent calls the command by, and only a name that is listed can run.
  It is found through `PATH`, so it works in a shell, in a script and from any program.
  Only a name that the shell has itself, such as `test`, needs `tenter outside` there.
- The name wins over a program of the same name in the tent, also for `tenter run`.
  `tenter show` and the agent's own text, `/etc/tenter`, name the program that it hides,
  and the agent can still start that by its full path.
- The name `tenter` is refused, since the agent would no longer find `tenter` itself.
- There is no shell. The line is split into words at each space, once, when the policy is read.
  Quotes, `\` and `${` are refused, and a sign such as `|` or `$` is passed on as it stands.
  For more than words, write a script of your own and name that.
- The first word is the name of a program, or its full path.
- With `doorman`, what the agent adds comes last, as separate words, and tenter judges none of it:
  the program must be one you wrote to judge what it gets. [doors.md](doors.md) shows how.
- The command can read what the policy closes to the agent,
  so list none that prints a file the agent names.
- `/tmp` in the tent is not `/tmp` outside. The agent sends contents on standard input.
- An entry named `git` [takes the place of tenter's own doorman for git](git.md#a-doorman-of-your-own),
  and must have the form with `doorman`. In the tent, `git` stays git.
- An agent that shares files with another tent can have the agent there ask for a command that its own tent lacks.
- `tenter up` finds the program in your `PATH` and keeps its full path.
  It refuses a program that lies where a tent of the policy can write, as for [`renew`](network.md#renewing-a-login).
  When there is no such program, it warns.
- A new or changed entry needs your yes in `tenter up`, [the same way as a login](network.md#settling-a-login),
  and the yes lasts as long. It is to the line and the path of the program.
  A new version of the program at that path asks nothing.
- `tenter show` lists the commands of a tent.
  To start a tent without those of a pack, run [`tenter run --without`](camp.md#fewer-packs-for-one-run).
- An agent [cannot ask for such a line](#when-an-agent-needs-more) with `tenter ask`.

## A program outside the tent

Some programs that run on your machine take requests through a [socket](glossary.md).
A pack lets the agent reach one by listing the folder the socket lies in under `sockets`:

```yaml
# my-service.yaml
sockets: ["${env:MY_SERVICE_DIR}"]
```

- The line opens the folder for reading, and every socket in it and below it for use.
  The agent cannot write there, also when `write` opens the folder around it, so it cannot replace a socket with its own.
  A `write` line inside the folder is the exception: the agent can write there.
  The sockets that lie there at the start are covered, but [one made there later is open](limits.md#other).
- A line under `write` or `read` that names a socket file itself is skipped,
  and `tenter run` warns about it when it stands in the policy,
  as for [nearly every skipped line](camp.md#the-check-before-the-start).
- `write` and `read` open no socket. One that lies in such a folder when the tent starts is covered,
  and a program that connects to it gets "Connection refused".
- `tenter run` says nothing about the covered sockets.
  `tenter show` lists each, with the line that would open it,
  or says that its folder is one [tenter locks](paths.md#names-tenter-protects).
- One that is made after the start gives "Permission denied",
  [where Linux can refuse it](limits.md#other).
- List the folder and not the file, since a program that starts again makes a new file. A line that names a file is refused.
- `exclude` wins over `sockets`.
- The sockets that programs in the tent make themselves work without a line.
- The program behind the socket must itself check what it agrees to. Tenter does not see what is said.
  Never open the socket of one that does whatever it is asked, such as that of Docker or `tmux`.

Such a pack comes from the program or from you, and lies in `packs/`.
To let the agent start a program only when it asks, list [a command](#commands-that-run-outside) instead.

## When an agent needs more

An agent in a tent can read the policy, so it can tell which line is missing.
Only someone outside the tents can add it: you, or [an agent you run there](camp.md#who-may-change-the-policy).

![An agent asks for nuget.org, which its tent is refused. You run tenter approve outside. On y the line stands in the policy, and only a new tent with the agent started again reaches the address. Every other answer opens nothing](figures/ask.svg)

1. The agent runs `tenter ask` in the tent, with the key, the value and why the line is needed:

   ```sh
   tenter ask network nuget.org 'dotnet restore fetches packages from there'
   ```

   The proposal goes to the camp, which keeps it in `.tenter` under a number that no waiting proposal has.
   It waits there also when the tent has ended.
   At most 20 proposals of one tent wait at once, and 100 of a camp. The camp refuses more.
   What the tent has open already is refused too, and the answer says that it is open.
2. You run `tenter approve` in a terminal outside the tent:

   ```text
   $ tenter approve
   Proposal 7. The agent in ~/Code/webshop/cart says: dotnet restore fetches packages from there
   A yes lets the agents of this camp reach nuget.org and every name below it, once they are started again.
   It asks for:
     + network: [nuget.org]
   Approve? [y/N]
   ```

   The line stands last, right above the question, and above it stands in plain words what a yes does.
   For a path that leads elsewhere through a link, that names the other place too.
   It also says when the path or the program does not exist now, and when the line opens nothing new.
   The camp refuses a line or a reason that goes over several lines or has more than 200 characters,
   since a long one could push the real line off the screen.
   It also refuses control characters and other signs that cannot be seen.

3. On `y`, tenter writes the line into the policy. Every other answer is a no. Either way the proposal is then gone.
   A yes to what the policy opens already adds nothing.
   A yes to `write` for a path that the policy or a pack opens only for reading cannot be carried out,
   since [that line wins](paths.md),
   and the question says so.
   Nor is a yes to `read` carried out for a path that leads through a link to a place open for writing,
   when the tent does not have that link:
   the new line would win and close the place for writing.
   The question says so, and the agent can use the place by its own path.
   When a yes cannot be carried out, tenter says why, and what becomes of the proposal, which usually waits still.
   `tenter approve` then ends with the exit code 125.

Without a terminal, `tenter approve` prints the proposals and changes nothing.
`tenter approve 7` says yes to number 7 without asking, and prints the line that it adds.
Both work also when the camp daemon has crashed.
After `tenter down`, the proposals wait until `tenter up` has started the camp again.
A proposal never changes: when the agent asks again, that is a new one with a new number.

**The policy keeps all else that stands in it.**
Tenter adds the value to the list that is there, or a new line at the end of the file.
Comments and every other line stay as they are.
It writes the file only when the new text says what the old one did with that one value more,
and nobody has saved the file meanwhile.
Otherwise it changes nothing and says why. When it cannot add the line itself, it prints it for you to write by hand.
When the policy with the line would let no tent start, such as by a path through a link that an agent can replace,
it puts the old text back and says why.
A value that the list holds already is not added again.
When `policy.yaml` is a link, the file that it leads to is changed.

A proposal adds one address, one program, or one full path under `read` or `write`.
The camp refuses your home folder and those above it, a protected name wherever it lies, what lies in a closed folder,
a folder that holds a login a pack names, all of `/run`, what [every tent has of its own](camp.md#what-every-tent-has),
and a path with a `*` or a variable in it.
It also refuses writing in a folder your shell finds programs in, or in one that holds such a folder.
A path is judged both as it is written and by where it leads.
An address that has [rules](network.md#logins-the-agent-never-sees) is refused too.
Such a line, and every other kind, is written straight into the policy from outside.

`tenter approve` checks all of this again, by the policy as it is then, and trusts nothing that lies in `.tenter`.
It judges each proposal as for a tent that is started where the asking one was, wherever you run the command,
since [`${worktree}`](paths.md#the-tents-own-worktree) opens another folder in each worktree.
A proposal that breaks a rule is not asked about: tenter names its file, says to remove it, and goes on with the next.
The camp judges by the list of the tent that asks, which does not name a closed folder that lies in nothing open,
nor what a pack left out with `--without` closes, its login or its addresses with rules.
Such lines are therefore refused only here.

## Making a pack with `tenter learn`

`tenter learn` runs a tool once, watches what it uses, and proposes a pack:

```sh
tenter learn dotnet test
```

- It needs a camp, as `tenter run` does, and passes on the tool's input, output and exit code in the same way.
- It needs `strace`, an ordinary Linux program that shows what another program asks the kernel for.
  No other command of tenter does.
- The tool runs in a tent that is looser than usual: it can read all of `/usr`, and reach every address on the internet.
  Tenter says so before the tool starts.
- Its `PATH` also has the folders of yours that the tent lacks, but for those that `exclude` closes,
  so that tenter sees the tool look for a program there.
- All else holds as in any tent. What `exclude` closes stays closed, the protected names are locked,
  and the proxy refuses this machine and the local network.
- That tent has no login, no command under `outside` and no git door, whatever the policy and its packs say.
  An address with rules is an ordinary one there.
- Your home folder is closed, but for what the policy opens.
  When the tool looks for `~/.nuget/packages`, it does not find it, and tenter notes the path
  and proposes it when it exists outside.
  A tool may stop at the first thing that is missing.
  Tenter then says so: open what it proposes, and run `learn` again.

**What the proposal holds:**

- Each program stands under `commands`, each folder or file under `read`, `write` or `cache`,
  and each address under `network`, with its port when that is not 443.
- What every tent has, and what the policy and its packs open, is left out.
- Three or more things in use in one folder become that folder.
  It is never your home folder, a folder right below `/`, or one that many programs share, such as `/usr/share` or `~/.config`.
- A path in your home folder is written with `~`, and a path or an address with your user name in it is not proposed.
- A path that often holds logins, such as `~/.ssh`, is never proposed, but named in a line of its own.
  So is what was used and no line of a pack can open, with the reason.
- A tool that starts git needs the pack `git`, and tenter says so.

**What you do with it:** tenter prints the pack when the tool ends, to standard error, so that the tool's own output stays as it is.
It keeps it in `.tenter/learned`, in a file named after the tool, where the next proposal for that tool replaces it.
It changes neither the policy nor `packs/`.
You read it, remove what does not belong, copy it to `packs/` and name it under `packs` in the policy.

The tool decides what it uses, so the proposal is no better than the tool.
[limits.md](limits.md#secrets) says what it can send meanwhile.

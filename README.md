# tenter

tenter runs a program on Linux in a **tent**: a closed area that holds only the files, programs and network addresses
that you list in a file, the **policy**.
It is for code you do not fully trust, such as a coding agent and the programs it writes.
The agent works in your real project, on your own machine, and the rest of the machine is out of its reach.
Outside the tent, tenter's **proxy** lets through only the addresses you list,
and its **git door** makes the commits, since the agent cannot write in `.git`.

![An agent in its tent: it reads and writes real folders, reaches the network through the proxy, and commits through the git door](docs/design/figures/tent.svg)

A tent is not a virtual machine.
Read [what it does not protect against](#what-it-does-not-protect-against) before you rely on it.

## What you need

- Linux on an `amd64` processor.
- `git`.
- `bwrap`, the program that tenter makes the tents with. The package is often called `bubblewrap`.
  It must be version 0.10 or newer, or the updated 0.9.0 of Ubuntu 24.04.
- Leave for `bwrap` to make tents without `sudo`.
  Ubuntu gives it from version 25.04, and on 24.04 an administrator must turn it on once,
  with the commands that `tenter up` prints.
  [What the machine needs](docs/design/README.md#what-the-machine-needs) says more.
- To build tenter, both of these:
  - [Go](https://go.dev/dl/) 1.26 or newer.
  - [Rust](https://rustup.rs) 1.100 or newer, a C compiler for it to link with, and the static C library, `libc.a`.
    On Ubuntu, the package `build-essential` brings the compiler and the library.
    Some distributions have the library in a package of its own, such as `glibc-static` on Fedora.

`tenter up`, which you meet below, says what is missing when it cannot make a tent.

## Install it

tenter is built from source. Run this as your own user, since tenter refuses to run as root:

```sh
git clone https://github.com/Knatte18/tenter.git
cd tenter
cargo install --path rust --locked --force --root ~/.local
CGO_ENABLED=0 go build -o ~/.local/bin/ ./cmd/tenter-proxy
```

That gives two files in `~/.local/bin`: `tenter`, which you run, and `tenter-proxy`,
which carries the network traffic of the tents.
`~/.local/bin` must be in your `PATH`. Ubuntu adds it when you log in, once the folder is there.
If your terminal does not find `tenter`, log out and in again,
or run `export PATH="$HOME/.local/bin:$PATH"` in that terminal.

To update, run `git pull` in the clone, and the last two lines again.
When you update tenter, build both again,
and run `tenter up` in each project whose camp, what the tents of a project share, is started.
Do that right after the install: until then, git is refused in the tents that run.
If you come from an earlier version, read [Updating tenter](docs/updating.md) too.

## Claude Code in a tent

Install Claude Code and log in to it as usual, outside any tent.
Git must know your name and email address.

**1. Make a policy.** In your project, a git repository:

```sh
tenter init
```

This makes `_tenter/policy.yaml`. Replace all it holds with this:

```yaml
path:    ..                # the project, seen from the folder _tenter
write:   ["${worktree}"]   # what the agent can read and change: the git worktree that you start it in
read:    [.]               # what it can read but not change: the rest of the project
exclude: [.env]            # closed, though it lies in an open folder: every file named .env
packs:   [claude, git]     # a pack is a file that opens what one tool needs
git:     [add, commit]     # what the agent may change with git
```

In a project that is one repository, the worktree is the whole project.
Outside git, the agent can change all of the folder that you start it in,
such as every worktree when you start it at the top of a folder that holds them.

**2. Start the camp, and then Claude:**

```sh
tenter up
tenter run claude
```

The **camp** is what the tents of a project share, such as the way to the network. It runs in the background.

- `tenter up` shows how the pack uses your Claude login, and asks whether the tents may use it. Answer `y`.
  The yes lasts over a reboot, for those lines as they are, until you run `tenter down`.
- Claude works in the tent with a false login, and tenter puts in the real one outside.
- What follows the program's name goes to the program, as in `tenter run claude --resume`.
- Claude can fetch web pages only from addresses under `network`. Its web search works without them.

The pack opens your own Claude setup for reading, such as `settings.json` and your skills.
[The pack `claude`](docs/design/claude.md) says what else it opens.

## A first tent with a shell

Here you look around in a tent as an agent would, and see what is closed.
This example also uses `curl`.

**1. Make a small project**, with a file that the agent shall not read:

```sh
mkdir ~/tent-test
cd ~/tent-test
git init
echo 'hello' > notes.txt
echo 'PASSWORD=secret' > .env
```

**2. Make a policy** with `tenter init`, and replace what `_tenter/policy.yaml` holds with this:

```yaml
path:     ..
write:    ["${worktree}"]
read:     [.]
exclude:  [.env]
packs:    [git]
git:      [add, commit]
commands: [curl]           # more programs; ordinary ones, such as ls and grep, are always there
network:  [example.com]    # open addresses, with those below them, such as www.example.com
```

The key `read` can also open folders outside the project, as in `read: [., ~/Code/shared-lib]`.
[Policy and packs](docs/design/packs.md) explains every key.

**3. Start the camp, and a shell in a tent:**

```sh
tenter up
tenter run bash
```

Try these in it:

```sh
cat .env                              # Permission denied
ls ~                                  # only tent-test
echo 'from the tent' >> notes.txt     # changes the real file
curl -I https://example.com           # works
curl -I https://www.wikipedia.org     # refused with 403
git add .                             # leaves out .env, and says so
git commit -m 'Try tenter'
exit
```

The tent is gone when its program ends. The change in `notes.txt` and the commit are still there.
`tenter log` shows both addresses, and which one was refused.

**4. Stop the camp:**

```sh
tenter down
```

A change in the policy holds from the next `tenter run`.
After a reboot, run `tenter up` again.
The same holds when you have logged out everywhere, unless you have run `loginctl enable-linger` once.
`tenter up` warns you when that is not done.

## How an agent works in a tent

- **Closed until opened.** What no line opens does not exist in the tent.
  Variables from your terminal do not come in either.
- **Real folders.** The agent works on your real files, at their real paths, and not on a copy.
  Names that can start programs outside, such as `.git` and `.vscode`, are locked when they are there at the start.
  So is `_tenter`, so the agent cannot change its own policy.
  [Files and folders](docs/design/paths.md) says more.
- **The network goes through the proxy.**
  It refuses what you have not listed, and also servers on your own machine and local network.
- **Logins stay outside.** When a pack handles a login, as `claude` does, the agent has only a false one.
- **Commits go through the git door**, and skip git hooks.
  The agent cannot make a merge that needs a commit. You do that outside the tent.
  The agent can push only when the policy lists `push`, as in `git: [add, commit, push]`,
  and you say yes to the address in `tenter up`.
  What it pushes is out before you have seen it.
  [Git](docs/design/git.md) says more.
- **A few commands can run outside**, when the policy lists them under `outside` and you say yes in `tenter up`.
  With `start-db: docker start testdb` listed, the agent runs `start-db`.
  They run with all your rights.
  [A program that judges what an agent asks for](docs/design/doors.md) shows how to let through only what you mean to.

## When the agent needs more

The agent asks with `tenter ask` in its tent, as in `tenter ask network nuget.org 'the build fetches packages there'`.
You run `tenter approve` outside, which shows the line and adds it to the policy when you say yes.
The line holds for tents that start after that.

## A limit on memory

With a line such as `memory: 8G` or `memory: 500M` in the policy, each tent may use that much memory at most.
Without the line there is no limit.
[A limit on memory](docs/design/packs.md#a-limit-on-memory) says what it needs of the machine.

## A tool that has no pack

`tenter learn` runs a tool once, watches what it uses, and proposes a pack for it.
It needs a started camp, and the program `strace`:

```sh
tenter learn hugo build
```

Read the proposal, which it also keeps in `.tenter/learned`.
Remove what does not belong, copy it to `_tenter/packs/`, and name it under `packs` in the policy.

The tent that `learn` makes can read all of `/usr` and **reaches every address on the internet**,
so use it only for a tool you trust.
[Making a pack](docs/design/packs.md#making-a-pack-with-tenter-learn) says more.

## Commands

| Command | What it does |
| --- | --- |
| `tenter init` | Makes a first policy |
| `tenter add <pack>` | Puts a pack into the policy: `claude`, `dotnet`, `git`, `go`, `node`, `python` or `rust` |
| `tenter up` | Starts the camp of the project |
| `tenter run <program>` | Runs the program in a new tent |
| `tenter show` | Shows all that a tent started here would open, and `tenter show <path>` whether one path is open and why |
| `tenter list` | Lists the running tents of this camp, and `tenter camps` all your camps |
| `tenter log` | Shows what the tents asked the network for, and with `--refused` the line of the policy that would open each refused address, if any |
| `tenter approve` | Answers what agents ask for |
| `tenter down` | Stops the camp and its tents, and takes back every yes you gave in `tenter up` |

[The commands](docs/design/camp.md#the-commands) lists all of them,
and `tenter <command> --help` says more about one, with its options.
For completion with Tab, put `source <(tenter completion bash)` in `~/.bashrc`,
or see `tenter completion zsh --help` or `tenter completion fish --help`.

## What it does not protect against

- **What the agent can read, it can send** to any open address.
  An agent that uses Claude can also send it through Claude.
- **A closed file can be read when it is made or replaced while a tent runs**, and many editors replace a file on saving.
  Keep secrets outside the folders you open.
- **A secret that was once committed** can be read from the history in `.git`.
- **The agent can make a new `.git`, `.envrc` or `.mcp.json`** where there was none,
  and a `.vscode` deeper in a repository.
  Git or another program outside can then start what lies in it.
  `tenter run` names new ones when the tent ends, unless `tenter run` is killed.
  It does not look in the [caches](docs/design/packs.md#caches) of the packs, such as `~/go/pkg/mod`,
  where a `.git` is not locked either.
  Look at it before you use the project.
- **The agent can leave a link that leads out of the folders you open.**
  A program outside that writes by the link's name then changes what the link leads to.
  `tenter run` names such links when a tent starts and when it ends, and the git door stores and makes none.
- **What the agent writes can do harm when you run it outside the tent**, such as a build script or a test.
  Look at its changes first.
- **A fault in the Linux kernel** can open a tent. Only a virtual machine protects against that.

[What tenter promises, and what it does not](docs/design/limits.md) has the whole list.

## Built on

- [Bubblewrap](https://github.com/containers/bubblewrap) makes the tents:
  a file system that holds only what is opened, and a network that leads nowhere.
- [Landlock](https://docs.kernel.org/userspace-api/landlock.html), a part of the Linux kernel,
  keeps a tent from sockets that programs outside make while it runs, where your Linux is new enough.
- [seccomp](https://docs.kernel.org/userspace-api/seccomp_filter.html), the kernel's filter on system calls,
  refuses the calls that ordinary programs do not need and that could harm the tent.

## Inspired by

Tenter took ideas and tests from these, and no code:

- [Sandlock](https://github.com/multikernel/sandlock): the fixed filter on system calls,
  the exact match of method and path for an address with a login, and `tenter learn`.
- [Sandcastle](https://github.com/mattpocock/sandcastle): tests of how a tent is stopped,
  and dangers to warn of, such as a link that an agent leaves behind.
- [sandbox-runtime](https://github.com/anthropics/sandbox-runtime) from Anthropic:
  how to hold a folder above a lock in place, and giving the reason for a refused address in the status line of the answer.

## Read more

- [The design](docs/design/README.md) explains how tenter works, and has [a glossary](docs/design/glossary.md).
- [The plan](docs/design/plan.md#built-in-this-order) says what is built, and what comes next.
- [The rules for the code](PATTERN.md) say what all code in tenter follows.

## License

Apache License 2.0, see [LICENSE](LICENSE).

# tenter

tenter runs a program on Linux in a **tent**: a closed area that holds only the files, programs and network addresses
you list.
It is for code you do not fully trust, such as a coding agent and the programs it writes.
The agent works in your real project, on your own machine, and the rest of the machine is out of its reach.

![An agent in its tent: it reads and writes real folders, reaches the network through the proxy, and commits through the git door](docs/design/figures/tent.svg)

## What you need

- Linux on an `amd64` processor.
- `bwrap`, the program that tenter makes the tents with. The package is often called `bubblewrap`.
  It must be version 0.10 or newer, or the updated 0.9.0 of Ubuntu 24.04.
- Leave for `bwrap` to make tents without `sudo`.
  Ubuntu gives it from version 25.04, and on 24.04 an administrator must turn it on once,
  with the commands that `tenter up` prints.
  [What the machine needs](docs/design/README.md#what-the-machine-needs) says more.
- Go 1.26 or newer and Rust 1.100 or newer, to build tenter, and `git`.
- `strace`, only if you use `tenter learn`.

`tenter up`, which you meet below, tries to make a tent, and says what is missing when it cannot.

## Install it

tenter is two files: `tenter`, which you run, and `tenter-proxy`, which carries the network traffic of the tents.
Build both from the same clone, and put them in the same folder:

```sh
git clone https://github.com/Knatte18/tenter.git
cd tenter
cargo build --release --locked
install -D target/x86_64-unknown-linux-gnu/release/tenter ~/.local/bin/tenter
CGO_ENABLED=0 go build -o ~/.local/bin/ ./cmd/tenter-proxy
```

When you update tenter, build both again, and run `tenter up` in each project whose camp is started.
Do that right after the install: until then, git is refused in the tents that run.
`tenter up` says so when the two files are not from the same version.
`go install` cannot install tenter, since `tenter` itself is written in Rust.

**Coming from an earlier version**: `tenter camps` lists your camps.
Once `tenter up` has been run for each of them, you can delete the file `tenter-tent`, which `v1.2.0` and `v1.1.0` had.

- `tenter up` names these running tents, which you must start again:
  - Tents of `v1.1.0` or older have no network and no commits after the update.
  - Tents of `v1.2.0` to `v1.6.0` keep their network, but the commands of the git door fail in them, such as `git commit`.
    One without `git` loses nothing, and is not named for this.
    Nor is one that was started with an empty line `git`, such as `git: []`.
- `tenter outside` works in tents of `v1.6.0` or newer, and `tenter ask` in those of `v1.3.0` or newer.
- `tenter list`, run in a project, shows when each of its tents was started, so you can find those from before the update.
- An entry under `outside` with `run` or `arguments`, as `v1.6.0` had it, is refused in a policy and in a pack.
  The message shows the same entry in the new form. `testdb: {run: testdb, arguments: any}` is now:

  ```yaml
  outside:
    testdb: {doorman: testdb}
  ```

  An entry with `run` alone is now a fixed command, such as `start-db: docker start testdb`.
- An entry under `outside` with the name `git` now [takes the place of tenter's git door](docs/design/git.md#a-doorman-of-your-own),
  and `tenter up` asks for a new yes to it. Give it another name to keep the git door.
- In a tent from before the update, a command under `outside` is called only with `tenter outside`, and not by its name alone.
- An entry under `outside` with the name `tenter` is refused. Give it another name.
- **A policy with the pack `git` and no line `git` no longer lets the agent commit.**
  Run `tenter add git` in the project, which adds `git: [add, commit]`. `tenter up` names a policy that lacks the line.

The releases `v1.2.0` and `v1.1.0` are `tenter` and `tenter-tent`, without `tenter-proxy`.
Build both from a clone of the release you want, here `v1.2.0`:

```sh
git clone --branch v1.2.0 https://github.com/Knatte18/tenter.git
cd tenter
cargo build --release --locked
install -D target/x86_64-unknown-linux-gnu/release/tenter-tent ~/.local/bin/tenter-tent
CGO_ENABLED=0 go build -o ~/.local/bin/tenter ./cmd/tenter
```

The release `v1.0.0` is `tenter` alone, which makes the tents itself and needs no Rust:

```sh
CGO_ENABLED=0 GOBIN=~/.local/bin go install github.com/Knatte18/tenter/cmd/tenter@v1.0.0
```

`~/.local/bin` must be in your `PATH`.
Run tenter as your own user. It refuses to run as root.

## A first tent

This example also uses `curl`, and git must know your name and email address.

**1. Make a small project**, with a file that the agent shall not read:

```sh
mkdir ~/tent-test
cd ~/tent-test
git init
echo 'hello' > notes.txt
echo 'PASSWORD=secret' > .env
```

**2. Make a policy.** The **policy** is the file that says what the tents of a project open.

```sh
tenter init
```

This makes `_tenter/policy.yaml`. Open it in an editor, and replace what it holds with this:

```yaml
path:     ..
write:    [.]
exclude:  [.env]
packs:    [git]
git:      [add, commit]
commands: [curl]
network:  [example.com]
```

| Key | What it says |
| --- | --- |
| `path` | Where the project lies, seen from the folder `_tenter`. In the other keys, a path such as `.` starts in the project |
| `write` | What the agent can read and change. Here it is the whole project |
| `exclude` | What is closed, though it lies in an open folder. Here it is every file named `.env` |
| `packs` | The packs to use. A **pack** is a file that opens what one tool needs. tenter comes with `claude`, `dotnet`, `git`, `go`, `node`, `python` and `rust`, and `tenter add <pack>` puts one in |
| `git` | What the agent may change with git, beside the pack `git`. Without it, git can only read. `git: [add, commit, restore, switch]` also lets the agent restore files and change branches. [Git](docs/design/git.md#the-commands-of-the-door) lists all the commands |
| `commands` | More programs. Ordinary ones, such as `bash`, `ls` and `grep`, are always there |
| `network` | The addresses that are open, with those below them, such as `www.example.com` |

One more key you will soon want is `read`, for folders the agent can read but not change,
as in `read: [~/Code/shared-lib]`.

[Policy and packs](docs/design/packs.md) explains every key.

**3. Start the camp.** The **camp** is what the tents of a project share, such as the way to the network.
It runs in the background.

```sh
tenter up
```

**4. Start a program in a tent.** Here it is a shell, so that you can look around as an agent would:

```sh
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

**5. Stop the camp:**

```sh
tenter down
```

A change in the policy holds from the next `tenter run`.
After a reboot, run `tenter up` again.
The same holds when you have logged out everywhere, unless you have run `loginctl enable-linger` once.
`tenter up` warns you when that is not done.

## With Claude Code

Install Claude Code and log in to it as usual, outside the tent. Then name the pack `claude` in the policy:

```yaml
path:    ..
write:   [.]
exclude: [.env]
packs:   [claude, git]
git:     [add, commit]
```

Start the camp, and then Claude, from inside the project:

```sh
tenter up
tenter run claude
```

- `tenter up` shows how the pack uses your Claude login, and asks whether the tents may use it. Answer `y`.
  The yes lasts over a reboot, for those lines as they are, until you run `tenter down`.
- Claude works in the tent with a false login, and tenter puts in the real one outside.
- What follows the program's name goes to the program, as in `tenter run claude --resume`.
- Claude can fetch web pages only from addresses under `network`. Its web search works without them.

The pack opens your own Claude setup for reading, such as `settings.json` and your skills.
[The pack `claude`](docs/design/claude.md) says what else it opens.

## How an agent works in a tent

- **Closed until opened.** What no line opens does not exist in the tent.
  Variables from your terminal do not come in either.
- **Real folders.** The agent works on your real files, at their real paths, and not on a copy.
  Some names that can start programs outside, such as `.git` and `.vscode`,
  are locked when they are there at the start: the agent can read them, but not change them.
  Where a folder such as `.vscode` is missing at the top of a repository, an empty, locked one holds its place
  [while a tent runs](docs/design/paths.md#protected-folders-that-are-missing).
  So is `_tenter`, so the agent cannot change its own policy.
- **The network goes through the proxy**, which runs outside the tent.
  It lets through the addresses you list, and refuses the rest, also servers on your own machine and local network.
- **Logins stay outside.** When a pack handles a login, as `claude` does, the agent has only a false one.
  The proxy puts the real one in the requests that the pack allows.
- **Commits go through the git door.** Its part outside the tent, the git doorman, checks each command and carries it out.
  The agent has only the commands that the policy lists under `git`.
  `git add` and `git commit -m` then work as usual, but skip git hooks.
  `git add` leaves out closed files, other repositories, links that lead out of what the tent opens,
  and files that need a filter, as with Git LFS.
  Others, such as `git restore`, `git switch` and `git cherry-pick`, change nothing at all when one of the files is closed or locked,
  or when a link that they would make leads out of what the tent opens.
  Commands that only look, such as `git status` and `git log`, always work.
  The agent cannot make a merge that needs a commit. You do that outside the tent.
- **The agent can push only when the policy lists `push`**, as in `git: [add, commit, push]`, and you say yes to the address in `tenter up`.
  `git push` then sends the branch that is checked out, never with force, and never to the main branch unless `push-main` is listed too.
  The agent never sees your login. What it pushes is out before you have seen it.
  [Git](docs/design/git.md) says more.
- **A few commands can run outside**, when the policy lists them under `outside` and you say yes in `tenter up`.
  With `start-db: docker start testdb` listed, the agent runs `start-db`. `tenter outside start-db` does the same.
  They run with all your rights.
  [A program that judges what an agent asks for](docs/design/doors.md) shows how to let through only what you mean to.

## Commands

| Command | What it does |
| --- | --- |
| `tenter init [folder]` | Makes a first policy in the folder |
| `tenter add <pack>...` | Puts packs into the policy, as in `tenter add git`, which also lets the agent commit |
| `tenter up [folder]` | Starts the camp of the project in the folder. `--yes` agrees to the logins, commands and addresses to push to that it shows |
| `tenter run <program>` | Runs the program in a new tent. `--write <folder>`, before the program, lets it change only that folder of the project, `--without <pack>` leaves a pack of the policy out of the tent, and `--label <text>` tells the commands that run outside what the tent is for |
| `tenter learn <program>` | Runs the program once in a looser tent, which can read all of `/usr` and reach every address on the internet, and [proposes a pack for it](docs/design/packs.md#making-a-pack-with-tenter-learn) |
| `tenter show [path]` | Shows all that a tent started here would open, or whether one path is open and why. Takes `--without <pack>` too |
| `tenter list` | Lists the running tents of this camp, with the packs each was started without |
| `tenter camps` | Lists all your camps. `--json` prints them for a program to read |
| `tenter log` | Shows what the tents asked the network for. `--refused` shows only the refused addresses, with the line of the policy that would open each, if any |
| `tenter ask <key> <value> <reason>` | Run by the agent in its tent. Asks for one line more in the policy, as in `tenter ask network nuget.org 'the build fetches packages there'` |
| `tenter outside <name>` | Run by the agent in its tent. Has a command that the policy lists under `outside` run outside the tent, [with all your rights](docs/design/packs.md#commands-that-run-outside) |
| `tenter approve [number]` | Shows what agents ask for, and adds the line to the policy when you say yes |
| `tenter down` | Stops the camp and its tents, and takes back every yes you gave in `tenter up`. `--yes` skips the question about running tents |
| `tenter help index` | Lists every command with its arguments and options, as a markdown list |
| `tenter --version` | Prints the version of tenter |

Without a folder, `init` and `up` use the one you stand in.
`tenter --help` lists the commands, and `tenter <command> --help` says more about one, with its options.
For completion with Tab, put `source <(tenter completion bash)` in `~/.bashrc`, or see `tenter completion zsh --help` or `tenter completion fish --help`.

This is how an agent gets more with `tenter ask`:

![An agent asks for nuget.org, which its tent is refused. You run tenter approve outside. On y the line stands in the policy, and only a new tent with the agent started again reaches the address. Every other answer opens nothing](docs/design/figures/ask.svg)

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

## Read more

- [The design](docs/design/README.md) explains how tenter works, and has [a glossary](docs/design/glossary.md).
- [The plan](docs/design/plan.md#built-in-this-order) says what is built, and what comes next.
- [The rules for the code](PATTERN.md) say what all code in tenter follows.

The earlier tenter lives in [tenter-legacy](https://github.com/Knatte18/tenter-legacy), and is kept for reference only.
Its releases, `v0.1.0` to `v0.17.0`, were published under the module path `github.com/Knatte18/tenter`,
which this repository keeps.

## License

Apache License 2.0, see [LICENSE](LICENSE).

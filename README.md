# tenter

tenter runs a program on Linux so that it, and every process it starts, reaches only what you list:
files, environment variables and network.

It is for running code you do not fully trust, such as a coding agent, on your own machine under your own user.
Without it, such a program reads every file you can, sees every variable in your shell and connects anywhere.

You list what the program gets in a grants file, `_tenter/grants.yaml` in your project,
and approve that file yourself before tenter uses it.
tenter enforces the list with Landlock, seccomp and user, mount, network and PID namespaces of its own.

## What it guards against

- **Files.** The program reads, writes and executes only the paths the file grants,
  and changes no file's metadata outside what it may write.
  Every start also lets it read the config directory and tenter's approval store.
  Paths you mark read-only, such as `.git/hooks`, stay read-only inside a writable directory.
- **Environment.** The program gets only the variables the file keeps or sets.
- **Network.** The program gets no network, or only a proxy that tenter runs outside the restriction.
  The proxy records every connection, caps what is uploaded to untrusted hosts,
  and can add your credential to requests for a trusted host, so the program never holds it.
- **Other processes.** The program cannot signal or inspect processes outside its start.
- **Git traps.** Under `git_check`, which every template sets,
  tenter watches the git directories and hooks in your work directory, and renames aside what the program plants there.
- **Itself.** The program cannot change the file that restricts it.
  A changed file is refused at the next start until you approve it,
  unless you approved the directory as standing, which logs each change and keeps every write grant off the directory.

## What it does not guard against

- **What runs later.** A file the program writes, such as a Makefile or a script, runs unconfined
  once you or a tool on your machine runs it.
- **What leaves through you.** Output you pass on, such as a pull request body, is outside tenter.
- **What a trusted host does.** tenter limits the requests the program can send it, not what it does with them.
  An untrusted tunnel to the same host, where the file allows one, skips the route's limits.
- **Your terminal.** The program can read what you type while it runs,
  and write escape sequences your terminal emulator answers.
  Run a program you do not trust on a terminal of its own.
- **Weaker machines.** These guarantees hold where the machine enforces every [requirement](#requirements).
  A start goes on without one only where the approval you gave showed it missing, and it says so.

[Open routes and the caller's duties](docs/limits.md) lists every gap and what you have to do about it.

## Requirements

- Linux on amd64 or arm64.
- Linux 7.1 or later, for Landlock.
- Unprivileged user namespaces; on Ubuntu, `kernel.apparmor_restrict_unprivileged_userns` at `0`.
- The kernel setting `dev.tty.legacy_tiocsti` at `0`.
- For the git watch, which every template turns on: a cgroup that tenter may write.
- Go 1.26 or later, to build it.

[Layers and requirements](docs/running.md#layers-and-requirements) names the exact settings,
and what a machine that lacks one of them can still run.

## Install

```sh
git clone https://github.com/Knatte18/tenter
cd tenter
go install ./cmd/tenter
```

The binary lands in Go's install directory, `$(go env GOPATH)/bin` unless `GOBIN` is set.

## First run

In your project directory:

```sh
tenter init
```

This writes `_tenter/grants.yaml` from the `minimal` template:
the program may run the system's programs, read `/etc` and write the project directory, with no network.
Edit the file to suit, and commit it.
Then approve it, which shows you what you are approving and asks for `yes`:

```sh
tenter approve
```

Run a program under it:

```sh
tenter run -- sh
```

Inside that shell the project is writable,
and the rest of your home directory is out of reach but for tenter's approval store, which the program may read.
After a change to `_tenter/`, run `tenter approve` again.

For Claude Code and Codex, start from `tenter init --template claude-code` or `--template codex`;
[Templates](docs/config-directory.md#templates) says what each grants and how to start it.

## Documentation

| Document | Holds |
| --- | --- |
| [Running a program](docs/running.md) | the command line, requirements, signals and exit statuses |
| [Config directories and approval](docs/config-directory.md) | `tenter init`, the templates, `tenter approve` |
| [The grants file](docs/grants-file.md) | grants, placeholders, read-only paths, environment, refusals |
| [Network, proxy and events](docs/network.md) | trusted routes, upload budgets, the event log and `tenter events`, which prints it readably |
| [Nested starts](docs/nested-starts.md) | `tenter run` inside another start |
| [The git check and tenter freeze](docs/git-check.md) | the git watch, and running host git beside a start |
| [Open routes and the caller's duties](docs/limits.md) | what stays open and what you must close |
| [Go package](docs/go-package.md) | checking a policy from Go, mounting the command, releases |
| [Overview](docs/overview.md) | the packages, how a start works and how tenter is tested |

## License

tenter is licensed under the Apache License 2.0 (`Apache-2.0`); [LICENSE](LICENSE) holds its full text.

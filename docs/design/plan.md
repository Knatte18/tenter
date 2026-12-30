# Plan

Part of [the design](README.md).

The first four steps under [Built in this order](#built-in-this-order) are done.
The other files state the rules for all steps, and do not say which are built.
What is not tried is gathered here.

## How a tent is made

[`tenter-tent`](rust.md), the program in Rust, makes the tent, and does it with `bwrap`.
It also works out what the tent holds, when `tenter`, the program in Go that you run,
[asks it for that](rust.md#what-go-asks-for), and does what else it is asked, such as bringing the packs up to date.
The reasons for `bwrap`, and what was tried, stand in
[the study of what covers each requirement](../research/tent-coverage-study.md).
Tenter itself adds:

1. **One finished list** of what is open, made from the policy, its packs and `--write`, with every path looked up.
   `bwrap` gets its mounts, the folders it puts into the tent, from it.
   The git guard, which is in `tenter-tent`, judges by it and makes its rooms from it,
   and `tenter show` prints what it would be without `--write`.
   Tenter opens each path it has looked up with `openat2` and `RESOLVE_NO_SYMLINKS`, and mounts what that call opened.
   A file from [`files`](packs.md#files-a-pack-puts-in-the-tent) is an ordinary file made with `--file`,
   but in a folder that a line opens it is mounted with `--bind-data`, since `--file` would write in the real file.
   In a closed folder it is mounted with `--ro-bind-data`,
   since `--file` would write in a real file if the folder became a link while the tent is made.
2. **A clean start of `bwrap`**, with an empty environment and no open files passed on.
3. **The filter for system calls**, one for a tent and a stricter one for git in a room.
   `tenter-tent` picks it by [the kind](rust.md#kinds) of what it makes. It begins with the list in the study.
   A call is taken off only when the risk of it is written down.
4. **A terminal for each tent.**
5. **[The check before the start](camp.md#the-check-before-the-start).**
6. **The proxy and the git door.**

[The trial of many tents](../research/many-tents-trial.md) ran 120 tents with one proxy, and settled how the mounts are made:

- **The order** is the project only for reading, each folder above a lock mounted on itself,
  the project for writing on top of those, and then the locks.
  The folders above a lock then stay in place, and files still move freely.
- **A closed folder** is covered with an empty one of mode `0000`, which gives "Permission denied".
  With an open folder inside it, the mode is `0111`, so that the path to the open one works.
- **A socket outside** that no line opens is covered with `/dev/null`, only for reading.
  Git passes over a device as it does over a socket, but would take an empty file for one of the project's.
  Tenter finds the sockets in `/proc/net/unix`, since a search through every open folder would take too long.
  When one goes away while the tent is made, `bwrap` can fail, and tenter then makes the tent again without that cover.
- **Before the program starts**, tenter compares the mounts in the tent with the finished list.
  Tenter's own first program says that it is ready when every mount is made, and then waits for a start message.
  Tenter sends it only when each mount is right, and without it nothing of the agent's runs.
- **As few places as possible**, since the start time grows with the square of their number.
  A protected name in a folder that is only open for reading needs no lock of its own.
- **The socket folders are kept** when the camp daemon starts again. Tents lose the way out when they are made anew.

[The trial of Claude in a tent](../research/trial-claude-in-tent.md) adds this for the relays,
which carry traffic in the tent to the sockets:

- `Ctrl-C` in the terminal must not end them.
- They must not be children of the program, since a program may wait for its children and never end.

Tenter's own first program in the tent meets both, so the relays run in it, and take no process of their own.

For the git door, [the trial](../research/trial-git-door.md) holds what the code must do, with the reasons:

- For the command itself, filters are turned off with the line `* -filter`,
  last in a copy of the repository's `info/attributes`.
  That holds for every filter, also one that the settings get while git works.
- For the questions, filters are turned off by name, with `GIT_CONFIG_KEY_<n>` and never with `-c`.
  Git cuts what follows `-c` at the first `=`, so a filter with that sign in its name would escape.
- `GIT_NO_LAZY_FETCH=1` is set, and `--trailer` is refused.
- A `.git` that is a file is covered with an empty file.
- The guard checks whether the commit was made, since git can make it and then end with an error.

### Landlock, for sockets

Landlock is a part of Linux where a program gives up rights to files, for itself and all it starts.
Tenter uses it for sockets, and in [the git door](git.md#the-git-door).
There any version of it keeps the git that answers the guard from attaching to a process beside it.
The rest of this section is about sockets.
A mount cannot close a socket that is made after the start, and Landlock can, from its version 9.

- Tenter's own first program turns it on, after `bwrap` is done and before anything of the agent's runs,
  since a program under it may not mount folders.
- Its rules come from the finished list: the folders under `sockets`, and the tent's own sockets, are open.
- Linux always lets a program use a socket that was made under the same rules, so programs in one tent can talk.
- Landlock refuses to move files between folders unless a rule allows it, so one rule allows it everywhere.
- On a machine without that version the tent starts all the same, and only [the covers](#how-a-tent-is-made) hold.

It could also give a second refusal if a mount were wrong, but does not do so now.
It cannot lock `.git` inside a folder that is open for writing, so it replaces no mount.

## Built in this order

Tenter is written in Go, but for [a program in Rust](rust.md), which makes the tents, reads the policy and its packs,
makes the finished list and brings the shipped packs up to date.
It is also the camp daemon, which guards git and renews logins,
does `init`, `show`, `list`, `camps`, `log`, `down` and `completion`,
and does what is left when a tent is gone.
In Go there are two programs: `tenter`, which does `up` and `run`,
and `tenter-proxy`, which the daemon starts.
For a tent or a git room, Go hands it the finished list and the facts of the start,
and Rust adds all that follows from them.
In `v1.0.0` all of it is one program in Go.
All the rest but the proxy moves to Rust, [part by part](rust.md#from-go-to-rust).
Parts 1, 2 and 3 are done, and some commands of part 4.

1. **A tent with Claude in it**, by hand, to see that the ground holds.
   Done in [the trial of Claude in a tent](../research/trial-claude-in-tent.md).
2. **Tents**: paths, packs, programs, scripts, `tenter init`, `tenter run` and `tenter show`,
   a first `tenter up` that updates the packs and marks the camp as started, and `tenter down`.
   Done.
3. **The camp daemon**: the proxy, logins and the log, with `list` and `log`, and the pack `claude`.
   Done, and [tried with the real Claude](tests.md#with-the-real-claude). [To try](#to-try) says what is left.
4. **The git door**: the git shim in the tent and the git guard outside, with `/etc/gitconfig`.
   Done.
5. **`tenter ask` and `tenter approve`**, then **`tenter learn`**.

The first packs for languages are Go and C#. A Python pack waits until a project needs it, and Node is left out.

Left for later: `push` and `fetch` through the git door, a tent without a camp,
and a command that lets you open a web page served in a tent.

### Tests

[tests.md](tests.md) says how the tests are made, and what each step tests.

Each step also goes through
[the attacks from the study of sandlock](../research/study-sandlock.md#attacks-tenters-tests-should-cover)
that concern it, and those the earlier tenter was tried with, in `cli/testdata/` in
[tenter-legacy](https://github.com/Knatte18/tenter-legacy).
Each is shown to fail, has nothing to aim at, or stands in [limits.md](limits.md).

## To try

**Claude:**

- `renew` as the pack has it, with `--no-session-persistence`: that it renews the file and leaves no conversation.
- A setup with real hooks, plugins and skills.
- `CLAUDE_CODE_PROJECT_DIR_NAME` with the name Claude itself would use:
  that `claude --resume` finds the conversation both in a tent and outside, also after a script that goes to another folder.
- `503` in a terminal. Claude's documentation says that it tries again up to ten times, with growing pauses.

**Codex**, with a pack of its own:

- That its terminal program and `codex exec` start with `trust: SSL_CERT_FILE` and a false login.
- Which paths they ask for, and that ordinary requests take over after the code `426`.
- Which command renews the login file. `codex login status` only reads it, and `codex exec` uses some of the plan.

**agy**, Google's Antigravity, with a pack of its own:

- The name and form of its login file, and which command renews it.
- That it starts with a false login, although it asks for user information.
- That every request can be moved by `CLOUD_CODE_URL` or read under `trust`, and that it takes the camp's certificate.
- What stops working without gRPC, which the proxy does not carry. Its changelog names gRPC for dictation.

**Files:**

- `dotnet restore` without your own `NuGet.Config`, which can hold passwords.
- `dotnet restore` of the same new package in many tents at once, with the shared `NUGET_SCRATCH`.

**Camp:**

- The proxy after the machine has slept.

**Other:**

- `strace` in the tent of `tenter learn`.
- Ubuntu 24.04 with Ubuntu's profile for `bwrap`.

## Not settled

- How does `dotnet restore` reach a private package source that needs a password?

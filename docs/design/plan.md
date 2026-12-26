# Plan

Part of [the design](README.md).

The first three steps under [Built in this order](#built-in-this-order) are done.
The other files state the rules for all steps, and do not say which are built.
What is not tried is gathered here.

## How a tent is made

`bwrap` makes the tent. The reasons, and what was tried, stand in
[the study of what covers each requirement](../research/tent-coverage-study.md).
Tenter itself adds:

1. **One finished list** of what is open, made from the policy, its packs and `--write`, with every path looked up.
   `bwrap` gets its mounts, the folders it puts into the tent, from it.
   The git door judges by it and makes its small tent from it,
   and `tenter show` prints what it would be without `--write`.
   Tenter opens each path it has looked up with `openat2` and `RESOLVE_NO_SYMLINKS`, and mounts what that call opened.
   A file from [`files`](packs.md#files-a-pack-puts-in-the-tent) is an ordinary file made with `--file`,
   but in a folder that a line opens it is mounted with `--bind-data`, since `--file` would write in the real file.
   In a closed folder it is mounted with `--ro-bind-data`,
   since `--file` would write in a real file if the folder became a link while the tent is made.
2. **A clean start of `bwrap`**, with an empty environment and no open files passed on.
3. **The filter for system calls.** It begins with the list in the study.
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
- **Before the program starts**, tenter compares the mounts in the tent with the finished list.
  Tenter's own first program says that it is ready when every mount is made, and then waits for a start message.
  Tenter sends it only when each mount is right, and without it nothing of the agent's runs.
- **As few places as possible**, since the start time grows with the square of their number.
  A protected name in a folder that is only open for reading needs no lock of its own.
- **The socket folders are kept** when the camp's program starts again. Tents lose the way out when they are made anew.

[The trial of Claude in a tent](../research/trial-claude-in-tent.md) adds this for the relays,
which carry traffic in the tent to the sockets:

- `Ctrl-C` in the terminal must not end them.
- They must not be children of the program, since a program may wait for its children and never end.

Tenter's own first program in the tent meets both, so the relays run in it, and take no process of their own.

For the git door, [the trial](../research/trial-git-door.md) holds what the code must do, with the reasons:

- Filters are turned off with the line `* -filter`, last in a copy of the repository's `info/attributes`,
  since turning them off by name can be escaped.
- `GIT_NO_LAZY_FETCH=1` is set, and `--trailer` is refused.
- A `.git` that is a file is covered with an empty file.
- The door checks whether the commit was made, since git can make it and then end with an error.

### Landlock, a possible second lock

Landlock is a part of Linux where a program gives up rights to files, for itself and all it starts.
It is not used now, and can be added later as an extra precaution:

- It takes its rules from the finished list, so it cannot disagree with `bwrap`, and no policy changes.
- It is turned on inside the tent, after `bwrap` is done, since a program under it may not mount folders.
- It gives a second refusal if a mount were wrong.
- It cannot lock `.git` inside a folder that is open for writing, so it replaces nothing.

## Built in this order

Tenter is written in Go.

1. **A tent with Claude in it**, by hand, to see that the ground holds.
   Done in [the trial of Claude in a tent](../research/trial-claude-in-tent.md).
2. **Tents**: paths, packs, programs, scripts, `tenter init`, `tenter run` and `tenter show`,
   a first `tenter up` that updates the packs and marks the camp as started, and `tenter down`.
   Done.
3. **The camp's program**: the proxy, logins and the log, with `list` and `log`, and the pack `claude`.
   Done, but the pack is tried only with a stand-in for Claude. [To try](#to-try) says what is left.
4. **The git door.**
   The stand-in for git in the tent, `/etc/gitconfig` and the door are done, but for this:
   - `git add` leaves nothing out. When it would take a closed file, a file that needs a filter or another repository,
     it adds nothing and names them.
   - `git commit` takes only what is staged, and refuses `-a`, `-i`, `-o` and paths.
     Submodules are not covered, so a commit with nothing staged can fail where one is checked out.
   - Commands in one worktree do not wait for each other, and git's own lock stops the second.
   - A command that is stopped after 60 seconds can leave its `index.lock`, and the next one then names it.
   - The answer does not say that hooks were skipped.
5. **`tenter ask` and `tenter approve`**, then **`tenter learn`**.

The first packs for languages are Go and C#. A Python pack waits until a project needs it, and Node is left out.

Left for later: `push` and `fetch` through the door, a tent without a camp,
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

- The shipped pack with the real Claude, by [the list in tests.md](tests.md#with-the-real-claude).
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

**Camp and git:**

- The proxy after the machine has slept.
- The git door with a file that is closed: that it is left out, and does not count as deleted.
- The git door with git 2.54, which lets the settings name hooks: that a commit works when the door turns each off by its name.

**Other:**

- `strace` in the tent of `tenter learn`.
- Ubuntu 25.04 or newer with its limit on making tents turned on, and 24.04 with Ubuntu's profile for `bwrap`.

## Not settled

- How does `dotnet restore` reach a private package source that needs a password?

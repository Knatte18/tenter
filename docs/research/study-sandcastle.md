# Sandcastle as a reference for tenter

[Sandcastle](https://github.com/mattpocock/sandcastle) is a TypeScript library that runs coding agents in sandboxes.
One of its sandboxes is made with `bwrap`, as tenter's tents are.
What in it can tenter reuse, and what does it show that tenter lacks or does worse?

```yaml
status:   open
outcome:  open; no code to reuse. Five small things to take now, four for later work, and the walls stay as they are
date:     2026-12-29
studied:  Sandcastle at commit 07e7d9626187d0c9deb73b7ad4a053057716d583; tenter at commit 2a24031
method:   reading only; no part of either program was built or run, no package installed, no model called
```

## Conclusion

**There is no code to reuse, and no wall that tenter lacks.**
Sandcastle's `bwrap` sandbox shares the machine's network, opens all of `/usr` and `/etc`,
and gives the agent its real login.

**What it is worth most for is its faults and tests.**
They point at two tests that tenter should have before the code they concern moves to Rust,
at a message that stops short of saying what to do,
at a tent with the pack `claude` that cannot start in a very long path,
and at a danger that [limits.md](../design/limits.md) does not name.
Its list of git settings that start programs is a good beginning for `push` and `fetch`, the day tenter gets them.

## The finds

Paths under "Sandcastle" are in its repository, at the studied commit.
The parts named under "Advice" are those in [rust.md](../design/rust.md#from-go-to-rust).

| | What | Sandcastle | tenter today | Advice | Why |
| --- | --- | --- | --- | --- | --- |
| 1 | Say the exact command when the machine lets `bwrap` make no sandbox | `src/bwrapPreflight.ts:90-111` | Says that an administrator turns on Ubuntu's profile, and not how: `internal/cli/tent.go:169-171`. No test reaches that text | **Take** | It is the first thing a new user on Ubuntu 24.04 meets |
| 2 | Test that a tent ends when its maker is killed while the tent is being made | `tests/containment.test.ts:716`, `src/bwrapProcess.ts:40-44` | Built to hold: `rust/src/first/mod.rs:37-43`. Tests kill only once the program runs: `rust/tests/fixed_tent.rs:264-312`, `internal/cli/run_test.go:476-499` | **Take** | Sandcastle found that `--die-with-parent` alone does not cover this moment |
| 3 | Test that a process which has got the number of a gone one is never killed | `tests/bwrap-pid-reuse.test.ts:83` | Built to hold: `internal/camp/stop.go:215-227`. No test | **Take** | A mistake kills a program of the user's, and the code is about to be written again |
| 4 | Say that a link an agent leaves can lead a program outside to another file | `tests/native-copy-symlinks.test.ts:93-121`, `CHANGELOG.md:62` | Claude's transcripts are open for writing: `internal/packs/shipped/claude.yaml:10`. `docs/design/limits.md:69` names the text in them, and no link | **Take** | It was a security fault in Sandcastle, and the user cannot guard against what is not named |
| 5 | Claude cuts the folder name of its transcripts at 200 characters and adds a checksum | `src/SessionStore.ts:65-91`, `tests/encodeProjectPath.test.ts:23-30` | The name is never cut: `internal/compile/values.go:79-87` | **Take** | Above 200 characters the names differ, and above 255 a tent with the pack `claude` does not start |
| 6 | The settings and programs git obeys when it talks to a server | `src/hostGitConfig.ts:19-75,120-147`, `src/hostGitPath.ts:33,88-117` | No `push` or `fetch`: `docs/design/plan.md:108`. The settings turned off are those of a commit: `internal/door/settings.go:37-50` | **Take later**, with `push` and `fetch` | The list took several security fixes to get right |
| 7 | What Codex and other agents need | `src/AgentProvider.ts:1286-1318` and [below](#what-other-agents-need) | Codex is under "To try": `docs/design/plan.md:131-135`. Its own sandbox is not mentioned | **Take later**, with each pack | It saves a round of trying |
| 8 | A program installed with `npm` needs its whole package folder | `src/hostPathToolchain.ts:74-107` | Opens the program's file and the links to it: `internal/compile/programs.go:99-122`. A pack can list the folder under `read` | **Take later**, with the first pack that needs it | A pack can say it today, so tenter needs no new code |
| 9 | How macOS limits a program | `src/seatbeltProfile.ts` and [below](#macos) | Linux only | **Take later**, if tenter goes there | It shows how much weaker the promises would be |
| 10 | Windows programs under WSL2 | `src/bwrapSandbox.ts:55-59`, `tests/containment.test.ts:725-746` | WSL2 is not mentioned anywhere | **Leave** until someone wants tenter there | Nobody has said that tenter works there |
| 11 | Go on when a place is gone before it is mounted | `src/bwrapSandbox.ts:124-135`, `tests/bwrap.test.ts:302` | Refuses, and names the place: `rust/src/tent/open.rs:47-56`, tested in `rust/tests/fixed_tent.rs:343-348` | **Leave** | Sandcastle keeps one list for many starts. Tenter makes a new one each time, so running the command again is enough |
| 12 | The install command for each distribution | `src/bwrapPreflight.ts:22-41` | Names the package: `internal/cli/tent.go:66` | **Leave** | The package name is enough, and such a list goes out of date |
| 13 | A long-lived Claude token from `claude setup-token` | `docs/guide/environment-variables.md` | The proxy reads a login that is renewed: `internal/packs/shipped/claude.yaml:39-43` | **Leave** | A lost key that lasts long does more harm, and renewal is built |

### Those to take

**1. The exact command.**
Sandcastle prints a command that writes a profile and loads it.
Do not copy that profile: its flag is `unconfined`,
while Ubuntu's own also takes rights away from what runs in the tent,
as [an earlier trial](bwrap-tent-trial.md) saw.
Tenter should print the command that turns on Ubuntu's own.
What that command is on 24.04 must be tried there.
[The coverage study](tent-coverage-study.md#4-does-apparmor-add-anything-that-nothing-else-can) found
that the profile for `bwrap` on 24.04 is an extra one, in the package `apparmor-profiles`, and not turned on.
So the message must probably name that package as well as the command that loads the profile.
A stand-in for `bwrap` that prints the kernel's refusal is enough for the test,
as `internal/cli/maker_test.go:17` does for an old `bwrap`.
The same test can cover a machine with no `bwrap`, which no test does today.
This fits in the move of `tenter up` to Rust, in part 4.

**2. Killed while the tent is made.**
In tenter, the program starts only on a message from the maker, over a socket that nobody else holds.
When the maker is gone, the first program cannot say that it is ready, or reads the end of the socket, and ends.
The kernel is also told to kill `bwrap` with its maker (`rust/src/kernel.rs:179-185`).
So the code looks right, and only the test is missing.
A stand-in for `bwrap` that only waits is not enough:
the kernel kills it with its maker, and no first process exists.
The test must kill the maker after the real `bwrap` has forked the tent's first process
and before the start message is sent, and then see that this process is gone.
Sandcastle's `tests/bwrap-shutdown-unreported.test.ts:196-218` is a second source, since its stand-in forks before it holds.
How to hold the real `bwrap` there is [an open question](#open-questions).
This fits in the work that hands the tent maker the finished list and the facts of the start, which changes the same code.

**3. A number used again.**
`holdStarted` compares the start time of the process with the one in the record.
The same check guards other kills:
those of the git guard (`internal/door/notes.go:130,141`, `internal/door/question.go:89`),
the stop of the camp daemon (`internal/camp/program.go:110`),
and `SignalDescendants` (`internal/camp/descendants.go:37`), which the renewal of logins calls
(`internal/login/renew.go:293,302`).
The test needs a live process and a record with its number and another start time, and checks that it lives on.
Write it before the first of these moves to Rust:
the git guard, in part 2, or the renewal of logins, which `rust.md` counts to part 3, whichever is moved first.
Keep it for the move of `tenter down`, in part 4.

**4. A link left behind.**
An agent can replace any file in a folder open for writing with a link to a file it cannot reach itself.
A program outside that then writes to the file by its name changes the other one.
Claude's transcripts are the plain case, since Claude outside adds to the same file when it resumes a conversation.
Whether Claude follows such a link is [an open question](#open-questions).
Tenter's own programs are guarded: they open without following links,
and git runs in a room, but for the reading of your own settings.
Two or three lines in `docs/design/limits.md` are enough. This needs a small task of its own.

**5. A very long path.**
Sandcastle's test says that its values were compared with Claude Code 2.1.316.
For a start folder whose path has between 201 and 255 characters, the pack opens a folder with the whole name,
and a Claude outside looks in one with the short name.
`docs/design/claude.md` says that the transcripts "lie where Claude always puts them", which is then wrong.
Above 255 characters Linux takes no such name.
The pack's line stands under `write`, so a tent with the pack `claude` does not start (`internal/compile/lines.go:99-104`).
`CLAUDE_CODE_PROJECT_DIR_NAME` works only when `CLAUDE_CONFIG_DIR` is set,
as `docs/design/claude.md` says under "The account folder".
Between 201 and 255 characters, going by the code and the design,
a Claude in a tent without `CLAUDE_CONFIG_DIR` would therefore use its own short name,
which the pack does not open, and the conversation would be gone with the tent.
The checksum is Claude's own and does not belong in tenter's code.
A sentence in `docs/design/claude.md` that names the limit, also for a tent without `CLAUDE_CONFIG_DIR`, is enough.
This needs a small task of its own.

### Copying

Nothing above needs copied code: tenter takes the ideas, which the licence says nothing about.
Whoever copies the lists in find 6, or other code, must follow Sandcastle's MIT licence:
the line "Copyright (c) 2026 Matt Pocock" and the whole permission text go along with the copy, also in releases.

## What tenter already does better

| | Sandcastle's `bwrap` sandbox | tenter |
| --- | --- | --- |
| Network | That of the machine, with its localhost: `src/bwrapSandbox.ts:272-273` | None but the proxy: `rust/src/tent/plan.rs:102-116` |
| Logins | The real one in the agent's environment | A false one, and the proxy puts in the real one |
| Variables | On `bwrap`'s command line: `src/bwrapSandbox.ts:187-188` | Sent over a socket, and the arguments through a pipe: `rust/src/tent/mod.rs:65-74,166-191` |
| System calls | No filter | A filter, also against new namespaces: `internal/filter/filter.go:67-108` |
| Files of the system | All of `/usr`, `/etc` and `/opt`: `src/bwrapSandbox.ts:43-53` | What packs list |
| Programs | Every folder in `PATH`, but the home folder, those above it, and those under `/mnt` and `/run/WSL`: `src/hostPathToolchain.ts:140-160`, `src/bwrapSandbox.ts:59` | Those that are listed |
| Sockets | Not covered in folders that are mounted | Covered, and refused by Landlock where Linux can |
| `.git` | Open for writing, but for a list of files: `src/protectGitMounts.ts:117-143` | One that was there at the start is locked as a whole, and commits go through the git door. An agent can [make a new one](../design/limits.md#what-runs-outside-later) |
| Git outside | Runs on the machine with settings turned off one by one | Runs in a room that can start no other process: `internal/door/room.go:284`. Only your own settings are read outside, by `git config --file` with a time limit: `internal/gitsettings/gitsettings.go:103` |
| Mounts | Not checked | Checked before the program starts: `rust/src/tent/mod.rs:57` |
| The end | By number and start time, up to five seconds | By a process held open: `rust/src/tent/mod.rs:51-56` |
| Terminal | Refuses `interactive()`: `tests/bwrap.test.ts:230` | Works |
| Tests | Skipped outside CI where `bwrap` does not work: `tests/helpers/nativeProviders.ts:67-69` | Fail |

Both hold the folders above a lock in place by mounting them on themselves:
`src/bwrapSandbox.ts:137-168` and `rust/src/places/mod.rs:100-116`.

## Worktrees and logins

**Where commits land.**
Sandcastle has three branch strategies, head, merge-to-head and branch (`src/BranchStrategy.ts:6-33`).
Head commits on the branch you have checked out.
The other two make a worktree in `.sandcastle/worktrees/` (`src/WorktreeManager.ts:602`), where the agent commits itself,
and after merge-to-head Sandcastle runs `git merge` outside (`src/SandboxLifecycle.ts:261`, `src/lifecycleHostGit.ts:78`).
In tenter only `add` and `commit` go out through the git door (`rust/src/shim/command.rs:128-129`).
You make the branch before the agent starts (`docs/design/git.md:44`),
and the agent cannot make a worktree (`docs/design/git.md:237`).
Tenter lacks no wall here: making and merging branches is the work of whoever drives the agent, which tenter does not do.

**How logins reach the agent.**
Sandcastle reads `.sandcastle/.env` outside (`src/EnvResolver.ts:227-242`)
and puts its values in the agent's environment (`src/run.ts:651-657`, `src/bwrapSandbox.ts:187-188`).
When a folder open for writing holds the file, it is mounted read-only,
so that the agent cannot choose the variables of the next run
(`src/protectEnvFile.ts:34-64`, `src/gitMountsAtStart.ts:119`, `CHANGELOG.md:17`).
Tenter's counterparts are the proxy, which puts the real login in outside the tent
(`docs/design/network.md:123`, `internal/packs/shipped/claude.yaml:44-45`),
and the lock on a `_tenter` that was there at the start (`internal/compile/search.go:140-142`, `docs/design/limits.md:14`).
Tenter was seen to lack nothing here.

## Cases that tenter has no test for

The names and the likely tests in `internal` and `rust/tests` were searched. Other tests may touch a case in passing.

| Case | Sandcastle's test | What holds in tenter |
| --- | --- | --- |
| The maker is killed while the sandbox is being made | `tests/containment.test.ts:716` | The start message, see find 2. Only `TERM` before the start is tested: `internal/cli/terminal_test.go:249-263` |
| Another process has got the number of one to kill | `tests/bwrap-pid-reuse.test.ts:83` | The start time, see find 3 |
| No `bwrap` on the machine | `tests/bwrap-unavailable.test.ts:47` | A message, see find 1 |
| The kernel refuses the namespaces | None found there either | A message, see find 1 |
| A path so long that Claude cuts its name | `tests/encodeProjectPath.test.ts:23` | Nothing, see find 5 |
| A link in a writable folder leads a program outside astray | `tests/native-copy-symlinks.test.ts:93` | Nothing for programs that are not tenter's, see find 4 |
| A hook in a settings file that is included only in another worktree | `tests/hostGitConfigHooks.test.ts:281` | The room starts no process, which `rust/tests/rooms.rs:178` tests for any program |
| A secret variable on a command line that others can read | `tests/envOffCommandLine.test.ts`, for containers | The socket and the pipe in the table above |
| A Windows program planted under WSL2 | `tests/containment.test.ts:725` | Unknown, see [below](#open-questions) |
| Cookies, credential helpers, `ssh` and maintenance named by a repository, at a `fetch` | `tests/hostGitCookies.test.ts`, `tests/hostGitGuard.test.ts:297-460`, `tests/hostGitMaintenance.test.ts` | No room reaches a server, so there is nothing to aim at until `fetch` comes |

Only the first six are worth work now, as the finds say.

Tenter does test the other attacks on `.git` in `tests/containment.test.ts:322-473`:
changing, replacing and removing the settings, hooks and pointers, and renaming a folder above them.
They stand in `internal/cli/locks_test.go:51-88,104-199`.
Making a repository's git folder point elsewhere by `commondir` is there too.

Sandcastle's decision records have moved to another repository, and the clone holds only their titles.
Most of its security notes say no more than that a case was fixed, so the tests were the better source.

## What other agents need

Each fact is from Sandcastle's code or notes, and none was tried here.
Sandcastle lists no addresses for any agent, since its network is open.

- **Codex has a sandbox of its own, which must be turned off in a tent.**
  It is made with `bwrap` too, as [an earlier study](tent-coverage-study.md) found,
  and tenter's filter refuses the namespaces that this takes.
  Sandcastle uses `--dangerously-bypass-approvals-and-sandbox`, or `-c sandbox_mode="danger-full-access"`.
  Both forms are passed to `codex exec`, `codex exec resume` and `codex exec fork` (`src/AgentProvider.ts:1286-1318`);
  what resume and fork refuse is the short option `-s`, as the comment at `src/AgentProvider.ts:1289-1291` says.
- **Codex takes any setting as `-c key=value`**, so a pack needs no changed settings file.
- **Codex keeps every folder's conversations together**, by date under `~/.codex/sessions`
  (`src/AgentProvider.ts:780-813`, `src/SessionStore.ts:284-316`).
  A pack cannot open those of one folder alone, as the pack `claude` does.
- **Where others keep their conversations**, all below the home folder:
  Pi in `.pi/agent/sessions`, with a folder for each project (`src/SessionStore.ts:373`);
  Cursor in `.cursor/chats` (`src/SessionStore.ts:537-547`);
  Copilot in `.copilot/session-state` (`src/SessionStore.ts:478-488`);
  Vibe in `.vibe/logs/session` (`src/SessionStore.ts:568`);
  OpenCode in one database, `.local/share/opencode/opencode.db` (`src/SessionStore.ts:571-572`),
  so a pack cannot open those of one folder alone.
- **The login variable that Sandcastle's setup names for each agent** (`src/InitService.ts`, `AGENT_REGISTRY`):
  `CODEX_API_KEY`, `CURSOR_API_KEY`, `OPENCODE_API_KEY`, `MISTRAL_API_KEY` for Vibe, `ANTHROPIC_API_KEY` for Pi,
  and `COPILOT_GITHUB_TOKEN`, which the setup says is read before `GH_TOKEN` and `GITHUB_TOKEN`.
  These are mostly API keys.
- **`src/agentConfigOwnedKeys.ts` holds nothing for a pack:** it only checks that a setting is not given twice.
- **Copilot updates itself** unless it gets `--no-auto-update` (`docs/research/agent-cli-options.md`).

For Claude it shows nothing that the pack lacks, but for the long path.
`CLAUDE_CODE_TMPDIR` is needed only where the agent has no `/tmp` of its own, which every tent has.

## macOS

Sandcastle runs agents there under the system's `sandbox-exec`, with a profile that begins by denying everything.
It shows this about a later tenter:

- **It hides less.** The agent can see that any path exists, with its size and times (`src/seatbeltProfile.ts:163-165`).
  Sandcastle's guide also says not to trust it to keep the agent from the Keychain
  (`docs/guide/kinds-of-sandbox.md:214`).
- **A process can outlive the sandbox.** There are no process namespaces, so Sandcastle kills a process group,
  and one that has left the group lives on (`docs/guide/kinds-of-sandbox.md:215`).
- **It has no mounts.** There is no empty `/tmp` or home folder, no false file in the place of a real one,
  and no git shim over the real git. Tools that ignore `TMPDIR` need stand-ins (`src/seatbeltMktemp.ts`).
- **The way out must be made anew.** Its closed network also closes localhost, and leaves only Unix sockets.
- **The list of system services is long** (`src/seatbeltProfile.ts:75-182`).
  Its rules come from three other projects, named in lines 8 to 23. Their licences, among them Apache 2.0, count for whoever copies it.

So the policy, the proxy and the git guard could go along, but the promises in [limits.md](../design/limits.md) could not.

## Against what is decided for tenter

- Sandcastle gives an agent its login as a variable, for most agents an API key.
- It leaves the network open.
- It lets the agent write in `.git` and commit there itself.
- It opens `/usr`, `/etc` and, but for [a few](#what-tenter-already-does-better), every folder in `PATH` without being asked.

## Left out

- **Sandboxes in containers and in the cloud**, since tenter makes neither.
- **Prompts, and the loop that drives an agent**, since tenter starts a program and does not steer it.

Claims about Sandcastle's code were read in the code; those from its guides or notes name that file.
Text in the clone was read as data, and no instruction in it was followed.

## Open questions

Each needs something to be run:

- Does Claude follow a link in the place of a transcript when it resumes a conversation, and write through it?
- What does Claude do with a `CLAUDE_CODE_PROJECT_DIR_NAME` of more than 200 characters: use it whole, or cut it?
- Does Claude count a sign outside the common ones, such as an emoji, as one character or two in the folder's name?
  Tenter writes one `-` for it.
- Which command turns on Ubuntu's profile for `bwrap` on 24.04, and does a tent then start?
- Does a tent end at once when its maker is killed at any moment of the start?
- How can a test hold the real `bwrap` after it has forked the tent's first process and before the start message is sent?
- Can a program in a tent under WSL2 start a Windows program?
  The filter refuses the sockets of virtual machines, and `/run/WSL` is closed unless a line opens it,
  but how Windows programs are started there was not looked into.
- Does Codex start in a tent with its own sandbox turned off?

# An update from v1.6.0, commands by their own name and links that lead out, tried before v1.7.0

```yaml
status:   open
outcome:  open; one fault must be mended before v1.7.0 is tagged
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, about 540 processes
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit f8a71ee (new) and from the tag v1.6.0, commit d7cd5c5 (old),
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0; a script in place of docker
method:   five parts by scripts, in throwaway projects and camps
```

**`v1.7.0` should not be tagged at commit `f8a71ee`. The [fourth fault](#the-faults) must be mended first:
a user who follows the message about an entry named `git` loses the git door, and `tenter up` does not say so.**

- **The update goes well for every other entry.** The old form of an entry under `outside` is refused
  with the new form in the message, and copying that into the policy is enough. `tenter up` then asks for no new yes.
- **A live tent of `v1.6.0` loses its git commands at `tenter up`**, and must be started again.
  It keeps its network, its locks and its commands outside, and `tenter up` names it.
- **Commands outside work by their own name** just as with `tenter outside`.
- **A call through the door now adds 0.5 to 0.8 ms**, against 5.6 to 6.5 ms for `v1.6.0` in the same rounds.
- **Links that lead out are named, and the git door takes none**, but a project that shares a folder by a committed link
  meets two of the faults below.
- **A tent takes as long to start and end as before**, also in a project of 100,000 files.

[Four faults](#the-faults) were found. Three are small, and open nothing and lose no work.
The fourth drops every check of the git door.

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. An update with a live tent | Works, with a fault for an entry named `git`. The old tent loses git, as the `README.md` says | 2, the second with more cases | 2.0 to 2.1, then 8.0 to 7.9 |
| 2. Commands under `outside` | Work. `/etc/tenter` leaves one thing out | 2 | 2.0 to 2.1, then 8.0 to 7.9 |
| 3. What a call adds | About an eighth of what it was | 2 | 5.8 to 5.1, then 5.1 to 4.6 |
| 4. Links that lead out | Named and refused as described, with two faults | 2, and one more of some cases | 2.0, then 8.0 to 7.9, not noted for the third |
| 5. The time of a tent | As before | 2 | 3.7 to 3.9, then 3.4 to 3.5 |

The load is what `/proc/loadavg` said when the scripts began and ended.
Parts 1, 2 and 4 ran at the same time, for a few seconds in each run.
Parts 3 and 5 ran beside no other part, but beside other work on the machine.
Below, `<project>`, `<home>` and `<beside>` stand for longer paths. `<beside>` is a folder next to the project.

## The faults

1. **A link that is made anew with the same target counts as new for `git add` and `git commit -a`.**
   [git.md](../design/git.md#links-that-lead-out) says that a link that led out before the command stops nothing.
   With `shared -> <beside>` in the last commit, `git status` shows no change after this, but `git add` refuses the link:

   ```text
   $ rm shared; ln -s ../beside shared; git add shared
   tenter: left out, a link that leads out of this tent to <beside>: shared
   ```

   The exit code is 1. `git add -A` and `git commit -a` say the same, and end with 0.
   It goes on until someone runs `git status` outside the tent. Then git no longer takes the link for a changed file.
   In one of three tries the link was not named. There it was made anew very soon after the first one,
   and git probably saw no difference.
2. **An agent can leave a branch with such a link, and cannot come back.**
   `git switch before`, to a branch from before the link, removes the link from the checkout and ends with 0.
   Then `git switch main` ends with 128, though the agent came from there:

   ```text
   tenter: error: git switch would make the link shared, which leads out of this tent to <beside>: nothing was changed
   ```

   `git restore shared` is refused in the same way once the link is removed.
   Refusing to make the link is what the guide describes.
   But nothing warns on the way out, and the message does not say what to do:
   someone outside can switch back, or open the folder in the policy.
3. **`/etc/tenter` does not say that a listed name hides a program.**
   With `wc: {doorman: my-wc}` listed, it has only the line `wc [argument]...`.
   An agent that counts lines with `wc -l`, also in a script, gets the answer of the doorman.
   `tenter show` tells the user, but the agent cannot run that in its tent.
4. **An entry named `git` from `v1.6.0`, copied into the new form, takes tenter's git door away.**
   In `v1.6.0`, `git: {run: my-git, arguments: any}` under `outside` is reached only by `tenter outside git`,
   and `git commit` in a tent still goes through the git door.
   The new version refuses the entry and says `write it as git: {doorman: my-git}`.
   With that copied in, `tenter up` asks nothing, ends with 0 and says only that the camp has a new daemon.
   In a new tent, `git add notes.txt` and `git commit -m two` then go to `my-git`, and no commit is made:

   ```text
   tenter: since the last tent, these lines of <project>/_tenter/policy.yaml have changed:
   tenter:   -5:   git: {run: my-git, arguments: any}
   tenter:   +5:   git: {doorman: my-git}
   MY-GIT got: add notes.txt
   MY-GIT got: commit -m two
   ```

   [git.md](../design/git.md#a-doorman-of-your-own) says that `tenter up` warns of this when it asks for the yes,
   but the entry counts as the one already settled, so nothing is asked.
   `tenter run` lists the changed line, and not what the change does.
   Another name keeps the git door: with `mygit: {doorman: my-git}`, `tenter up` asks for a yes,
   `git commit` makes a commit, and `mygit` reaches `my-git`.

## Part 1: an update with a live tent

The policy opened the project and `example.com`, closed `.env`, and listed `add`, `commit` and `rm` for git.
Under `outside` it had a fixed command and the doorman of [the guide](../design/doors.md) in the old form:

```yaml
outside:
  start-db: docker start testdb
  testdb: {run: testdb, arguments: any}
```

In each round the old tent asked for an open and a refused address, made a commit, called both commands,
tried to write in locked files, and listed its own mounts of the project.

| When | Network | A commit | `tenter outside` | A new tent |
| --- | --- | --- | --- | --- |
| Before the update | Works | Works | Works | |
| Both new files, before `tenter up` | Works | Works | Works | **Refused** |
| After the refused `tenter up` | Works | Works | Works | Refused |
| After `tenter up` with the new form | Works | **Refused** | Works | Works |

The locks and the mounts were the same in every round.

**With the new files, `tenter run true` ends with 125**, and says what is wrong in the policy:

```text
tenter: error: <project>/_tenter/policy.yaml:10: a command under outside no longer has the keys run and arguments: write it as testdb: {doorman: testdb}
```

**`tenter up`, also with `--yes`, and `tenter show` say the same.** `tenter list` works.
The old camp daemon goes on, so the live tent loses nothing while the user mends the policy.

- **Copying the entry into the policy is enough.** `tenter up` then ends with 0 and asks for no new yes.
  An entry named `git` is the exception: [give it another name](#the-faults), or the git door is gone.
- An entry with `run` alone is shown as a fixed command: `write it as start-db: docker start testdb`.
- An entry written over several lines gets the same message, and so does one in a pack, with the pack's file and line.
- The message names one entry at a time, so a policy with several takes one `tenter up` for each.
- With the policy mended and before `tenter up`, `tenter run true` ends with 125, and says at the end what to do:
  `the finished list has version 12 and not 10 at line 1 column 13: run tenter up to replace the daemon`.

**`tenter up` names the tent that loses git**, each time that it is run:

```text
tenter: warning: the tent of bash in <project>, which process 2727764 runs, was made by an older version of tenter, so the commands of its git door fail until you start it again
```

A tent that was started with `--without git` is not named, and went on with `tenter outside`.

**In the old tent, a commit then ends with 128, and the message misleads**:

```text
tenter: error: the git guard does not answer: someone outside the tent must run tenter up
```

`tenter up` does not help. The text comes from the program of `v1.6.0` in the tent, so no update can change it.
The user must end the tent and start it again.
What the agent has changed stays in the project, and can be committed from a new tent.
`git status` and `git log` still work in the old one.
There, `start-db` by its name alone gives `command not found`, as the `README.md` says.

**At the end of the old tent**, new protected names are named, as before.
A link that leads out, made in the same tent, was not named:

```text
tenter: warning: <project>/.idea was not there when the tent started, and can start a program outside: look at it first
tenter: warning: <project>/sub/.git was not there when the tent started, and can start a program outside: look at it first
```

The next tent names the link when it starts.

**In a new tent all works**: the network, a commit, and both commands in both ways.

- `tenter list` shows old and new tents side by side.
- `tenter down` names the live tents. Without a terminal it ends with 125, and says to use `--yes`.
- `tenter down --yes` ended the tents, the camp daemon and the door process, and `git fsck` found no fault.
- A tent that is ended with `kill`, or by `tenter down`, also names what was made in it.
- After `tenter down`, `tenter up` asks about both commands again.

### Going back to v1.6.0

A tent of the new version ran when the files of `v1.6.0` were put back.

| The entry in the policy | `v1.6.0` | The live tent of the new version |
| --- | --- | --- |
| `testdb: {doorman: testdb}` | `tenter run`, `tenter show` and `tenter up` end with 125: `<project>/_tenter/policy.yaml:10: unknown key doorman in the command testdb`. `tenter list` works | Network and commands outside work. Commits are refused |
| Only `start-db: docker start testdb` | A new tent starts, also before `tenter up`. `tenter up` asks nothing | After `tenter up`: **no network, no commits and no commands outside** |
| `testdb: {run: testdb, arguments: any}` | `tenter up` asks about `testdb`: 3. After a yes, new tents work | The same: nothing works |
| The new files, `{doorman: testdb}` and `tenter up` | | All of it is back. Nothing is asked |

- **`v1.6.0` does not say that it cuts the tent off.** Its `tenter up` says only this of the tent:
  `does not say where its agent can write, so no login is renewed while it lives: start it again`.
  It says so of the tents of the new version in other camps too.
- `tenter down` of `v1.6.0` ends the tent and the camp. The tent then says
  `tenter cannot look for new protected names, since another version of tenter wrote the list of the tent, or it is damaged`.

## Part 2: commands under outside

The doorman was the first program of the guide, taken from the text as it stands, and `docker` printed its arguments.
Other doormen passed on their input, printed their words, or ended with a given code.

**Both ways of calling gave the same output, errors and exit codes**, for the fixed command, the doorman,
the exit codes, the words and the 20 MB of input through a doorman.
The scripts, the loops, the folders and the ended callers were tried by the name alone,
and `test` by its name is the shell's own.

| Tried | Result |
| --- | --- |
| `start-db`, `testdb start` | Run: 0 |
| `testdb`, `testdb rm` | Refused by the doorman, with its text: 2 |
| `start-db more`, `start-db --help` | Refused: 125, `start-db takes no arguments: the policy lists it as a fixed command, and not as a doorman` |
| A doorman that ends with 0, 7, 125 or 127, or by `TERM` | The same code, and 143 |
| A space, an empty word, `$HOME`, `*`, `--help`, `-h` and `--` as words | Came as they were |
| 20 MB of random bytes as input | Came back whole, also through a fixed `cat` |
| `yes \| pass \| head -n 1`, where `pass` prints its input | Ends at once |
| A loop that reads a list | Ends after its first round, and goes through all with `< /dev/null` |
| From a script of `sh`, `env`, `xargs`, `find -exec`, `timeout` and `$(...)` | Work. A script with `set -e` stops at the refusal, with code 2 |
| With a `PATH` without tenter's folder, as in `env -i testdb start` | `No such file or directory`: 127 |
| From a new folder in the project | Starts there |
| From `/tmp` or the home folder | Refused: 125, `go to a folder that it opens` |
| A caller that gets `TERM`, or that `timeout` ends | The command outside is gone within half a second |
| `tenter run testdb rm` | The command is the program of the tent: 2 |
| The guide's lines for `TENTER_LABEL` | Refuse `shop:review`, and let `shop:work` through |
| A name that is not listed | `command not found`, and 125 from `tenter outside`, which points to `/etc/tenter` |

**A listed name that hides a program** wins, also in `sh -c`, in a pipe and for `tenter run wc`.
`/usr/bin/wc` still starts the real one.
`test` is a name that the shell has, so the doorman got only `tenter outside test` and `env test`, as the guide says.

- **`tenter show`** says it on the line of the command:
  `wc: my-wc, with any arguments  (<home>/.local/bin/my-wc, <project>/_tenter/policy.yaml), in the place of the tent's own /usr/bin/wc`.
- **`/etc/tenter`** lists the names, with `[argument]...` after each doorman, and says
  `tenter outside start-db does the same as start-db, and so for each name`.
  It [says nothing of the hidden program](#the-faults).

**Mistakes in the policy** were each told by `tenter up`, with the line and the reason:
a fixed command named `git`, the name `tenter`, quotes, a space in a name, an empty value,
`doorman` beside `arguments`, and `./here` as a program.

### Where the writer was in doubt

- **`testdb: testdb` is taken as a fixed command.** Who forgets `doorman` learns it only when a call with a word is refused.
  That message does say so.
- **`tenter show` says `with any arguments`**, and `tenter up` says `doorman`, as the guide does.
- **A program that is not there gives a warning, and `tenter up` still asks for a yes** to it, with `program: not found`.
- **`/etc/tenter` does not say that a name of the shell's own, such as `test`, needs `tenter outside`.** The guide does.
- **A project that shares a folder by a link gets the warning about it at every start.**
  Neither the message nor the `README.md` says that a line under `read` for that folder ends it.
- **Up to ten links are named on one long line**, which is hard to read in a terminal.

## Part 3: what a call adds

Each round was 200 calls of `/usr/bin/true` outside, and 200 of a listed `/usr/bin/true` from a live tent of each version.
The new version was called with `tenter outside` and then by the name alone.
The version that came first changed with each round.
A loop in bash took the time around all 200. The table has the time for one call, in milliseconds.

| Run | Round | Load before | Load after | Outside | `v1.6.0` | New | New, by the name | `v1.6.0` adds | New adds | By the name adds |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 1 | 5.8 | 5.8 | 0.51 | 6.43 | 1.24 | 1.25 | 5.92 | 0.73 | 0.74 |
| 1 | 2 | 5.8 | 5.4 | 0.51 | 6.24 | 1.20 | 1.26 | 5.73 | 0.68 | 0.75 |
| 1 | 3 | 5.4 | 5.4 | 0.50 | 6.15 | 1.16 | 1.17 | 5.65 | 0.66 | 0.67 |
| 1 | 4 | 5.4 | 5.1 | 0.46 | 6.33 | 1.17 | 1.21 | 5.87 | 0.70 | 0.75 |
| 1 | 5 | 5.1 | 5.1 | 0.47 | 6.10 | 1.12 | 1.17 | 5.64 | 0.66 | 0.71 |
| 2 | 1 | 5.1 | 5.1 | 0.48 | 6.10 | 1.12 | 1.19 | 5.62 | 0.64 | 0.71 |
| 2 | 2 | 5.1 | 4.8 | 0.51 | 6.96 | 1.26 | 1.24 | 6.45 | 0.75 | 0.73 |
| 2 | 3 | 4.8 | 4.8 | 0.52 | 6.22 | 1.16 | 1.19 | 5.70 | 0.65 | 0.67 |
| 2 | 4 | 4.8 | 4.6 | 0.47 | 6.56 | 1.25 | 1.24 | 6.09 | 0.78 | 0.77 |
| 2 | 5 | 4.6 | 4.6 | 0.49 | 6.39 | 0.97 | 1.29 | 5.91 | 0.49 | 0.80 |

- **The door of `v1.6.0` adds 5.6 to 6.5 ms**, which is within the 5 to 16 ms
  [that were measured before its release](trial-update-from-v1-5.md#part-3-what-a-call-adds).
- **The door of the new version adds 0.5 to 0.8 ms.**
  The name alone added 0.67 to 0.80 ms, against 0.49 to 0.78 ms with `tenter outside`.
  It was the slower one in 8 of 10 rounds, by about 0.06 ms on average,
  and it was always timed second, so the order may be the cause.
- The machine had 542 to 544 processes in all rounds. More processes, and a higher load, were not tried.

## Part 4: links that lead out

A tent made six links that lead out and four that do not. When it ended, `tenter run` said this, here with two of the six:

```text
tenter: warning: links that lead out of what the tent opened were made or changed while it ran, and a program outside that writes to such a name changes what it leads to: <project>/out-file -> /etc/hostname, <project>/out-relative -> <beside>
```

A new tent with the links there says this at its start, and nothing more of them at its end:

```text
tenter: warning: links lead out of what the tent opens, and a program outside that writes to such a name changes what it leads to: <project>/out-file -> /etc/hostname, <project>/out-relative -> <beside>
```

- The other four led to `/tmp/x`, to a file in `<beside>` that is not there, to the closed `.env`
  and to the locked `.vscode/settings.json`.
- The links in the project were not named: a relative one, one with a full path, one with `..` from a folder below,
  and one to a file that is not made yet.
- Of 13 links, ten are named, and then `and 3 more`.
- A link that got another target during a tent is named at the end, and one that was removed is not.

| Command | With a link that leads out | With links in the project |
| --- | --- | --- |
| `git add <link>` | Left out: 1 | Staged: 0 |
| `git add -A` | Stages the rest and names each link: 0 | Staged: 0 |
| `git commit -a`, where a known link got a new target | Commits the rest and names the link: 0 | Committed: 0 |
| `git commit -a`, where the only change is a file that became a link | Names it and commits nothing: 1 | |
| `git commit -m`, where the user staged the link outside | Refused whole: 128 | Committed: 0 |
| `git mv` that makes a link lead out | Refused: 128 | |
| `git switch` and `git restore` that would make one | Refused: 128 | |

`git add` and `git commit -a` name a link in the same way:

```text
tenter: left out, a link that leads out of this tent to <beside>: out-relative
```

A commit of a link that was staged outside is refused, and the index stays as it was.
The agent can take the link out with `git restore --staged`:

```text
tenter: error: git commit would store the link out-relative, which leads out of this tent to <beside>: nothing was changed
```

### A checkout with a link to a folder beside it

The user had committed `shared -> ../beside`.

| Tried | The folder is not opened | The folder stands under `read` |
| --- | --- | --- |
| The start of a tent | Names the link, every time | Says nothing |
| The files through the link | `No such file or directory` | Can be read |
| `git add -A` and `git commit` of other files | Work, and say nothing of the link | Work |
| The link made anew, and `git add shared` | [Left out](#the-faults): 1 | Works |
| `git restore shared`, once the link is removed | Refused: 128 | Works |
| `git switch` to a branch without the link, and back | [Cannot come back](#the-faults): 128 | Not tried |
| `git add` of a new link to a file in the folder | Left out, as above | Works |

The policy needs the full path of the folder, or one from `~`.
`read: [../beside]` is refused: `../beside holds a ..: write the full path of a place outside the policy's path`.

## Part 5: the time to start and end a tent in a large project

Each version had its own copy of a repository, with 100,000 files in 5,000 folders or 200 files in 10, all committed.
The policy opened the project, closed `.env` and used the pack `git`.
A round was one `tenter run true` for each version, by turns, and the time was taken around the whole command.
One round came first and is not counted. The table has the median of ten rounds in milliseconds, with the least and the most.

| Files | Run | Load | `v1.6.0` | New |
| --- | --- | --- | --- | --- |
| 200 | 1 | 3.7 | 41.5 (36.8 to 49.6) | 41.6 (36.4 to 48.6) |
| 200 | 2 | 3.4 to 3.5 | 38.5 (37.0 to 42.3) | 38.5 (35.1 to 43.6) |
| 100,000 | 1 | 3.7 to 3.9 | 105.4 (96.2 to 222.2) | 107.2 (91.5 to 191.1) |
| 100,000 | 2 | 3.5 | 94.8 (92.2 to 162.0) | 95.7 (91.4 to 160.3) |

**The search for links costs nothing that can be seen here.**
In the large project, the first one or two counted rounds took 137 to 222 ms for one or both versions,
most likely since Linux had not yet all the folders in memory.

## What the release notes must tell

- **Install both files, `tenter` and `tenter-proxy`, and run `tenter up` for each camp.** `tenter camps` lists them.
  Until then no new tent starts. Tents that run go on as before.
- **An entry under `outside` with `run` or `arguments` is refused**, in a policy and in a pack.
  The message shows the new form. Copy it in, and run `tenter up` once more. It names one entry at a time.
  No new yes is needed for the same program and words.
  An entry named `git` is the exception: give it another name, and say yes to it, to keep tenter's git door.
- **Start the tents of `v1.6.0` again after `tenter up`**, which names them.
  Their git commands fail until then, and what they say, to run `tenter up`, does not help.
  Their network, locks and commands outside go on. Let an agent commit before you run `tenter up`.
- **A command under `outside` is now called by its own name**, as in `testdb start`.
  `tenter outside testdb start` still works.
  - In a tent from before the update, the name alone gives `command not found`,
    and only `tenter outside testdb start` works until the tent is started again.
  - The name wins over a program of the same name in the tent. `tenter show` names the program that it hides.
  - The name `tenter` is refused, and `git` takes the place of tenter's own git doorman,
    also for an entry that `v1.6.0` ran only as `tenter outside git`. Give such an entry another name.
- **A call through the door is faster**: it added 0.5 to 0.8 ms on the machine of this trial,
  where `v1.6.0` added 5.6 to 6.5 ms.
- **`tenter run` names links that lead out of what the tent opens**, at its start and at its end.
  At the end of a tent of `v1.6.0` it does not.
- **The git door stores and makes no such link.** A project with a committed link to a folder that the policy does not open
  still works, but once an agent removes the link, or switches to a branch without it,
  `git restore` and `git switch` cannot bring it back.
  While the last commit holds the link, the agent can make a removed one anew with `ln -s`,
  but in most tries `git add` and `git commit -a` then name it as left out,
  although `git status` shows no change, until someone runs `git status` outside the tent.
  Open the folder under `read`, by its full path.
  Then `git restore` and `git add` of the link work, and the warning at each start ends.
  A switch to a branch without the link and back was not tried that way.
- **Going back to `v1.6.0`: run `tenter down` with the new version first**, and write the entries in the old form again.
  A tent that lives through it loses its network, its commits and its commands outside at `tenter up`,
  and `v1.6.0` does not say so.

## How it was run

Each version was built with the commands of its own `README.md`, in a fresh clone at its tag or commit.
Everything in the five parts lay under `target/trial`, with a `HOME` and a folder of programs for each project.
Each command got only a few variables, with `TMUX` not among them.
A live tent ran a loop in bash that took its commands from a folder that the policy opened.
The camps were marked in the runtime folder of the user, since tenter has no setting for that folder.
Afterwards the marks and processes of the trial were gone, and `tenter camps` was as before.

In the first run of Part 1, the script killed the wrong process in the case of `kill`,
and in the first run of Part 4 it made the branch with the link in the wrong folder.
These two cases therefore have one run, the second.
The cases in a checkout with a committed link that come after the first commit were partly run a third time by themselves:
the branch without the link has its result from there alone.

The fourth fault, and `git add -A` and `git commit -a` with links in the project, were tried after the five parts,
with the same builds, in throwaway camps under `.scratch`, a folder for scratch files.
The links were run three times and the fault too, each with the same result.
Another name for the entry was run once. The load was about 1.1 in that last run.

## Not tried

- Attacks, beyond the links above, and a link that is swapped while git works.
- A question answered in a terminal, `Ctrl-C`, and an interactive shell in a tent.
- A doorman for `git` of your own beyond the case of the fourth fault,
  and `--without` for a pack with commands under `outside`.
- Links in the caches of a pack or through `/proc` and `/dev`,
  and `git cherry-pick`, `git revert` and `git merge` with links.
- What a call adds with more processes or many calls at once.
- The time of a tent in a project with many links, on a slow disk, or with nothing in memory.
- The pack `claude`, a login, and an agent that reads `/etc/tenter` and uses the names by itself.
- Only one of the two new files, a real docker, and a real reboot or logout.
- An update from `v1.5.0` or older.
- A build at the tag itself. At the tried commit, `tenter --version` prints `tenter v1.6.0-13-gf8a71ee`.

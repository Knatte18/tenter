# An update from v1.5.0, the door for commands and the new git commands, tried before v1.6.0

```yaml
status:   open
outcome:  open; v1.6.0 can be tagged at the tried commit
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors,
          about 550 processes in the second run of Part 3
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit d7cd5c5 (new) and from the tag v1.5.0, commit e9c1bb7 (old),
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0; a script in place of docker
method:   four parts by scripts, in throwaway projects and camps
```

**`v1.6.0` can be tagged at commit `d7cd5c5`. Nothing must be mended first.**

- **The update goes well, once `tenter up` is run.** A live tent of `v1.5.0` then has its network, its git door and its locks.
  Between the new files and `tenter up`, no new tent starts and no old tent can commit. Both say to run `tenter up`.
- **The door does what its guide says**, also when the caller, the tent or the door process is killed.
- **A call through the door takes longer than was told**: on this machine it added 5 to 6 ms in one run,
  and 12 to 16 ms in the other, which had a higher load,
  not 1.0 to 1.4 ms.
- **The new git commands work**, and refuse a locked file without changing anything.

[Five small faults](#the-faults) were found: three in messages, one in what a call costs, and one in what the guide leaves out.
None opens anything or loses work.
How the door stands against an attack was not tried here.

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. An update with a live tent | Works after `tenter up`. Going back cuts live tents off | 2, the second with more cases | 17.2 to 16.0, then 10.5 to 9.6 |
| 2. The door, `tenter outside` | Works. Three messages and the guide have faults | 2, and a part of it once more | 17.2 to 9.1, then 10.5 to 6.2, then 15.5 to 14.7 |
| 3. What a call adds | More than was told, and more with more processes | 2 | 7.7 to 21.9, then 14.7 to 12.8 |
| 4. The new git commands | Work | 2, the second with more forms | 17.2, then 10.5 to 10.2 |

The load is what `/proc/loadavg` said when the scripts began and ended.
Parts 1, 2 and 4 ran at the same time. Part 3 ran beside no other part, but beside other work on the machine.
Below, `<project>` and `<home>` stand for longer paths.

## The faults

1. **A call costs more the more processes the machine has.**
   Before the door process gives the answer, it reads the state of every process on the machine,
   to see whether any of the command's group is left (`has_live_member` in `rust/src/camp/process.rs`).
   [Part 3](#part-3-what-a-call-adds) has the figures.
2. **In a tent that was started while the door process was dead, the refusal gives the wrong reason.**
   `tenter run` warns rightly. In the tent, `/etc/tenter` names the commands, but `tenter outside start-db` says:

   ```text
   tenter: error: the command was not run outside: the policy of this tent lists none under outside
   ```

   The policy does list it. After `tenter up`, the same tent can run it, and nothing in the refusal says so.
3. **`tenter outside` without a name does not ask for one.** In a tent it ends with 125 and this:

   ```text
   tenter: error: this is a tent, and here only tenter ask and tenter outside work, of all of tenter's commands
   ```

   `tenter` has a better text, which begins with `name a command, as in`, but a tent never gets to it.
4. **The refusal of quotes in the policy shows two backslashes for one**:
   `quoted runs as it is written, without a shell, so quotes and \\ would be passed on`.
5. **A call takes all input that it can get, also for a command that reads none.** This loop ends after its first round:

   ```sh
   printf 'one\ntwo\nthree\n' | while read -r word; do tenter outside start-db; echo "$word"; done
   ```

   With `< /dev/null` after `start-db`, it goes through all three.
   [packs.md](../design/packs.md#commands-that-run-outside) says that input passes "as if the command ran in the tent",
   where a command that reads nothing takes nothing. Neither it nor the guide warns.

## Part 1: an update with a live tent

The policy opened the project and `example.com`, closed `.env`, and listed the five git commands that `v1.5.0` knows.
The project held a `.vscode`.
In each round a tent asked for an open and a refused address, made a commit, and listed its own mounts of the project.
The new files were put in place with the last two commands of the `README.md`, while the old camp and its proxy ran.

| When | The tent of `v1.5.0` | A new tent |
| --- | --- | --- |
| Before the update | Network and commits work | |
| Both new files, before `tenter up` | **Network works, commits are refused** | **Refused** |
| After `tenter up` | Network and commits work | Works |
| After a command under `outside` and one more `tenter up` | The same | Works, and can run the command |
| Beside a new tent | The same | The same |

**Before `tenter up`, `tenter run true` ends with 125**, and says at the end what to do:

```text
tenter: error: the camp daemon does not serve the tent: <camp>/tents/<tent>/list cannot be read: the finished list has version 10 and not 9 at line 1 column 13: run tenter up to replace the daemon
```

**A commit in the old tent is refused in the same time**, and nothing is changed:

```text
tenter: error: the git guard could not run git: tenter was replaced since the camp was started: someone outside the tent must run tenter up
```

This is new to a user of `v1.4.0`, where [both worked before `tenter up`](trial-update-from-v1-4.md#part-1-an-update-with-a-live-tent).
When the key `outside` was in the policy already, `tenter run` said instead that the command is not settled,
and also to run `tenter up`.

**The old tent keeps its locks.** Its mounts of the project were the same in every round. After the update, one `git rm` in it gave:

```text
tenter: error: git rm would change .vscode/settings.json, which is locked in this tent by tenter's own rule: nothing was changed
```

**The old tent has no `tenter outside`**, also after the policy lists a command and `tenter up` has a yes to it.
It holds the program of `v1.5.0`, which ends with 125 and this:

```text
tenter: error: this is a tent, and here only tenter ask works, of all of tenter's commands
```

**`tenter list` shows both tents**, and `tenter down` names both and asks.
Without a terminal it refused, and said to use `--yes`. `n` stopped nothing.
After `y` the tents, the camp daemon and the door process were gone, and `git fsck` found no fault.

### Going back to v1.5.0

A tent of the new version ran, with a command under `outside`, when the files of `v1.5.0` were put back.

| When | What happens |
| --- | --- |
| With the key `outside` in the policy | `tenter run`, `tenter show` and `tenter up` end with 125: `<project>/_tenter/policy.yaml:8: unknown key outside`. `tenter list` and `tenter down` work |
| Without the key, before `tenter up` | A new tent starts. The live tent has network, but its commits are refused |
| Without the key, after `tenter up` | New tents work. **The live tent has neither network nor commits. It can still run the command outside** |
| The new files again, and `tenter up` | The live tent has all of it back |
| `tenter down` of `v1.5.0` | Ends the tents and the camp. The door process ends by itself soon after, in one of two runs not yet after half a second. A command that ran was gone with it |

- **`v1.5.0` does not say that it cuts the tent off.** Its `tenter up` says only this of the tent:
  `does not say where its agent can write, so no login is renewed while it lives: start it again`.
- It says so of the tents of the new version in every other camp too, though these go on as before.
- The door process lives on, since `v1.5.0` knows nothing of it.
  Taking the key out of the policy therefore does not take the command from a tent that runs.
- After the `tenter down` of `v1.5.0`, the new version asked about the command again.
- With one of the new git commands in the policy, `tenter up` of `v1.5.0` ends with 125 too:
  `the git door knows no command switch: git takes add, commit, rm, mv and restore`.

## Part 2: the door

The filter was the first program of [the guide](../design/doors.md), taken from the text as it stands.
`docker` was a script that prints its arguments.
A fault in a script of the trial cut both runs short in the cases of killed processes, so that half was run once more by itself.
These cases therefore have one whole run, the log under `target/trial/runs/ends-1`:
a caller that gets `TERM`, `Ctrl-C`, `setsid`, `tenter up` while a command runs,
what becomes of a command and its caller when the door process is killed,
the refusal of the next call, the commits beside the dead door process,
and the refusal of a command that left the policy.
In the logs of `door-1` and `use-2`, those steps gave up waiting, found no file, printed nothing or were not taken.

### The question of tenter up

Without a terminal, `tenter up` ends with 3 when it must ask, and starts nothing. This is all it shows:

```text
tenter: the command testdb in <project>/_tenter/policy.yaml, which runs outside the tents with all your rights, is new:
tenter:   run: testdb
tenter:   arguments: any
tenter:   program: <home>/.local/bin/testdb
tenter: error: the commands above are not settled, and there is no terminal to ask in: run tenter up --yes to settle them
```

| Step | `tenter up` |
| --- | --- |
| A new command | Asks: 3 |
| In a terminal, `n` and then `y` | Settles nothing and ends with 125, and then starts the camp |
| One more command, or a changed line | Asks about that one alone, and shows what it was before: 3 |
| The policy is changed while it asks | Shows what is new after the `y`, and asks again |
| After a reboot | Asks nothing, and the command runs |
| After `tenter down` | Asks about all: 3 |
| Other contents in the same program | Asks nothing |
| A program of the same name earlier in `PATH` | Asks, and shows both paths: 3. Until then the settled one runs |

- Until a changed line is settled, `tenter run` ends with 125, names the command and says to run `tenter up`.
- A reboot was played by removing the camp's folder in the runtime folder, after which the camp daemon and the door process ended.
- After that, `tenter down` said only `no camp covers <project>`, and the yes stayed until `tenter up` and `tenter down` were run.
  Commit `0d248cd` on `main`, after the tried one, changes this. It was not tried.
- Ten mistakes in the policy were tried, such as `arguments: all`, `~/bin/docker ps`, an unknown key and a name with a space.
  `tenter up` told of each. Nine were refused with the line and the reason,
  and a program that is not there gives a warning and the question.
- A program in the project was refused, since an agent could replace it.

### What passes through

- **Input, output and errors** came through whole and apart, also 20 MB of random bytes.
- **Exit codes:** 0, 1, 2, 7, 125 and 127 came as they were, and a command that ended itself with `TERM` gave 143.
- **Without `arguments: any`**, one argument too many is refused:
  `start-db takes no arguments: the policy lists it without arguments: any`.
- **With it**, a space, an empty word, `$HOME`, `*` and `--help` came as words of their own, and were not touched.
- **A name that is not listed** is refused: `the policy of this tent lists no docker under outside: /etc/tenter names what it lists`.
- **The command starts in the folder of the caller**, also a new one.
  From `/tmp` and from the home folder it was refused:
  `the policy does not open /tmp, where it would start: go to a folder that it opens`.
- A command that leaves a process behind does not hold up the call, and `tenter outside try yes | head -n 1` ends at once.

### What is told

- **`tenter show`** lists each command with its line, the full path of the program and the file it stands in,
  under `commands that run outside, with all your rights`.
- **`/etc/tenter`** lists the names in the form the agent types, and says what 125 means and that `/tmp` is not shared.
- **`tenter camps --json`** has `"door":"running"`, and no such key when the policy lists no command.
- **`TENTER_FOLDER`, `TENTER_WRITE` and `TENTER_LABEL`** held the folder, both folders of two `--write`, and the label.
  A tent that set `TENTER_LABEL` and `TENTER_FOLDER` itself changed nothing. Other variables are those of `tenter up`.
- The filter of the guide that goes by the label refused `shop:review` and let `shop:work` through.
- A command that starts a tent of its own worked, and the closed `.env` was closed there.

### When something is killed

| What happens | The command | What the user or the agent is told |
| --- | --- | --- |
| `tenter outside` gets `KILL` or `TERM` | Ends | Nothing by tenter |
| `Ctrl-C` in the terminal of the tent | Ends | Nothing by tenter. The exit code is 130 |
| `tenter run` is killed | Ends | Nothing by tenter |
| A process of the command has a session of its own, by `setsid` | That process lives on, as the guide says | |
| `tenter up` | Ends | 125 to the caller. Nothing to the one who runs `tenter up` |
| The door process is killed | **Lives on until the next `tenter up` or `tenter down`** | 125 to the caller |

- At `tenter up`, the caller reads
  `the command outside was cut off: tenter stopped it, since the door was started again or the camp stopped`.
- When the door process is killed, it reads
  `the command outside was cut off: the door process of the camp is gone, and someone outside the tent must run tenter up`.
- The next call is refused with `the camp does not answer: someone outside the tent must run tenter up`, and more.
- Commits worked beside the dead door process, and `tenter camps --json` had `"door":"crashed"`.
- After `tenter up`, the live tents could call again without being started anew.
- When a command left the policy, `tenter up` named the live tent that has it, and its calls were refused.

### Where the writer was in doubt

- **Only `tenter camps --json` tells the user that the door process is dead.**
  `tenter camps` says `running`, `tenter list` says nothing,
  and the `tenter up` that mends it says the same as any other time.
- **`tenter up` cuts off the commands that run, and does not say so** to the one who types it. The guide does.
- **A filter can be changed without a new yes.** [packs.md](../design/packs.md#commands-that-run-outside) says so. The guide does not.
- **A live tent does not get a command that is listed later.**
  The refusal sends the agent to `/etc/tenter`, and does not say that a new tent would have it.
- **125 can come from the command too.** Only the text on standard error tells the two apart, as the guide says.

## Part 3: what a call adds

Each round was 200 calls of `/usr/bin/true` outside, and then 200 of a listed `/usr/bin/true` with `tenter outside` from one live tent.
A loop in bash took the time around all 200. The table has the time for one call, in milliseconds.

| Run | Round | Load before | Load after | Outside | Through the door | The door adds |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 1 | 7.7 | 18.4 | 0.36 | 15.3 | 15.0 |
| 1 | 2 | 18.4 | 19.7 | 2.16 | 17.4 | 15.2 |
| 1 | 3 | 19.7 | 20.2 | 0.82 | 15.3 | 14.4 |
| 1 | 4 | 20.2 | 20.2 | 1.26 | 16.9 | 15.6 |
| 1 | 5 | 20.2 | 21.9 | 1.07 | 13.4 | 12.3 |
| 2 | 1 | 14.7 | 14.7 | 0.56 | 6.3 | 5.8 |
| 2 | 2 | 14.7 | 13.7 | 0.43 | 6.2 | 5.8 |
| 2 | 3 | 13.7 | 13.7 | 0.49 | 6.0 | 5.5 |
| 2 | 4 | 13.7 | 13.7 | 0.33 | 5.3 | 5.0 |
| 2 | 5 | 13.7 | 12.8 | 0.35 | 5.2 | 4.9 |

- **The door adds 4.9 to 15.6 ms**, and not the 1.0 to 1.4 ms in the description of the change that made it.
  The same description gives 0.8 to 3.9 ms for rounds while the machine was busier,
  and even the lowest figure here is above that.
  Those figures were taken before its last fixes, as it says itself.
- **It is not the start of the program.** In the same rounds, `/usr/bin/true` in the tent took as long as outside,
  and `tenter --version` in the tent 0.3 to 1.4 ms.
- **It grows with the number of processes.**
  The second run had 553 to 557 processes on the machine. One more round, beside 500 more that only slept, had 1052.
  Outside, a call took 0.32 ms there, and through the door 9.6 ms, against 5.2 ms right before.
  The processes were counted only in the second run,
  so the gap between the two runs cannot be divided between load and processes.

For a command such as `docker start` this is little. For a filter that is called hundreds of times, it is felt.
The load came from other work on the machine, so the figures show the size of the cost and not its least value.

## Part 4: the new git commands

The policy listed all fourteen commands. The repository had a branch `locked` that changes `.vscode/settings.json`.

| Tried | Result |
| --- | --- |
| `git add -A` beside a changed file, a new one, and a closed `.env` that git ignores | Stages the first two, says nothing of `.env`, and ends with 0 |
| `git add .env`, also with `-f` | Left out and named, with the line that closes it: 1 |
| `git branch`, `git switch`, also with `-c`, `-f` and `--detach`, `git checkout`, also with `-b`, `--detach` and `-` | Work |
| `git switch` to a branch that only the remote has | Makes the branch, and notes no branch to follow |
| `git switch` to a tag without `--detach` | Refused, and says to add it or to use `-c` |
| `git switch` to a branch that another worktree has | Refused by git |
| `git tag`, also with `-a` and `-m` or `-F` | Work |
| `git merge --ff-only` | Moves the branch forward. Refused when both branches have commits, and without the option |
| `git cherry-pick`, also with `-n` and `--quit`, and `git revert` | Work |
| A `git cherry-pick` that does not fit | Leaves both sides in the file, ends with 1, and says how to go on |
| `git reset` with `--soft`, `--mixed` and `--hard`, `git clean`, `git mv`, `git rm`, and `git restore`, also with `-s` | Work |
| `git cherry-pick --abort`, `git branch -D`, `git stash` | Refused, with what to do instead |

**The refusal of a locked file**, from `git switch locked`, which ended with 128:

```text
tenter: error: git switch would change .vscode/settings.json, which is locked in this tent by tenter's own rule: nothing was changed
```

The branch, the file and `git status` were as before. `git cherry-pick locked` gave the same with its own name.
Afterwards `git fsck` found only trees that nothing points to.

## What the release notes must tell

- **Install both files, `tenter` and `tenter-proxy`, and run `tenter up` for each camp at once.** `tenter camps` lists them.
  Until then no new tent starts, and no tent that runs can commit. The network of running tents goes on.
- **Tents of `v1.5.0` that still run then keep their network, their git door and their locks.**
  They cannot use `tenter outside`: start them again for that.
- **A policy or a pack can list commands under `outside`**, which an agent runs outside its tent with `tenter outside <name>`.
  - They run with all your rights. Read [the guide](../design/doors.md) before you list one that takes arguments.
  - `tenter up` asks about each. Without a terminal it ends with 3, or agrees with `--yes`.
    The yes lasts over a reboot, until the line or the path of the program changes or `tenter down` is run.
    At the tried commit, after a reboot run `tenter up` first and then `tenter down` to take a yes back,
    since `tenter down` alone finds no camp and leaves it.
    This advice falls away when the release also holds commit `0d248cd`, which was not tried.
  - Every `tenter up` ends the commands that run.
  - A call takes the input that it is given. In a loop that reads, put `< /dev/null` after it.
  - A call adds some milliseconds, and more on a machine with many processes.
- **`tenter run --label <text>` is new**, and tells those commands what a tent is for.
- **`tenter camps --json` has the key `door`** for a camp with such commands. When it is `crashed`, run `tenter up`.
- **The policy can list nine more git commands**, for branches, tags and commits:
  `reset`, `checkout`, `switch`, `branch`, `tag`, `revert`, `cherry-pick`, `clean` and `merge`.
  `git reset --hard`, `git clean` and the option `-f` can delete changes that are in no commit.
- **Going back to `v1.5.0`: run `tenter down` with the new version first**, and take `outside`
  and the new git commands out of the policy.
  Tents that live through it lose network and commits, and `v1.5.0` does not say so.
  They can still run their commands outside, until `tenter down`.

## How it was run

Each version was built with the commands of its own `README.md`, in a fresh clone at its tag or commit.
Everything lay under `target/trial`, with a `HOME` and a folder of programs for each run.
Each command got only a few variables, with `TMUX` not among them.
Questions were answered, and `Ctrl-C` was typed, in a terminal that a small Go program made for each command.
The camps were marked in the runtime folder of the user, since tenter has no setting for that folder.
Afterwards the marks and processes of the trial were gone.

## Not tried

- Attacks on the door, beyond a tent that sets the three variables itself.
- Commands under `outside` in a pack, and `--without` for such a pack.
- The limit of 32 commands at once, a command that takes no notice of `TERM`, and many full tents.
- A real docker, a real reboot or logout, and a camp in the home folder itself.
- The pack `claude`, a login, and an agent that reads `/etc/tenter` and uses the door by itself.
- Only one of the two new files, and a git command under way while `tenter up` replaces the daemon.
- The new git commands with a submodule, a filter such as Git LFS, or a commit under way in another tent.
- What a call adds on a quiet machine.
- An update from `v1.4.0` or older.
- A build at the tag itself. At the tried commit, `tenter --version` prints `tenter v1.5.0-5-gd7cd5c5`.

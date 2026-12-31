# Trial: every command and flag, and a new user's first tent

Does every command and flag of `tenter` do what its help and [the camp design](../design/camp.md) say,
and does a new user get from nothing to a working tent by the messages alone?

```yaml
status:   open
outcome:  open; every command did what its help says, and a new user gets to a commit in a tent by the messages; eight small faults
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 31 GB of memory
tools:    tenter and tenter-proxy built from commit 220f607, Go 1.26.8, Rust 1.100.1
method:   scripts that ran each command and kept its code, output and errors apart,
          and a small program that typed in terminals of its own;
          all in throwaway projects with a HOME of their own
```

## The answer

**Yes to both, with eight small faults.** None loses work.
The first can lead a user to a camp without what the project's own policy closes.

What held:

- **Every command and flag** ended with the code that the design gives, except as in fault 5.
  Every refusal began with `tenter: error: `, stood on standard error alone and ended with 125,
  or with 3 where `tenter up` needs a yes.
- **`tenter run`** passed on all 256 exit codes, the signals, the input and 1 GB in each direction.
  Nothing that a program left in the background lived on.
- **In a terminal**, a shell, `less` and `vim` worked as without tenter,
  with `Ctrl-C`, `Ctrl-Z`, `Ctrl-D` and a new window size.
  The settings of the terminal were the same afterwards.
- **Only `y` and `yes` count as a yes**, in small or capital letters.
- **`tenter approve`** kept every comment and every other line of the policy.
- **A new user** got from an empty `HOME` to a commit in a tent, and to `tenter down`, by the messages alone.

### The faults

The name in brackets is that under which the fault is followed up.

1. **`tenter up` gives advice that leads wrong when it finds no `_tenter`** (`T1`, `up-init-advice-misleads`).
   It always says `run tenter init to make one`.
   In a subfolder of a project whose camp is down, following that makes a second policy there,
   and a camp that covers only the subfolder.
   The project's own policy, with what it closes, is passed over without a word.
   After `tenter up ./shop`, the advice makes the policy in the wrong folder.
   After `tenter up ./missing`, it leads to a bare `No such file or directory`.
2. **An example in [packs.md](../design/packs.md#commands-that-run-outside) does not work in a shell**
   (`T1`, `up-init-advice-misleads`).
   The agent is to run `jobs add nightly`, but `jobs` is a builtin of `sh` and `bash`: `sh: 1: jobs: No such job: add`.
   `tenter outside jobs add nightly` works.
3. **Each `git status` in a tent warns about tenter's own folder** (`T17`, `status-warns-about-tenter`):
   `warning: could not open directory '.tenter/': Permission denied`.
   The list and the code are right. It is the first thing that a new user sees of git in a tent.
4. **`tenter ask network ''` gives a message without a subject** (`T18`, `ask-empty-value`):
   `tenter: error:  is not an address with a dot in it, such as nrk.no or example.com:8443`.
5. **A reader that ends early can make `tenter` end with 141** (`T24`, `completion-pipe-ends-with-141`),
   as in `tenter completion bash | true`.
   [camp.md](../design/camp.md#the-commands) gives 125 for a failure and 0 for anything else.
6. **The message for a missing program names no file and no line** (`T24`, `completion-pipe-ends-with-141`).
7. **Neither the first policy nor the help says where the keys are explained** (`T24`, `completion-pipe-ends-with-141`).
8. **`tenter log` does not say which line opens a refused `https` address** (`T24`, `completion-pipe-ends-with-141`).

### Where the messages did not suffice for a new user

Fault 1 is one such place: from a subfolder, `tenter run` says `run tenter up first`,
and `tenter up` then leads to a second policy.
The others stopped nothing, but the user had to guess:

- `tenter init` says to read the policy, which shows four keys (fault 7, `T24`).
  Nothing there, and nothing in `tenter --help`, says that `commands` and `network` exist.
- `it is on this machine, but no line under commands lists it` names the key,
  but neither the file nor the line to write (fault 6, `T24`).
  The guess `commands: [make]` was right.
  `commands: [git]` was too, and commits worked with it, though the pack `git` is what the design points to.
- For an `https` address, `curl` shows only `CONNECT tunnel failed, response 403`,
  as [the design says](../design/network.md#which-addresses-are-open).
  `tenter log` then says `refused, not listed`, and not which line would open it
  (fault 8, `T24`).
  `curl -v` shows the line, and for an `http` address the answer holds it.

## The cases

| Case | What was done | Expected, and from where | What happened |
| --- | --- | --- | --- |
| 1. A new user | An empty `HOME`, a repository with a script and a `.env`. `init`, `up`, `run`, a commit in the tent, `log` and `down`, each step taken from the last message | A working tent by the messages, `README.md` and [camp.md](../design/camp.md#the-commands) | Works. `.env` was closed, and the commit was in the repository. Faults 1 and 3 |
| 1. Each message to the letter | A missing program, git without a name, a refused address, an unknown key, no camp, a subfolder | Each message leads on, the question | All but faults 1 and 6 to 8 |
| 2. Ordinary use | `init` and `up` with and without a folder, `up --yes`. `run`, and with `--write`, `--without` and `--label`. `show` with and without a path and `--without`. `list`, `camps` with and without `--json`, `log` with and without `--refused`, `ask`, `outside`, `approve` with and without a number, `down` with and without `--yes`, `completion` for each shell with and without `--no-descriptions`, `--version` | As the help of each says, [camp.md](../design/camp.md#the-commands) | Held. `up` without `--yes` gave 3 for a new login and command. `--no-descriptions` changed the scripts for zsh and fish, and not that for bash, as its help says |
| 2. Help | `--help`, `-h` and `tenter help` for all 13 commands | The same text, code 0, [camp.md](../design/camp.md#the-commands) | Held |
| 2. Wrong use | A wrong flag for each command. Missing, extra and empty arguments, `--yes=maybe`, a misspelt command | 125, and the reason on standard error, camp.md | Held. Fault 4 |
| 2. Places | Outside a project, in a subfolder, with the camp down | `init`, `up` and `camps` work without a camp, the rest find it from the folder, camp.md | Held. Fault 1 |
| 2. In a tent | 24 command lines through `tenter run tenter` | Only `ask`, `outside`, help, version and completion work, camp.md | Held |
| 2. As root | `--help`, `--version`, `completion fish`, `list`, `run` and `up` as user 0 in a user namespace that `bwrap` made | Only the first three work, camp.md | Held |
| 3. JSON | `tenter camps --json` with four camps, one of them with two tents and a door process | Whole, and the same camps in the same order as the text, camp.md | `jq` read it, and path, state, tents and policy were equal in every row |
| 3. Output closed early | Nine commands into a reader that had ended | Nothing is printed, the question, and 0 or 125, [camp.md](../design/camp.md#the-commands) | Nothing was printed, but the codes were 141 or 0, and 141 is not a code the design gives. Fault 5 |
| 3. A full disk | The same nine into `/dev/full` | An error and 125, [camp.md](../design/camp.md#the-commands) | Held. `tenter log` had nothing to print, and ended with 0 |
| 4. Exit codes | A program that ended with each of 0 to 255 | The program's own, camp.md | All 256 right, 45 ms each |
| 4. Signals | A program ended by each of 15 signals. `INT`, `QUIT`, `TERM`, `HUP`, `USR1` and `USR2` sent to `tenter run`, with and without a handler in the program. `TERM` 2 to 50 ms after the start | 128 and the number, the signal reaches the program, camp.md | Held. A signal before the program started gave 125 and said so. `QUIT` was tried with `sh`, since `bash` ignores it, also outside a tent |
| 4. No start | Missing, not executable, a folder, a wrong first line, no first line, a false binary, closed to the tent, a name with a control character | 125 and the reason, camp.md | Held. The control character was printed as `\x1b` |
| 4. Input | A file, a pipe, a slow pipe with bytes that are not text, `/dev/null`, closed, and unread by the program | As without tenter, but [the input is read at once](../design/limits.md#other) | Held, also that a loop loses its list without `</dev/null` |
| 4. 1 GB | Through `cat` in a tent, and out of a tent | Unchanged, as without tenter, [camp.md](../design/camp.md#what-every-tent-has) | The same SHA-256 on both sides, in 1.5 s. Out of the tent it took 0.4 s |
| 4. Left in the background | An ordinary child, one in a session of its own, and one that ignores `TERM` and `HUP` | All ends with the program, camp.md | Held: each run ended within 0.1 s, and nothing was left outside |
| 5. A shell | `bash` in a tent: `Ctrl-C`, `Ctrl-Z` and `fg` of a program in it, `Ctrl-D`, a new size | As without tenter, camp.md | Held |
| 5. `tenter run` itself | `Ctrl-Z`, `fg`, `Ctrl-C`, `Ctrl-\`, `Ctrl-D`, a start with `&` | The program stops and goes on with it, camp.md | Held: it stood still while stopped, and the codes were 6, 130 and 131 |
| 5. Full screen | `less` with a new size, and `vim` with `Ctrl-Z`, `fg` and saving | As without tenter, [camp.md](../design/camp.md#a-tent) | Held |
| 5. An end from outside | `tenter down --yes` while `vim` was stopped with `Ctrl-Z` | The program is asked to end, and the terminal is set right, camp.md | Held: `vim` ended by itself, and the settings were the same |
| 5. The questions | `up`, `down` and `approve` answered with `y`, `yes`, `YES`, `n`, nothing, nonsense, `yes please`, `Ctrl-D`, and `Ctrl-C` for the first two | Only a yes counts, a no gives 125, camp.md and [packs.md](../design/packs.md#when-an-agent-needs-more) | Held. After every other answer the camp and the tents were as before |
| 5. No terminal | `up` with input or errors that are no terminal, `down` with live tents | 3 from `up`, 125 from `down`, and `--yes` is named, camp.md | Held |
| 6. `ask` | An address with and without a port, a program, paths to read and to write, through a link, with `~`, and missing. 32 that must be refused | packs.md | Held, but for fault 4 |
| 6. The limits | 21 proposals from one tent, 101 from a camp | 20 and 100, packs.md | Held, and all 100 waited over `down` and `up` |
| 6. `approve` | Seven in one terminal, by number, two numbers at once, one number twice at once, and one by number while a terminal asked about it | One yes counts once, packs.md | Held: the late one said `proposal 1 was answered meanwhile` and gave 125 |
| 6. The policy | A policy with comments, odd spaces, both forms of a list and no line break at its end | Every other line stays, packs.md | Held: the difference was the added values, and a line break before a new last line |
| 6. A yes that fails | A policy that cannot be written, one with a fault, a path through a link that is open for writing | Nothing is changed, 125, and why, packs.md | Held |
| 7. Completion | 22 beginnings and `Tab` in a real `bash`, with a blank in a name and with `--write=` | Commands, options, folders and files, `tenter completion --help` | Held in 21. The other was the name of a program after `tenter run`, which the script does not offer |
| 8. Examples | See below | Each works as it stands, the question | Fault 2 |

### The examples in the design

| File | What was run | Result |
| --- | --- | --- |
| [README.md](../design/README.md#an-example) | The policy of `webshop`, `init`, `up`, `run claude`, `down` | Works |
| [camp.md](../design/camp.md) | `--write ./fix-cart`, `--without claude dotnet`, `show --without claude`, `--label shop:review`, `camps --json`, and the policy for several worktrees | Works. A commit in one worktree went through, and the other could not be changed |
| [packs.md](../design/packs.md) | `start-db` and `jobs`, the loop with and without `</dev/null`, the script `cart`, `news.yaml`, `files`, `env`, `sockets`, `ask` and `approve` | Works, but for `jobs` in a shell |
| packs.md | `tenter learn dotnet test` | `unknown command learn`. It is [not built yet](../design/plan.md) |
| [doors.md](../design/doors.md) | The program `testdb` as it stands, and the `case` on the label | Works |
| [git.md](../design/git.md#a-doorman-of-your-own) | The policy with `my-git` | Works |
| [paths.md](../design/paths.md) | Paths from variables, set, not set and not a full path. Lines inside each other | Works |
| [network.md](../design/network.md#logins-the-agent-never-sees) | The entries with `via` and with `trust`, and one request that `allow` does not list | Works: refused with 403, and logged |
| [network.md](../design/network.md#which-addresses-are-open) | `network: [learn.microsoft.com, nrk.no]` with `up` and `show`, and no request | Both are open on port 443 |
| [camp.md](../design/camp.md#the-camp-daemon) | `kill` on the process id that `tenter list` shows | The run ended with 143 |
| [camp.md](../design/camp.md#the-commands) | `tenter run dotnet test`, in a folder without a project | `dotnet` ran, and ended with 1 since there was no project |
| [packs.md](../design/packs.md#examples) | `go.yaml` and `dotnet.yaml` against the shipped packs, then `up`, `show`, `go version`, `gofmt -h` and `dotnet --version`. A changed `go.yaml` compared with `diff` | The same lines. All ran, and `up` named both files of the changed pack |
| [packs.md](../design/packs.md#commands-that-run-outside) | `tests: make -C <folder of shop> test` | Works: `make` ran outside |
| [doors.md](../design/doors.md) | `testdb start` and `testdb rm`, outside and in a tent, the line `cd ~/Code/shop && exec tenter run make test` as a doorman, `note < /tmp/text`, and `tenter outside git push --force` | Works: `testdb rm` and the push were refused by the doorman |
| [claude.md](../design/claude.md) | `claude.yaml` against the shipped pack, and `tenter run claude --resume` | The same file, and `claude` got `--resume` |

`claude`, `docker`, `my-jobs`, `my-git`, `note` and the doorman for `shop` were small scripts of the trial's own,
and every login was made up.
The paths of the examples led into the trial's folder, and `~` was the `HOME` of the trial.

## How it was run

Each part ran in a project of its own. The load is what `/proc/loadavg` said for one minute when a part began and ended.

| Parts | Longest part | Load | Least memory available |
| --- | --- | --- | --- |
| 1 | 4 s | 36.8 to 36.4, then 23.7 | 14259 MiB |
| 2 and 3 | 3 s | 23.7 to 15.4 | 15050 MiB |
| 4 | 15 s | 13.7 to 13.1, and 35.3 to 37.0 for the signals | 15273 MiB |
| 5 to 8 | 26 s | 35.3 to 37.4, and 23.7 to 14.8 | 14445 MiB, and 12997 MiB in a run that was ended |
| Ordinary use and the rest of the examples | 4 s | 9.8 to 13.3 | 13957 MiB |

- The last row is from runs made after the others.
  Each command ran once, but for the completion scripts, which were printed twice because of a mistake in a script.
  They used the `tenter` of that commit from the build folder, and a `tenter-proxy` built again from the same source,
  without its commit. Their memory was read at the start and the end of each part,
  and once in between for ordinary use, and not each second.

- Other trials of tenter ran on the machine all the time, with camps and tents of their own, and made most of the load.
  The times are therefore no measure of tenter's speed.
- Available memory was read each second, and a part was to end below 4 GB. None did for that reason.
- **Some parts ran more than twice, because of mistakes in the trial's own scripts, and not because of tenter.**
  They were those with signals to `tenter run`, with keys in a terminal, and with completion.
  A shell that starts a program with `&` has it ignore `INT` and `QUIT`,
  and keys that are typed before a program has started go to the shell.
  One script waited for ever for that reason, until it was ended after four minutes,
  and another was ended after 90 seconds.
  The table holds the results from after these mistakes were mended.
- All runs together took less than 15 minutes.
- Two of the first scripts changed the trial's own throwaway policy with `sed -i`,
  which the rules for this trial do not allow. The later ones copied ready-made files.

**What was left:** after the last part, `tenter camps` showed no camp of the trial.
No process had its program or its folder under the trial's folder, by `/proc/*/exe` and `/proc/*/cwd`.
`/proc/self/mounts`, `/proc/net/unix` and the files in the runtime folder of tenter did not name that folder either.
No empty folder that holds a missing name was left. The trial's folder itself was then removed.
The same checks showed the same after the later runs.

## Ideas

- Completion could offer programs after `tenter run`.

## What was not tried

- **`zsh` and `fish`**, which are not installed. Their scripts were printed, and not run.
- **The real Claude, a model and a real login**,
  and so the tests that [tests.md](../design/tests.md) starts with `go test -tags realclaude`,
  `claude --resume` and `claude --continue` outside a tent, and the `renew` line of the pack `claude`.
- **What fetches from the network:** `dotnet test` of a real project, also with `--without claude`,
  `go mod download`, and requests that would reach a server of an example.
- **Commands in the design that are no use of tenter by itself**, such as the `git` commands that
  [git.md](../design/git.md) names, the parts of a doorman's own code, and `chmod u+w`.
- **A real `docker`**, and a socket of a program outside: the folder under `sockets` held none.
- **Commands that change the machine or the user's own git settings**, such as `loginctl enable-linger`.
- **A real root**, which takes `sudo`.
- **A request that `allow` lists**, `network: all`, and the lines `git:` in git.md and packs.md
  with `restore`, `switch` and `cherry-pick`.
  They belong to the trials of the network and of the git door.
- **`tenter camps --json` for a camp that is stopping, or whose record cannot be read**,
  and for a path that is not UTF-8,
  and the commands in a camp whose daemon has crashed.
- **The steps in the repository's `README.md`**, as they stand there.
  Only `tenter --help` and the messages led the new user.
- **A person at the keyboard.** The keys came from a program.

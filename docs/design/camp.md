# Camp and tents

Part of [the design](README.md).

## The commands

| Command | What it does |
| --- | --- |
| `tenter init <folder>` | Makes [a first policy](packs.md#the-first-policy) in the folder |
| `tenter add <pack>...` | Puts [packs into the policy](packs.md#adding-a-pack) that is there, and for `git` the line that lets the agent commit |
| `tenter up <folder>` | Starts the camp from the `_tenter` folder given, and [updates its packs](packs.md#packs-shipped-with-tenter). Asks first when [a login](network.md#settling-a-login), [a command that runs outside](packs.md#commands-that-run-outside) or [an address to push to](git.md#pushing) is new or changed, unless it gets `--yes` |
| `tenter run <program>` | Makes a tent in the camp, and starts the program, or [a script of your own](packs.md#scripts), in it |
| `tenter list` | Shows the tents: the program, the folder, when it started, the process id of its `tenter run` or `tenter learn`, and the packs it was [started without](#fewer-packs-for-one-run) |
| `tenter camps` | Shows [every camp](#every-camp-at-once) of yours, from any folder, and with `--json` in a form for programs |
| `tenter down` | Stops every tent, and the camp. Asks first when there are live tents, unless it gets `--yes`. Takes back [every yes](network.md#settling-a-login) of the camp |
| `tenter show` | Prints what a tent started here would open, with each path looked up, and the file each line comes from, and the sockets it would cover |
| `tenter show <path>` | Says whether the path is open, and which line decides it |
| `tenter log` | Shows [the network log](network.md#the-log), and with `--refused` only the refused addresses, with the line that would open each, if any |
| `tenter completion <shell>` | Prints a script that completes tenter's commands in bash, zsh or fish |
| `tenter help index` | Lists every command with its arguments and options, as a markdown list |
| `tenter --version` | Prints [the version of tenter](rust.md#the-version-of-a-build) in one line |
| `tenter ask <key> <value> <reason>` | Run by the agent in its tent: [asks for a change](packs.md#when-an-agent-needs-more) of the policy |
| `tenter outside <name>` | Run by the agent in its tent: has [a command that the policy lists](packs.md#commands-that-run-outside) run outside it. Everything after the name goes to that command |
| `tenter approve` | Shows [a change an agent asks for](packs.md#when-an-agent-needs-more), and makes it when you say yes |
| `tenter approve <number>` | Says yes to that one change, without asking |
| `tenter learn <program>` | Proposes [a new pack](packs.md#making-a-pack-with-tenter-learn) by watching a tool |

Everything after the program's name belongs to the program, as in `tenter run dotnet test`.

`tenter --help` lists the commands that are built, and `tenter <command> --help` explains one of them.
Both work everywhere, also as root and in a tent, since they change nothing and start nothing.
So do `tenter help`, `tenter --version` and `tenter completion`.
`tenter ask` and `tenter outside` work only in a tent, and every other command only outside.
For `tenter run` and `tenter learn`, only a `--help` before the program's name is tenter's own.

All commands stand in [one table](rust.md#the-commands) in `tenter`, which does every one of them.
The camp daemon, and what runs in a tent, such as the git shim, are the same file.
What that file is started for in a camp, or at the end of a tent, runs before the table is read.

Tenter does not run as root: the closed files and your own folders would then mean something else.

What tenter itself says goes to standard error, so it does not mix with what a program prints.
Each line is of one of three kinds:

| Begins with | When | Examples |
| --- | --- | --- |
| `tenter: ` | All is as it should be | The camp is started; a pack was replaced; the lines that changed since the last tent |
| `tenter: warning: ` | It works, but you should look at it | A crashed camp that was started again; a line that was skipped; a missing login file |
| `tenter: error: ` | It stopped | A line of a policy that breaks a rule, named with its file and line |

What a command is asked to print, such as the rows of `tenter list`, goes to standard output without such a beginning.

A command that is refused, or that fails, ends with the exit code 125, and any other with 0.
`tenter up` ends with 3 instead when [a login](network.md#settling-a-login),
[a command that runs outside](packs.md#commands-that-run-outside) or [an address to push to](git.md#pushing)
needs a yes and there is no terminal to ask in.
Every check before that question has then passed, and nothing is settled or started.
A no in the terminal ends with 125.
`tenter run` and `tenter learn` end with the program's own code,
or with 128 and the signal's number when a signal ended the program.
Their 125 means that the program never started, but [a program can end with 125 too](limits.md#other).
`tenter outside` ends with the code of the command, and with 125 when tenter [refused it or cut it off](doors.md#when-it-ends).

When the reader of what a command prints ends first, as in `tenter completion bash | true`,
the signal `SIGPIPE` can end the command, as it ends most programs.
Nothing is then said, and a shell gives the code as 141, which is 128 and the signal's number.
The command ends with 0 when it had printed all before the reader ended.

## The camp

![A camp with three tents, which share the policy, the proxy and the git doorman](figures/camp.svg)

There is one camp for each `_tenter` folder, and it has one policy.
The camp runs the proxy and the git doorman, one of each, however many tents there are.

- `tenter up` takes a `_tenter` folder, or a folder that holds one. It uses the first of these:
  1. the folder given as an argument
  2. the folder in the variable `TENTER_CONFIG_DIR`, when that is set and not empty
  3. the current folder

  The variable must hold a full path. When it names no such folder, `tenter up` stops and names the variable.
  It can linger in a shell and start the camp of another project,
  so the line that says the camp is started names the `_tenter` folder beside the path.

  When the folder has no `_tenter`, `tenter up` names the nearest folder above it that has one,
  and the `tenter up` that starts that camp.
  When there is none above either, it names the `tenter init` that makes a policy in the folder.
- Every command but `init`, `up` and `camps` finds the camp from the folder you stand in: the camp whose `path` covers it.
  None of them reads `TENTER_CONFIG_DIR`, but for `tenter add`, which needs no camp:
  where none covers the folder, it finds the policy as `tenter up` does.
  A folder has at most one camp:
  `tenter up` refuses when its `path` lies inside that of another camp that runs, is stopping or has crashed, or around it.
- `tenter up` needs the record of another camp only to compare the paths, and only for a new camp:
  - A camp that is started already, also one that has crashed, was compared with the others when the later of the two was new.
    So it is started again whatever the record of another camp says.
  - A new camp is refused while the record of any other cannot be read, since the two may overlap.
    The refusal names that camp, by its folder in `/run/user` when the record does not tell more, and what to do.
  - A camp whose own record cannot be read is refused too.
  - What agents can write in is told by the records of the tents, and not by that of their camp.
    So [no login is renewed](network.md#renewing-a-login) by a program that an agent of such a camp could replace.
- The other commands need the record of another camp only when no camp with a whole record covers the folder you stand in.
- `path` is settled by `tenter up` and stays the same until `tenter down`.
  Every policy that cannot be read stops `tenter up`.
  The refusal names the file, and the line when one is to blame.
  Nobody else can start the camp or update its packs until `tenter up` is done.
  When the policy leads to another `path` later, `tenter up` refuses, and says to run `tenter down` first.
  `tenter run` goes on with the settled one.
- Without a camp, `tenter run` stops and says to run `tenter up`.
- The camp runs in the background, and lives on when the terminal is closed.
- After a reboot there is no camp until `tenter up` is run.
  `tenter down` then only takes back [the yes that is kept](network.md#settling-a-login).

### The camp daemon

Each camp has one program in the background, the camp daemon, which is [`tenter`](rust.md#the-camp-daemon) itself.
A camp with commands under `outside` has [the door process](doors.md#the-door-process) beside it,
which `tenter up` and `tenter down` start and stop in the same way.
`tenter up` starts it, and ends only when the daemon says that it serves, or says why it does not.

- **It takes nothing with it from where `tenter up` was run.**
  It has a session of its own, starts in `/`, and gets no open files and an empty environment.
  The proxy starts in the same way.
  Variables such as `SSL_CERT_FILE` would otherwise change which servers it trusts.
  `tenter up` hands the daemon the variables as data, and only the git doorman uses them.
- **It stays in the cgroup of whatever ran `tenter up`**, under that cgroup's limits, such as on memory.
  A cgroup is a group of processes that Linux limits together, and systemd makes one for each scope and service.
  A session of its own does not move the daemon out, and what the daemon starts is in that cgroup too.
  - When systemd stops the scope or service that the cgroup belongs to, it ends the processes in it,
    unless the unit's `KillMode=` says otherwise.
    The camp has then crashed.
  - A scope does not end by itself while a process lives in it, so an ordinary terminal is no problem.
    Something has to stop it, such as a program that stops the scope it made,
    or a logout where `KillUserProcesses=` is on.
    When a process there is killed for memory, the daemon ends too where the scope's `OOMPolicy=` is `stop` or `kill`.
  - A service is different: by default it ends when its main process does,
    and systemd then ends the daemon too.
    So a daemon that `tenter up` starts in a service lasts no longer than the service's main process.
    With `systemd-run` without `--scope`, that process is `tenter up` itself.
  - A program that gives its commands a scope that it stops, or that has a memory limit,
    runs `tenter up` outside that scope.
  - `tenter up` starts the daemon again when it has ended.
  - Tenter starts nothing through systemd, so that it needs no session bus
    and behaves the same on a machine without one.
    The one exception is a tent whose policy has [the line `memory`](packs.md#a-limit-on-memory).
    Without the line, tenter touches neither systemd nor the bus.
- **It has the tents served through sockets.**
  `tenter run` asks it, through a socket in the camp's folder that no tent holds, to serve the new tent.
  The git doorman and the proxy then listen in a folder of that tent's own,
  and so does the daemon itself, for what the agent [asks for](packs.md#when-an-agent-needs-more).
  All of this listening stops when the `tenter run` ends, also when that was killed.
- **It and the proxy have as many open files as the machine allows them.**
  `tenter up` says so when that is too few for eight tents that use the network as much as they can.
- **It holds a lock** in the camp's folder for as long as it lives, and its process id lies beside the lock.
  A camp that is started and whose lock is free has crashed.
- **The [git doorman](git.md#the-git-door) is a part of it.**
  When the daemon is asked to end, with `TERM`, `INT` or `HUP`, git gets the time to end too.
- **It has one helper, the [proxy](network.md)**, which is a process of its own, `tenter-proxy`.
  - It speaks with the proxy [over a socket](rust.md#the-proxy-as-a-helper) that nobody else holds.
  - The proxy ends with it. When it is asked to end, the proxy gets eight seconds, and is then killed.
    When it is killed, the kernel kills the proxy.
  - `tenter up` starts the proxy once by itself first, and ends it again when it has said that it is ready.
    A `tenter-proxy` that cannot start, or that speaks another version of the messages, stops `tenter up` there.
    So the old daemon lives on, and the refusal says why.
    Of what a proxy that ended wrote to its errors, it holds only the first line.
    When the proxy got no more memory, it names the limits on memory of the shell as the likely cause.
    For another version, it also says to install all of tenter's files from the same version.
    When the proxy was built from another commit than `tenter`, `tenter up` starts the camp and warns.
    It says nothing when one of the two does not [know its commit](rust.md#the-version-of-a-build).
  - The proxy holds the daemon's lock too, so the lock is free only when both are gone.
  - When the proxy ends by itself, or does not answer within 20 seconds, the daemon ends as well,
    and writes why in `faults`, in the same words. The camp has then crashed.
    Only that camp waits meanwhile, and commands for your other camps go on.
- **It takes what the agents [ask for](packs.md#when-an-agent-needs-more)**, checks it, and keeps it in `.tenter`.
  It never changes the policy.
- **It reads no real key.** Only the proxy does, and only the proxy opens the camp's private key.
- **It says when a login is renewed, and [has a process of its own renew it](rust.md#the-renewal-of-a-login)**,
  which lives on when the daemon ends.
- **It and the proxy give no core dumps**, since their memory can hold logins.
- **It gives freed memory back to the system** once a second or two pass in which no git command and no tent ends.
  The C library would otherwise keep most of what many tents at once had needed.
- **It ends by itself when the camp's folder is gone**, as after a logout, or when another folder has taken its place.
- **It writes its own faults**, and why it ended by itself, in the file `faults` in `.tenter`.
  That file never holds a key, a header or what a program wrote,
  but for the first line that a `tenter-proxy` which ended wrote to its errors.
  A control character in it is written as `\x` and two digits.
  Each fault begins with its time, and its further lines are indented, so that no path can look like a fault of its own.
  When a link, a pipe or anything else than an ordinary file has the name, the daemon goes on, and writes nothing there.
  - The daemon and the door process write a line there also when they get no more memory and end because of that.
  - One that is killed with `KILL` can write nothing, as when the kernel ends it because the memory of the machine runs out.
    When nothing in the file tells why the daemon ended, the next `tenter up` says so,
    and it says the same of the door process when it keeps the daemon and starts only a new door process.

**When the camp daemon crashes**, every tent is without network and commits until you run `tenter up`.
The commands of a tent with [its own git doorman](doors.md#a-doorman-for-git) still go out.
`tenter run` makes no tent meanwhile, and says to run `tenter up`.
`tenter list` and `tenter log` work, and `tenter list` says that the daemon has crashed.
Such a crash is a fault in tenter, to be fixed there, unless something outside ended the daemon or the proxy.
Nothing starts the daemon again by itself.
A git command that was under way is cut off,
and the next `tenter up` or `tenter down` [clears up after it](git.md#a-command-that-is-stopped).

**While the camp daemon is there but does not answer**, as when something has stopped it with `STOP`, the camp has not crashed:

- `tenter run` says so after five seconds, names `tenter up`, and goes on waiting.
  Without an answer after 30 seconds it refuses the start.
  When it is the door process that does not answer, it says so in the same way,
  and then starts the program with a warning that the tent can run no command outside.
- `tenter list` and `tenter camps` show the camp as one that runs, since they look only at the lock.
- A git command in a live tent waits without a word. So does a command that runs outside while the door process does not answer.
  `tenter ask` gives up after two minutes.
  The requests to the network go on, except that no login is renewed.
- `tenter up` replaces the daemon, also one that is stopped, and `tenter down` ends it.

**`tenter up` for a camp that has crashed or still runs** starts its daemon again, and the tents live on.
It makes every check and asks about what needs a yes first.
Before it asks, it names the live tents with an old login or an old command,
those of the camp whose git the doorman no longer answers,
and those of any camp that keep logins from [being renewed](network.md#renewing-a-login).
A policy with a fault, a proxy that does not fit, or a no,
leaves the old daemon running and what is settled as it was.
The old door process also goes on after a no.
The packs may have been updated by then.
The old daemon is asked to end, and is killed after ten seconds.
`tenter up` and `tenter down` wait for its lock too, which the proxy holds until it ends, also when the daemon is gone.
When the lock is still held ten seconds after the kill, they name the `_tenter` folder and the lock,
and say to run the command again.
A login that is being renewed is no part of it, and goes on.
A `tenter run` started meanwhile waits for the new daemon.
When the new daemon does not start, the camp has crashed, and `tenter up` says so.
A request under way is cut off, and the agent must send it again.
So are a git command and a command that runs outside, and the agent must first look at whether it was done.
A request to the proxy, a git command, a `tenter ask` or a command that runs outside is refused
when it begins while the process that takes it is being replaced.
It was not done, and the refusal says to try again in a few seconds.
What each tent was started with lies in a file outside the tents, so each is still judged by its own policy.

**When only the door process has ended**, `tenter up` starts that alone.
The camp daemon and its proxy go on, and no request and no git command is cut off.
All of this must hold, and otherwise the daemon is replaced too:

- The daemon lives and answers.
- The policy, its packs and the ready-made files that they put in the tents are as when the daemon was started,
  and so is everything that needs a yes, such as a login or an address to push to.
- The files of `tenter` and `tenter-proxy` are the same ones.
  Another file in the place of one counts as another version, also when it holds the same.

The new door process gets the variables and the limit on open files of this `tenter up`,
and the daemon and its proxy keep those that they were started with.
Another `tenter up`, once the door process lives, gives them the new ones.

**Run `tenter up` for every camp after an update of tenter too.**
Git is refused in the live tents from the install until then, so run it right after the install.
Until then `tenter run` can be refused, and says to run `tenter up`.
A camp daemon of the older version may not be able to read the record of a new tent in another camp,
and then renews no login while that tent lives.
When a live tent was made by a version that does not fit together with the new one, it goes on without network and commits.
A tent of `v1.1.0` or an older version is such a tent.
`tenter up` names it, says that it has neither, and says to start it again.
A tent of a later version up to `v1.6.0` keeps its network, but the commands of its git door fail.
`tenter up` names each of these that holds `git`, and says to start it again,
except one that was started with an empty line `git`, such as `git: []`.
In a tent of `v1.6.0` the commands that run outside still work.

**`tenter down` with live tents** names them, and asks. `--yes` skips the question.
It asks each program to end, and kills the tents that are left after ten seconds.
A `tenter run` that has not ended ten seconds after that is killed too, and `reset` then sets its terminal right.
The door process and the camp daemon are stopped after the tents, in the same way as by `tenter up`.
Then [every yes](network.md#settling-a-login) of the camp is taken back.
A camp that is stopping takes no new tent, and cannot be started.
When `tenter down` is cut off, the camp goes on being one that is stopping, and the next `tenter down` finishes it.
To stop one tent, use `kill` on the process id that `tenter list` shows:

```text
PROGRAM  FOLDER       STARTED              PROCESS  WITHOUT
claude   webshop      2026-12-26 19:04:04  2325184  -
sh       webshop/src  2026-12-26 19:10:31  2325977  claude
```

A folder is written from the name of the folder that the camp covers.

### Every camp at once

`tenter camps` prints a line for each of your camps, sorted by path:

```text
PATH                   STATE    TENTS  STARTED              POLICY
/home/me/Code/webshop  running  2      2026-12-26 19:04:04  /home/me/Code/webshop/_tenter
```

- The state is `running`, `stopping` or `crashed`.
- The time is when `tenter up` made the camp, which a new daemon for it does not change.
- The policy is the `_tenter` folder.

A camp whose record cannot be read, such as one of another version, is listed with what is known about it.

`tenter camps --json` prints the same camps in the same order for a program to read, as one JSON array:

```json
[
  {
    "path": "/home/me/Code/webshop",
    "state": "running",
    "tents": 2,
    "started": "2026-12-26T18:04:04Z",
    "policy": "/home/me/Code/webshop/_tenter"
  }
]
```

- The time is in RFC 3339, in UTC.
- What is not known about a camp is `null`.
- A camp with commands that run outside also has the key `door`,
  which is `running` when [the door process](doors.md#the-door-process) lives and else `crashed`.
- A camp whose record cannot be read also has the key `fault`, with the text of the warning.
- Without any camp the array is empty, and the exit code is 0.
- Messages and warnings go to standard error, so standard output is valid JSON whenever the exit code is 0.
  A command that fails before it prints leaves standard output empty and ends with 125.
- A byte in a path that is not UTF-8 is printed as the character U+FFFD, since JSON cannot hold it.

A program that starts tents can use it to learn when to run `tenter up`:
when the state of its camp or its `door` is `crashed`, or when its camp is not in the list.
When only the `door` is `crashed`, `tenter up` [cuts nothing off](#the-camp-daemon),
unless the policy or tenter itself has changed since the daemon was started.
On a camp where both are `running`, `tenter up` would start the camp daemon again and cut off requests.
`tenter up` refuses a camp that is `stopping`, and `tenter down` finishes the stopping.
An entry with `fault` is one for a person to look at.
While there is one whose record cannot be read, `tenter up` refuses that camp and every new one,
and still starts a crashed camp again when that camp's own record is whole.
When `tenter up` ends with 3, a person must say yes.
A program cannot find a camp whose `path` is not UTF-8 by comparing paths,
and must not take that camp as missing from the list.

### Who may change the policy

Whoever works outside the tents: you, or an agent you run there, such as one that builds tenter or sets up a project.
It writes the policy and the packs as ordinary files, and nobody has to approve them.
Every command can be used without a person at a terminal:
`--yes` answers the questions of `tenter up` and `tenter down`, and without it they stop where nobody can answer.

An agent in a tent can change none of it, whatever it runs:

- `_tenter` is [locked](paths.md#tenters-own-folders) in its tent, and `.tenter` is closed.
- The camp takes only `tenter ask` and `tenter outside` from a tent, and the latter runs only what the policy lists.
  `add`, `up`, `down`, `approve` and `learn` are refused there.

Tenter does not ask whether a person or a program runs it outside.
So [an agent that shall not change the policy must run in a tent](limits.md#other).

## A tent

`tenter run` makes a tent for that one run.
It reads the policy and [works out what the tent holds](rust.md#the-making-of-the-finished-list).
Then it [starts its own file anew](rust.md#how-tenter-run-makes-a-tent), which makes the tent
from that and from [what `tenter run` knows of you and the start](rust.md#the-list).
That is the same process, and these files call it `tenter run` all the same.
A changed policy therefore holds for the next tent, and the camp goes on.
When the policy or a pack has changed since the last tent, `tenter run` prints the changed lines,
and goes on without asking.
It prints the changed lines of a [file that is put in the tent](packs.md#files-a-pack-puts-in-the-tent) too,
and says only that it has changed when it is not text in UTF-8 or holds more than 1 MiB.
Only a changed [login](network.md#logins-the-agent-never-sees) or [command that runs outside](packs.md#commands-that-run-outside)
stops it, until you have run `tenter up`.

| Shared by the tents of a camp | Own for each tent |
| --- | --- |
| The policy | Processes: an agent cannot see or stop another's |
| The real folders the policy opens | `/tmp`, and a home folder that is empty but for what is opened |
| The proxy and the git doorman | The network: two agents can use the same port, and do not meet there |
| | Environment variables, and so the [Claude account](claude.md#the-login) |

- **The program starts in the folder you stand in.**
  When the tent does not open that folder, tenter stops and says so.
- **When the program ends, all it started ends too**, and the tent is gone.
  What it wrote in `/tmp`, or in the home folder outside the opened folders, is gone with it.
- **The program is started by `tenter run`, and belongs to it.**
  The terminal, `Ctrl-C` and the exit code work as without tenter,
  and whoever started the run can see it, stop it and limit its memory like any other process.
  With [the line `memory`](packs.md#a-limit-on-memory), the programs in the tent are in a group of their own,
  which has the lower of the two limits. They end with `tenter run` all the same, also when its whole group is killed.
- **Signals reach the program.** `tenter run` passes on `INT`, `TERM`, `HUP`, `QUIT`, `USR1`, `USR2` and `TSTP`,
  and lives until the program ends.
  `Ctrl-Z` stops the program and `tenter run` with it, and `fg` continues both.
  A `HUP` also continues what is stopped in the program's process group, so that the program can act on it.
  When nobody is left who could continue a stopped `tenter run`, as when its shell is killed,
  the program is continued and gets a `HUP`.
  A run that is started with `&` goes on in the background.
- **At the end, tenter names the [protected names](paths.md#names-tenter-protects) that were made during the run**,
  such as a new `test/repo/.git`, so that you can look at them.
  It names a new `_tenter` too, and each folder it cannot search,
  as when the agent took the right away or put a link in its place.
  It also names the [links that lead out](paths.md#links-that-lead-out) that are new or changed since the start,
  where those that were there already are named.
  It does not look in [the caches of the packs](packs.md#caches).
  The search is a part of [the end of the tent](rust.md#the-end-of-a-tent).
  A signal such as `Ctrl-C` cuts it off, and tenter says so.
- **While the tent lives, empty folders hold the place of
  [protected folders that are missing](paths.md#protected-folders-that-are-missing).**
  `tenter run` makes them once the tent is recorded, and before it is made.
  At the end, tenter does not name one that is still empty, whichever tent it was made for,
  but it names one with something in it, also when you put that there.
  It then removes the empty ones at the top of each checkout that the tent could write in,
  also when a signal cut the search off.
  It leaves those that another live tent of any camp has a use for,
  and all of them when it cannot read what another one has.
  A tent of `v1.0.0` that lives through an update can name empty ones at its end, and they can start nothing.

### Agents that an agent starts

An agent that starts agents of its own, such as Claude with its subagents, has them all in its own tent.
They have the same files, network and locks as the agent that started them, no more and no less, and end when it ends.

- A subagent cannot get a worktree of its own, since [making one changes `.git`](git.md#worktrees).
- `tenter run` does not work inside a tent, so whatever an agent starts there shares its tent.
- An agent gets a tent of its own when a program outside starts it with `tenter run`.
  An agent can ask such a program for it, as [a command that runs outside](packs.md#commands-that-run-outside)
  or through [the program's socket](packs.md#a-program-outside-the-tent).
  That program must itself decide what an agent may ask for,
  since a new tent opens all the policy opens unless `--write` or `--without` narrows it.

### Fewer folders for one run

`--write` narrows what one tent can change:

```sh
tenter run --write ./fix-cart claude
```

- The agent can change `fix-cart`, and only read the rest of what the policy has under `write`.
- `--write` can be given several times.
  Each is relative to the folder you stand in, must exist, and must lie in something the policy opens for writing.
- It only takes away: what the policy has under `read`, `sockets` or `exclude` stays so.
- The folders the packs open, such as the package folders, stay as they are.
- The git doorman follows it: it takes commands in `fix-cart` when that is a whole repository or worktree,
  and nowhere else.

**A program that starts many tents over many worktrees should start each in its own worktree.**
With [`write: ["${worktree}"]`](paths.md#the-tents-own-worktree) in the policy, each tent can change only that worktree,
and the git doorman takes commands there and in no other worktree.
With `write: [.]`, `--write .` does the same for one tent.
[The locks](paths.md) of the other worktrees then need not be laid in the tent.

A running agent cannot get more folders. It must be started again.

### Fewer packs for one run

`--without` leaves a pack that the policy names out of one tent,
such as for a test run that shall not reach the login of an agent:

```sh
tenter run --without claude dotnet test
```

- The tent is made as if the policy did not name the pack.
  It has nothing that only that pack opens, no login of the pack, and none of the files that the pack puts in.
  What the policy itself or another pack opens stays open.
- **What only that pack closes is not closed either**, such as by its `exclude`.
  The file of a login in the pack is then an ordinary file, which a line of the policy can open.
  To keep a path closed in every tent, list it under `exclude` in the policy.
- `--without` can be given several times. No option adds a pack.
- A name that the policy does not hold is refused, so a spelling mistake makes no tent.
  So is [`default`](packs.md#the-default-pack), which is in every tent.
- Nothing changes for other tents. The next one has the pack again,
  and names only the lines of it that have changed since the last tent that had it.
  When the very first tent was made without the pack, the first tent with it names none of its lines.
  A pack that was added to the policy later, and that no tent has had, is named whole.
- `tenter show --without claude` shows what such a tent would open,
  and `tenter list` shows which packs each live tent was started without.

### A label for one run

`tenter run --label shop:review claude` gives the tent a label, which opens and closes nothing.
[The commands that run outside](doors.md#what-a-command-gets) for that tent get it in `TENTER_LABEL`.
It is one line of any length, and can hold a `:`. The agent cannot change it.

## What every tent has

No policy can turn these off:

- **An empty environment.** Variables from your terminal do not come in, since they often hold logins.
  [`env`](packs.md#environment-variables) lets single ones in.
- **No open files from outside.** A file that was open at the start would otherwise go past every rule for paths.
  Input, output and errors are the exception, and tenter carries them through a terminal or pipes of the tent's own,
  so that `tenter run dotnet test > result.txt` works and the agent never holds the file itself.
- **A filter on system calls.** A system call is how a program asks the kernel, the core of Linux, for something.
  The filter refuses those that ordinary programs do not need and that could harm the tent, such as mounting a disk.
- **A limit of 0 on core dumps**, the copies of a program's memory that Linux can store when it crashes.
  No program in the tent can raise it.
  [limits.md](limits.md#other) says what a crash still leaves outside the tent.
- **A terminal of its own**, when both input and output of `tenter run` are a terminal, and pipes otherwise.
  `Ctrl-C` reaches the program in the tent, and the program cannot type into your terminal.
  Errors go through a pipe of their own when they do not go to a terminal.
  [limits.md](limits.md#other) says what it means that `tenter run` reads its input at once.
- **Sockets of its own** to the proxy, the camp and, when it holds `git`, the git doorman,
  so that each knows which tent asks.
  A tent with [a git doorman of your own](git.md#a-doorman-of-your-own) has none to tenter's.
  The proxy has one more for each [address with a `via` line](network.md#logins-the-agent-never-sees),
  and a tent with commands that run outside has one to [the door process](doors.md#the-door-process).
  A socket is a file two programs talk through.
- **No socket of another program outside**, unless [a line under `sockets`](packs.md#a-program-outside-the-tent) opens it.
  [limits.md](limits.md#other) names those that an older Linux leaves open.
- **A small fixed system**: its own `/proc` and `/dev`, the folders where Linux shows processes and devices,
  the links `/bin`, `/sbin`, `/lib` and `/lib64` where the machine has them as links,
  and an `/etc/passwd`, an `/etc/group` and an `/etc/hosts` that hold only your user, your group and `localhost`.
  A tent that holds `git` has an `/etc/gitconfig` too, with [your name and address](git.md#new-repositories) when you have any,
  and an ignore file for git with the lines of your own, wherever that file lies outside, and one that hides `.tenter`.
  It also has a file with the commands that [its git door takes](git.md#the-commands-of-the-door),
  and an empty one that says when [a doorman of your own](git.md#a-doorman-of-your-own) gets them.
  A tent with [commands that run outside](packs.md#commands-that-run-outside) has an empty file that says so,
  and `tenter` under the name of each but `git`.
  None of these files can be changed. There is no `/sys`.
  A tent with [a `trust` line](network.md#a-program-that-takes-only-https) also has a file with certificates.
- **A short text for the agent**, `/etc/tenter`.
  It says that this is a tent, that what is missing or denied may be closed on purpose,
  and that the agent shall not look for a way round a closed door.
  It says to ask for a path that the project names and that is missing, and that asking needs no leave.
  It says that a socket of a program outside needs a line under `sockets`.
  It names the commands that the tent can have run outside, when there are any,
  and the program of the tent that such a name hides.
  It says that such a name needs `tenter outside` in a shell that has the name itself, such as `test`.
  It names the limit on memory, when the policy has one.
  It says what git can do here, where the policy lies, and how to ask for a change with `tenter ask`,
  which is in the `PATH` of every tent.
  It also says that a `403` from the proxy means a refusal, and that the answer says why.
  A `503` means to try again, or to do what the answer says.
  It says that logins in the tent are false and work only there, and names no program.
  A `401` from the proxy means that someone must log in outside the tent, when the answer says so.
  A pack can point its agent to the text, as [the pack `claude`](claude.md#the-files-the-pack-puts-in) does.

## The check before the start

Tenter makes no tent, and says which file and line is wrong, when a line breaks a rule in these files, and also when:

- the policy or a pack has a key it does not know, such as `exlude`, or a value of the wrong kind;
- a protected name, `_tenter` or `.tenter` that is itself a symbolic link lies in a folder open for writing,
  where the agent could replace it; no new tent starts until the link is gone;
  this does not hold for a name that the policy opens by its [bare name](paths.md#names-tenter-protects),
  since the agent may change that one anyway;
- a `.git` file or link leads to [its git folder](git.md#worktrees) through a link that lies in such a folder;
- a closed file has a second name, a so-called hard link, in a place the agent reaches, and that name is not closed,
  since the agent could read it by that name;
- a file in `_tenter` or under a protected name has a second name in a folder the agent can write in,
  and that name is not locked, since the agent could change the file by it;
- a file that the tent can only read has a second name in a folder the agent can write in,
  unless [a tool or git shares it](#files-that-tools-share),
  or it is one of [the few that tenter does not find](limits.md);
  tenter names both, and you remove the second name or put a copy in its place;
- you have no right to read a folder of your own that the policy opens or closes,
  since a file in it can have a second name, or a name that must be locked or closed;
  one deeper in a closed folder counts only when tenter [must look there](paths.md#what-a-closed-folder-costs);
  give yourself the right with `chmod u+rx`, or move the folder out of what the policy opens and closes;
- the policy has [the line `memory`](packs.md#a-limit-on-memory), and the limit cannot be set,
  or a line opens the folder where the agent could leave its group;
- the list has more places than `bwrap` can take; tenter names the folder that holds the most.
  The limit is just under 3000 places that are open or locked, 1800 closed files or 1500 closed folders,
  since a closed place takes more of the arguments that `bwrap` has room for.
  What every tent has takes some of that room too,
  and so does each folder between a place and the folder open for writing that it lies in.
  When each place lies in such a folder of its own, the limits are about 1500, 1100 and 1000.
  From 1000 places the start takes about a second longer.
  Tenter then says so, and that `--write` gives fewer that are open or locked.
  What is closed stays closed with `--write`, and closing a whole folder in place of what lies in it gives fewer.

**A missing program or path never stops the start.**
It is skipped, but for [the folders and lock files tenter makes](paths.md#folders-that-are-missing).
Only one of these that cannot be made stops the start.
Tenter names it in one line when the policy itself lists it, and `tenter show` names them all.
Only `tenter show` names a bare name under `exclude` that matches nothing, such as `.env` in a project without one:
the line is no mistake, and a warning at every start would teach you to overlook the others.
A path under `exclude` that does not exist is more likely a typing error, and `tenter run` warns about it.
A place that a `*` led to is the exception when the line covers something else,
as [folders that are missing](paths.md#folders-that-are-missing) says.

### Files that tools share

A package manager such as `uv` gives the files of its store a second name in every `.venv`,
and a local `git clone` does the same with the files that hold the history.
Two worktrees, one under `write` and one under `read`, can then share thousands of files.
To refuse them would stop an ordinary setup, so the tent starts when a file has one of these signs:

- It has a name that tenter does not find in what the tent opens, such as the one in the store.
- It has the same name in a folder of the same name on both sides, as `lib/six.py` has in two `.venv`.
  This holds also after the store was emptied.
- It is one of git's object files.
- It can be changed in a folder that a `cache` line opens, as a file of the store can when a pack opens the store.

**The agent can change these files.**
`tenter run` says so in one line, with how many they are and both names of one of them.
A file that a line under `read` names itself, and not only a folder around it, is refused whatever signs it has.
A name that a `*` or a bare name matches does not count.
So to keep one file, name it there, or put a copy in its place: `cp file copy && mv copy file`.

What [`--write`](#fewer-folders-for-one-run) leaves only for reading is checked in the same way.

**A file open for writing can also have a name outside what the tent opens**,
as `.venv/bin/ruff` has when `uv` linked it from its store, where the `ruff` installed for you is the same file.
A change in the tent then reaches that one too.
The start is never refused for this.
`tenter run` warns of it, with how many such files there are and the name of one of them in the tent,
in the same line as the files above when there are both.
It cannot say where the other name is, since Linux tells only how many names a file has.
A copy in place of the file ends it, and [limits.md](limits.md#what-runs-outside-later) says how to have `uv` make copies.

## Where things lie

| Folder | What it holds | In git |
| --- | --- | --- |
| `_tenter` | The policy, the packs. You write here, and tenter when it updates a pack, when you approve a change, or when you run `tenter add` | Yes |
| `.tenter`, beside it | What tenter writes for itself: the log, the faults of the camp daemon, what agents ask for, its own version of a pack you have changed, a copy of the last policy and its packs, the packs that [`tenter learn` proposed](packs.md#making-a-pack-with-tenter-learn), and [what you said yes to](network.md#settling-a-login). Always closed to the agents | No |
| `~/.tenter` | A checksum of what you said yes to for each camp. Made at the first yes, and closed to the agents like every `.tenter` | No |
| `/run/user/<your number>/tenter` | Which camps are started or stopping, the lock and process id of each camp daemon and door process, a checksum of what the daemon was started from, their sockets, what is settled, the camp's own certificate and, in another file, its private key, what each tent was started with, a note of each git command that runs, a mark for each command that runs outside and for each [push](git.md#pushing), a folder for [each git room](rust.md#the-git-rooms), and a lock for each login file that is renewed | No |

Tenter puts a `.gitignore` in `.tenter` that ignores all of it, so no file of the project changes.
Linux allows only about 100 characters in the path of a socket, so the sockets cannot lie deep in a project.

Linux removes the folder in `/run/user` when you log out everywhere, also when programs live on in `tmux`.
`loginctl enable-linger`, run once, keeps it. `tenter up` says so when that is not done.
[limits.md](limits.md#other) says what happens to such tents without it.

## Several worktrees

A git repository can be checked out in several folders at once, called worktrees.
When they lie side by side in one folder, one policy and one camp serve all of them:

```yaml
# ~/Code/webshop-hub/_bolt/_tenter/policy.yaml
path:    ../..                 # ~/Code/webshop-hub, with every worktree in it
write:   ["${worktree}"]       # only the worktree the tent is started in
read:    [., ./_bolt]          # the other worktrees, and _bolt also for a tent started in it
exclude: [.env]
packs:   [claude, dotnet, git]
git:     [add, commit]
scripts: [./_bolt/scripts]
```

`_bolt` here is a repository of its own, so the policy is in git without belonging to one of the worktrees.

**Start each tent in its worktree, and not in `webshop-hub` itself.**
That folder lies outside git, so [`${worktree}`](paths.md#the-tents-own-worktree) is then the folder the tent is started in,
and the agent can change every worktree in it.
`write: [.]` in place of the two first lines lets every tent change them all, wherever it is started.

A program that starts agents uses the same commands:
`tenter up` once, and `tenter run` for each agent and each test run.
It runs outside the tents.
When the agents must reach it, a pack lists [the folder with its socket](packs.md#a-program-outside-the-tent)
under `sockets`, or a command of it under [`outside`](packs.md#commands-that-run-outside).

# Camp and tents

Part of [the design](README.md).

## The commands

| Command | What it does |
| --- | --- |
| `tenter up <folder>` | Starts the camp from the `_tenter` folder given |
| `tenter run <program>` | Makes a tent in the camp, and starts the program, or [a script of your own](packs.md#scripts), in it |
| `tenter list` | Shows the tents: the program, the folder, when it started and the process id of its `tenter run` |
| `tenter down` | Stops every tent, and the camp |
| `tenter show` | Prints what a tent started here would open, with each path looked up, and the file each line comes from |
| `tenter show <path>` | Says whether the path is open, and which line decides it |
| `tenter log` | Shows [the network log](network.md#the-log) |
| `tenter ask` | Run by the agent in its tent: [asks for a change](packs.md#when-an-agent-needs-more) of the policy |
| `tenter approve` | Shows [a change an agent asks for](packs.md#when-an-agent-needs-more), and makes it when you say yes |
| `tenter approve <number>` | Says yes to that one change, without asking |
| `tenter learn <program>` | Proposes [a new pack](packs.md#making-a-pack-with-tenter-learn) by watching a tool |

Everything after the program's name belongs to the program, as in `tenter run dotnet test`.

## The camp

![A camp with three tents, which share the policy, the proxy and the git door](figures/camp.svg)

There is one camp for each `_tenter` folder, and it has one policy.
The camp runs the proxy and the git door, one of each, however many tents there are.

- Every command but `up` finds the camp from the folder you stand in: the camp whose `path` covers it.
  A folder has at most one camp:
  `tenter up` refuses when its `path` lies inside that of another camp that runs or has crashed, or around it.
- `path` is settled by `tenter up` and stays the same until `tenter down`.
- Without a camp, `tenter run` stops and says to run `tenter up`.
- The camp runs in the background, and lives on when the terminal is closed.
- After a reboot there is no camp until `tenter up` is run.

**When the camp's program crashes**, every tent is without network and commits until you run `tenter up`.
Such a crash is a fault in tenter, to be fixed there, and nothing starts the program again by itself.

**`tenter up` for a camp that has crashed or still runs** starts its program again, and the tents live on.
A request under way is cut off, and the agent must send it again.
What each tent was started with lies in a file outside the tents, so each is still judged by its own policy.
Run it after an update of tenter too.
When a tent and the camp come from versions that do not fit together, the error says which of them to start again.

**`tenter down` with live tents** says how many there are, and asks. `--yes` skips the question.
It asks each program to end, and stops what is left after ten seconds.
To stop one tent, use `kill` on the process id that `tenter list` shows.

### Who may change the policy

Whoever works outside the tents: you, or an agent you run there, such as one that builds tenter or sets up a project.
It writes the policy and the packs as ordinary files, and nobody has to approve them.
Every command can be used without a person at a terminal:
`--yes` answers the questions of `tenter up` and `tenter down`, and without it they stop where nobody can answer.

An agent in a tent can change none of it, whatever it runs:

- `_tenter` is [locked](paths.md#tenters-own-folders) in its tent, and `.tenter` is closed.
- The camp takes only `tenter ask` from a tent. `up`, `down`, `approve` and `learn` are refused there.

Tenter does not ask whether a person or a program runs it outside.
So [an agent that shall not change the policy must run in a tent](limits.md#other).

## A tent

`tenter run` reads the policy and makes a tent for that one run.
A changed policy therefore holds for the next tent, and the camp goes on.
When the policy or a pack has changed since the last tent, `tenter run` prints the changed lines,
and goes on without asking.
Only a changed [login](network.md#logins-the-agent-never-sees) stops it, until you have run `tenter up`.

| Shared by the tents of a camp | Own for each tent |
| --- | --- |
| The policy | Processes: an agent cannot see or stop another's |
| The real folders the policy opens | `/tmp`, and a home folder that is empty but for what is opened |
| The proxy and the git door | The network: two agents can use the same port, and do not meet there |
| | Environment variables, and so the [Claude account](claude.md#the-login) |

- **The program starts in the folder you stand in.**
  When the tent does not open that folder, tenter stops and says so.
- **When the program ends, all it started ends too**, and the tent is gone.
  What it wrote in `/tmp`, or in the home folder outside the opened folders, is gone with it.
- **The program is started by `tenter run`, and belongs to it.**
  The terminal, `Ctrl-C` and the exit code work as without tenter,
  and whoever started the run can see it, stop it and limit its memory like any other process.
- **What tenter itself says goes to standard error**, so it does not mix with what the program prints.
- **At the end, tenter names the [protected names](paths.md#names-tenter-protects) that were made during the run**,
  such as a new `test/repo/.git`, so that you can look at them. It names a new `_tenter` too.

### Agents that an agent starts

An agent that starts agents of its own, such as Claude with its subagents, has them all in its own tent.
They have the same files, network and locks as the agent that started them, no more and no less, and end when it ends.

- A subagent cannot get a worktree of its own, since [making one changes `.git`](git.md#worktrees).
- `tenter run` does not work inside a tent, so whatever an agent starts there shares its tent.
- An agent gets a tent of its own when a program outside starts it with `tenter run`.
  An agent can ask such a program for it, through [the program's socket](packs.md#a-program-outside-the-tent).
  That program must itself decide what an agent may ask for,
  since a new tent opens all the policy opens unless `--write` narrows it.

### Fewer folders for one run

`--write` narrows what one tent can change:

```sh
tenter run --write ./fix-cart claude
```

- The agent can change `fix-cart`, and only read the rest of what the policy has under `write`.
- `--write` can be given several times.
  Each is relative to the folder you stand in, must exist, and must lie in something the policy opens for writing.
- It only takes away: what the policy has under `read` or `exclude` stays so.
- The folders the packs open, such as the package folders, stay as they are.
- The git door follows it: it takes commits in `fix-cart` when that is a whole repository or worktree, and nowhere else.

A running agent cannot get more folders. It must be started again.

## What every tent has

No policy can turn these off:

- **An empty environment.** Variables from your terminal do not come in, since they often hold logins.
  [`env`](packs.md#environment-variables) lets single ones in.
- **No open files from outside.** A file that was open at the start would otherwise go past every rule for paths.
  Input, output and errors are the exception, and tenter carries them through a terminal or pipes of the tent's own,
  so that `tenter run dotnet test > result.txt` works and the agent never holds the file itself.
- **A filter on system calls.** A system call is how a program asks the kernel, the core of Linux, for something.
  The filter refuses those that ordinary programs do not need and that could harm the tent, such as mounting a disk.
- **A terminal of its own**, when both input and output of `tenter run` are a terminal, and pipes otherwise.
  `Ctrl-C` reaches the program in the tent, and the program cannot type into your terminal.
  `tenter run` reads its input as soon as the program runs,
  so a run in a loop that reads a file takes the rest of the file,
  and a run piped to a program that also reads the terminal, such as `less`, shares the keys with it.
  `</dev/null` on `tenter run` avoids both.
- **Sockets of its own** to the proxy, the git door and the camp, so that each knows which tent asks.
  A socket is a file two programs talk through.
- **A small fixed system**: its own `/proc` and `/dev`, the folders where Linux shows processes and devices,
  the links `/bin`, `/lib` and `/lib64`,
  and an `/etc/passwd` and an `/etc/hosts` that hold only your user and `localhost`.
- **A short text for the agent**, `/etc/tenter`.
  It says that this is a tent, that some files are closed on purpose, what git can do here,
  that a `403` from the proxy means an address that is not listed, where the policy lies, and how to ask for a change.
  A pack can point its agent to the text, as [the pack `claude`](claude.md#the-files-the-pack-puts-in) does.

## The check before the start

Tenter makes no tent, and says which file and line is wrong, when a line breaks a rule in these files, and also when:

- the policy or a pack has a key it does not know, such as `exlude`, or a value of the wrong kind;
- a protected name, `_tenter` or `.tenter` that is itself a symbolic link lies in a folder open for writing,
  where the agent could replace it; no new tent starts until the link is gone;
- a closed file has a second name, a so-called hard link, since the agent could read it by that name;
- a file in `_tenter` or under a protected name has a second name in a folder the agent can write in,
  and that name is not locked, since the agent could change the file by it;
- the list has more places than `bwrap` can take, just under 3000; tenter names the folder that holds the most.
  From 1000 places the start takes about a second longer. Tenter then says so, and that `--write` gives fewer.

**A missing program or path never stops the start.**
It is skipped, but for [the folders tenter makes](paths.md#folders-that-are-missing).
Tenter names it in one line when the policy itself lists it, and `tenter show` names them all.

## Where things lie

| Folder | What it holds | In git |
| --- | --- | --- |
| `_tenter` | The policy, the packs. You write here, and tenter when it updates a pack or you approve a change | Yes |
| `.tenter`, beside it | What tenter writes for itself: the log, what agents ask for, newer packs, and a copy of the last policy and its packs. Always closed to the agents | No |
| `/run/user/<your number>/tenter` | The sockets of the running camp, and what each tent was started with | No |

Tenter puts a `.gitignore` in `.tenter` that ignores all of it, so no file of the project changes.
Linux allows only about 100 characters in the path of a socket, so the sockets cannot lie deep in a project.

Linux removes the folder in `/run/user` when you log out everywhere, also when programs live on in `tmux`.
`loginctl enable-linger`, run once, keeps it. `tenter up` says so when that is not done.

## Several worktrees

A git repository can be checked out in several folders at once, called worktrees.
When they lie side by side in one folder, one policy and one camp serve all of them:

```yaml
# ~/Code/webshop-hub/_bolt/_tenter/policy.yaml
path:    ../..                 # ~/Code/webshop-hub, with every worktree in it
write:   [.]
read:    [./_bolt]
exclude: [.env]
packs:   [claude, dotnet, git]
scripts: [./_bolt/scripts]
```

`_bolt` here is a repository of its own, so the policy is in git without belonging to one of the worktrees.

A program that starts agents uses the same commands:
`tenter up` once, and `tenter run` for each agent and each test run.
It runs outside the tents.
When the agents must reach it, a pack opens [the folder with its socket](packs.md#a-program-outside-the-tent).

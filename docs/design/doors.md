# A program that judges what an agent asks for

Part of [the design](README.md).

This is a whole program that lets agents start and stop one database, and nothing else:

```sh
#!/bin/sh
if [ $# -ne 1 ]; then
  echo "say start or stop, and nothing more" >&2
  exit 2
fi
case $1 in
  start) exec docker start testdb ;;
  stop) exec docker stop testdb ;;
  *) echo "only start and stop are allowed" >&2; exit 2 ;;
esac
```

Save it as `testdb` in a folder of your `PATH` where no agent can write, such as `~/.local/bin`, and make it executable.
Then list it in [the policy](packs.md#commands-that-run-outside), and run `tenter up`, which asks you to agree:

```yaml
outside:
  testdb: {doorman: testdb}
```

In a tent, the agent now runs `testdb start`, as you do outside. `tenter outside testdb start` does the same.

Such a program is called a doorman here: it stands outside the tent, and says yes or no to a call.
It needs no library and nothing from tenter:

- What the agent asks for comes as ordinary arguments, and its input as ordinary input.
- What the doorman prints goes to the agent as it comes, and so does its exit code. Any refusal is a text and a code.
- It can be in any language, and you can try it by hand outside a tent: `testdb start`, `testdb rm`.

A command that takes nothing from the agent needs no doorman.
List it as it is, such as `start-db: docker start testdb`.

## Mistakes to avoid

Say what is allowed, and refuse the rest. A list of what is forbidden misses what nobody thought of.
Everything the agent sends is made to trick you, so look out for these:

- **A word that looks like an option.** An agent that may name a file can name `--output=/home/me/.bashrc`.
  Refuse a word that begins with `-`, or put `--` before it where the program knows that sign.
- **Text put into a shell line.** In `sh -c "wc -l $1"`, the name `x; rm -r ~` is a command.
  Hand it on as an argument of its own, in quotes: `wc -l -- "$1"`. Never use `eval`.
- **A link that leads elsewhere.** The file `notes.txt` can be a link to your keys,
  and the agent can swap it after you have looked at it.
  Take contents on input instead of a file name, or let the doorman know the files itself.
- **A file the policy closes.** The doorman runs as you, and can read `.env` where the agent cannot.
  So do not print or send a file that the agent names.
- **A program that runs a file the agent can change.** `make`, `npm test`, `git` in the agent's repository
  and a test script all run what the agent wrote, now with all your rights.
  Have the doorman start a tent for these: `cd ~/Code/shop && exec tenter run make test`.

`/tmp` in the tent is not `/tmp` outside. Have the agent send contents on standard input:
`note < /tmp/text`.

## A doorman for git

An entry named `git` takes the place of [the git doorman](git.md#the-git-door), the doorman for git that tenter ships:

```yaml
outside:
  git: {doorman: my-git}
```

The agent writes `git commit -m "Fix the cart"` as before, and `my-git` gets the words `commit`, `-m` and `Fix the cart`.
The shim sends only a command that [the policy lists](git.md#the-commands-of-the-door),
and only where `.git` is locked in the tent.
It goes by the name of the command alone, so with `restore` listed, `git reset --hard` comes as well.
The agent can also call the doorman itself, as `tenter outside git push --force`,
with any words and from any folder that the policy opens, so the doorman must refuse every form that it does not know.

**Tenter checks nothing of what such a doorman does**, and `tenter up` says so when it asks you to agree.
The agent still cannot write in `.git` itself, but whatever your doorman lets through is done with all your rights.
A doorman that only passes the words on to `git` lets the agent run any program outside:

- Git starts the hooks, the filters and the other programs that the settings of a repository name,
  and an agent may have made that repository.
- An option can start a program or write a file, also one before the command, such as `-c core.fsmonitor=<program>`.
- `git add` takes a file that the policy closes, and the agent then reads it in the history.
- `git add` and `git commit` store a link that leads out of what the tent opens,
  and a later checkout makes it on the real disk.

So let through a few exact forms, such as `commit -m <text>`, in the repositories that you know,
and turn off what starts programs, as with `-c core.hooksPath=/dev/null`.

## What a command gets

- **Its arguments**: the words of the line in the policy, and then those of the agent when the line has `doorman`.
  There is no shell on the way, so a space or a `$` in a word stays as it is.
- **The folder that the agent stands in.** The call is refused when the tent does not open that folder.
  Do not trust what lies there.
- **The environment that `tenter up` was started with**, and nothing from the tent.
- **Which tent asks**, in three variables that the agent cannot change:

| Variable | What it holds |
| --- | --- |
| `TENTER_FOLDER` | The folder that the tent was started in |
| `TENTER_WRITE` | The folders given with `tenter run --write`, one on each line. Empty when nothing was narrowed |
| `TENTER_LABEL` | The text given with `tenter run --label`. Empty without one |

- **No terminal.** Input, output and errors are pipes.
- **All the input that the call can get**, whether the command reads it or not.
  So in a loop that reads a list, the agent must put `< /dev/null` after the call, or the rest of the list is gone.
- **No time limit.** The command runs until it is done, or until the one who called it is gone.

With a label, whoever starts the tents can tell a doorman what each is for:

```sh
tenter run --label shop:review claude
```

```sh
case $TENTER_LABEL in
  *:review) echo "a reviewer cannot start the database" >&2; exit 2 ;;
esac
```

A label says which tent asks, and not which agent.
Agents that share files can have each other ask, so give no tent a right
that would do harm in the hands of an agent it can share files with.

## When it ends

- The exit code of the command is that of the call.
  A command that is ended by a signal gives 128 and the number of the signal.
- **125 with a text that begins with `tenter: error: `** is from tenter.
  `the command was not run outside: ` follows when the call was refused,
  and `the command outside was cut off: ` when the command had begun.
  A command that the agent writes as `git ...` for [a doorman for git](#a-doorman-for-git) ends with 128 in place of 125,
  as git does when it gives up, with the same text.
- When the call or its tent ends first, the command and all in its process group get `TERM`,
  and `KILL` after five seconds.
  The same happens when the door process ends, as at `tenter up` and `tenter down`.
- A process that the command puts in a session of its own, as with `setsid`, is left alone and lives on.
  That is how a command starts a server that is to stay.
- One tent can have 32 commands running at once. One more is refused, and the others are not held up.

## The door process

The commands are started by a process of their own, `tenter door-process`, one for each camp.
`tenter up` starts it after [the camp daemon](camp.md#the-camp-daemon), and only when the policy or a pack has a line under `outside`.
What an agent does to it can therefore not reach the network or the logins of the camp,
nor, without an entry named `git`, its commits.

- It listens in the socket folder of each tent, and knows the tent by the socket that a call came through.
  A tent has no such socket when it has no commands.
- It starts only what the user [has settled](network.md#settling-a-login), with the program that `tenter up` found.
- When it has ended, calls are refused until `tenter up` starts it again,
  which [leaves the camp daemon as it is](camp.md#the-camp-daemon) when nothing has changed.
  Without an entry named `git`, nothing else in the camp is touched.
  With one, the git commands that go to it go through this process, and are refused meanwhile.
  The tents that run reach the new one without being started anew.
  `tenter camps --json` [says whether it lives](camp.md#every-camp-at-once).
- `TERM`, `INT` and `HUP` ask it to end, and it then stops the commands that run.
- When it was killed, the next `tenter up` or `tenter down` stops the commands that it left.
- It has the usual limit on open files, since the commands inherit it.
  Many full tents at once can use that up, and a call is then refused.
- While nobody calls, it only waits.

[rust.md](rust.md#the-door-process) has the form of a call.

A program that is no command but runs all the time, and has a socket of its own,
is opened with [`sockets`](packs.md#a-program-outside-the-tent) instead.

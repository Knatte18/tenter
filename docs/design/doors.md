# A door of your own

Part of [the design](README.md).

A program outside the tents can offer the agents a few of its commands, through a [socket](glossary.md) that a pack opens.
Such a way out is called a door here, as [the git door](git.md#the-git-door) is, but tenter has no part in what it lets through.
The folder [`examples/door`](../../examples/door) holds one that runs, to copy and fill in.
Its service is made up: it tells an agent its name, and counts the lines of a file.

> **Never open the socket of a program that does whatever it is asked**, such as that of Docker or `tmux`.
> An agent that reaches it can start any program outside the tent, and the tent then protects nothing.
> Put a server like this one in front, which offers only the few things the agents need.

## Who does what

| Part | Where it runs | What it does | In the example |
| --- | --- | --- | --- |
| tenter | Outside | Opens the client and one folder with a socket. It does not see what is said | The pack `example-door.yaml` |
| The client | In the tent | Sends the agent's words, and prints the answer. It protects nothing, since an agent can use the socket without it | `example-door` |
| The server | Outside | Knows who asks, judges it, and does it | `example-door-server` |

The two programs share the small file `door.go`, with the form of a message and of an answer.

## The pack

```yaml
# example-door.yaml
commands: [example-door]
sockets:  ["${env:EXAMPLE_DOOR_DIR:-/nonexistent}"]
env:      [EXAMPLE_DOOR_DIR]
```

- `commands` puts the client in the tent. It must lie in your `PATH`, where no agent can write.
- `sockets` opens the folder that the variable names where `tenter run` is started.
  Without the variable the line names a folder that does not exist, [which is skipped](paths.md#folders-that-are-missing),
  so the tent starts and has no door.
- `env` tells the client where the folder is.

## Try it

Build both programs from a clone of tenter, and start the server outside the tents:

```sh
CGO_ENABLED=0 go build -o ~/.local/bin/ ./examples/door/example-door ./examples/door/example-door-server
example-door-server /run/user/$(id -u)/example-door alice="$HOME/Code/webshop/alice" bob="$HOME/Code/webshop/bob"
```

It makes a folder with a socket for each agent, says `ready`, and goes on until it is stopped.
Copy the pack to `_tenter/packs/`, and add `example-door` under `packs` in the policy.
Then, in another terminal, start a tent for `alice`:

```sh
cd ~/Code/webshop/alice
tenter up
EXAMPLE_DOOR_DIR=/run/user/$(id -u)/example-door/alice tenter run bash
```

In the tent:

```sh
example-door whoami            # alice
example-door lines notes.txt   # the number of lines
example-door rm notes.txt      # refused, with the exit code 125
```

**The server is stopped** with `Ctrl-C`, or with `kill` and its process id, and never by tenter.
It answers what it has begun, and removes its sockets.
Start it again with the same folder, and the tents that run reach it again.
Nothing starts it after a reboot, unless you have your system do so.

## The rules, and why

### 1. Everything is refused until it stands on a list

The server has one list, `commands` in `commands.go`, with each command and how many arguments it takes.
A list of what is forbidden would miss what nobody thought of.
Offer the narrow thing the agent needs, such as "count the lines", and not a program with all its options.

### 2. The caller is known from the outside

What an agent says of itself proves nothing, so a message has no field for it.
Each agent has a socket in a folder of its own, and the server knows the agent by the socket that the connection came through.
The tent holds only the folder that was named when it was started, and whoever starts `tenter run` outside chooses it.

The other way is to ask the kernel which process connected, with `SO_PEERCRED`, and to look up which tent it is in.
It needs no folder for each agent, but more code, and it has a hole that the folders lack:
the process can have ended before it is looked up, and another can have got its number.
The example therefore uses the folders.

| What is not covered | With a folder for each agent | With the process from the kernel |
| --- | --- | --- |
| A tent that lends its door to another, by passing on what that one says, which [a trial](../research/many-tents-trial.md#4-does-each-tents-own-socket-tell-the-proxy-which-tent-asks) found | Taken for the tent that lends | The same |
| A process number that is used again | Does not matter | Another tent can be taken for the caller, unless the start time of the process is compared too |
| Two tents started with the same variable | Taken for one agent | Told apart |
| Programs of yours outside the tents | Can use every socket | Can be told from those in a tent |

So give an agent no right through the door that would do harm in the hands of an agent it can share files with.
And set the variable on the line that starts the tent, as above: exported in a shell, it follows to every tent started there.

### 3. What the agent sends is data

- **It never goes into a shell line.** There, `x; rm -r ~` is a command. Start a program by its full path, with a list of arguments.
- **It can look like an option.** A file can be named `--output=...`.
  The example hands the program a file that is open already. Otherwise put `--` before it, where the program knows that sign.
- **A path is checked by opening it**, and not by reading its text.
  A link, or a folder that the agent swaps for one after the check, leads elsewhere than the text says.
  The example opens files with Go's `os.Root`, which follows no link out of the agent's folder.
  It then checks that it got an ordinary file, since a pipe could hold the server.
- **The server can read what the policy closes**, since it runs outside.
  Give it a folder where no `exclude` line closes anything for that agent,
  or have it refuse those files itself. `os.Root` does not know them.
- **Quote what the agent sent before you print or log it**, as with `%q` in Go.
  It can hold signs that change what your terminal shows. The example logs none of it.

### 4. What the agent sends has a limit

| Limit in the example | Without it |
| --- | --- |
| 64 KiB for a message | One message could fill the memory |
| 10 seconds for a message to come, for a command to run and for the answer to be read, each (`-patience`) | A connection held open without a word would never end |
| 4 connections at once for each agent. More of them wait | One agent could use them all, or start any number of programs |

The last limit counts for each agent and not for all together, so an agent that uses up its own holds up only itself.
When a command of yours can print much, limit that too.
A command of yours that starts a program keeps the lines of the example with `SysProcAttr`, `Cancel`, `WaitDelay`
and `syscall.Kill`, since what that program starts must end too.

### 5. The client is small, and the server runs already

A client that starts a large program for each question can cost more than the question itself.
The server is a program that does nothing but serve the door.
A daemon that is there for another job does not serve it too: what an agent does to the door would then reach that job,
and all that the daemon may do would lie one fault away from the agent.
While nobody asks, the server only waits, and uses next to nothing.

### 6. The server is started from outside only

- An agent cannot start it, and no agent can write in the folder of the sockets, the server's settings or its program.
  Keep them out of every folder that a `write` line opens. The example has its settings on the command line.
  An agent that could write there could put its own socket in place, or give itself more.
- The server makes the folders of the sockets open to your user only, and they stay when the server starts again.
  A folder that is there already keeps its rights, so it must not be one that other users can enter.
  A tent holds the folder that was there at its start, so one that is removed and made anew is not in it.
- Linux allows only about 100 characters in the path of a socket.
  `/run/user/<your number>` is short and yours, but Linux empties it [when you log out everywhere](camp.md#where-things-lie).

## Fill it in

1. Copy the folder `examples/door` without its test, and give the programs, the pack and the variable names of your own.
   The copy needs a Go module: run `go mod init <your module>` in the copied folder, unless it lies in a module already.
   Change the import `github.com/Knatte18/tenter/examples/door` to the path of the copy,
   in `example-door/main.go`, `example-door-server/main.go` and `example-door-server/commands.go`,
   since the programs otherwise do not build, or use the names in tenter's own `door.go` and not yours.
   The variable's new name goes in `DirVariable` in `door.go`, and the pack must have the same name.
2. Replace the two commands in `commands.go`, and keep `answer` and `carryOut` as they are.
3. Go through the rules above for each command, with an agent in mind that tries to break it.
4. Try the attacks in `door_test.go` on your own commands.

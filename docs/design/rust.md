# The program in Rust that makes the tent

Part of [the design](README.md).

`tenter-tent` is a program of its own, in `rust/`.
It makes a tent from the finished list, sets its locks, and runs what lives in the tent.
Go keeps the policy, the finished list, the camp daemon, the proxy and the git door.

- **Step 1** builds it [piece by piece](#the-pieces). `tenter` does not use it, and a release does not hold it.
- **Step 2**, after `v1.0.0`, lets it take over from the Go code, once it stops every attack that the Go code stops.

[The first measurement](../research/rust-tent-memory.md) shows how much less memory it holds than `tenter run` while a tent lives.

**Before step 2, no tent of this program is a lock to trust.**
A piece can lack a lock that a later one brings. Only tests run it until then.

## Two builds

| Command | What it makes |
| --- | --- |
| `go build ./cmd/tenter` | `tenter` |
| `cargo build --release --locked` | `tenter-tent` |

Neither build starts the other, but [the tests in Go](#tests) start the second.
From step 2, a release holds both files, from the same commit and side by side in one folder.
`tenter` finds the other beside its own file.

`tenter-tent` is static, since it is mounted in tents that hold no shared library.
`.cargo/config.toml` says how.

## Which side does what

Go decides and Rust builds.
Whatever says what a tent holds is decided in Go. Rust keeps only how it is done:
it never reads a policy, it widens nothing, and what it cannot do as the list says, it refuses.

**Go checks, before it writes the list:**

- every rule of the policy, second names, and links on the way to a place;
- that no agent can write where a program lies that tenter starts;
- that no line opens what each tent has of its own.

It names the file and the line.

**Rust checks, for every list:**

- [the form](#the-list), and the rules that can be seen from the list alone;
- that each place is opened with `openat2` and no link on the way, and that what was opened is what is mounted;
- which sockets must be covered now, and that each mount landed where it should before the program starts,
  also those of its own file, the socket folder, the shim and the real git;
- that the file it runs from is still the one at the path that `bwrap` is given for the first program;
- that `bwrap` can take the arguments and the open files.

What can change between the two is checked by the one that builds, at the last moment.
Some attacks can only be stopped with something from the policy.
Go then works that out, and hands it over in a new field.

When Rust makes no tent, it ends with 125 and writes `tenter: error: ` and the reason.
With an [outcome file](#the-outcome-file) it writes the reason there instead.
In text from a list or a tent that it prints, visible ASCII and the space stay, a backslash is doubled,
and every other byte is written as `\x` and two digits.

## The list

`internal/handover` writes the list and `rust/src/list` reads it.
`tenter-tent make <list>` takes the path of a file with it.

The list is one object in JSON, in one exact version:

- **Every path, name, value and content is bytes in base64.**
  None is an ordinary JSON string, since Go's `encoding/json` replaces bytes that are not UTF-8 without a word.
- **Every field is written each time.** An empty list is `[]`, and what is absent is `null`.
- **Rust refuses** a field, a kind or a version that it does not know, and a field that comes twice.
  It also refuses a list where a field is missing, even one that may be `null`.
- **The version** stays 1 until step 2, since both sides are built from one commit and no list is kept.
  From then on it changes whenever a field or its meaning does,
  since an update that is half done can leave two files that do not fit.

| Field | What it is | May be `null` |
| --- | --- | --- |
| `version` | The number 1 | |
| `bwrap` | The path of `bwrap` | |
| `filter` | The bytes of the system call filter, which are never none | |
| `places` | [The places](#places) | |
| `home` | The looked-up path of the home folder, which is an empty folder in memory | |
| `files` | `path` and `content` of each small file that tenter writes, such as `/etc/passwd`, which has the rights `0444` | |
| `environment` | `name` and `value` of each variable but `PATH` | |
| `search_path` | The folders of `PATH` | |
| `start_folder` | The folder that the program starts in | |
| `program` | `name`, `path` and `arguments` without the name. Its `path` is full or seen from the start folder, and is `null` when the name is looked up in `PATH` | Yes: the tent is made, checked and ended, or takes orders |
| `socket_folder` | The folder with the sockets that lead out | Yes |
| `relays` | `port` in the tent and `socket`, the name of a socket in that folder | |
| `outcome_file` | Where Rust writes how it went | Yes |
| `first_process_file` | Where Rust writes the number and start time of the tent's first process, before the program starts | Yes |
| `at_end` | `path` and `arguments` of what Rust becomes when the tent is gone. It adds the exit code as the last argument | Yes |
| `git` | The file that gets the git shim. The real one is mounted at `/run/tenter/git` | Yes |
| `replaces_first` | Whether the program takes the place of the tent's first one, so that no process is made for it | |
| `read_only` | Whether `/tmp`, `/dev` and the home folder are closed for writing too | |
| `orders` | The number of an open socket where orders come | Yes |
| `order_filter` | The stricter filter that the program of each order gets | Yes, exactly when `orders` is |

These rules hold too, and Rust checks them all:

- A path is full, with no `.`, no `..`, no empty part and no zero byte.
- No other text has a zero byte either. Only a content and a filter may.
- The name of a variable is not empty, has no `=` and is not `PATH`.
- A program's path is not empty.
- Relays need a socket folder, a port is above 0, no two have the same port, and `socket` is one name and not a path.
- There is no program when there are orders.
- A program that takes the place of the first one has a full path.

The filters are made only in Go.
The one copy of each, for the tests in Rust, is compared by a test in Go.
Rust refuses an `order_filter` that is not whole, or that has more instructions than the kernel takes.
The number in `orders` must be that of an open file that Rust was started with.
Rust knows nothing of users, explanations, certificates or git settings: they are small files like any other.

### Places

A place has `path`, `kind`, `target` and `content`.

| `kind` | What it is |
| --- | --- |
| `read` | Can be read |
| `write` | Can be read and changed |
| `closed-folder`, `closed-file` | Closed |
| `locked` | Can be read whatever lies around it, and not changed |
| `link` | A symbolic link that holds `target` |
| `put-in` | A file with `content`, of which the tent has a copy of its own |
| `empty-folder` | An empty folder in the place of the real one |
| `sockets` | A folder that can be read, and whose sockets can be used |

- A `link` has a target that is not empty and a `put-in` has a content, which may be empty.
  They are `null` for every other kind.
- Places are sorted by path, compared part by part between the slashes, and none comes twice.
  A folder then comes right before all that lies in it: `/p`, `/p/x`, `/p-old`.
- No readable place covers `/proc`, `/dev`, tenter's own files in the tent or one of `files`, and none lies in `/proc`.
  Every kind is readable but the closed ones and `link`.
- The links of the system, such as `/bin`, and those on the way to the home folder are places of the kind `link`.
  Go reads them from the disk.
  It writes none that lies in a readable place or in a closed folder, or that is in the list already.

### What else passes between the two

It is JSON under the same rules for bytes and for what is unknown or missing.

- **An order** and **its answer** are [one line each](#orders).
  Neither has a version, since the list that opened the socket has one.
- **The outcome file** has the version of the list, and [a form of its own](#the-outcome-file).
- **The first process file** holds the number and the start time under the names that they have in the tent's record,
  `first_process` and `first_process_start`.
  Its form never changes, since every version of tenter must be able to stop a tent.
  It is written before the program starts, and no program starts when it cannot be written.

Both files are written under another name and then renamed, so a reader finds a whole file or none.

### Orders

A tent with `orders` runs one program after the other, each of which is an order on that socket.
The next order may be sent only when the one before has its answer.

| Field of an order | What it is |
| --- | --- |
| `path` | The full path of the program in the tent |
| `arguments` | Its arguments, which begin with its name |
| `environment` | `name` and `value` of every variable, also `PATH` |
| `folder` | The folder that it starts in |

The program's input, output and errors are sent beside the order, in this order, as three open files.

| Field of an answer | What it is |
| --- | --- |
| `exit_code` | That of the program, or 128 and the number of the signal that ended it |
| `error_number` | The kernel's number for why the program never ran |

Exactly one of the two is there, and the other is `null`.

- **Each program is alone.** It gets `order_filter` beside the filter of the tent, so it can start no other process.
  Landlock shuts it off from the first program, which has the socket and is not under the stricter filter.
  Both are set in the process that becomes the program. A Linux without Landlock goes without that part.
- **The tent ends when the socket does**, with the exit code 0.
  Anything but a whole order with its files gets no answer, and ends the tent with the exit code 1.

### The outcome file

It is one object with `version`, `kind` and the fields below. A field that its kind does not have is `null`.

| `kind` | What happened | Its fields |
| --- | --- | --- |
| `ended` | The program ran and ended | `exit_code`, and `number` when a part of its output could not be written, though it had a reader, or when the program could not be waited for and was killed |
| `made` | The tent was made and checked, and the list had no program | |
| `not-found` | No folder of `PATH` has the program | `name` |
| `not-started` | The kernel refused to start the program | `name` and `number` |
| `bwrap` | `bwrap` could not make the tent | `text`: what it said |
| `ended-early` | The tent was made, and ended before the program was started | `text`: what `bwrap` said |
| `misplaced` | A mount did not land where it should, or could not be checked | `path`, or `null` when no mount could be checked, and `text`: why it could not |
| `replaced` | Another file has the place of the one that `tenter-tent` runs from | `path` |
| `signal` | A signal came before the program was started | `number` |
| `other` | Anything else that stopped the start | `text` |

`number` is that of an error of the kernel, but for `signal`.
Names, paths and texts are the bytes themselves, which whoever prints them makes safe.

With such a file Rust writes nothing about the tent to its errors, unless the file cannot be written.
A list that Rust cannot read, or that it refuses, gives no file.

### What Rust becomes at the end

When the tent is gone, Rust becomes the command in `at_end`, also when no tent was made.
The command gets the exit code as its last argument, and the environment, the folder, the limit on open files
and the open files that Rust was started with.
When it cannot be started, Rust says so and ends with the exit code itself.

## How `tenter` uses it

A field of `cli.Settings` names the program, and says how the command in `at_end` begins.
`cmd/tenter` leaves it empty until step 2, and the Go code then makes the tent.
No command, option, variable or file sets it, so only a test can.

- **`tenter run` becomes this program.**
  It does all that it does today up to the making of the tent, writes the list in the tent's own folder in the camp,
  and becomes `tenter-tent make <list>` by exec.
  So one process waits outside, with the process id, the terminal and the parent that it had.
  The lock on the tent's record stays open through this, so the camp still sees the tent as live.
- **At the end it becomes `tenter` again**, with a word of its own, the tent's folder and the number of the open lock.
  That `tenter` gives the advice and the warnings, names new protected names, removes the record,
  and ends with the exit code that it was given.
  It changes nothing unless the open file with that number is the tent's own lock file and holds the lock.
- **`tenter up` starts it as a child** to try whether the machine can make tents, with a list without a program.
  The files of the try lie in a folder of its own beside the camps, with a lock.
  The next `tenter up` removes such a folder when nobody holds the lock.
- **The tent's record** holds the full path of the program that made the tent.
  That path is checked like those of `bwrap` and git: no line of the policy may let an agent write there.

Four things differ from a tent that the Go code makes:

- A signal that comes in the moment of either exec ends the process.
  Before the tent there is then no message, and after it no exit code of the program, no advice and no new protected names.
  The next tent removes the record.
- A `tenter down` from before this piece ends such a tent, but does not wait for its last process.
- A tent runs the `tenter` that is installed when it ends.
- A `tenter run` whose list this program refuses leaves its record until the next tent,
  since what to become at the end stands in that list.

## The git rooms

A field of `door.Settings` has the git guard make [its rooms](git.md#the-git-door) with this program.
`cmd/tenter` leaves it empty until step 2, and the Go code then makes them.
With the field set, the guard starts the program that made the asking tent,
and the one that the field names when the Go code made that tent.

- **The guard refuses the command when an agent could replace that program**, by what the list of the asking tent opens for writing.
  It also refuses when the list is of a form that does not say so.
- **Each room is a child of the camp daemon**: `tenter-tent make <list>`, with nothing to become at the end.
  The kernel kills it when the daemon ends.
  - The room for a command that writes has git as its program, with `replaces_first`.
  - The room for questions has `read_only` and `orders`, and each question is an order.
- **Each room has a folder of its own**, in `rooms` in the camp's folder.
  It holds the list, the outcome file, the first process file and a lock, which the child holds for as long as it lives.
  The guard removes the folder when the room is over.
- **[The note](git.md#a-command-that-is-stopped) of such a command** has the version 2, and names the folder in place of the first process.
- **To stop git, the guard sends `TERM` to the child**, which passes it on to git. After two seconds it kills the child.
- **Before it clears up after a kill, it waits until the child has let go of the lock**, and then kills the first process and waits for its end.
  A child that is still there could start git after the locks of git were removed.
- **The first process file tells whether git can have started.**
  Without it, git never did, and the guard tells the agent why.
  With it but no outcome file, the child was killed, and git counts as killed with it.

## The git shim

`tenter-tent` also lies over the file in `git`, and is [the git shim](git.md#what-happens-to-a-command) there.
It is so when the name it is started by, or the file it runs from, is called `git` or begins with `git-`,
and the real git lies at `/run/tenter/git`.

It does what the shim in Go does, and sends the git guard a request in the same form.
These things differ:

- In its own lines, a character outside ASCII is escaped, as in all that this program prints.
- `INT`, `QUIT`, `TERM` and `HUP` stay ignored for git when the shim was started to ignore them.
  In Go that holds for `INT` and `HUP` alone.
- An empty list in a request is `[]`, where the Go shim writes `null`;
  the guard reads both the same.
- A path in quotes in a `--pathspec-from-file` file is read by git's own rules;
  the Go shim also takes other forms, such as `\x41`.
- When nobody reads the output or the errors of the shim any longer,
  the shim goes on, and ends with the exit code that it would have had;
  the Go shim is ended by `SIGPIPE` when it writes there.
- An error of the system, such as a file that cannot be read, stands in other words.

## Libraries and `unsafe`

The owner of the repository has said yes to these, and [`PATTERN.md`](../../PATTERN.md) asks for the same for any other:

| Library | Why |
| --- | --- |
| `serde`, `serde_json` | Read the list, and refuse what is unknown or comes twice |
| `base64` | Bytes in the list |
| `rustix` | Kernel calls without `unsafe` |
| `landlock` | The rules for sockets, and those that close the program of an order off from other processes |
| `signal-hook` | Catch signals without `unsafe` |
| `seccompiler` | Set the filter for each order in a tent that already runs |

The compiler refuses `unsafe` in the whole program, but for one file, `rust/src/kernel.rs`.
It is allowed there to run calls between fork and exec, to take over an open file by its number,
and to set what a signal does or block one in a thread.
Each block has its reason beside it.

## The pieces

Each piece lands alone. All are built but 8.
The making of a tent, in `rust/src/tent`, calls the folders at fixed places, so that pieces can be built at the same time:

| Folder | What it is asked for |
| --- | --- |
| `places` | The mounts of its kinds, the folders held in place, the covers over sockets, and the check of the mounts before the program starts |
| `shim` | The mounts of the shim and the real git. It also holds [the shim itself](#the-git-shim) |
| `stay`, `rooms` | What the first program does: whether it becomes the program, stays beside it or takes orders |
| `rooms` | The tent's own folders that are closed for writing, and the signals to a program that took the first one's place |
| `stay` | The mount of the socket folder, and the signals that come outside while the tent is made and while it lives |
| `terminal` | What the program reads and writes through, the copying between that and the streams outside, and the terminal of the session in the tent |
| `ending` | The two files that a tent is told about in, and the command that this program becomes |

| Piece | What it brings | Waits for |
| --- | --- | --- |
| 1. A fixed tent | The list, and a tent with the kinds `read`, `write` and `link`: the namespaces, the filter, Landlock for sockets, pipes, the exit code, and an end that leaves nothing | |
| 2. Every kind of place | The other kinds, the folders held in place, the covers over sockets outside, and the check of each mount before the program starts | 1 |
| 3. A first program that stays | It passes on signals, tells of stop, continue and end, and runs the relays | 1 |
| 4. The way from `tenter run` and `tenter up` | `outcome_file`, `first_process_file`, `at_end` and a list without a program, and the tests of the command line against both programs | 2, 3 |
| 5. The terminal | A terminal for the program, with job control | 4, 6 |
| 6. The git shim | `git` | 1 |
| 7. The git rooms | `replaces_first`, `read_only`, `orders` and `order_filter` | 4, 6 |
| 8. The takeover, step 2 | `tenter` uses this program, and the Go code that made tents goes away | All of them, their attacks, and `v1.0.0` |

- **The attacks on all the pieces are one piece of work**, which waits for pieces 5 and 7.
  It tries what no test in Go already tries against this program. Only the takeover waits for it.
- Some things are lacking, or differ from the Go code, without a refusal, since no field names them:
  - a signal that would end a program is acted on only once `bwrap` has been given its arguments,
    so a step before that which blocks, such as reading the list from a pipe
    or opening a place on a file system that hangs,
    can be ended only with `KILL`, while the Go code ends at once;
  - a program that takes the first one's place, or that of an order, and whose file has no `#!` line, is run by `/bin/sh`,
    since Rust's standard library then goes through the C library's `execvp`, while the Go code refuses it.

### Parts to write by hand

These are small, have clear answers, and teach text, slices, threads and enums in turn.
Each is a file of its own with no `unsafe`, so a person who learns Rust can take one. No piece waits for that.

| Part | Piece | How it is checked |
| --- | --- | --- |
| Make text safe to print | 1 | The answers of `escape.Text` for ASCII and control bytes, and a character outside ASCII, which is escaped |
| Read the paths from `/proc/net/unix`, as `internal/sockets` does | 2 | A made-up list with line breaks and a false entry in a path |
| Carry bytes between a port and a socket, as `internal/carry` does | 3 | Bytes come back unchanged, and a closed side stays closed |
| Read git's words, as `door.ReadWords` does | 6 | The Go code's table of command lines |

## Tests

**A test that starts `tenter-tent` itself with a list is written in Rust**, in `rust/tests`.
It follows [the rules for all tests](tests.md): each attack is run in the tent and again where the lock is missing.
These tests run the program that Cargo builds for them, and make real tents with `bwrap`.

- `rust/tests/lists` writes lists by hand. `rust/tests/tents` makes throwaway folders, and tents of them.
- Each `tenter-tent` that could outlive the test run is started by `setpriv --pdeathsig`,
  so the kernel ends it, and its tent, when the test run is killed.
- The files in `internal/handover/testdata` tie the two sides together: lists and an order as Go writes them, and the system call filters.
  Both sides read them, and a test in Go fails when Go writes anything else.

**The tests of `tenter` stay in Go.**
Those that make a tent run once with the Go code and once with this program, through `EachMaker` in `internal/tenttest`.
Those that make no other tent than the small one of `tenter up`, and test something else, do not run once with each.
The test builds the release program with Cargo, and fails without it.
The run with this program fails when the Go code made a tent or a git room.

The program has no setting, feature or variable for tests, since the one that is used would then be the untested one.

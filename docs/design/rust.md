# The program in Rust that makes the tent

Part of [the design](README.md).

`tenter-tent` is a program of its own, in `rust/`.
It makes a tent from the finished list and a few facts, sets its locks, and runs what lives in the tent.
It also does what [Go asks it for](#what-go-asks-for): it reads the policy to check the camp's path,
brings the packs up to date, and makes the finished list.
When a tent is gone, it [does what is left](#the-end-of-a-tent).
It is [the camp daemon](#the-camp-daemon), with the git guard in it, and [renews a login](#the-renewal-of-a-login).
It does [the commands that Go hands on](#the-commands-that-go-hands-on):
`init`, `show`, `list`, `camps`, `log`, `down` and `completion`.
Only Rust reads a policy and a pack.
Go keeps the commands `up` and `run`, which are the program `tenter`.
It also keeps the proxy, which is [a program of its own](#the-proxy-as-a-helper), `tenter-proxy`.

In `v1.0.0`, `tenter` makes the tents itself, in Go.
[The first measurement](../research/rust-tent-memory.md) shows how much less memory this program holds
than that `tenter run` while a tent lives.

## Two builds

| Command | What it makes |
| --- | --- |
| `go build -o <folder> ./cmd/tenter ./cmd/tenter-proxy` | `tenter` and `tenter-proxy` |
| `cargo build --release --locked` | `tenter-tent` |

Neither build starts the other, but [the tests in Go](#tests) start the second.
The second leaves out [a program that only the tests use](#tests).
A release holds the three files, from the same commit and side by side in one folder.
`tenter` finds the other two beside its own file.
Every command says so when `tenter-tent` is missing,
and `tenter up` and `tenter run` say so when `tenter-proxy` is.

`tenter-tent` is static, since it is mounted in tents that hold no shared library.
`.cargo/config.toml` says how.

## Which side does what

For a tent, Rust decides and builds, in modules apart.
The module `decide` reads the policy and its packs and makes [the finished list](#the-finished-list-in-its-file).
The module `tent` builds what [the list that Go hands it](#the-list) says:
it never reads a policy, it widens nothing, and what it cannot do as the list says, it refuses.
It adds what each tent has of its own: its small files, the links of the system and the system call filter.
The code that changes the packs or looks for made names lies in modules of its own too.
None of these modules but `tent` starts a program, and `tent` calls none of them.

**`decide` checks, as it makes the finished list:**

- every rule of the policy, second names, and links on the way to a place;
- that no agent can write where a program lies that tenter is or starts:
  `tenter`, `tenter-tent`, `tenter-proxy`, `bwrap` and `git`.

It names the file and the line.
Go may ask `tenter-tent` a question before anything has shown that no agent can replace it.
No tent is ever made from a list that opens `tenter-tent` for writing, or a link that leads to it,
so no agent in a tent gets to replace it.
A false `tenter-tent` that lies in its place already is started.
Whoever can write there can as a rule replace `tenter` too, which no check in `tenter` can find.
A planted `bwrap` or `git` is never started.

**Go checks, before it writes the list for a tent:**

- that no line opens what each tent has of its own;
- that no live tent can replace the program of a `renew`, which Rust checks again before each renewal;
- that the tent opens the folder it starts in.

**The module `tent` checks, for every list:**

- [the form](#the-list), and the rules that can be seen from the list alone;
- that each place is opened with `openat2` and no link on the way, and that what was opened is what is mounted;
- which sockets must be covered now, and that each mount landed where it should before the program starts,
  also those of its own file, the socket folder, the shim and the real git;
- that the file it runs from is still the one at the path that `bwrap` is given for the first program;
- that `bwrap` can take the arguments and the open files.

What can change between the two is checked by the one that builds, at the last moment.
Some attacks can only be stopped with something from the policy.
`decide` then works that out, and it is handed over in a new field.

When Rust makes no tent, it ends with 125 and writes `tenter: error: ` and the reason.
With an [outcome file](#the-outcome-file) it writes the reason there instead.
In text from a list or a tent that it prints, visible ASCII and the space stay, a backslash is doubled,
and every other byte is written as `\x` and two digits.
The commands and the end of a tent do the same, but leave visible characters outside ASCII as they are.
So does a refusal that names the program or a mount, or that repeats what `bwrap` said.

## The list

`internal/handover` writes the list and `rust/src/list` reads it.
`tenter-tent make <list>` takes the path of a file with it.
It holds [the finished list](#the-finished-list-in-its-file), what Go knows about the user and the start,
and the [kind](#kinds) of what is made.

The list is one object in JSON, in one exact version:

- **Every path, name, value and content is bytes in base64.**
  None is an ordinary JSON string, since Go's `encoding/json` replaces bytes that are not UTF-8 without a word.
- **Every field is written each time.** An empty list is `[]`, and what is absent is `null`.
- **Rust refuses** a field, a kind or a version that it does not know, and a field that comes twice.
  It also refuses a list where a field is missing, even one that may be `null`.
- **The version** changes whenever a field or its meaning does,
  since an update that is half done can leave two files that do not fit.

| Field | What it is | May be `null` |
| --- | --- | --- |
| `version` | The number 2 | |
| `kind` | [What is made](#kinds) | |
| `finished` | The finished list, as the object itself. A tent is made from its `places`, `environment`, `search_path` and `start_folder` | |
| `bwrap` | The path of `bwrap` | |
| `user` | `name`, `number`, `group` and `home` of the user who owns the tent. `home` is a full path that may lead through links | |
| `explanation` | The text of `/etc/tenter` | |
| `certificates` | The content of `/run/tenter/certificates.pem` | Yes: the tent has no such file |
| `git` | The file that gets the git shim. The real one is mounted at `/run/tenter/git` | Yes |
| `git_settings` | The text of `/etc/gitconfig` | Yes: the tent has no such file |
| `program` | `name`, `path` and `arguments` without the name. Its `path` is full or seen from the start folder, and is `null` when the name is looked up in `PATH` | Yes: the tent is made, checked and ended, or takes orders |
| `socket_folder` | The folder with the sockets that lead out | Yes |
| `relays` | `port` in the tent and `socket`, the name of a socket in that folder | |
| `outcome_file` | Where Rust writes how it went | Yes |
| `first_process_file` | Where Rust writes the number and start time of the tent's first process, before the program starts | Yes |
| `at_end` | `path` and `arguments` of what Rust becomes when the tent is gone. It adds the exit code as the last argument | Yes |
| `orders` | The number of an open socket where orders come | Yes, for every kind but the room for questions |

These rules hold too, and Rust checks them all:

- A path is full, with no `.`, no `..`, no empty part and no zero byte.
- No other text has a zero byte either. Only the content of a file may.
- The name of a variable is not empty, has no `=` and is not `PATH`.
- A program's path is not empty.
- Relays need a socket folder, a port is above 0, no two have the same port, and `socket` is one name and not a path.
- The program and the orders are those that the kind has.

The number in `orders` must be that of an open file that Rust was started with.

### Kinds

| `kind` | What it is | What runs | Its system call filter |
| --- | --- | --- | --- |
| `tent` | An ordinary tent | The program, beside the tent's first one. It may be `null` | The ordinary one |
| `room-for-the-command` | The room where git does a command | The program, in the place of the first one, so that no process is made for it. Its path is full | The one that also refuses new processes |
| `room-for-questions` | The room where git answers the guard | [Orders](#orders), and no program | The ordinary one for the room, and the one that refuses new processes for each order |

In the room for questions, `/tmp`, `/dev` and the home folder are closed for writing too.

The list names the kind and never a filter, so git in a room cannot get the filter of a tent by a mistake in the list.
`rust/src/filter.rs` makes both filters.

### What Rust adds

- **The small files**, each with the rights `0444`: `/etc/passwd`, `/etc/group` and `/etc/hosts`,
  which hold only the user, the group and `localhost`, and those with a text from the list.
- **The home folder**, which is an empty folder in memory at the looked-up path of `home`.
- **The links** on the way to the home folder, and `/bin`, `/sbin`, `/lib` and `/lib64` where the machine has them as links.
  Rust reads them from the disk when it makes the tent.
  It adds none that lies in a place of the list, or that is such a place.

### Places

A place has `path`, `kind`, `decider`, `target` and `content`. The tent is the same whatever the `decider` is.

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
- Places come in any order, and none comes twice.
- No readable place covers `/proc`, `/dev`, tenter's own files in the tent or one of the small files,
  and none lies in `/proc`.
  Every kind is readable but the closed ones and `link`.

### What else passes between the two

It is JSON under the same rules for bytes and for what is unknown or missing.

- **The outcome file** has [a form and a version of its own](#the-outcome-file),
  since the `tenter-tent` that is installed when a tent ends can be newer than the one that made it.
- **The first process file** holds the number and the start time under the names that they have in the tent's record,
  `first_process` and `first_process_start`.
  Its form never changes, since every version of tenter must be able to stop a tent.
  It is written before the program starts, and no program starts when it cannot be written.

Both files are written under another name and then renamed, so a reader finds a whole file or none.

### Orders

A room for questions runs one program after the other, each of which is an order on that socket.
The next order may be sent only when the one before has its answer.
An order and its answer are one line of JSON each.
Neither has a version, since the list that opened the socket has one.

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

- **Each program is alone.** It gets the filter that refuses new processes beside that of the room.
  Landlock shuts it off from the first program, which has the socket and is not under the stricter filter.
  Both are set in the process that becomes the program. A Linux without Landlock goes without that part.
- **The tent ends when the socket does**, with the exit code 0.
  Anything but a whole order with its files gets no answer, and ends the tent with the exit code 1.

### The outcome file

It is one object with `version`, which is the number 1, `kind` and the fields below.
A field that its kind does not have is `null`.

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
`tenter run` has it become [the end of the tent](#the-end-of-a-tent).

## What Go asks for

Go asks Rust for what has moved there, with one word for each thing:

| Command | What it answers |
| --- | --- |
| `tenter-tent path-of-the-camp <lock>` | The looked-up path that the policy settles for the camp, and the packs it uses. `tenter up` asks first of all |
| `tenter-tent bring-packs-up-to-date <lock>` | What it did with [the packs](packs.md#packs-shipped-with-tenter). `tenter up` always asks for this, and `tenter run` when a pack is missing or its copying was cut off |
| `tenter-tent finished-list <lock>` | [The finished list](#the-finished-list-in-its-file) of a tent, or why the policy gives none. `tenter run` and `tenter up` ask for it, and `tenter show` has it made in its own process |

- **Go can ask before it knows that no agent can replace the program,**
  since the finished list is what shows that. [What this accepts](#which-side-does-what) stands above.
- **Rust alone reads the policy, and every policy it refuses stops `tenter up`,** with file and line,
  also one that gives no finished list.
  `tenter up` compares the policy that the finished list was made from with the one the path was settled from,
  and stops when it was changed in between.
- **The question is one JSON object on input, and the answer one on output**, under [the rules of the list](#the-list)
  for bytes and for what is unknown or missing.
  They have no version, so a `tenter-tent` that does not fit is told by a wrong form,
  or by an error that starts with `usage: `, which it gives for a word that it does not know.
  Go then says to install all of tenter's files from the same version.
  It says the same when `tenter-tent` exits with any other error, and keeps the reason,
  since it cannot tell whether the version is the cause.
  It does not say so when the program could not be started or was ended by a signal.
- **`<lock>` is the number of an open file**: the lock on `.tenter`, which Go holds and hands over.
  Rust holds the same lock by it and takes none of its own,
  so no other `tenter` changes the policy or the packs between the question and the start.
- **The process has the folder and the variables of the `tenter` that starts it.**
- **It ends with the `tenter` that asks.** The kernel kills it when that process ends, or the thread that started it.
  `Ctrl-C`, `Ctrl-Z` and `fg` reach both.
  When `INT`, `TERM` or `HUP` has ended Rust first, `tenter up` ends by the same signal, and names no fault.
  At `QUIT` it ends as it does at any other time, with the stacks of its goroutines and the exit code 2.
  `tenter run`, which asks for the packs and the list before the tent,
  says at each of these four signals that a signal came first, and ends with 125.
- **It ends with 0 when it has answered, also with a refusal.** Otherwise it ends with 125 and writes why, as for a list.
- **No word but the one for the first program does anything in a tent.** Rust knows a tent by `/etc/tenter`.

The question about the path has one field, `tenter_folder`, the looked-up path of `_tenter`.
Exactly one of the two fields of the answer is there, and the other is `null`:

| Field | What it holds |
| --- | --- |
| `settled` | `path`, the `position` of the policy's `path` line, the names of the `packs` in use, the default pack first and each once, and the content of the `policy` that was read |
| `refusal` | `text`, and the `position` of the line to blame, or `null` when it is the whole file |

A `position` has `file` and `line`.
A `text` holds the bytes themselves, which Go makes safe before it prints them.

The question about the packs has these fields:

| Field | What it holds |
| --- | --- |
| `tenter_folder` | The looked-up path of `_tenter` |
| `packs` | The names of packs, each once. Rust passes over those that are not shipped |
| `only_missing` | Whether a copy that is there stays as it is, as in `tenter run` |

Rust first finishes a move that was cut off. Its answer has these fields:

| Field | What it holds |
| --- | --- |
| `copied` | For each pack that was copied, its `name` and the full path of the copy, `file` |
| `replaced` | The names of the packs whose copies were replaced |
| `kept` | For each pack whose copy was kept, its `name`, the full path of the copy, `file`, and that of the pack as this tenter ships it, `shipped` |
| `error` | Why it could not do all of it, or `null`. What it did before that stands in the other fields |

A pack that was up to date is in none of `copied`, `replaced` and `kept`.

The shipped packs lie in `rust/src/packs/shipped`, and the checksum of every version in `rust/src/packs/checksums.txt`.
The program in Rust takes these files in when it is built.

The question for the finished list has these fields:

| Field | What it holds |
| --- | --- |
| `tenter_folder`, `project_folder`, `start_folder` | The looked-up paths of `_tenter`, of the folder that relative lines start in, and of the folder the tent is started in |
| `runtime_folder` | The folder `tenter` in the user's folder under `/run/user` |
| `user` | The name of the user |
| `only_write` | The folders given with `--write`, as full paths that may hold `.` and `..`, or `null` |
| `own_programs` | The programs that tenter starts or is, as far as they were found |
| `false_key` | What stands for every key, or `null` when no tent is made |
| `with_uncopied` | Whether a shipped pack without a copy is read from the program itself |

Exactly one of the three fields of the answer is there, and the others are `null`:

| Field | What it holds |
| --- | --- |
| `refusal` | Why the policy or a pack cannot be read: `text`, and the `position` of the line to blame or `null` |
| `unready` | The packs must be copied first: `is_cut_off` when a copying was cut off, and else the names of the packs without a copy in `missing` |
| `read` | What was read: `packs` with the `name` and `state` of each, `files` with the `path` in `_tenter` and the `content` of each, `logins`, and exactly one of `list` and `refused` |

- A `state` is `as-shipped`, `not-copied` or `changed`.
- `refused` has `text` and `position` like a `refusal`, for a line that was read and gives no list.
- The home folder, `PATH` and the variables that the lines name are those of the process.
- The search for the locked and closed names goes through what the lines open,
  but not through [a cache](packs.md#caches) that the policy itself does not open.
  It puts a path together only for a folder and for a name that may get a rule.
- A folder that it cannot read stops the list, and the refusal names the folder.
  It passes over a folder that is gone, and one that a folder of another user's closes.
  A folder of yours that can be listed and not searched stops the list too, at the first folder in it,
  since you can give back the right, and so can an agent where the folder around it is open for writing.
- A refusal about a path in such a folder names the path and the folder, and gives the `chmod u+x` that opens it.
  A folder whose name is printed escaped gets no command, since the command would name another path.
  To close the folder under `exclude` is not enough,
  since the files in a closed folder are searched for second names.

### The end of a tent

`tenter-tent end-of-the-tent <folder of the tent> <lock> <exit code>` is what [a `tenter run` becomes](#how-tenter-uses-it)
when its tent is gone.
`<lock>` is the number of the open file with the lock on the tent's record.
It ends with the exit code that it was given.

- **It tells what the user must know**: that output was lost, or why no program was started and what to do about that,
  and else the [protected names](paths.md#names-tenter-protects) that were made in the tent.
  It reads this from [the outcome file](#the-outcome-file) and [the finished list](#the-finished-list-in-its-file).
- **It removes the record**, also when it cannot read one of the two files.
  It then says that it could not look for new protected names.
- **It changes nothing unless the open file is the tent's own lock file and holds the lock.**
- The search goes through what the list opens for writing, but not through [its caches](packs.md#caches).
  It looks for no more in a protected name that was not there when the list was made.
  It puts a path together only for a folder and for a name that tenter protects.
- It names a folder that it cannot search to the end, as when an agent took the right away.
  It passes over a folder of another user's that is closed to you, since no program in the tent could open it either.
- **A signal that would end a program cuts the search off**, and `Ctrl-Z` and `fg` stop and continue it.
  No signal keeps the record from being removed.

**A tent that `v1.1.0` or an older version made** starts `tenter` with the same word and arguments,
and that `tenter` becomes `tenter-tent` with them.
Its finished list has a form that is no longer read, so no protected names are looked for.
When there is no `tenter-tent`, the next tent removes the record.

### The renewal of a login

`tenter-tent renew-a-login <camp's folder> <login file> <name>...` is no question like those above, since it can take minutes.
The names lead to the end of the key in the file, one for each level.
[network.md](network.md#renewing-a-login) says what the command gets, and which programs may do it.

- **The camp daemon says when a file is renewed**, and Rust looks again once it has the lock on the file.
  Rust chooses the tent whose login counts, checks the program, runs the command and waits for all that it started.
- **The daemon starts it from the file that the daemon itself runs from**,
  so an update of tenter puts no other version in its place.
- **It lives on when the daemon ends.** It has a session of its own, starts in `/`, and gets an empty environment.
  It holds the lock on the login file and none of the daemon's.
  When nobody is left to read its answer, it ends all the same.
- **The answer is one JSON object on output**, under the rules for the answers above.
  Its one field, `fault`, is the text that says what went wrong, or `null` when nothing did.
  The login can be renewed all the same, as when the folder of the command could not be removed.
  The text holds no part of a login.
- **It ends with 0 when it has answered.** Otherwise the daemon writes down how it ended.
- **It reads the records of all camps and their live tents.**
  Of the forms of a tent's record it takes only form 4, and it reads no file that Go's `encoding/gob` wrote.
  A tent with another form is one that does not say where its agent can write.
- **It signals a process only when its start time is the one it was found with**,
  since another process can have got the number.

### The commands that Go hands on

`tenter` becomes `tenter-tent command-line <arguments>` by exec, with all that stood after `tenter` as it was written.
Nothing else passes between the two, and the exit code and both outputs are those of the Rust program.

- **Go does a command line itself when it names `up` or `run`**, also when it asks for the help of one.
  Every other goes to Rust, such as `tenter --help` and one with an unknown command.
- **The one table of commands** is `rust/src/cli/commands.rs`.
  It has every command, also those that Go does, with its options and a line of help for each.
  The help and the completion scripts are made from it.
  Rust refuses a command line whose command Go does.
- **A completion script is fixed text.** It offers commands, options, and folders and files, and starts no program of tenter's.
- **Rust checks for itself that it does not run as root or in a tent.**
  Only the help and the completion scripts are printed there.
- **`tenter down` stops the tents and the daemon of every version** that writes the records of a camp and of a daemon
  in [the forms below](#the-finished-list-in-its-file), and `version`, `process_id`, `first_process`
  and `first_process_start` in that of a tent.
  It knows each process by its number and start time, or by the lock that the process holds, before it sends a signal.
  Before it removes the camp's folder, it [clears up after git](git.md#a-command-that-is-stopped).

### What YAML may hold

Only Rust reads a policy and a pack, in `rust/src/policy`.
Readers of YAML differ in what they take for the end of a line, and a line that one of them sees could be lost in another.
Rust therefore refuses these, with the file and the line, before it looks at anything else:

- the signs U+0085, U+2028 and U+2029, which end a line in some readers;
- a byte order mark, U+FEFF, anywhere but at the start of the file;
- a control character, but for the tab and the ends of lines;
- a file that is not UTF-8, such as one in UTF-16.

The reader takes these forms, although the library for YAML refuses them:

- A list or map in brackets and a text in quotes may go on at any indentation,
  and a comment may follow a bracket, a comma or a quote directly.
  The reader adds spaces to a copy of the file until the library takes it, which changes no meaning and no line.
  It reads at most 32 MiB again for one file.
- A lone `!` tag says nothing about what follows it.

An empty value in braces, as in `{via:` with `}` on the next line, is refused on the line of its colon.

## The finished list in its file

Each tent's folder in the camp has a file `list`, with [the finished list](plan.md#how-a-tent-is-made) that the policy gave.
The camp daemon, the renewing of logins, [the end of the tent](#the-end-of-a-tent) and `tenter up` read it.
`internal/place` writes and reads it.
For the tent that `tenter up` tries,
Go writes a finished list that holds only what the tent is made from, and nothing in the other fields.
`rust/src/finished` reads the finished list too, as a part of [the list that a tent is made from](#the-list)
and as the file itself.
It refuses any other version, and a field that is unknown, missing or there twice,
and also a text with a zero byte.
Of its paths, it refuses one that is not full, but for those that it holds as texts, such as `home` and `project_folder`.
It takes the fields in any order, and where Go writes `null`, it also takes an empty list, or an empty text that is no path.

It is JSON under the rules of [the list that a tent is made from](#the-list): bytes in base64, and every field written each time.
Go refuses a field that is unknown, missing, there twice or out of its order, and any version but this one.
The kinds are [the same words](#places).

| Field | What it is |
| --- | --- |
| `version` | The number 8 |
| `places` | `path`, `kind`, `decider`, `target` and `content` of each place. A `put-in` has a content, which may be empty |
| `skipped` | `position`, `in_policy`, `key`, `text` and `reason` of each line that opens and closes nothing |
| `folders_to_make` | `path` and `decider` of each folder that is made before the tent |
| `repositories` | `folder`, `git_folder`, `common_folder` and `narrowed_by_write` of each git repository. `folder` is `null` when no files are checked out |
| `warnings`, `notes` | What the user is told at the start |
| `environment` | `name` and `value` of each variable but `PATH` |
| `search_path` | The folders of `PATH` in the tent |
| `programs` | `name` and `path` of each listed program that the tent holds |
| `start_folder`, `project_folder` | Where the program starts, and what the camp covers |
| `protected_names`, `policy_folders` | What the search for new protected names goes by |
| `caches`, `opened_in_caches` | The folders under [`cache`](packs.md#caches) that are not searched, and what another line opens for writing in them without a place of its own, which is searched |
| `network` | `host`, `port` and `decider` of each open address |
| `every_address` | Whether every address on the internet is open |
| `entries` | The addresses with rules: `host`, `port`, `decider`, `variable`, `local_port`, `trust`, `allow` and `login` |
| `logins` | [The entries with a login](network.md#settling-a-login) as they are written: `file`, `address`, `rules` and `environment` |
| `false_key` | What the tent has in place of every real key, or `null` |
| `home`, `outside_path` | The home folder and the value of `PATH` outside |
| `widest` | `places` as they would be without `--write` |

- A `decider` or a `position` is the `file` and the `line` of a policy or a pack, and `null` for a rule of tenter's own.
  The line is 0 when only the file is known.
- In an entry, `variable` and `local_port` are `null` with `trust`, and `trust` is `null` without.
  `allow` holds the `method` and `path` of each request.
- A `login` is `null`, or has `file`, `key`, `header`, `adds`, `expires`, `renew` and `renew_environment`.
  `expires` and `renew` are `null` when the policy does not have them.

**The settled logins** of a camp are JSON under the same rules, in the file `logins` in the camp's folder.
They have `version`, which is the number 2, and `logins`, as in the finished list.
Go writes and reads them, and `rust/src/finished` reads them for the renewal of a login.
A camp with nothing settled has no such file, or an empty one.

`v1.1.0` and older versions wrote both with Go's `encoding/gob`, which nothing reads any longer.
Such settled logins count as none, so `tenter up` asks about each login again.
A tent's record has form 4 when its list is JSON.
Form 3 counts as that of another version in both languages, so its tent [gets no network](camp.md#the-camp-daemon).

**The record of a tent** is the file `tent.json` in the tent's folder.
Go writes it, and Rust reads it for [the camp daemon](#the-camp-daemon), [the renewal of a login](#the-renewal-of-a-login),
`tenter list` and `tenter down`.
It is one object in JSON, with bytes in base64, and a reader passes over a field that it does not know.

| Field | What it is |
| --- | --- |
| `version` | The number 4 |
| `process_id` | The process that makes the tent, and ends with it |
| `first_process`, `first_process_start` | The number and start time of the tent's first process, both 0 until the tent is made. [The first process file](#what-else-passes-between-the-two) counts before them |
| `program`, `start_folder` | The program, and the folder that it starts in, as bytes |
| `started` | When the tent was asked for, in seconds since 1970, and 0 when that is unknown |
| `bwrap`, `git`, `maker` | The paths of `bwrap`, of the real git and of the program that makes the tent, as bytes |

**The record of a camp** is the file `camp.json` in the camp's folder, under the same rules.
`tenter up` writes it as `started`, and `tenter down` as `stopping`:

| Field | What it is |
| --- | --- |
| `version` | The number 1 |
| `tenter_folder`, `path` | The looked-up paths of `_tenter` and of what the camp covers, as bytes |
| `state` | `started` or `stopping` |
| `started` | When the camp was made, in seconds since 1970, and 0 when that is unknown |

**The record of a camp daemon** is the file `program.json` in the camp's folder.
The daemon writes it, and `tenter up`, in Go, and `tenter down`, in Rust, read it to end the daemon.
It has `version`, which is the number 1, and `process_id` and `process_start`, the number and start time of the process.
The daemon holds the lock on `program.lock` beside it.

## The network log in its files

The proxy, in Go, writes [the log](network.md#the-log), and `tenter log`, in Rust, reads it.
Each day has a file in `.tenter`, `network-<day>.log`, with the day in UTC as in `network-2026-12-25.log`.
Each line is one JSON object. It has ordinary texts, since the proxy writes only visible ASCII and spaces in them.
A field without a value is left out.

| Field | What it is |
| --- | --- |
| `time` | When it was, in RFC 3339 and in UTC |
| `folder` | Where the program of the tent was started, seen from the folder that the camp covers, or as a full path when it lies outside |
| `address` | The address that was asked for, with its port when that is not 443 |
| `method`, `path` | Those of the request, for an address with rules |
| `outcome` | What happened to the request. It is a refusal when it begins with `refused`, which `IsRefused` in Go and `is_refused` in Rust both go by |
| `count` | How many more requests like this one came in the same minute |
| `counts` | How many requests have no line of their own, by outcome. Such a line has only this and `time` |
| `full` | `true` in the line that says that the rest of the day is only counted |

## How `tenter` uses it

Two fields of `cli.Settings` name the program:
one for the making of tents and the questions,
and one for the camp daemon, the end of a tent and the commands that are handed on.
`cmd/tenter` sets both to the file `tenter-tent` beside its own.
No command, option, variable or file changes it.

- **`tenter run` becomes this program.**
  It asks for the finished list, writes [the list with it and the facts](#the-list) in the tent's own folder in the camp,
  and becomes `tenter-tent make <list>` by exec.
  So one process waits outside, with the process id, the terminal and the parent that it had.
  The lock on the tent's record stays open through this, so the camp still sees the tent as live.
- **At the end it becomes `tenter-tent end-of-the-tent`**, which [does what is left](#the-end-of-a-tent),
  still as the same process and with the lock open.
- **`tenter up` starts it as a child** to [bring the packs up to date and check the camp's path](#what-go-asks-for),
  and then to try whether the machine can make tents, with a list without a program.
  The files of the try lie in a folder of its own beside the camps, with a lock.
  The next `tenter up` removes such a folder when nobody holds the lock.
- **The tent's record** holds the full path of the program that made the tent.
  That path is checked like those of `bwrap` and git: no line of the policy may let an agent write there.

This follows from the change of program:

- A signal that comes in the moment of either exec ends the process.
  Before the tent there is then no message, and after it no exit code of the program, no advice and no new protected names.
  The next tent removes the record.
- A signal that comes right before an exec can be lost instead, and before the tent the program then starts all the same.
- A tent runs the `tenter-tent` that is installed when it ends.
- A `tenter run` whose list this program refuses leaves its record until the next tent,
  since what to become at the end stands in that list.

**A tent that `v1.0.0` made lives on after an update**, with its network and its git door, until its program ends.
Its record names no program that made it.
A `tenter down` of `v1.0.0` ends a tent of this program, but does not wait for its last process.

## The git rooms

The git guard makes [its rooms](git.md#the-git-door) with this program.
It starts the path that the camp daemon was started by, whatever file made the asking tent.
So the two fit together, and a tent goes on when the file that made it is gone.

- **The guard refuses the command when an agent could replace that program**, by what the list of the asking tent opens for writing.
  It also refuses when the list is of a form that does not say so.
- **Each room is a child of the camp daemon**: `tenter-tent make <list>`, with nothing to become at the end.
  The kernel kills it when the daemon ends.
  - The room for a command that writes is a `room-for-the-command`, with git as its program.
  - The other is a `room-for-questions`, and each question is an order.
  - In both, the user is called `tenter`.
- **Each room has a folder of its own**, in `rooms` in the camp's folder.
  It holds the list, the outcome file, the first process file and a lock, which the child holds for as long as it lives.
  The guard removes the folder when the room is over.
- **[The note](git.md#a-command-that-is-stopped) of a command** names this folder.
  One that `v1.0.0` left names the first process instead, and is still cleared up after.
- **To stop git, the guard sends `TERM` to the child**, which passes it on to git. After two seconds it kills the child.
- **Before it clears up after a kill, it waits until the child has let go of the lock**, and then kills the first process and waits for its end.
  A child that is still there could start git after the locks of git were removed.
- **The first process file tells whether git can have started.**
  Without it, git never did, and the guard tells the agent why.
  With it but no outcome file, the child was killed, and git counts as killed with it.
  When neither file is there and the daemon's own file was replaced meanwhile,
  the guard says only that someone must run `tenter up`:
  the new program can ask for more than that, such as installing both files again,
  which is not needed when both are from one release.

## The camp daemon

`tenter-tent camp-daemon <folder of the camp> <.tenter>` is [the daemon of one camp](camp.md#the-camp-daemon).
`tenter up` starts it, with two pipes, and what passes there is one JSON object in each:

| Number | From | Fields |
| --- | --- | --- |
| 4 | `tenter up` | `environment`: each variable as `NAME=value`, in base64 |
| 3 | Daemon | `serves`, and `reason`: why it does not serve, which is empty when it does |

Before it answers, it takes its lock, writes [its record](#the-finished-list-in-its-file) and starts the proxy.
While the proxy gets ready, it clears up after the git commands that a killed daemon left, for at most 15 seconds.
What could not be cleared up is written in the file of faults, and does not keep it from starting.
It then has all live tents served at once, but for those of another version.

**A `tenter run` asks it to serve a new tent** over `socket` in the camp's folder, on a connection for each request.
The request is one line with `version`, which is 5, and `tent`, the name of the tent's folder.
The answer has the fields `serves` and `reason` too.
A request of another version is refused, and the reason says to run `tenter up`.
A daemon that is ending gives no answer, and `tenter run` then asks the next one.

**The git guard is a part of it.**
For each tent whose list has the program `git`, the guard listens on `door` in the socket folder,
in the place of an earlier socket.
Its limits and its texts to the agent are those of [the git door](git.md#the-git-door).
Each request has a thread of its own, which starts the rooms and lives until they are over.
A panic there cuts off that command alone, and a panic in any other thread ends the daemon.
The file of faults then names the place of the panic in the code, and never a value.

**It ends** when `TERM` asks it to, when the camp's folder is gone, and when the proxy fails.
It then takes no more requests, stops the commands of git and closes its socket to the proxy, all at once.
Its exit code is 1 when it ended by itself, and else 0.

Whoever starts `camp-daemon` can have commits made in the name of a list that they write.
It works only outside a tent, where they could make those commits themselves.

## The proxy as a helper

`tenter-proxy <folder of the camp> <.tenter>` carries the network traffic of the tents of one camp,
until the camp daemon ends it.
It is a program in Go, in `cmd/tenter-proxy` and `internal/proxy`.
The daemon starts the file `tenter-proxy` beside the path that the daemon itself was started by.
The proxy gets a socket to the daemon as number 3 and the daemon's lock as number 4.
It turns off core dumps, and ends when its parent is not the process that made the socket pair.
Before it answers that it is ready, it opens the camp's private key, or makes it,
and writes [the certificate](network.md#a-program-that-takes-only-https) in a file of its own.
A start that fails before the answer writes why to its errors and ends with 125.

The messages are one JSON object on each line, under the rules of [the list](#the-list):
bytes in base64, every field written, and anything unknown or missing refused.
The daemon also refuses a field that is there twice, which the proxy, in Go, does not see.

| From | Message | Fields |
| --- | --- | --- |
| Daemon | the first | `version`, which is 1, and `environment`, which is always empty: the proxy is not to know the variables |
| Proxy | its answer | `version`, and `refusal`: why it is not ready, or `null` |
| Daemon | `serve` | `tent`, `socket_folder` and `network` |
| Proxy | `serves` | `tent`, and `refusal`: why it does not listen, or `null` |
| Daemon | `forget` | `tent` |
| Proxy | `report` | `text`, for the file of faults |
| Proxy | `wait` | `number`, `tent` and `entry`: the place of an entry in the list of that tent, from 0 |
| Daemon | `waited` | `number` of the `wait` that it answers, and `result`: `renewed`, `still-renewing` or `not-renewed` |

All but the first of each side have the field `message` with that word.
The proxy refuses another version in its answer, and ends with a report at a message that it cannot read.

- **`network` is the part of the finished list that the proxy needs**, in the form of that list:
  `network`, `every_address`, `entries`, `false_key`, and `start_folder` and `project_folder` for the log.
  `renew_environment` is always empty in it.
  The proxy is told no other path that the policy opens, and never reads the policy.
- **A `wait` asks the daemon to say when an expired key is renewed.**
  The proxy names an entry of a list that the daemon gave it, and never a file or a command.
  An entry that the tent does not have, or that has no login that is renewed, ends the proxy as a fault.
- For each `serve`, the proxy listens on [its sockets](#what-go-and-rust-both-know) in the socket folder,
  in the place of earlier ones.
- After `forget`, the tent's connections are cut off. Once the daemon closes its socket, this holds for all tents.
  The process ends when the log is written.

The proxy alone reads the real keys and the camp's private key.
The daemon reads of a login file only when its key ends.

## The git shim

`tenter-tent` also lies over the file in `git`, and is [the git shim](git.md#what-happens-to-a-command) there.
It is so when the name it is started by, or the file it runs from, is called `git` or begins with `git-`,
and the real git lies at `/run/tenter/git`.

- It sends the git guard a request of options that it has read itself.
  The guard refuses an option that is not on its own list, since an agent can send a request without the shim.
- `INT`, `QUIT`, `TERM` and `HUP` stay ignored for git when the shim was started to ignore them.
- A path in quotes in a `--pathspec-from-file` file is read by git's own rules.
- When nobody reads the output or the errors of the shim any longer,
  the shim goes on, and ends with the exit code that it would have had.

## Libraries and `unsafe`

The owner of the repository has said yes to these, and [`PATTERN.md`](../../PATTERN.md) asks for the same for any other:

| Library | Why |
| --- | --- |
| `saphyr-parser` | Read YAML with the line of each part, and with the anchors and tags that a policy may not have |
| `serde`, `serde_json` | Read the list, and refuse what is unknown or comes twice |
| `base64` | Bytes in the list |
| `jiff` | Read the date that a key ends at and the times in the network log, and print times in the time zone of the user |
| `rustix` | Kernel calls without `unsafe` |
| `landlock` | The rules for sockets, and those that close the program of an order off from other processes |
| `signal-hook` | Catch signals without `unsafe` |
| `seccompiler` | The form of a step in a filter, and to set the filter for each order in a tent that already runs |

`jiff` brings `jiff-core` along.
`log`, `jiff-static`, `portable-atomic` and `portable-atomic-util` stand in `Cargo.lock` because of it too,
but no build for Linux on `amd64` compiles them.

The compiler refuses `unsafe` in the whole program, but for one file, `rust/src/kernel.rs`.
It is allowed there to run calls between fork and exec, to take over an open file by its number,
and to set what a signal does or block one in a thread.
Each block has its reason beside it.

## The pieces

The crate is a library and a main file.
`rust/src/main.rs` only hands the library's function `run` what differs between a release and a test,
beside the arguments of the process: how long the command that renews a login may take,
how long the git guard waits for a command and for your settings, what makes its rooms,
what the camp daemon starts as the proxy and how long it waits for that,
the user, the folder of the camps and the mark of a tent that the commands go by,
and how long `tenter down` waits for what it stops.
The library also shows some modules to the tests:
`policy`, since no answer says line by line what a policy or a pack holds, `packs`, for packs with earlier versions,
`decide`, for the search for new protected names, `repositories`, since it answers no question of its own, `sha256`,
`filter`, since a filter is judged call by call,
`finished`, for the look-ups in it, which the guard uses, and for the form of the settled logins,
`login`, for how a login file is read and for when it is renewed, `camp`, for the signals to a process with a used number, for the stopping of a camp and for who may remove a tent's record,
`guard`, for the rules of the git guard and the clearing up after it,
`cli`, for the table of commands, and `log`, for how a line of the network log is read.

These pieces answer questions:

| Piece | What it does |
| --- | --- |
| `asked.rs` | Reads a question and writes its answer |
| `camp_path.rs` | Settles the camp's path |
| `policy` | Holds the rules of a policy and a pack |
| `packs` | Copies and replaces the shipped packs |
| `repositories` | Knows a repository, a worktree and a submodule by the files that git keeps for them |
| `sha256.rs` | Works out the checksums. It guards no secret, so it is no library |
| `finished` | Holds the finished list and the look-ups in it, and reads the settled logins |
| `decide` | Makes the finished list from the policy and its packs, finds the protected names that were made in a tent, and why a program was not found. It also checks the program and the `PATH` of a `renew` |
| `guard` | Says which requests the git guard takes and in which checkout, and finds each `.git` that a tent can see. It clears up after a camp daemon that was killed: reads the notes of its commands, ends their processes and removes their locks |

These are the camp daemon, and renew a login:

| Piece | What it does |
| --- | --- |
| `daemon` | Decides which tents are served, takes the requests at the camp's socket, has logins renewed, and says when the daemon ends |
| `guard` | Also [serves the git guard to the tents](#the-camp-daemon) |
| `helper` | Starts the proxy, exchanges the messages with it, and ends it |
| `faults` | Writes the file of faults in `.tenter`, and catches panics |
| `listening.rs` | Listens on a socket in the place of an earlier one, for the daemon and the guard |
| `login` | Says when a login file is renewed, without a clock of its own. In a process of its own it reads the file, chooses the tent whose login counts, runs its command and says how it went |
| `camp` | Reads the records of the camps and their live tents, takes their locks, that of the daemon and that of a login file, and knows a process by its number and start time. The commands use it too: it finds the camp that covers a folder, lists the camps with their state, and stops a camp with its tents and its daemon. At the end of a tent it takes over the tent's record and removes it |

These do the commands that are handed on:

| Piece | What it does |
| --- | --- |
| `cli` | Holds the table of commands, reads the command line, prints the help and the completion scripts, and does `init`, `show`, `list`, `camps`, `log` and `down` |
| `log` | Reads the files of the network log |

Three pieces serve more than one other: `list` holds the list that a tent is made from and the small files that follow from it,
`look_up.rs` follows a path link by link, for the finished list and for the home folder,
and `messages.rs` writes what tenter says to the user, for the commands and the end of a tent.

The making of a tent, in `rust/src/tent`, calls these at fixed places:

| Piece | What it is asked for |
| --- | --- |
| `filter.rs` | The system call filter of the tent's kind, and that of each order |
| `places` | The mounts of its kinds, the folders held in place, the covers over sockets, and the check of the mounts before the program starts. `tenter show` finds the sockets with it too |
| `shim` | The mounts of the shim and the real git. It also holds [the shim itself](#the-git-shim) |
| `stay`, `rooms` | What the first program does when it stays beside the program, and when it takes orders |
| `rooms` | The room's own folders that are closed for writing, and the signals to a program that took the first one's place |
| `stay` | The mount of the socket folder, and the signals that come outside while the tent is made and while it lives |
| `terminal` | What the program reads and writes through, the copying between that and the streams outside, and the terminal of the session in the tent |
| `ending` | The two files that a tent is told about in, and the command that this program becomes. It also does [the end of a tent](#the-end-of-a-tent), and is handed the search in `decide` for that |

Two things can surprise:

- A signal that would end a program is acted on only once `bwrap` has been given its arguments.
  A step before that which blocks, such as opening a place on a file system that hangs, can be ended only with `KILL`.
- A program that takes the first one's place, or that of an order, and whose file has no `#!` line, is run by `/bin/sh`,
  since Rust's standard library goes through the C library's `execvp`.

## From Go to Rust

All of tenter but the proxy moves to this one crate, a part at a time.
Tenter works after each part, and a part leaves nothing out that worked before.

| Part | What it moves |
| --- | --- |
| 1 | The policy, the packs, and the making of the finished list |
| 2 | The git guard |
| 3 | The camp daemon and the renewing of logins. The proxy becomes a Go program of its own |
| 4 | The commands. The program in Rust is then `tenter` |

Until part 4 is whole, Go starts `tenter-tent` with one word for each thing that has moved.
Parts 1, 2 and 3 are done.
Of part 4, `init`, `show`, `list`, `camps`, `log`, `down`, the completion, the table of commands and the end of a tent have moved.

### What Go and Rust both know

What stands in both languages is kept small, since each such thing can come to differ.
Whoever moves something compares every file, socket, pipe, argument and rule that both then hold with these two tables.
Within a part more can stand in both.

**For good:**

| What | Why both need it |
| --- | --- |
| [The messages between the camp daemon and the proxy](#the-proxy-as-a-helper), and the part of the finished list in them | They are two programs |
| [A line of the network log, and the name of a day's file](#the-network-log-in-its-files) | The proxy writes the files and removes old ones by their names, and `tenter log` finds and reads them |
| The form of a host name, the default port, and which parts of a path are ambiguous | The policy checks them when it is read, and the proxy for each request |
| How a login file is read: through no link, only an ordinary file of at most 1 MiB that holds a whole JSON object, with up to a second of patience while it is being written | The daemon reads the end of the key in it, and the proxy the key |
| Where a key ends: a number, a date or a JWT, in a login file | The daemon decides when to renew, and the proxy whether a key can be used |
| The names of the proxy's sockets in a tent's folder: `proxy`, and `via-` with a port | The proxy makes them, and `tenter run` leads the tent's ports to them |
| The name and content of the file with the camp's certificate: `certificate.pem` in the camp's folder, with that one certificate as PEM | The proxy writes it, and `tenter run` reads it |
| How a file in `.tenter` is opened: through no link, never waiting, and only an ordinary file | The daemon writes faults there, the proxy writes the log, and `tenter log` reads it |
| How `.tenter` is made when it is missing: with the rights 0700, and a `.gitignore` that holds `*` and gets its name only when it is whole. Of the daemon and the proxy, only the one that made the folder writes it, under a name that `tenter up` does not use for its own | The same |
| The most connections that one tent has at once, 256 | The proxy refuses more, and `tenter up` counts with it when it warns about the limit on open files |

One difference in how a login file is read is left:
Rust refuses a file whose values are nested 128 levels deep or more, which Go reads.

**For a while:**

| What | In both from | Until |
| --- | --- | --- |
| Escaping text | Today | Part 4 |
| The name of the user who runs tenter, by the number in `/etc/passwd` and then by `USER` | Part 4 | Part 4 is whole |
| The paths of what every tent has of its own, such as `/etc/tenter`, `/run/tenter/sockets` and `/run/tenter/certificates.pem` | Today | Part 4 |
| The port in the tent that leads to the proxy, 28128: Rust writes it in the tent's variables, and `tenter run` names it for the relays | Part 1 | Part 4 |
| The names `_tenter`, `.tenter`, `policy.yaml` and `packs`, the folder `tenter` in the user's folder under `/run/user`, and the most that a policy or a pack holds, 1 MiB | Part 1 | Part 4 |
| [The finished list in its file](#the-finished-list-in-its-file), and the look-ups in it | Part 1 | Part 4 |
| What Go asks Rust for, and the answers | Part 1 | Part 4 |
| Looking up a path link by link, and finding a program in a `PATH` | Part 1 | Part 4 |
| The lock on `.tenter` | Part 1 | Part 4 |
| What the tent maker is handed, and how it tells how it went, which `tenter up` reads for the tent that it tries | Today | Part 4 |
| What a user can do about a `bwrap` that makes no tents, by what it said | Part 4 | Part 4 is whole |
| The word for [the end of a tent](#the-end-of-a-tent) and its arguments | Part 4 | Part 4 is whole |
| Which signals end a `tenter run` that has no program: Go acts on them before the tent, and Rust after that | Part 4 | Part 4 is whole |
| Reading your git name and settings: Go takes the repository from the finished list | Part 2 | Part 4 |
| The check that no agent can replace the program of `renew` | Part 1 | Part 4 |
| The records and locks of camps and tents, which camp covers a folder, the state of a camp, and which tents are live | Part 3 | Part 4 |
| How a camp daemon is stopped: `TERM` and then `KILL` to the process in its record, until its lock is free too. `tenter up` does it for a new daemon, and `tenter down` for good | Part 4 | Part 4 is whole |
| How a user is asked: only when input and errors are a terminal, with `y` or `yes` as the only yes | Part 4 | Part 4 is whole |
| The names, options and lines of help of `up` and `run` | Part 4 | Part 4 is whole |
| Which command a command line names, that tenter runs neither as root nor in a tent, and the texts that say so | Part 4 | Part 4 is whole |
| How the camp daemon is started: its arguments, its variables and its answer | Part 3 | Part 4 |
| The request of `tenter run` to the camp daemon, and its answer | Part 3 | Part 4 |
| The settled logins | Part 3 | Part 4 |

Go and Rust now both read your git name and settings, as the row for that says.

Outside `.tenter`, both also open paths without following links, by the same kernel call, which leaves nothing to agree on.
The camp daemon and the proxy each turn off their own core dumps and raise their own limit on open files,
and neither depends on how the other does it.

### Examples that both sides read

The folder `examples` holds one example of each form in the first table,
and of each one in the second that is a file or a message of its own.
Tests on both sides read them, so that neither side changes a form alone.
It has these so far.
Both sides read them, but for `v1.1.0`:
of that, Rust still writes and reads the outcome file in the same form,
and reads the tent's record for `tenter list` and `tenter down` but not to serve the tent or to choose the one whose login counts.
Both sides refuse the finished list and the settled logins:

| Example | What it is |
| --- | --- |
| `path-of-the-camp.json` | [The question](#what-go-asks-for) about the camp's path, and an answer of each sort |
| `packs-of-the-camp.json` | The question that brings the packs up to date, and an answer of each sort |
| `unknown-word.json` | A word that Rust does not know, and the start of the error it gives |
| `rules-of-a-request.json` | The default port, host names that are accepted and refused, and paths that are clear and ambiguous |
| `list-of-the-camp.json` | A policy, the question for its finished list, and an answer of each sort |
| `finished-list.json`, `settled-logins.json` | The two forms as they are written now, with names that are not UTF-8. The space between the parts is for the reader |
| `login-files.json` | What can lie at the path of a login file, also while it is being read, and what the reading finds |
| `ends-of-keys.json` | A login file with ends of keys in every form, and with values that look like one. Each end is in seconds since 1970 |
| `start-of-the-daemon.json` | The arguments and variables that start [the camp daemon](#the-camp-daemon), and an answer of each sort |
| `request-to-serve-a-tent.json` | The request of a `tenter run` to the camp daemon, and an answer of each sort |
| `messages-of-the-helpers.json` | The arguments that start [the proxy](#the-proxy-as-a-helper), and each message between it and the daemon |
| `files-in-the-records.json` | What can lie at the path of `.tenter` and of a file in it, whether the file is opened, and how a missing `.tenter` is made |
| `record-of-a-tent.json`, `record-of-a-camp.json` | The records of a tent and of a camp, as Go writes them. Rust writes the second in the same form |
| `record-of-a-daemon.json` | The record of a camp daemon, as Rust writes it |
| `network-log.json` | Names of files that hold a day of [the network log](#the-network-log-in-its-files) and names that do not, and a line of each sort |
| `commands.json` | The commands that Go does, each with its options, and the line of help of each |
| `v1.1.0` | A tent's record, its outcome file, its finished list and the settled logins, as `v1.1.0` wrote them. The last two are in base64, and say the same as those in JSON |

What passes between Go and `tenter-tent` today has its examples in `internal/handover/testdata`.

## Tests

**A test that starts `tenter-tent` itself with a list or a question is written in Rust**, in `rust/tests`.
It follows [the rules for all tests](tests.md): each attack is run in the tent and again where the lock is missing.
These tests run the program that Cargo builds for them, and make real tents with `bwrap`.

- `rust/tests/lists` writes lists by hand. `rust/tests/tents` makes throwaway folders, and tents of them.
  `rust/tests/questions` asks what Go asks, with the examples.
  `rust/tests/daemons` starts camp daemons, and a shell script there lets the test itself be their proxy.
- Each `tenter-tent` that could outlive the test run is started by `setpriv --pdeathsig`,
  so the kernel ends it, and its tent, when the test run is killed.
- The files in `internal/handover/testdata` tie the two sides together: the list of a tent, as Go writes it.
  Both sides read it, and a test in Go fails when Go writes anything else.
- The two system call filters lie there too, byte for byte, and a test in Rust compares what each kind gets with them.

**The tests of `tenter` stay in Go.**
`internal/tenttest` builds the release program with Cargo for them, and they fail without it.

The program has no setting, feature or variable for tests, since the one that is used would then be the untested one.
Where a test in Go needs a shorter time, or plays the renewal of a login, it uses a second small program, `rust/tester`, which is in no release.
That one hands the same library other times, which it reads in the folder of the test's project.
For the git guard, it reads the milliseconds in `git-wait`, or takes ten minutes, gives one minute for your settings,
and takes the program that makes the rooms from the path in `tent-maker`.
It has the camp daemon start the program in `proxy` as its proxy, which is [the test program](tests.md#the-proxy-in-a-test),
and wait for its answers for the milliseconds in `answer-wait`.
For the renewal of a login, it runs the shell script in `renewal-script`, when there is one,
in place of the process that renews.
It also hands the library the user and the folder of the camps of that project,
which stand before the word in its arguments.
The camp daemon, the renewal of a login, the end of a tent and the commands that are handed on are started from it,
and all else from the released program.

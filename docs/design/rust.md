# The program in Rust

Part of [the design](README.md).

`tenter` is one program in Rust, in `rust/`. It does all but the network traffic of the tents:
[`tenter-proxy`](#the-proxy-as-a-helper), a program in Go, carries that.
A user starts it with [a command](#the-commands). It also starts itself, with a word that is no command:

| Started as | What it does |
| --- | --- |
| `tenter make <list>` | Makes a tent or a git room from [a list](#the-list), sets its locks, and runs what lives in it |
| `tenter start-in-the-group …` | [The step before `bwrap`](#the-group-of-a-tent-with-a-limit) in a tent with a limit on its memory |
| `tenter end-of-the-tent …` | [What is left when a tent is gone](#the-end-of-a-tent) |
| `tenter camp-daemon …` | [The camp daemon](#the-camp-daemon), with the git doorman in it |
| `tenter door-process …` | [The door process](#the-door-process), which runs commands outside for the tents of a camp |
| `tenter renew-a-login …` | [The renewal of a login](#the-renewal-of-a-login) |
| `tenter first-program-in-the-tent …` | The first program in each tent, at `/run/tenter/tenter` |
| `git` | [The git shim](#the-git-shim) in a tent |
| A name under `outside` | The same as `tenter outside` with that name, in a tent |

- **In a tent, only the last three, `tenter ask` and `tenter outside` do anything.**
  The help, the version and the completion scripts are printed there, and every other word is refused.
  `tenter` knows a tent by `/etc/tenter`, which a git room has too.
  Where it is missing, `first-program-in-the-tent` is refused.
- **The words of its own run before the table of commands is read**, and `tenter --help` does not list them.
  They are for tenter itself, so their arguments can change in any version, but for those of the end of a tent,
  which a tent that lives through an update still uses.

In `v1.0.0`, tenter was one program in Go.
[The first measurement](../research/rust-tent-memory.md) shows how much less memory the program in Rust holds
than that `tenter run` while a tent lives.

## Two builds

| Command | What it makes |
| --- | --- |
| `cargo build --release --locked` | `tenter` |
| `CGO_ENABLED=0 go build -o <folder> ./cmd/tenter-proxy` | `tenter-proxy` |

Neither build starts the other, but [the tests in Go](#tests) start the first.
That one leaves out [a program that only the tests use](#tests).
A release holds the two files, from the same commit and side by side in one folder.
`tenter` finds `tenter-proxy` beside its own file, and `tenter up` and `tenter run` say so when it is missing.

`tenter` is static, since it is mounted in tents that hold no shared library.
`.cargo/config.toml` says how.

### The version of a build

`tenter --version` prints the version that `rust/build.rs` found when `tenter` was built:

| Built from | What it prints |
| --- | --- |
| A release tag | `tenter v1.3.0` |
| A commit after it | `tenter v1.3.0-4-g58f9cf7`: the last release, how many commits came after it, and the commit |
| A clone without a release tag | `tenter 58f9cf7`, the commit |
| Any of these, with a change in a file that git tracks | The same with `-dirty` at the end |
| An archive that `git archive` made | What a clone of that commit prints without `-dirty`: the first, the second or the third, which git wrote in `rust/archived-version` |
| Any other folder without git | `tenter of an unknown version, built without git` |

A release tag begins with `v` and a digit. The `version` in `rust/Cargo.toml` is not used.
Cargo looks for the version again only after a change of the commit, of a tag, or of a file that `tenter` is built from.
So after a change elsewhere, such as in a doc, or after its undoing,
`-dirty` can be wrong until the next such change;
a build in a fresh clone is always right.

When the variable `TENTER_GIVEN_COMMIT` holds the full name of a commit during the build, `tenter` takes that for its own,
and prints `tenter of the given commit` with that name.
Git is then not asked, so another commit causes no new build.
[The tests in Go](#tests) build with it. A build for a release must not set it.

`rust/build.rs` also hands `tenter` the full name of the commit.
`tenter-proxy` finds its own in what the Go compiler notes about a build in a clone,
or in `internal/program/archived-commit`, which `git archive` fills in.
[It tells `tenter up`](#the-proxy-as-a-helper), which warns when the two are not the same.
A change that is not committed does not count.
Neither knows its commit when it is built without git, and Go notes none in a linked worktree.
Then nothing is compared.

## Which module does what

The code that decides what a tent holds and the code that builds it lie in modules apart.
The module `decide` reads the policy and its packs and makes [the finished list](#the-finished-list-in-its-file).
The module `tent` builds what [the list that it is handed](#the-list) says:
it never reads a policy, it widens nothing, and what it cannot do as the list says, it refuses.
It adds what each tent has of its own: its small files, the links of the system and the system call filter.
The code that changes the packs or looks for made names lies in modules of its own too.
None of these modules but `tent` starts a program, and `tent` calls none of them.
`tenter run` hands the list from the one to the other in a file, and starts itself anew in between,
so the process that waits while the tent lives has read no policy and holds little memory.

**`decide` checks, as it makes the finished list:**

- every rule of the policy, second names, and links on the way to a place;
- that no agent can write where a program lies that tenter is or starts: `tenter`, `tenter-proxy`, `bwrap` and `git`,
  and `systemd-run` when the policy has the line `memory`;
- that no agent can write in `/sys/fs/cgroup` when the policy has that line.

With [`${worktree}`](paths.md#the-tents-own-worktree) under `write`, each tent has other folders open for writing.
For the programs, the links on the way to a place and those on the way to a git folder,
what the lines open only for reading in the folder that the camp covers then counts as open for writing too,
since a tent can be started there.

It names the file and the line.
No tent is ever made from a list that opens one of these for writing, or a link that leads to it,
so no agent in a tent gets to replace it.
Whoever has replaced `tenter` in another way decides what it checks, which no check in it can find.

**`tenter run` checks, before it writes the list for a tent:**

- that no line opens what each tent has of its own;
- that no live tent can replace the program of a `renew`, which is checked again before each renewal;
- that the tent opens the folder it starts in.

**The module `tent` checks, for every list:**

- [the form](#the-list), and the rules that can be seen from the list alone;
- that each place is opened with `openat2` and no link on the way, and that what was opened is what is mounted;
- which sockets must be covered now, and that each mount landed where it should before the program starts,
  also those of its own file, the socket folder, the shim and the real git;
- that the file it runs from is still the one at the path that `bwrap` is given for the first program;
- that `bwrap` can take the arguments and the open files;
- that the tent is in a group of its own with its limit on memory, when it has one, before `bwrap` is started.

What can change between the two is checked by the one that builds, at the last moment.
Some attacks can only be stopped with something from the policy.
`decide` then works that out, and it is handed over in a new field.

When the tent maker makes no tent, it ends with 125 and writes `tenter: error: ` and the reason.
With an [outcome file](#the-outcome-file) it writes the reason there instead.
In text from a list or a tent that it prints, visible ASCII and the space stay, a backslash is doubled,
and every other byte is written as `\x` and two digits.
The commands and the end of a tent do the same, but leave visible characters outside ASCII as they are.
So does a refusal that names the program or a mount, or that repeats what `bwrap` said.

## The list

`rust/src/list` holds the list, and both writes and reads it.
`tenter make <list>` takes the path of a file with it.
It holds [the finished list](#the-finished-list-in-its-file), what is known about the user and the start,
and the [kind](#kinds) of what is made.
In the rest of this file, Rust stands for the program that makes the tent of the list.

The list is one object in JSON, in one exact version:

- **Every path, name, value and content is bytes in base64.**
  None is an ordinary JSON string, since such a string cannot hold bytes that are not UTF-8.
- **Every field is written each time.** An empty list is `[]`, and what is absent is `null`.
- **Rust refuses** a field, a kind or a version that it does not know, and a field that comes twice.
  It also refuses a list where a field is missing, even one that may be `null`.
- **The version** changes whenever a field or its meaning does,
  since an update that is half done can leave two files that do not fit.

| Field | What it is | May be `null` |
| --- | --- | --- |
| `version` | The number 5 | |
| `kind` | [What is made](#kinds) | |
| `finished` | The finished list, as the object itself. A tent is made from its `places`, `environment`, `search_path`, `start_folder` and `memory` | |
| `moved` | What lies at another path than its own: `source` outside, `path` inside, and `can_be_changed` | |
| `bwrap` | The path of `bwrap` | |
| `systemd_run` | The path of `systemd-run`, which sets the limit on memory. It is there exactly when `memory` in the finished list is | Yes |
| `user` | `name`, `number`, `group` and `home` of the user who owns the tent. `home` is a full path that may lead through links | |
| `explanation` | The text of `/etc/tenter` | |
| `certificates` | The content of `/run/tenter/certificates.pem` | Yes: the tent has no such file |
| `git` | The file that gets the git shim. The real one is mounted at `/run/tenter/git` | Yes |
| `git_settings` | The text of `/etc/gitconfig` | Yes: the tent has no such file |
| `git_ignored` | The content of `/run/tenter/ignore`, [the tent's ignore file for git](git.md#new-repositories) | Yes: the tent has no such file |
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
- Only a room for the command has something in `moved`, and each `path` there counts as that of a place.

The number in `orders` must be that of an open file that Rust was started with.

### Kinds

| `kind` | What it is | What runs | Its system call filter |
| --- | --- | --- | --- |
| `tent` | An ordinary tent | The program, beside the tent's first one. It may be `null` | The ordinary one |
| `room-for-the-command` | The room where git does a command | The program, in the place of the first one, so that no process is made for it. Its path is full | The one that also refuses new processes |
| `room-for-questions` | The room where git answers the doorman | [Orders](#orders), and no program | The ordinary one for the room, and the one that refuses new processes for each order |

In the room for questions, `/tmp`, `/dev` and the home folder are closed for writing too.

The list names the kind and never a filter, so git in a room cannot get the filter of a tent by a mistake in the list.
`rust/src/filter.rs` makes both filters.

### What Rust adds

- **The small files**, each with the rights `0444`: `/etc/passwd`, `/etc/group` and `/etc/hosts`,
  which hold only the user, the group and `localhost`, and those with a text from the list.
  A tent with `git` also has `/run/tenter/git-commands`, with each of the list's `git_commands` on a line of its own,
  and an empty `/run/tenter/own-git-filter` when `outside` in the finished list has an entry with the name `git`.
  A tent whose `outside` has any entry has an empty `/run/tenter/has-outside-commands`.
  By it, a call that finds no socket tells a door process that was dead when the tent started
  from a policy that lists no command.
- **A link to `tenter`** in `/run/tenter/bin`, a folder that comes last in the `PATH` of the program.
  Only a `tent` has it.
- **The names of the commands that run outside**, in `/run/tenter/outside`, a folder that comes first in that `PATH`.
  The file of `tenter` is mounted under each name in `outside` but `git`, and nobody in the tent can change it.
  `tenter` knows by the path of the file it runs from that it was started by such a name.
  A link would not do, since the caller chooses the name that a program is given.
- **The home folder**, which is an empty folder in memory at the looked-up path of `home`.
  Outside, that path must lead to a folder or to nothing. Rust refuses anything else, such as `/dev/null`.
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

### What else passes through files

It is JSON under the same rules for bytes and for what is unknown or missing.

- **The outcome file** has [a form and a version of its own](#the-outcome-file),
  since the `tenter` that is installed when a tent ends can be newer than the one that made it.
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
A field that its kind does not have is `null`, but for `met_limit`, which is then left out.
An older tenter can so read the file of every tent that did not meet its limit.

| `kind` | What happened | Its fields |
| --- | --- | --- |
| `ended` | The program ran and ended | `exit_code`, and `number` when a part of its output could not be written, though it had a reader, or when the program could not be waited for and was killed. `met_limit` when the tent met [its limit on memory](#the-group-of-a-tent-with-a-limit) |
| `made` | The tent was made and checked, and the list had no program | |
| `not-found` | No folder of `PATH` has the program | `name` |
| `not-started` | The kernel refused to start the program | `name` and `number` |
| `bwrap` | `bwrap` could not make the tent | `text`: what it said |
| `ended-early` | The tent was made, and ended before the program was started | `text`: what `bwrap` said |
| `misplaced` | A mount did not land where it should, or could not be checked | `path`, or `null` when no mount could be checked, and `text`: why it could not |
| `replaced` | Another file has the place of the one that the tent maker runs from | `path` |
| `signal` | A signal came before the program was started | `number` |
| `other` | Anything else that stopped the start | `text` |

`number` is that of an error of the kernel, but for `signal`.
`met_limit` has `ended`, how many processes the kernel ended at the limit,
or `null` when the group was gone before that was read,
and `of_starter`, the limit in bytes of `tenter run` itself when that was the lower one, and otherwise `null`.
Names, paths and texts are the bytes themselves, which whoever prints them makes safe.

With such a file Rust writes nothing about the tent to its errors, unless the file cannot be written.
A list that Rust cannot read, or that it refuses, gives no file.

### What Rust becomes at the end

When the tent is gone, Rust becomes the command in `at_end`, also when no tent was made.
The command gets the exit code as its last argument, and the environment, the folder, the limit on open files
and the open files that Rust was started with.
When it cannot be started, Rust says so and ends with the exit code itself.
`tenter run` has it become [the end of the tent](#the-end-of-a-tent).

## The making of the finished list

`tenter run`, `tenter up`, `tenter show` and `tenter approve` make the finished list in their own process,
with `rust/src/decide`.
They hold the lock on `.tenter` meanwhile, so no other `tenter` changes the policy or the packs.

- **A pack that is missing** is copied first by `tenter run`, which also finishes a replacing that was cut off.
  `tenter show` reads a shipped pack without a copy from the program itself, and changes nothing.
- The shipped packs lie in `rust/src/packs/shipped`, and the checksum of every version in `rust/src/packs/checksums.txt`.
  The program takes these files in when it is built.
- The home folder, `PATH` and the variables that the lines name are those of the process.
- The search for the locked and closed names goes through what the lines open,
  but not through [a cache](packs.md#caches) that the policy itself does not open.
  It puts a path together only for a folder and for a name that may get a rule.
- The same search notes the links in the folders open for writing,
  and those that [lead out](paths.md#links-that-lead-out) go in the list.
  Many links can lead into one folder, so a folder in which the search has looked something up is not looked at again.
- A folder that it cannot read stops the list.
  The refusal names the folder and the line that decides for it.
  When the folder is your own, it says to give the right back:
  with `chmod u+rx`, or in words alone when the folder's name is printed escaped.
  It passes over a folder that is gone, and one that a folder of another user's closes.
  A folder of yours that can be listed and not searched stops the list too,
  since you can give back the right, and so can an agent where the folder around it is open for writing.
  It stops the list at the first folder in it, and in a folder open for writing, a cache included,
  at the first file or folder in it, since the search for second names looks at each there.
- A refusal about a path in such a folder names the path and the folder, and gives the `chmod u+x` that opens it.
  A folder whose name is printed escaped gets no command, since the command would name another path.
  To close the folder under `exclude` is not enough,
  since the files in a closed folder [can have to be searched](paths.md#what-a-closed-folder-costs) for second names.
- The search for second names goes through the closed folders and through what is open in turns,
  and ends when either shows that no file in a closed folder is open.
  What is open shows it when every name of each file there is seen.
  The names that are missing then are first looked for right in the folders around what is open, such as `/usr/bin`,
  since many programs of the system have several names and a tent opens only some.
  A name is told by the folder that holds it, since a folder mounted in two places gives two paths for one name.
  A mount of one file, or of a folder of a mounted folder, can still count as a name,
  so where `/proc/self/mountinfo` shows one file or folder at two paths, or cannot be read,
  the closed folders are searched in full.
  What is open is then also searched in full when a file with several names is closed or locked.
  A mount over the very path it shows is no second path.
- The search for files that are only read and that [another name lets an agent change](camp.md#files-that-tools-share)
  goes through what is open for writing first.
  What is open only for reading holds the large folders of the system, and is gone through only
  when a file that can be changed has a name that was not seen, or a mount may show one twice.
  A folder of another user's that only packs open, as the pack `default` opens folders of the system,
  is not gone through at all, and neither is what lies in it without a line of its own.
  The number of each file comes with its name there, so no file but those looked for is looked at itself.
  A file that can be changed and still has a name that was not seen after that
  is counted as one with [a name outside what the tent opens](camp.md#files-that-tools-share),
  also when the name lies in one of those folders of another user's that are not gone through,
  and no further search is made for it.

## The end of a tent

`tenter end-of-the-tent <folder of the tent> <lock> <exit code>` is what [a `tenter run` becomes](#how-tenter-run-makes-a-tent)
when its tent is gone.
`<lock>` is the number of the open file with the lock on the tent's record.
It ends with the exit code that it was given.

- **It tells what the user must know**: that output was lost, that the limit on memory was met,
  or why no program was started and what to do about that,
  and else the [protected names](paths.md#names-tenter-protects) that were made in the tent,
  and the [links that lead out](paths.md#links-that-lead-out) that the list does not hold with the same target.
  It reads this from [the outcome file](#the-outcome-file) and [the finished list](#the-finished-list-in-its-file).
  Where the policy lies, which it names when a program is missing, it reads from the record of the camp,
  and the packs that were left out from the record of the tent.
- **It removes the record**, also when it cannot read the outcome file or the finished list.
  Without the list it says that it could not look for new protected names and links, and asks the user to look.
  It says the same when the record itself is gone, as after `/run/user` was emptied, or cannot be used.
- **It removes the empty folders that held [missing protected ones](paths.md#protected-folders-that-are-missing)**,
  at the top of each checkout that the list opens for writing,
  unless another live tent has a place or a folder to make there.
  It does so with the record, under one hold of the lock on all camps, which also guards the adding of a record.
  So of two tents that end together, the second removes them.
  `tenter run` does the same when it refuses a start after it has recorded the tent.
- **It changes nothing unless the open file is the tent's own lock file and holds the lock.**
- The search goes through what the list opens for writing, but not through [its caches](packs.md#caches).
  It looks for no more in a protected name that was not there when the list was made.
  It puts a path together only for a folder and for a name that tenter protects.
- It names a folder that it cannot search to the end, as when an agent took the right away.
  It passes over a folder of another user's that is closed to you, since no program in the tent could open it either.
- **A signal that would end a program cuts the search off**, and `Ctrl-Z` and `fg` stop and continue it.
  No signal keeps the record from being removed.

**A tent that `v1.1.0` or an older version made** starts `tenter` with the same word and arguments.
Its finished list has a form that is no longer read, so no protected names or links are looked for,
and the user is asked to look.

## The renewal of a login

`tenter renew-a-login <camp's folder> <login file> <name>...` is a process of its own, since it can take minutes.
The names lead to the end of the key in the file, one for each level.
[network.md](network.md#renewing-a-login) says what the command gets, and which programs may do it.

- **The camp daemon says when a file is renewed**, and this process looks again once it has the lock on the file.
  It chooses the tent whose login counts, checks the program, runs the command and waits for all that it started.
- **The daemon starts it from the file that the daemon itself runs from**,
  so an update of tenter puts no other version in its place.
- **It lives on when the daemon ends.** It has a session of its own, starts in `/`, and gets an empty environment.
  It holds the lock on the login file and none of the daemon's.
  When nobody is left to read its answer, it ends all the same.
- **The answer is one JSON object on output**, under [the rules of the list](#the-list)
  for bytes and for what is unknown or missing. It has no version, since the daemon started this very file.
  Its one field, `fault`, is the text that says what went wrong, or `null` when nothing did.
  The login can be renewed all the same, as when the folder of the command could not be removed.
  The text holds no part of a login.
- **It ends with 0 when it has answered.** Otherwise the daemon writes down how it ended.
- **It reads the records of all camps and their live tents.**
  Of the forms of a tent's record it takes only form 4, and it reads no file that Go's `encoding/gob` wrote.
  A tent with another form is one that does not say where its agent can write.
- **It signals a process only when its start time is the one it was found with**,
  since another process can have got the number.

## The commands

- **The one table of commands** is `rust/src/cli/commands.rs`.
  It has every command, with its options and a line of help for each.
  `clap` reads the command line by it, and prints the help. The completion scripts and `tenter help index` are made from it too.
  The index marks the commands that work only in a tent.
- **A command line that is refused ends with 125**, where `clap` by itself gives 2.
  Its message is put on one line, and what the user wrote in it is made safe to print.
- **A completion script is fixed text.** It offers commands, options, and folders and files, and starts no program of tenter's.
  It offers no packs after `--without`, since it does not read the policy.
- **No command runs as root, and only `tenter ask` and `tenter outside` run in a tent.**
  The help, the version and the completion scripts are printed in both.
  `tenter ask` and `tenter outside` are refused outside the tents.
- **`tenter approve` takes the lock on `.tenter` only once it has an answer**, so a question holds up no other `tenter`.
  Under the lock it looks that the proposal still waits, reads the policy, checks the line again,
  and puts the new file in the place of the old in one move.
  It writes nothing when the policy opens this already, and the proposal is then gone too.
  It writes nothing either for a path to write that a line opens only for reading,
  or for a path to read that would close for writing the place its link leads to, and the proposal then waits still.
  Right before the move it reads the old file once more, and stops when someone saved it meanwhile.
  It then makes the finished list from the new policy, and puts the old file back when that is refused.
  The proposal is removed before the lock is let go.
  It writes the line that it showed, and does not read the proposal again.
- **`tenter up` does all of its work under one lock on `.tenter`**, from the first reading of the policy
  until the new daemon and the new door process serve, so no other `tenter` changes the policy or the packs meanwhile.
  It lets go only while it waits for an answer about a login, and then reads and checks everything again.
  - Every policy that cannot be read stops it, with file and line.
    One that gives no finished list starts the camp all the same, with a warning, and then no tent is tried.
  - It compares the policy that the finished list was made from with the one the path was settled from,
    and stops when an editor changed it in between.
  - It tries whether the machine can make tents, with [a list](#the-list) without a program.
    A `tenter make` of its own makes that tent, and the kernel kills it when `tenter up` ends.
    The files of the try lie in a folder of its own beside the camps, with a lock.
    The next `tenter up` removes such a folder when nobody holds the lock.
  - It then tries [the proxy](#the-proxy-as-a-helper) in such a folder, as the camp daemon would start it.
- **`tenter down` stops the tents and the daemon of every version** that writes the records of a camp and of a daemon
  in [the forms below](#the-finished-list-in-its-file), and `version`, `process_id`, `first_process`
  and `first_process_start` in that of a tent.
  It knows each process by its number and start time, or by the lock that the process holds, before it sends a signal.
  Before it removes the camp's folder, it [clears up after git](git.md#a-command-that-is-stopped).

## What YAML may hold

A policy and a pack are read in `rust/src/policy`.
Readers of YAML differ in what they take for the end of a line, and a line that one of them sees could be lost in another.
Tenter therefore refuses these, with the file and the line, before it looks at anything else:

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
An empty key after a `?` is refused on the line of the `?`, and a key after a `?` without a value on its own line.

## The finished list in its file

Each tent's folder in the camp has a file `list`, with [the finished list](plan.md#how-a-tent-is-made) that the policy gave.
The camp daemon, the renewing of logins, [the end of the tent](#the-end-of-a-tent) and `tenter up` read it.
`rust/src/finished` writes and reads it, as the file itself and as a part of [the list that a tent is made from](#the-list).
For the tent that `tenter up` tries, the finished list holds only what the tent is made from, and nothing in the other fields.
The reader takes the versions 8 to 14 and refuses any other.
It refuses a field that is unknown or there twice, and also a text with a zero byte.
So a live tent from before an update keeps its network.
The git shim of a tent with version 8, 9 or 10 asks the git doorman in an older form.
The doorman does not listen for such a tent, and `tenter up` names it as one to start again.
A list without `git_commands`, as every one of version 8, counts as one with none.
One without `outside`, as every one of version 8 or 9, has no commands that run outside.
One without `links_out`, as every one before version 12, does not tell which links led out at the start,
so the end of its tent names none.
One without `files_to_make`, as every one before version 13, has none to make.
One without `memory`, as every one before version 14, has no limit.
Any other missing field is refused.
Of its paths, it refuses one that is not full, but for those that it holds as texts, such as `home` and `project_folder`.
It takes the fields in any order, and where `null` is written, it also takes an empty list, or an empty text that is no path.

It is JSON under the rules of [the list that a tent is made from](#the-list): bytes in base64, and every field written each time.
The kinds are [the same words](#places).

| Field | What it is |
| --- | --- |
| `version` | The number 14 |
| `places` | `path`, `kind`, `decider`, `target` and `content` of each place. A `put-in` has a content, which may be empty |
| `skipped` | `position`, `in_policy`, `key`, `text` and `reason` of each line that opens and closes nothing |
| `folders_to_make` | `path` and `decider` of each folder that is made before the tent. One with `null` as its `decider` holds [a missing protected folder](paths.md#protected-folders-that-are-missing), also when a line closes it, and is removed at the end |
| `files_to_make` | `path` and `decider` of each missing [lock file](packs.md#lock-files) that is made, empty, before the tent, sorted by path |
| `repositories` | `folder`, `git_folder`, `common_folder` and `narrowed_by_write` of each git repository. `folder` is `null` when no files are checked out |
| `warnings`, `notes` | What the user is told at the start |
| `environment` | `name` and `value` of each variable but `PATH` |
| `search_path` | The folders of `PATH` in the tent, but for [tenter's own](#what-rust-adds): `/run/tenter/outside`, which comes before them, and `/run/tenter/bin`, which comes after |
| `programs` | `name` and `path` of each listed program that the tent holds |
| `git_commands` | The words for [what the git door takes](git.md#the-commands-of-the-door), and none in a tent without `git` |
| `outside` | [The commands that run outside](packs.md#commands-that-run-outside) as they are written: `file`, `name`, `words` and `takes_arguments`, and `program`, the full path of the program, or `null` when it was not found |
| `start_folder`, `project_folder` | Where the program starts, and what the camp covers |
| `protected_names`, `policy_folders` | What the search for new protected names goes by |
| `caches`, `opened_in_caches` | The folders under [`cache`](packs.md#caches) and the files under [`lock-files`](packs.md#lock-files) that are not searched, and what another line opens for writing in them without a place of its own, which is searched |
| `links_out` | `path` and `leads_to` of each [link that leads out](paths.md#links-that-lead-out), sorted. `leads_to` is where it leads with every link followed |
| `network` | `host`, `port` and `decider` of each open address |
| `every_address` | Whether every address on the internet is open |
| `entries` | The addresses with rules: `host`, `port`, `decider`, `variable`, `local_port`, `trust`, `allow` and `login` |
| `logins` | [The entries with a login](network.md#settling-a-login) as they are written: `file`, `address`, `rules` and `environment` |
| `false_key` | What the tent has in place of every real key, or `null` |
| `home`, `outside_path` | The home folder and the value of `PATH` outside |
| `widest` | `places` as they would be without `--write` |
| `memory` | `mebibytes` and `decider` of [the limit on memory](packs.md#a-limit-on-memory), or `null` without one |

- A `decider` or a `position` is the `file` and the `line` of a policy or a pack, and `null` for a rule of tenter's own.
  The line is 0 when only the file is known.
- In an entry, `variable` and `local_port` are `null` with `trust`, and `trust` is `null` without.
  `allow` holds the `method` and `path` of each request.
- A `login` is `null`, or has `file`, `key`, `header`, `adds`, `expires`, `renew` and `renew_environment`.
  `expires` and `renew` are `null` when the policy does not have them.

**What is settled** for a camp is JSON under the same rules, in the file `logins` in the camp's folder.
It has `version`, which is the number 2, and `logins` and `outside`, as in the finished list.
`pushes` has an object for each repository that an agent [can push from](git.md#pushing):
`repository`, the full path of the git folder that its worktrees share, and `address`, both as bytes.
`outside` and `pushes` are left out when they are empty, and a file without one of them has none.
`own_git_doorman` is `true` when `outside` has an entry named `git`, and is otherwise left out.
Without it, an entry named `git` counts as not settled:
`v1.6.0` ran such an entry only by `tenter outside git`, so a yes from then is none to [a doorman for git](git.md#a-doorman-of-your-own).
`tenter up` writes the file, and `rust/src/finished` reads it for it, for `tenter run`, for the renewal of a login
and for each push.
`tenter run` takes the program of each command from there, so another `PATH` than that of `tenter up` changes nothing.
A camp with nothing settled has no such file, or an empty one.

`tenter up` also writes the same content in `.tenter/agreed-logins`, where it lasts over a reboot,
and its SHA-256 checksum in `~/.tenter/agreed-checksums`, in a file named by the checksum of the path of `_tenter`.
It reads them only for a camp that has nothing settled of its own.
When one of the two files is missing, nothing counts as settled.
The same holds when they do not fit together or the form is another, and `tenter up` then says so.
`tenter down` removes both files, [also without a camp](network.md#settling-a-login), and so does a `tenter up` whose policy needs no yes.

`v1.1.0` and older versions wrote both with Go's `encoding/gob`, which nothing reads any longer.
Such settled logins count as none, so `tenter up` asks about each login again, and says nothing when there is none.
Tenter still knows a whole file in that form, as it knows one in JSON with another `version`,
and says that another version of tenter wrote it.
It calls any other file that it cannot read damaged.
The copy in `.tenter` is never called damaged.
With a checksum that fits, it is as tenter wrote it, so one in an unknown form is from another version,
and with a checksum that does not fit, `tenter up` says that it is not as it was written last.
A tent's record has form 4 when its list is JSON.
Form 3 counts as that of another version, so its tent [gets no network](camp.md#the-camp-daemon).

**The record of a tent** is the file `tent.json` in the tent's folder.
`tenter run` writes it, and it is read for [the camp daemon](#the-camp-daemon), [the renewal of a login](#the-renewal-of-a-login),
`tenter list` and `tenter down`.
It is one object in JSON, with bytes in base64, and a reader passes over a field that it does not know.

| Field | What it is |
| --- | --- |
| `version` | The number 4 |
| `process_id` | The process that makes the tent, and ends with it |
| `first_process`, `first_process_start` | The number and start time of the tent's first process, both 0 until the tent is made. [The first process file](#what-else-passes-through-files) counts before them |
| `program`, `start_folder` | The program, and the folder that it starts in, as bytes |
| `started` | When the tent was asked for, in seconds since 1970, and 0 when that is unknown |
| `bwrap`, `git`, `maker` | The paths of `bwrap`, of the real git and of the program that makes the tent, as bytes |
| `without` | The names of the packs [left out of the tent](camp.md#fewer-packs-for-one-run), as bytes. A record without the field counts as one with none |
| `only_write`, `label` | The looked-up folders given with `--write`, and the text given with `--label`, as bytes. Both are empty when they were not given, and a record without them counts as such |

**The record of a camp** is the file `camp.json` in the camp's folder, under the same rules.
`tenter up` writes it as `started`, and `tenter down` as `stopping`:

| Field | What it is |
| --- | --- |
| `version` | The number 1 |
| `tenter_folder`, `path` | The looked-up paths of `_tenter` and of what the camp covers, as bytes |
| `state` | `started` or `stopping` |
| `started` | When the camp was made, in seconds since 1970, and 0 when that is unknown |

**The record of a camp daemon** is the file `program.json` in the camp's folder.
The daemon writes it, and `tenter up` and `tenter down` read it to end the daemon.
`tenter run` reads it too, to tell a new daemon from the one that did not answer.
It has `version`, which is the number 1, and `process_id` and `process_start`, the number and start time of the process.
The daemon holds the lock on `program.lock` beside it.
The door process has a record and a lock in the same form, `door.json` and `door.lock`.

**What a camp daemon was started from** stands in the file `started-from` in the folder of a camp with commands under `outside`.
`tenter up` writes it when the daemon serves, and the next one reads it
to tell whether [the door process alone](camp.md#the-camp-daemon) is to be started.
It has `version`, which is the number 1, the `process_id` and `process_start` of the daemon that it is about,
and `basis`, a SHA-256 checksum over three things:

- the names and contents of the policy, its packs and the ready-made files that were read for the finished list
- what is settled, in the form of `logins`
- the path, the device, the inode, the size and the time of the last change of the files of `tenter` and `tenter-proxy`

A file that is missing, has another form or is about another process has the daemon replaced,
as after a `tenter up` of a version that does not write it.

## The network log in its files

The proxy, in Go, writes [the log](network.md#the-log), and `tenter log`, in Rust, reads it.
Each day has a file in `.tenter`, `network-<day>.log`, with the day in UTC as in `network-2026-12-25.log`.
Each line is one JSON object. It has ordinary texts, since the proxy writes only visible ASCII and spaces in them.
A field without a value is left out.
When the last line was cut off, the proxy begins a new one after it, so only the cut line cannot be read.

| Field | What it is |
| --- | --- |
| `time` | When it was, in RFC 3339 and in UTC |
| `folder` | Where the program of the tent was started, seen from the folder that the camp covers, or as a full path when it lies outside |
| `tent` | The name that the camp has given the tent, so that the requests of one tent can be told from those of another. A line of an earlier version has none |
| `address` | The address that was asked for, with its port when that is not 443, cut at 200 signs |
| `method`, `path` | Those of the request, for an address with rules |
| `outcome` | What happened to the request. It is a refusal when it begins with `refused`, which `IsRefused` in Go and `is_refused` in Rust both go by. `refused, not listed` is the one for an address that a line under `network` would open, which is `RefusedNotListed` in Go and `is_opened_by_line` in Rust. `let through` and `not reached` are the outcomes of a request that was open, which are `LetThrough` and `NotReached` in Go, and which `is_sent_on` in Rust goes by |
| `count` | How many more requests like this one came in the same minute |
| `counts` | How many requests have no line of their own, by outcome. Such a line has only this and `time` |
| `full` | `true` in the line that says that the rest of the day is only counted |

## How `tenter run` makes a tent

- **`tenter run` becomes the tent maker**, which is its own file started anew.
  It [makes the finished list](#the-making-of-the-finished-list), records the tent in the camp
  and has [the camp daemon](#the-camp-daemon) serve it.
  Then it writes [the list with the facts](#the-list) in the tent's own folder in the camp,
  and becomes `tenter make <list>` by exec.
  No command, option, variable or file has it start another program for this.
  So one process waits outside, with the process id, the terminal and the parent that it had.
  The lock on the tent's record stays open through this, so the camp still sees the tent as live.
- **At the end it becomes `tenter end-of-the-tent`**, which [does what is left](#the-end-of-a-tent),
  still as the same process and with the lock open.
- **The tent's record** holds the full path of the program that made the tent.
  That path is checked like those of `bwrap` and git: no line of the policy may let an agent write there.

- **A signal that would end a program** before the first exec refuses the start: `tenter run` names the signal, and ends with 125.

This follows from the change of program:

- A signal that comes in the moment of either exec ends the process.
  Before the tent there is then no message, and after it no exit code of the program, no advice,
  and no new protected names or links.
  The next tent removes the record.
- A signal that comes right before an exec can be lost instead, and before the tent the program then starts all the same.
- A tent runs the `tenter` that is installed when it ends.
- A `tenter run` whose list the tent maker refuses leaves its record until the next tent,
  since what to become at the end stands in that list.

**A tent that `v1.0.0` made lives on after an update**, without network and commits, until its program ends.
Its record names no program that made it.
A `tenter down` of `v1.0.0` ends a tent of this program, but does not wait for its last process.

### The group of a tent with a limit

`rust/src/tent/group.rs` puts a tent with [a limit on its memory](packs.md#a-limit-on-memory) in a group of its own,
a scope of the user's systemd. A tent without a limit, and every git room, is made without any of this.

- **Only `bwrap` and what it starts are in the group.**
  The tent maker stays where it was started, and the kernel kills `bwrap`, and the tent with it, when the maker ends.
- **The maker starts `systemd-run --scope`**, which makes the group and becomes `tenter start-in-the-group`.
  That says so on the socket of the first program, waits for leave, and becomes `bwrap`.
  It is one process all the way, so the maker knows its number.
- **The maker gives leave only once it has read the limit back**:
  the process is in another group than the maker, `memory.max` is the lowest limit, and `memory.swap.max` is 0.
  A systemd that may not limit memory says nothing of it, and starts the program all the same.
- **The first program stays after the program's end until the maker has read `memory.events`**,
  since the group and its counts are gone with the last process in it. The same message lets it go.
- **The program and everything it starts get a higher `oom_score_adj`**,
  so that the kernel ends one of them before `bwrap` or the first program, with either of which the tent would end.
- **At the limit systemd does nothing**, by `OOMPolicy=continue`. By default it would end the whole group.

## How `tenter learn` watches a program

- **It makes two finished lists.** The one of an ordinary tent says what is open already.
  The other is made by the same rules with what is looser added, and only the one tent gets it.
  A line that closes something wins over what is added.
- **It stays beside the tent**, and starts `tenter make <list>` as a process of its own in the same process group.
  Signals are passed on to that, and the kernel kills it when `tenter learn` ends.
- **`strace` runs in the tent**, as the program that the tent is made for, and starts the tool.
  So nothing outside reads the memory of a process in the tent, the system call filter is the ordinary one,
  and `strace` ends with the tent.
  With `-DDD` it stands apart from the tool, which keeps its parent, its signals and its exit code.
- **The lines come out through a named pipe** in the tent's own socket folder, which the tent can only read.
  `tenter learn` reads them while the tool runs, and keeps only the paths, up to a fixed number.
  The tool could write in the pipe too. It gains nothing by it, since it can use any path that it wants proposed.
- **No name can pass for a line.** `strace` writes every text in hexadecimal digits,
  and a line that is not in the one known form counts as nothing.
  A value that a policy could not have on one line is never written in the pack.
- **The addresses come from [the network log](#the-network-log-in-its-files)**, by the name of the tent in each line.

## The git rooms

The git doorman makes [its rooms](git.md#the-git-door) with this program.
It starts the path that the camp daemon was started by, whatever file made the asking tent.
So the two fit together, and a tent goes on when the file that made it is gone.

- **The doorman refuses the command when an agent could replace that program**,
  by what the list of the asking tent opens for writing.
  It also refuses when the list is of a form that does not say so.
- **Each room is a child of the camp daemon**: `tenter make <list>`, with nothing to become at the end.
  The kernel kills it when the daemon ends.
  - The room for a command that writes is a `room-for-the-command`, with git as its program.
  - The other is a `room-for-questions`, and each question is an order.
  - In both, the user is called `tenter`.
  - A room where git writes in the project's files and in the git folder has that folder a second time,
    [at a path made at random](git.md#commands-on-branches-and-commits) below `/run/tenter`, through `moved` in the list.
    The copy of the branches that a git which goes to a branch gets lies there in the same way.
- **Each room has a folder of its own**, in `rooms` in the camp's folder.
  It holds the list, the outcome file, the first process file and a lock, which the child holds for as long as it lives.
  The doorman removes the folder when the room is over.
- **[The note](git.md#a-command-that-is-stopped) of a command** names this folder.
  One that `v1.0.0` left names the first process instead, and is still cleared up after.
- **To stop git, the doorman sends `TERM` to the child**, which passes it on to git. After two seconds it kills the child.
- **A room that is not made yet is asked to end in the same way**, also the one for questions.
  Until `bwrap` has set up the first process of a tent, that process does not end when `bwrap` is killed.
  The child therefore kills `bwrap` and then all that is left in the session of `bwrap`, as `tenter run` does too.
  When something else has killed `bwrap` before the program is started, both kill what is left and refuse the start.
  Both watch `bwrap` while the program runs too, and kill what is left when it has ended.
  A room for questions that is made is killed at once.
- **Before it clears up after a kill, it waits until the child has let go of the lock**, and then kills the first process and waits for its end.
  A child that is still there could start git after the locks of git were removed.
- **The first process file tells whether git can have started.**
  Without it, git never did, and the doorman tells the agent why.
  With it but no outcome file, the child was killed, and git counts as killed with it.
  When neither file is there and the daemon's own file was replaced meanwhile,
  the doorman says only that someone must run `tenter up`:
  the new program can ask for more than that, such as installing both files again,
  which is not needed when both are from one release.
- **An outcome of the kind `bwrap` has the doorman [make the room once more](git.md#the-git-door)**, in a new folder.
  The child writes that kind only when it has sent the first program in the room no start message,
  and that program starts git only after it has got one.
- **After any other failure without a first process file, it looks its places up again**,
  and makes the room anew only when one of them is gone.

## The camp daemon

`tenter camp-daemon <folder of the camp> <.tenter>` is [the daemon of one camp](camp.md#the-camp-daemon).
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
The request is one line with `version`, which is 6, and `tent`, the name of the tent's folder.
The answer has the fields `serves` and `reason` too.
A request of another version is refused, and the reason says to run `tenter up`.
When the reason is that the daemon cannot read the record or the list of the tent, as after an update,
`tenter run` itself adds that.
It knows such a reason by its words, also from an older daemon, so they stay the same in every version.
A daemon that is ending gives no answer, and `tenter run` then asks the next one.

**The git doorman is a part of it.**
It stands behind [the same code that carries the calls of the door process](#the-door-process),
which hands it each call without starting a program.
For each tent whose list has the program `git`, and no command `git` under `outside`,
that code listens on `door` in the socket folder, in the place of an earlier socket.
The only word of a call there is [a request in JSON](#the-git-shim).
The doorman judges by the folder in the request, and passes over that of the call.
What git wrote goes to the agent when git is done, the output first and then the errors,
and the agent may take as long as it likes to read it.

The doorman runs here and not in the door process for two reasons:

- It must know the places of every live tent, which this daemon has read already for the network.
- Every camp has this daemon.
  A door process runs only in a camp with commands under `outside`, and the others would need one more process for git.

Its limits and its texts to the agent are those of [the git door](git.md#the-git-door).
It knows the places of every live tent whose list the daemon has read,
also of those without `git` and those that it cannot serve,
so that [no command takes a lock away from another tent](git.md#commands-that-change-files).
A daemon that starts learns them all before the doorman takes the first request.
Each request has a thread of its own, which starts the rooms and lives until they are over.
While git lists the files that it knows, a second thread looks for other repositories in the checkout.
The first one waits for its end before the command goes on.
A panic in either cuts off that command alone, and a panic in any other thread ends the daemon.
The file of faults then names the place of the panic in the code, and never a value.

**It takes what the agents ask for**, on the socket `ask` in the socket folder of each tent, and nothing else there.
One thread for each tent answers one connection after the other, and gives each ten seconds to send its request.
A request and its answer are one JSON object each, with ordinary texts,
and one with an unknown, missing or repeated field is refused:

| From | Fields |
| --- | --- |
| `tenter ask` | `version`, which is 1, `key`, `value` and `reason` |
| Daemon | `version`, `number` of the proposal or `null`, and `refusal`: why there is none, which is empty when there is one |

The tent does not say who it is: the daemon knows it by the socket.
The daemon [checks the line](packs.md#when-an-agent-needs-more) by the finished list of that tent,
and writes the proposal in `.tenter/proposals`, in a file named by its number, such as `7.json`.
It has the fields of the request, with a `version` of its own, which is 1,
and `tent` and `folder`: the name of the tent's folder, and the folder that the tent started in, in base64.
`.tenter/last-proposal` holds the last number that was given.
It is written before the proposal, so that no number is used twice.
When that file is missing or holds no number, the daemon goes on from the highest number that waits,
so the number of an answered proposal can then come back.
When a folder, a link or a pipe has its name, the daemon refuses each proposal,
and says that someone outside must remove what lies there.
The daemon writes both without the lock on `.tenter`, and each gets its name only when it is whole.

**It ends** when `TERM`, `INT` or `HUP` asks it to, when the camp's folder is gone, and when the proxy fails.
It then takes no more requests or proposals, stops the commands of git and closes its socket to the proxy, all at once.
Its exit code is 1 when it ended by itself, and else 0.

Whoever starts `camp-daemon` can have commits made in the name of a list that they write.
It works only outside a tent, where they could make those commits themselves.

## The door process

`tenter door-process <folder of the camp> <.tenter>` runs [the commands of the tents](doors.md#the-door-process).
`tenter up` starts it as it does the camp daemon, with the same two pipes, and the variables are for the commands.
It reads once what is settled, and then serves every live tent whose list has commands.
A `tenter run` asks it to serve a new tent over `door-socket` in the camp's folder,
in [the form that the camp daemon takes](#the-camp-daemon).

It listens on `outside` in the socket folder of the tent. A connection is one call:

1. The caller, `tenter outside` or [the git shim](#the-git-shim), sends one JSON object, and closes its side for writing:
   `version`, which is 1, `words`, the name and the arguments, and `folder`, where the caller stands, as bytes.
2. When the command has started, the door process sends a `+` with three open files:
   the ends of three pipes, for the input, the output and the errors of the command.
   The agent's side copies between these and its own streams, so no byte of them passes through the door process.
3. It sends one JSON object and closes the connection: `code`, the exit code, and `reason`, which is empty then.
   `code` is `null` when the call was refused or the command stopped, and `reason` says why.
   A refused call gets this object alone, without the `+`.

The caller is gone when the connection hangs up. The tent is gone when the process that makes it has ended.
Either ends the process group of the command.
After the end of the command, the agent's side takes what is left in the pipes and waits for no more,
so a process that lives on and holds them does not hold up the call.

The folder of the caller must be one that the list of the tent opens.
It is opened without following any link, and the command starts in the folder that was opened,
so a link that is put in its place later leads nowhere.

A mark in `outside-commands` in the camp's folder names each command that runs,
by its process id, its start time and the session of the door process.
The next door process and `tenter down` end what is marked, when the one that made the marks was killed.
The git doorman starts the git of [a push](git.md#pushing) with the same code, and marks it in `pushes`.

What a door gets from the general one lies in `rust/src/doors/door`, which knows neither the policy nor the list,
and names no single door:

- `calling` holds the form of a call and the side in the tent.
- `doorway` takes calls on a listener and hands each to a doorman, which refuses it, names a program to start,
  or gives code of `tenter` itself to run with the three streams, as [the git doorman](#the-camp-daemon) does.
- `waiting.rs` is the one wait of a thread that carries a command: for its pipes, its end, and the one who asked.
- `turns.rs` is the queue for what must not run at once.
- `beside.rs` runs the real program beside the one that stands in its place, and passes the signals on.

`calling` and `beside.rs` need nothing of the other three, since the git shim uses them
and is a part of [what makes a tent](#what-may-reach-what-in-the-doors).

What only this door has lies in `rust/src/doors/outside_door`: `caller.rs` puts the names in the tent and makes the call,
`process.rs` is the process of a camp, and `doorman.rs` is the doorman that goes by the list.

The git door keeps what is special to git, in `rust/src/doors/git_door`:

- **The table and the reading of words**, since each option has a purpose that is git's own.
  The door process hands its words on unread.
- **Standing in the place of a program**, since the list has a field for that for git alone.
  The mounting itself is general, in `rust/src/tent`.
- **The git rooms**, since they go by the list of the asking tent.
  The making of a small tent is general, in `rust/src/tent` and `rust/src/rooms`.
- **The notes and the clearing up**, since a note tells which git folders a command worked in, for the locks that git leaves.
  For a program that runs outside, and for a push, the marks of `doorway` do this work.
- **The push**, in `push.rs`, with the address of a repository in `push_address.rs`
  and the git that reaches another machine in `far_git.rs`.
- **The serving of tents**, since the git doorman forgets one tent at a time, knows what every tent holds in place,
  and stops with a deadline. The door process does none of these.

## The proxy as a helper

`tenter-proxy <folder of the camp> <.tenter>` carries the network traffic of the tents of one camp,
until the camp daemon ends it.
It is a program in Go, in `cmd/tenter-proxy` and `internal/proxy`.
The daemon starts the file `tenter-proxy` beside the path that the daemon itself was started by.
Before that, `tenter up` [tries the file](#the-commands): it takes the place of the daemon until the first answer.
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
| Daemon | the first | `version`, which is 2, and `environment`, which is always empty: the proxy is not to know the variables |
| Proxy | its answer | `version`, `commit`: what it was built from, or `null` when it does not know, and `refusal`: why it is not ready, or `null` |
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
- **A `wait` asks the daemon to say when an expired key, or a login file that cannot be read, is renewed.**
  For such a file that no try of the daemon came before,
  as [renewing a login](network.md#renewing-a-login) counts them, the answer is `still-renewing` at once.
  The proxy names an entry of a list that the daemon gave it, and never a file or a command.
  An entry that the tent does not have, or that has no login that is renewed, ends the proxy as a fault.
- For each `serve`, the proxy listens on [its sockets](#what-go-and-rust-both-know) in the socket folder,
  in the place of earlier ones.
  It refuses a socket folder that is not a full path before it makes or removes anything.
- After `forget`, the tent's connections are cut off. Once the daemon closes its socket, this holds for all tents.
  The process ends when the log is written.

The proxy alone reads the real keys and the camp's private key.
The daemon reads of a login file only when its key ends.

## The git shim

`tenter` also lies over the file in `git`, and is [the git shim](git.md#what-happens-to-a-command) there.
Its code lies in `rust/src/doors/git_door/shim`.
It is so when the name it is started by, or the file it runs from, is called `git` or begins with `git-`,
and the real git lies at `/run/tenter/git`.
A file in `/run/tenter/outside` is never the shim, also when its name begins with `git-`.

- **The one table of the git door's commands** is `rust/src/doors/git_door/table.rs`,
  with the options of each and the words that let it in.
  `reset` and `checkout` have two rows, one for the form with paths and one for the form with a commit.
  The policy, the shim, the doorman and the text for the agent all go by it.
- It reads the words that its tent has in `/run/tenter/git-commands`.
- It sends the git doorman a request of options that it has read itself, as the only word of [a call](#the-door-process).
  The doorman refuses an option that is not in the table, and a command that the finished list does not let in,
  since an agent can send a request without the shim.
- The command gets no input, since the shim has read what a `-F -` asks for, and leaves the rest to the next program.
- In a tent with `/run/tenter/own-git-filter`, it calls the command `git` of [the door process](#the-door-process) instead,
  with every word as the agent wrote it and with its own input.
- `INT`, `QUIT`, `TERM` and `HUP` stay ignored for git when the shim was started to ignore them.
- A path in quotes in a `--pathspec-from-file` file is read by git's own rules.
- When nobody reads the output or the errors of the shim any longer,
  the shim goes on, and ends with the exit code that it would have had.

## Libraries and `unsafe`

These are the direct libraries of `tenter`, and [`PATTERN.md`](../../PATTERN.md) says how a new one is chosen:

| Library | Why |
| --- | --- |
| `saphyr-parser` | Read YAML with the line of each part, and with the anchors and tags that a policy may not have |
| `serde`, `serde_json` | Read the list, and refuse what is unknown or comes twice |
| `clap` | Read the command line, print the help, and suggest a near name for a misspelt one |
| `clap_complete` | Write the completion scripts |
| `base64` | Bytes in the list |
| `jiff` | Read the date that a key ends at and the times in the network log, and print times in the time zone of the user |
| `rustix` | Kernel calls without `unsafe` |
| `landlock` | The rules for sockets, and those that close the program of an order off from other processes |
| `signal-hook` | Catch signals without `unsafe` |
| `seccompiler` | The form of a step in a filter, and to set the filter for each order in a tent that already runs |

`clap` brings `clap_builder`, `clap_lex`, `anstyle` and `strsim` along, and `clap_derive` with `heck` for the build alone.
`jiff` brings `jiff-core` along.
`log`, `jiff-static`, `portable-atomic` and `portable-atomic-util` stand in `Cargo.lock` because of it too,
but no build for Linux on `amd64` compiles them.

The compiler refuses `unsafe` in the whole program, but for one file, `rust/src/kernel.rs`.
It is allowed there to run calls between fork and exec, to take over an open file by its number,
to set what a signal does or block one in a thread,
and to have the C library give the kernel back the memory that the process has freed.
Each block has its reason beside it.

## The pieces

The crate is a library and a main file.
`rust/src/main.rs` only hands the library's function `run` what differs between a release and a test,
beside the arguments of the process: how long the command that renews a login may take,
how long the git doorman waits for a command, for a push and for your settings, what makes its rooms,
how long a command that runs outside gets to end,
what `tenter up` and the camp daemon start as the proxy and how long they wait for that,
the user, the folder of the camps, the mark of a tent, the folder that says whose programs outlive the last login,
and the paths of tenter's own programs, which the commands go by,
and how long `tenter up` and `tenter down` wait for what they stop.
The library also shows some modules to the tests:
`policy`, since no command says line by line what a policy or a pack holds, `packs`, for packs with earlier versions,
`decide`, for the finished list, the search for new protected names and the check of a `renew`,
`repositories`, since no command prints what it finds, `sha256`,
`filter`, since a filter is judged call by call,
`finished`, for the look-ups in it, which the doorman uses, and for the form of what is settled,
`login`, for how a login file is read and for when it is renewed,
`camp`, for the signals to a process with a used number, for the starting and the stopping of a camp,
for when it takes a tent, for the lock on `.tenter`, for the copy of the last policy and its packs,
and for who may remove a tent's record,
`doors/git_door/doorman`, for the rules of the git doorman and the clearing up after it,
`ask`, for what can be asked for, the numbers of the proposals and the change of the policy,
`learn`, for what is read from the lines of `strace` and the pack that is made of it,
`calling` and `doorway` in `doors/door`, for a call that is made and answered without a tent,
`waiting` there, for what can end a command that a test has the git doorman carry out,
`cli`, for the table of commands, and `log`, for how a line of the network log is read.

These pieces decide what a tent holds, and what git may do:

| Piece | What it does |
| --- | --- |
| `camp_path.rs` | Settles the camp's path for `tenter up` |
| `policy` | Holds the rules of a policy and a pack, and adds one value, or packs, to the text of a policy |
| `packs` | Copies and replaces the shipped packs |
| `repositories` | Knows a repository, a worktree and a submodule by the files that git keeps for them, the git folder that any other `.git` file, or a `.git` that is a link, leads to, and which repositories lend objects to one |
| `sha256.rs` | Works out the checksums. It guards no secret, so it is no library |
| `finished` | Holds the finished list and the look-ups in it, and reads what is settled |
| `decide` | Makes the finished list from the policy and its packs, finds the protected names that were made in a tent, the links that lead out of it, and why a program was not found. It also checks the program and the `PATH` of a `renew` |
| `doors/git_door/doorman` | Says which requests the git doorman takes and in which checkout, and finds each `.git` that a tent can see. It clears up after a camp daemon that was killed: reads the notes of its commands, ends their processes and removes their locks |

These are the camp daemon, and renew a login:

| Piece | What it does |
| --- | --- |
| `daemon` | Decides which tents are served, takes the requests at the camp's socket, has logins renewed, and says when the daemon ends. It also starts the daemon for `tenter up` |
| `doors/git_door/doorman` | Also [answers the calls for git](#the-camp-daemon), which `doorway` hands it |
| `ask` | Holds the rules for [what an agent can ask for](packs.md#when-an-agent-needs-more). It says in plain words what a line would open, and whether that is open already. It takes the proposals of the tents, keeps them in `.tenter`, and changes the policy by one that was approved. `tenter ask` and `tenter approve` use it too, and `tenter add` changes the policy with the same code |
| `helper` | Starts the proxy, exchanges the messages with it, and ends it |
| `faults` | Writes the file of faults in `.tenter`, also a line when the process aborts for lack of memory, tells `tenter up` whether the file says why a process ended, puts what failed with a path in words, and catches panics |
| `records_folder.rs` | Makes `.tenter`, and opens and writes files in it through no link, for the faults, the proposals and the kept logins |
| `listening.rs` | Listens on a socket in the place of an earlier one, and reads and answers with a limit on the time, for the daemon, `doorway` and `ask` |
| `login` | Says when a login file is renewed, without a clock of its own. In a process of its own it reads the file, chooses the tent whose login counts, runs its command and says how it went |
| `camp` | Reads the records of the camps and their live tents, takes their locks, those of the daemon and the door process and that of a login file, and knows a process by its number and start time. The commands use it too: it finds the camp that covers a folder, lists the camps with their state, starts a camp or marks it while it gets a new daemon or door process, notes what the daemon was started from, settles what needs a yes, records a new tent, and stops a camp with its tents, its daemon and its door process. It takes the lock on `.tenter`, and keeps the copy of the last policy and what is settled there. At the end of a tent it takes over the tent's record and removes it, together with the empty folders that held missing protected ones and that no other live tent has a use for |

These carry the calls out of the tents, and run commands outside for them:

| Piece | What it does |
| --- | --- |
| `doors/door/calling` | Holds the form of a call, and makes one from a tent, for `tenter outside` and the git shim |
| `doors/door/doorway` | Takes the calls of one tent, has each judged by a doorman, runs the program or the code that the doorman names, and stops it when the caller is gone |
| `doors/door/waiting.rs` | Moves what the pipes of a program hold, waits for its end or for what ends the wait, and finds what a killed program has left running. The camp daemon, the proxy's helper, `listening.rs` and `ask` use it too |
| `doors/door/turns.rs` | Gives turns for each key in the order they were asked for, for the git doorman |
| `doors/door/beside.rs` | Runs a program with the signals passed on to it, for the git shim and `tenter learn` |
| `doors/outside_door` | [The door process](#the-door-process) of a camp: decides which tents are served, and judges each call by the list of its tent. It also has the caller in the tent |

### What may reach what in the doors

The folder `doors` holds code for both sides of the tent, so what decides and what makes a tent may reach only some of it:

| Who | What it may reach in `doors` |
| --- | --- |
| What decides, such as `decide` and `policy` | `git_door/table.rs` |
| What makes a tent: `make` and `tent` | `door/beside.rs`, `door/calling`, `git_door/table.rs`, `git_door/shim` and `outside_door/caller.rs` |

A test in `internal/pattern` follows the paths in the source from both, and fails on every other file there.
So that no path is hidden from it, it also fails in the files that it reads, and in `lib.rs`,
on another name for `crate` or `super`, on a glob that takes all of the crate, and on a name with `r#` in such a path.
It fails in the same way on braces in such a path that it cannot read to their end.
`lib.rs` takes nothing from `doors` with a `use`, and writes the full path instead.
The `mod.rs` of `doors`, `door`, `git_door` and `outside_door` only declare modules.

### The rest

These do the commands:

| Piece | What it does |
| --- | --- |
| `cli` | Holds the table of commands, reads the command line, prints the help, the version and the completion scripts, and does each command. `starting.rs` works out what a tent is started with: the user, the git settings, and where `bwrap`, git and `systemd-run` lie. `explaining.rs` writes the text in `/etc/tenter`. `push_addresses.rs` finds the addresses that `tenter up` asks about |
| `learn` | Reads what `strace` writes about a program, and makes [a pack](packs.md#making-a-pack-with-tenter-learn) of what an ordinary tent does not open. `login_places.rs` has the one list of places where logins often lie, and `gathering.rs` knows the folders that many programs share |
| `log` | Reads the files of the network log |
| `random.rs` | Makes up the false key and the name of a tent's folder |

These pieces serve more than one other:
`list` holds the list that a tent is made from and the small files that follow from it,
`held_folders.rs` names the protected folders, and makes, knows and removes the empty ones that hold a missing one,
`doors/git_door/table.rs` holds [the table of the git door's commands](#the-git-shim),
`look_up.rs` follows a path link by link, for the finished list and for the home folder,
`misspelling.rs` finds the command or the key of a policy that a misspelt word is meant for,
`mount_list.rs` reads the kernel's list of mounts, for the search for second names and the check of a tent's mounts,
and `messages.rs` writes what tenter says to the user, for the commands and the end of a tent.

The making of a tent, in `rust/src/tent`, calls these at fixed places:

| Piece | What it is asked for |
| --- | --- |
| `filter.rs` | The system call filter of the tent's kind, and that of each order |
| `places` | The mounts of its kinds, the folders held in place, the covers over sockets, and the check of the mounts before the program starts. `tenter show` finds the sockets with it too |
| `doors/git_door/shim` | The mounts of the shim and the real git. It also holds [the shim itself](#the-git-shim) |
| `doors/outside_door/caller.rs` | The mounts of `tenter` under the names of the commands that run outside |
| `stay`, `rooms` | What the first program does when it stays beside the program, and when it takes orders |
| `rooms` | The room's own folders that are closed for writing, and the signals to a program that took the first one's place |
| `stay` | The mount of the socket folder, and the signals that come outside while the tent is made and while it lives |
| `terminal` | What the program reads and writes through, the copying between that and the streams outside, and the terminal of the session in the tent |
| `ending` | The two files that a tent is told about in, and the command that this program becomes. It also does [the end of a tent](#the-end-of-a-tent), and is handed the search in `decide` for that. It knows what a user can do about a `bwrap` that makes no tents, by what it said |

Two things can surprise:

- A signal that would end a program is acted on only once `bwrap` has been given its arguments.
  A step before that which blocks, such as opening a place on a file system that hangs, can be ended only with `KILL`.
- A program that takes the first one's place, or that of an order, and whose file has no `#!` line, is run by `/bin/sh`,
  since Rust's standard library goes through the C library's `execvp`.

## From Go to Rust

All of tenter but the proxy has moved to this one crate, a part at a time.

| Part | What it moved |
| --- | --- |
| 1 | The policy, the packs, and the making of the finished list |
| 2 | The git doorman |
| 3 | The camp daemon and the renewing of logins. The proxy becomes a Go program of its own |
| 4 | The commands. The program in Rust was called `tenter-tent` until then, and is `tenter` since |

### What Go and Rust both know

What stands in both languages is kept small, since each such thing can come to differ.
Nothing else than this does:

| What | Why both need it |
| --- | --- |
| [The messages between the camp daemon and the proxy](#the-proxy-as-a-helper), and the part of the finished list in them | They are two programs |
| [A line of the network log, and the name of a day's file](#the-network-log-in-its-files) | The proxy writes the files and removes old ones by their names, and `tenter log` finds and reads them |
| The form of a host name, the default port, and which parts of a path are ambiguous | The policy checks them when it is read, and the proxy for each request |
| Which names an open address covers: its own and those below it, on its port | The proxy judges each request by it, and `tenter ask` and `tenter approve` say by it what is open already |
| How a login file is read: through no link, only an ordinary file of at most 1 MiB that holds a whole JSON object, with up to a second of patience while it is being written | The daemon reads the end of the key in it, and the proxy the key |
| Where a key ends: a number, a date or a JWT, in a login file | The daemon decides when to renew, and the proxy whether a key can be used |
| The names of the proxy's sockets in a tent's folder: `proxy`, and `via-` with a port | The proxy makes them, and `tenter run` leads the tent's ports to them |
| The name and content of the file with the camp's certificate: `certificate.pem` in the camp's folder, with that one certificate as PEM | The proxy writes it, and `tenter run` reads it |
| How a file in `.tenter` is opened: through no link, never waiting, and only an ordinary file | The daemon writes faults there, the proxy writes the log, and `tenter log` reads it |
| How `.tenter` is made when it is missing: with the rights 0700, and a `.gitignore` that holds `*` and gets its name only when it is whole. Of the daemon and the proxy, only the one that made the folder writes it, under a name that `tenter up` and `tenter run` do not use for their own | The same |
| The most connections that one tent has at once, 256 | The proxy refuses more, and `tenter up` counts with it when it warns about the limit on open files |

One difference in how a login file is read is left:
Rust refuses a file whose values are nested 128 levels deep or more, which Go reads.

Outside `.tenter`, both also open paths without following links, by the same kernel call, which leaves nothing to agree on.
The camp daemon and the proxy each turn off their own core dumps and raise their own limit on open files,
and neither depends on how the other does it.

### Examples that both sides read

The folder `examples` holds an example of each form and rule in that table.
Tests on both sides read them, so that neither side changes a form alone:

| Example | What it is |
| --- | --- |
| `rules-of-a-request.json` | The default port, host names that are accepted and refused, names that an open address covers and does not, and paths that are clear and ambiguous |
| `list-of-the-camp.json` | A policy and its finished list. The test of the proxy takes from it what [the proxy is told](#the-proxy-as-a-helper) |
| `login-files.json` | What can lie at the path of a login file, also while it is being read, and what the reading finds |
| `ends-of-keys.json` | A login file with ends of keys in every form, and with values that look like one. Each end is in seconds since 1970 |
| `messages-of-the-helpers.json` | The arguments that start [the proxy](#the-proxy-as-a-helper), and each message between it and the daemon |
| `files-in-the-records.json` | What can lie at the path of `.tenter` and of a file in it, whether the file is opened, and how a missing `.tenter` is made |
| `network-log.json` | Names of files that hold a day of [the network log](#the-network-log-in-its-files) and names that do not, and a line of each sort |
| `v1.1.0` | A tent's record, its outcome file, its finished list and the settled logins, as `v1.1.0` wrote them. The last two are in base64, and the settled logins say the same as `settled-logins.json` in `rust/tests/kept` |

Of `v1.1.0`, tenter still writes and reads the outcome file in the same form,
and reads the tent's record for `tenter list` and `tenter down`,
but not to serve the tent or to choose the one whose login counts.
It refuses the finished list and what is settled.

The forms that only Rust knows, and that must not change by a mistake, have their examples in `rust/tests/kept`:
the finished list, what is settled, the list of a tent, the records of a tent, a camp and a camp daemon,
and the request of a `tenter run` to the daemon.

## Tests

**A test of a rule, or one that hands `tenter` a list, is written in Rust**, in `rust/tests`.
It follows [the rules for all tests](tests.md): each attack is run in the tent and again where the lock is missing.
These tests run the program that Cargo builds for them, and make real tents with `bwrap`.

- `rust/tests/lists` writes lists by hand. `rust/tests/tents` makes throwaway folders, and tents of them.
  `rust/tests/bounds` works out what the policy of such a folder opens.
  `rust/tests/daemons` starts camp daemons, and a shell script there lets the test itself be their proxy.
- Each `tenter` that could outlive the test run is started by `setpriv --pdeathsig`,
  so the kernel ends it, and its tent, when the test run is killed.
- The two system call filters lie in `rust/tests/kept` byte for byte, and a test compares what each kind gets with them.

**The tests that run commands on a real camp are written in Go**, with [the attacking program](tests.md#how-a-test-is-made).
`internal/tenttest` builds the release program with Cargo for them, and they fail without it.

The program has no setting, feature or variable for tests, since the one that is used would then be the untested one.
The commands in the tests in Go are therefore done by a second small program, `rust/tester`, which is in no release.
That one hands the same library other times, which it reads in the folder of the test's project.
For the git doorman, it reads the milliseconds in `git-wait`, and for a push those in `push-wait`, or takes ten minutes,
gives one minute for your settings,
and takes the program that makes the rooms from the path in `tent-maker`.
A command that runs outside gets one second to end there.
It has the camp daemon start the program in `proxy` as its proxy, which is [the test program](tests.md#the-proxy-in-a-test),
and wait for its answers for the milliseconds in `answer-wait`.
For the renewal of a login, it runs the shell script in `renewal-script`, when there is one,
in place of the process that renews.
It also hands the library the user and the folder of the camps of that project,
which stand before the word in its arguments.
For `tenter up`, it takes the folder `linger` there in place of the one of the system,
tries that same proxy with the same wait, and names itself as the program of the camp daemon.
The commands, the camp daemon, the renewal of a login and the end of a tent are started from it,
and the released program makes every tent and git room.
One test in `internal/roomtest` starts [the two released files](tests.md#the-proxy-in-a-test) beside each other.

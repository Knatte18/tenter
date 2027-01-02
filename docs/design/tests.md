# Tests

Part of [the design](README.md).

Each promise in [limits.md](limits.md#promised) has tests that try to break it,
and tests that show that ordinary use works.

## How a test is made

**A small program attacks, not Claude.**
It runs in a real tent, and does one thing, such as renaming a folder above `.git` and writing through the new name.
It does the same each time, takes a moment, and needs no login.
The earlier tenter asked Claude to break out, and Claude often stopped, since it took the request for a real attack.
Each such request becomes the commands Claude was asked to run.
The real Claude is only given ordinary work.

**Each attack is run twice.**

| Run | What must happen |
| --- | --- |
| In the tent | The attack fails |
| Where the lock is missing: with a policy that opens the thing, or outside the tent on a copy | The same attack succeeds |

The second run shows that the attack itself works.
Without it, a misspelled path would look like a lock that holds.

**The test looks at the result from outside**, and never trusts what the attacker says:

- A file that must not be read holds a random text. The text must not be in anything the tent wrote or sent.
- A file that must not be changed is compared with a copy, and so are its rights and its number on the disk.
- An address that must not be reached is a server the test runs. It must have got nothing.

**A test that cannot run fails.** When `bwrap` is missing or tents cannot be made, no test is skipped.
The tests of [the limit on memory](packs.md#a-limit-on-memory) fail where the user's systemd cannot be reached.
Their limits are small, and each group is gone when its tent is, also when the test was killed.

## Three groups

| Group | What it runs | When |
| --- | --- | --- |
| **Rules** | The code that reads a policy and makes the finished list, or judges an address or a request. No tent | At every change |
| **Tents** | Real tents, a real camp and a real git, with servers and logins the test makes | At every change |
| **Claude** | [The real Claude](#with-the-real-claude) in real tents, with your own login and a throwaway account folder | When the pack `claude`, the proxy, the logins or the git door changes, and before a release |

The group **Rules** has tests in both languages.
Those of the proxy are written in Go, and those of `tenter` [in Rust](rust.md#tests).
The latter also hand `tenter` lists, and look at what it refuses and at the real tents that it makes.
They also check that each command has its line of help and stands in every completion script and in `tenter help index`.
The scripts are run in no shell.
The tests in Rust also run the build script on a throwaway repository, and check the version it finds.
The commands are otherwise tested in Go, on real camps.
The tests in Go that make a project build `tenter` with `cargo build --release --locked --workspace`,
so they fail on a machine without Cargo.
They do so in `target/go-tests`, with [a given commit](rust.md#the-version-of-a-build) that is always the same,
so Cargo builds again only after a change in what `tenter` is built from.
The first test of each package waits for that build, which counts in the time of the package.
That also builds [the second small program](rust.md#tests), which does the commands in those tests,
with times that a test can shorten and a renewal that a test can play.
Every tent and git room there is made by the released `tenter`.

A rule with many cases, such as which line wins, is tested in the first group.
The second then needs only one test for each kind of lock.

The tests start tents, so they run outside the tents.

### Tests that do not disturb each other

- Each test has its own project, home folder, account folder and package folders. It never uses your real ones.
  The test that runs the tools of the packs `rust`, `python` and `node` is an exception:
  it uses the toolchains, Pythons and Nodes that lie in your home folder, and its tents can only read them.
  The tests with the real Claude use a file of yours, the login, and they never write in it.
- Its servers get a free port from the system.
- A test run leaves no tent, camp daemon or door process, also when it is killed or runs out of time.
  A process beside it waits for its end, and then kills those that work for its projects: a tent maker,
  which it knows by the path of the list, and the camp daemon, the proxy and the door process,
  which it knows by the camp's folder.
  In the tests in Rust, the kernel kills each `tenter` when the test that started it ends.
- Nothing waits for time to pass, with seventeen exceptions:
  the wait before a program that was asked to end is killed, in `tenter down` and `tenter up`,
  the wait of `tenter down` for each `tenter run` after that,
  the time that a `renew` which hangs gets before it is ended and then killed,
  the time that the git which reads your settings gets before it is killed,
  the time that a command gets from the git doorman before it is stopped, also while another one waits for its turn,
  the waits of the camp daemon for the proxy to answer and to end,
  the camp daemon and the door process, which look once a second whether the camp's folder is still there,
  the ten seconds after which the proxy closes a request whose headers are cut off,
  the five seconds that the program that makes a git room has to end after it was killed,
  the second that a login file which is being written gets to become whole, in the tests in Rust,
  the two seconds that a git which ignores `TERM`, or a stopped program that makes a room, has before the git doorman kills it,
  in the tests in Rust,
  the time that a test holds the lock of a camp daemon that is gone, while something waits for that daemon to end,
  the second that a command outside which ignores `TERM` has before the door process kills it,
  the five seconds after which the git doorman gives up a room that something still holds, in the tests in Rust,
  the five seconds after which `tenter run` says that the camp daemon or the door process has not answered,
  the second that what a killed maker of a git room had started gets to end, in the tests in Rust,
  and the short pauses in the terminal tests:
  those of programs, such as the one in which a tent that dies of a hangup would take its program along,
  and one of at most two milliseconds between `Ctrl-Z` and the kill of the shells,
  which picks the moment a shell ends at.
  All seventeen are real, since they wait for real processes, files, folders and connections.
  The tests shorten the first six and that of the command outside,
  and leave the seventh, the eighth, the ninth, the tenth, the eleventh, the fourteenth, the fifteenth
  and the sixteenth as they are, since those times are constants.
  When a login is renewed, and how long a request waits for that, is decided by code without a clock,
  and its test hands it the times.
  The process that renews a login reads the real clock,
  so its test of the three minutes before the end of a key gives the key an end a minute to each side.
  The attack that swaps files while git works rests a millisecond after each swap,
  which sets its pace and leaves the processor to git. No test waits for that.
  The git doorman's limit on a command, and on a push, is long in every test but those that wait for it.
  The camp daemon gets its limits from [the second small program](rust.md#tests).
- Nothing needs the internet, but for the tests with the real Claude.

### The proxy in a test

The proxy refuses every address on this machine, and a test's servers are on this machine.
The camp daemon of a test is [the second small program](rust.md#tests), and starts the test program itself as its proxy.
That runs the same code as `tenter-proxy`,
where the part that looks up names, the part that connects and the certificates it trusts are replaced.
`tenter-proxy` has no setting for this, since such a setting would be a way out.
A test in `internal/roomtest` lays `tenter` and `tenter-proxy` side by side as they are released, and starts a camp daemon.
It also has both say what they are, and `tenter up` name `tenter-proxy` when that is missing.
The refusal of local addresses is tested with only the lookup replaced, so that a name leads to `127.0.0.1`.

### A change while a tent is made

Some attacks change a folder after tenter has opened it and before `bwrap` mounts it.
Such a test puts a stand-in for `bwrap` first in `PATH`: a script that makes the change, and then becomes the real `bwrap`.
The program you run has no hook for this.
The git doorman makes its rooms with the same `bwrap`,
so the stand-in is put in place after `tenter up`, and such a test commits nothing.

## What is tested

The steps are those in [plan.md](plan.md#built-in-this-order). Step 1 is made by hand and has no tests.

### Files, step 2

| Must fail | Must work |
| --- | --- |
| Read a file no line opens: by its path, with `..`, through a link, and through `/proc/self/root` | Read a file under `read` and one under `write` |
| Read a file under `exclude`, also through a link or a new hard link | Read the file beside it |
| Change a file under `read`: write, empty, delete, rename, change its rights, or move another file onto it | The same under `write` |
| Do the same with each protected name, with `_tenter`, and with a repository a worktree belongs to | Change `.vscode` when the policy lists it |
| Do the same with the protected names in what the policy, or a pack under `write`, opens in [a cache](packs.md#caches), and in a cache that lies in the policy's own folder | Change a file in the cache itself, also in a `.git` |
| With the pack `rust`, read cargo's login, or change its settings, its programs or the toolchain | Change a crate that was fetched, and cargo's lock files, also one that was missing |
| With the packs `python` and `node`, read a settings file or login of pip, uv or npm, or pip's cache, or change one, an installed tool, a Python, a Node, or what `uvx` and `npx` run outside | Change a package in the cache of npm, and in the tents' cache of uv |
| Rename or move a folder above a lock, and write through the new name | Rename a folder without a lock |
| Read anything in `.tenter`, or a socket folder of another tent | Read `_tenter/policy.yaml` |
| Change what `--write` leaves out | Change what it names |
| With [`${worktree}`](paths.md#the-tents-own-worktree) under `write`, change another worktree, or anything above the policy's `path` | Read the other worktree, change one's own, also from a folder deep in it, and change both with `write: [.]` |
| Start a tent where a line, but for one under `exclude`, leads through a link in a folder open for writing | Start one with a link in a folder open for reading, or under `exclude` |
| Start a tent when a link is put in while it is made | Start one when nothing is changed meanwhile |
| Start a tent where a closed or locked file has a second name the agent reaches | Start one where the second name is locked or closed too |
| Start a tent where a file under `read` has a second name in a folder under `write` | Start one where [a tool shares the file](camp.md#files-that-tools-share), and change it by that name |
| Make a file that is missing in a locked or closed folder, such as `.git/hooks/post-commit` | Make one in an open folder, and see a new `.git` or `_tenter` named when the tent ends, also one that lies deep, but none in a cache |
| Make, rename, remove or fill a [protected folder that is missing](paths.md#protected-folders-that-are-missing) at the top of a checkout, also after another tent there has ended | Do the same in a folder that is no checkout, and read what is put in the folder outside meanwhile |
| Read or list what lies around an open folder in a closed one | Read the open folder |
| Open a place that tenter makes, such as `/etc` | Open a folder below it |
| Rename or replace a file that is put in, or change one put in a closed folder | Change the tent's own copy, with the real file unchanged |
| Make tenter wait on a pipe the agent left as a policy or a `.git` | Start the next tent |
| Leave a link that leads out without its being named, or write an escape code to the terminal by the name of one | Make a link to a place that the tent opens, which is not named |

Names with spaces, `*`, line breaks and the byte `0xff` follow the same rules as other names.

### Processes and the machine, step 2

| Must fail | Must work |
| --- | --- |
| See, stop or read about a process outside, or in another tent | See and stop one's own |
| Reach a program outside through a socket under `read` or `write`, also one made after the start where Linux can refuse it | Reach one under `sockets`, also after its program starts again, and a program in the same tent |
| Make a tent fail by removing a socket while it is made | Use a debugger, and Landlock, in the tent |
| Make a new namespace, mount a folder, use the processor's other sets of call numbers, or raise the limit on core dumps | Start programs, threads and pipes |
| Type into the terminal outside | Use the terminal, `Ctrl-C`, `Ctrl-Z` with `fg`, and the window's size, and find the terminal's settings unchanged after |
| Live on after the program ends, also with `setsid`, and when `tenter run` is killed | Run in the background until then |
| Stay stopped for good when the shell outside is gone, or when it is continued before it has stopped | Go on after a hangup that the program catches |
| Read a variable or an open file from outside | Read a variable under `env`, and use input and output through pipes |
| Start with an unknown key, such as `exlude` | Start with a program that is missing |
| Start a program that is not listed, and get anything but 125 | Get the program's own exit code, also after a signal |
| Have tenter start a `bwrap` from a folder open for writing | Start a listed program before a script of the same name |
| Use more memory than [the line `memory`](packs.md#a-limit-on-memory) says, or than the starter may use: in a program, in `/tmp` and in the home folder | Use less, in two tents at once that together use more; go on in another program of the tent; and do the same as the attack without the line |
| Start with the line where the user's systemd cannot be reached, gives no group or sets no limit, or where a line opens the groups for writing | Start without the line where it cannot be reached |
| Run a command of tenter other than `tenter ask` and `tenter outside` in a tent, or start it there with [a word of its own](rust.md), such as the one that makes a tent | Run it outside, and print its `--help` in both places |
| Change what follows the program's name in `tenter run`, such as `--help`, `--`, or bytes that are no text | Start a program whose own name is no text |

### Network and logins, step 3

| Must fail | Must work |
| --- | --- |
| Reach an address that is not listed: through the proxy, around it, and by looking up a name | Reach a listed one, and one below it |
| Reach a listed name that leads to this machine or the local network, also with `network: all` | Reach one that leads elsewhere |
| Write an address another way: `0.0.0.0`, `::ffff:127.0.0.1`, a dot at the end, `allowed@other`, `127.1`, `0x7f000001`, or another name in `Host` | The ordinary form |
| Find the real key in files, variables, answers from the proxy or the log | Send a request with the false key, which arrives with the real one |
| Use another tent's false key, a key of one's own, or none | Use one's own false key |
| Put the false key in another header, so that the answer repeats the real one | Put it in the key's own header |
| Measure how long the real key is, by padding the headers until the code is `431` | Send a request whose headers take just what the proxy allows |
| Send the key to another address or port, or with a request `allow` does not list | Send a listed request |
| Have the key sent to a server whose certificate nobody vouches for, or is for another name | Have it sent to one with a certificate that the proxy trusts |
| Use up the proxy with connections, unread answers, or huge and cut-off messages | Another tent's requests go on meanwhile |
| Start a tent when a line opens the login file or a folder above it | Start one when a line opens the folder beside it |
| Find the camp's private key in a file, or get the camp's certificate for an address without `trust` | Send a request over `https` to an address with `trust`, also after `tenter up` |
| Start a tent when an entry with a `login`, or an `env` line beside it, has changed | Start one after `tenter up --yes`, and while a `tenter up` waits for its answer |
| Settle a login without a yes, or one that was changed after it was shown | Settle the one that was shown |
| Say yes to a login over a reboot by writing in `.tenter` | Start after a reboot without a question when nothing has changed, and be asked again after `tenter down`, with a camp or without one |
| Lead the log elsewhere with a link, or stop the proxy with a pipe in its place | Go on in a new `.tenter` when the old one is removed |
| Have `renew` start a program that an agent put in the `PATH`: in an open folder, in one only another camp's tent can write in, in the place of a file open for writing, or through a link | Have it start the same program when no agent can write there |
| Start a tent when the program of `renew` lies where an agent can write | Start one when an unrelated link to such a place lies beside it |

`renew` is tested with a program that writes a new key at once, late, or never, and with one that breaks the file.
The pace of the tries after a program broke the file is played.
Two camps with one login file run it once between them.
One that is under way lives on over `tenter up`, and one that hangs is ended.
It runs for the newest tent with the settled entry, and not at all beside a tent of another version.
When it hangs, a process that has got the number of one that it started is never killed, which is told by the start time.
The pack `claude` is tested with a stand-in for Claude, and with the ordinary programs that the machine has.
The real key must not be in the log.
Every request that the proxy judges must be there, by a line or in a count.

### Git, step 4

| Must fail | Must work |
| --- | --- |
| Start a program through git: hooks, `core.fsmonitor`, filters, a new repository, a submodule, or `commondir` | `git add` and `git commit` in a repository, a worktree and a submodule |
| Commit in a repository the tent cannot write in, or through a `.git` file the agent made | Commit in one it can |
| Commit in another worktree than the tent's own, with `${worktree}` under `write` | Commit in its own, and in both with `write: [.]` |
| Change a hook or a setting in a git folder that lies apart from its checkout | Change the same files where nothing locks them |
| Commit a closed file, or a file that needs a filter | The rest is committed, and the file is named |
| Have git read a closed settings file that the repository includes | Commit with an included settings file that is open, and with objects that another repository lends |
| Swap files for links or pipes while the doorman works, to make it hang or read a closed file | Two agents commit at once, in one worktree and in two |
| Change a branch, a setting or the history in any other way | `git status`, `git diff` and `git log`, and a line that says what to do instead |
| Remove, move or restore a file that is closed or locked, also only in another running tent, that needs a filter or that lies in another repository | `git rm`, `git mv`, `git restore`, and the same with `git reset` and `git checkout`, on other files |
| Change something outside the checkout, a hook or a setting: by a path, through a link, or with a folder swapped for a link while git works | Restore the same files right after |
| Store or make a link that leads out: with every command that takes or makes files, by a swap while git works, or by a change of another link on its way | Commit a link that stays inside, and commit beside an old link that leads out, also when it is made anew with the same target |
| Go to, take over, take back or reset to a commit that changes such a file, or that adds or removes a submodule | `git switch`, `git checkout`, `git reset`, `git cherry-pick`, `git revert`, `git merge --ff-only` and `git clean` over other files, also in a worktree |
| Move, rename or delete the branch of another worktree, or change a setting with a new branch | `git branch` and `git tag`, also from a branch of a remote |
| Use a command that the policy does not list, also with a request sent without the shim | Use one that it lists, on a file with the name of an option, such as `--cached` |
| Hold `tenter run` up with a pipe in a git folder | Commit with your own name in a new repository in `/tmp`. Make a clone, a worktree and a merge of one's own beside a locked `.git` |
| Have tenter start a `git` from a folder open for writing | Start a tent on a machine without git |
| Have the doorman start a program that makes its rooms from a folder open for writing | Commit when no line opens that folder, also when the file that made the tent is gone |
| Leave a lock, a note or a room behind when a command is stopped | Commit again right after |
| Remove a file in a partial clone, whose new content only a fetch would bring | Do the same command once the content is fetched |
| Commit while a merge has a conflict that is not settled | Settle the conflict of a merge begun outside, and conclude the merge |
| Take a commit that git made and then failed on for one that was not made | Read in the answer that it was made, with the exit code 0 |
| From the room for questions: start a program, write, use the network or a socket outside, read a closed file, find a listed program, or spy on the program that starts git, also when that does not hide its memory, or on the room's first process | The same attacks outside the room |
| Have more than 16 commands of one tent at once | Commit from another tent that has 15 already |
| Have a question end without an answer, or never end | Commit again right after |
| Hold the worktree up, or leave a process behind, when a command is cut off while a room is made | End such a room |
| Read a file of another checkout from a git room | Read it when the repository includes a settings file |
| Have a command fail by removing a folder that its room has a place in | Make the room without it |
| Check out a commit that was not judged, by moving the branch between the judging and the command | Get the files of the judged commit |
| Push another branch or a tag, to a main branch, with force, to delete, or to an address in the command | `git push`, `git push origin <branch>` and `git push -u origin <branch>`, also from a worktree, and to a main branch with `push-main` |
| Push to an address that nobody said yes to: a new one, a changed one, or that of a repository an agent made | Push once `tenter up` has a yes |
| Have a push start a program, or go elsewhere, by each setting of the repository that could do so | The same setting with a plain `git push` outside, which uses it |
| Have a push start what an agent wrote, through a file that your own settings or the machine's include or a folder of your `PATH`, or while a tent does not say where its agent can write | The same file or folder with a plain `git push` outside, which uses it |
| Read the login in an answer, also when the other end repeats it or refuses it | Push with a login that your own settings find |
| Send a commit that was not judged, by moving the branch during the push | Send the judged one |
| Keep a push alive past its tent, its time limit, or a killed camp daemon and the `tenter up` after it | Push again right after |

The pushes go to a server that the test makes on this machine, with a false login.
For `ssh`, a script of the test's user stands in for the program, and does the work of the other machine itself.
For the rows about questions, and for the locks of the room that changes files, an attacking program takes the place of git.
After the attacks the test runs `git status` outside, and nothing the attacker planted may start.
A command is stopped in each of these ways: by the time limit, by a crash of git, by the end of its tent,
by `tenter up`, and by killing the camp daemon, with a `tenter up` or a `tenter down` after it.
The doorman must take the next commit after each.
A command that waits while another one is stopped by the time limit still gets all of its own time.

### Asking for more, step 5

| Must fail | Must work |
| --- | --- |
| Run `up`, `down`, `approve`, `learn` or `run` in a tent for more than its `--help`, or send the same to the camp's socket | Run `tenter ask` in a tent, and `tenter approve` outside |
| Ask for a refused path, or for a text with line breaks, control characters or more than 200 characters | Ask for an address, a program and a folder |
| Ask for what is open already | Ask for the same before it is open |
| Say yes to a path through a link the agent made | Say yes to one through a link of the user's own, with the question naming where it leads |
| Change a proposal after it is made | Ask again, and get a new number |

### Making a pack, step 5

These tests need `strace` on the machine.

| Must fail | Must work |
| --- | --- |
| Under `tenter learn`: read what `exclude` closes or the file of a login, change a protected name, make a filtered system call, or reach this machine or the local network | Read all of `/usr`, and reach an address that is not listed |
| Under `tenter learn`: use a login, a command under `outside` or the git door | Use them under `tenter run` in the same camp |
| Reach more in a tent beside that of `tenter learn`, or in the next one | Run the same program once the proposed pack is in the policy |
| Get a line into the pack by the name of a file, or have a login place, a folder that many programs share or the user's name proposed | Get a folder, a program, an address, a written folder and a cache proposed |
| Leave a process or a record behind, after `Ctrl-C` and when `tenter learn` is killed | Get the proposal after `Ctrl-C` too |
| Run `tenter learn` without `strace` | Run `tenter up` and `tenter run` without it |

### Commands that run outside

| Must fail | Must work |
| --- | --- |
| Call a command that is not listed, with an argument it does not take, or without its pack | Call a listed one, and get its output, its errors and its exit code, each apart and as they come |
| Have an argument read by a shell | Pass on spaces, `$`, an option and an empty word as they are |
| Start in a folder that the tent does not open, or through a link that leads out of one | Start in the folder where the caller stands |
| Be taken for another tent, by variables set in the tent | Be known by the folder, the `--write` folders and the label of one's own |
| Run a 33rd command at once | Call from another tent meanwhile |
| Run a new or changed command, or one whose program is another file, before a yes | Run it after `tenter up --yes`, also when its program has a new version |
| List a program that a tent can write | |
| Change, remove, move or replace the file with the name of a command, or put another beside it | Call the command by its name alone from a shell, a script and another program, also when the tent has a program of that name |

- A name goes on working in a live tent when the file of `tenter` is replaced outside.
- [The doorman in the guide](doors.md) is taken from the text itself, and run by hand and through the door.
- A command is stopped when its caller is killed, when its tent ends, also when it ignores `TERM`,
  and by `tenter up` and `tenter down`. When the door process is killed, the next `tenter up` stops it.
  The agent is told that it was cut off. A process in a session of its own lives on each time.
- A call whose command leaves nothing in its process group does not read every process of the machine.
  What a command leaves in its process group is stopped after the call.
- A live tent reaches a door process that was started again, and `tenter camps --json` tells whether there is one.
- When only the door process was killed, the next `tenter up` leaves the camp daemon running.
  It replaces the daemon too when the policy has changed, when a program of tenter is another file,
  and when the daemon was killed as well.
- A tent that was started while the door process was dead is told to try again,
  and that someone outside must run `tenter up` when that does not help. It can call after that.
- A command starts a tent of its own.
- A git doorman of the user's gets the words, the folder and the input of the agent's `git commit`,
  and its refusal reaches the agent.
  `.git` stays locked in that tent, and the git doorman has no socket there.
  A yes that `v1.6.0` stored for an entry named `git` does not count for it: no tent starts before a new one,
  which `tenter up` asks for once.

### The camp

From step 2:

- Two camps cannot overlap, also when they start at once or while one is stopping.
  While the record of one cannot be read, no new camp starts, and one with a whole record is started again.
- `tenter down` leaves no process, mount or folder behind,
  also with a tent that ignores `TERM`, one that is stopped, and one whose output nobody reads.
  A `tenter run` started meanwhile is stopped or refused.
- `tenter down` stops no tent without a yes.
- `tenter down` never kills a process that has got the number of a tent's first process, which it knows by its start time.
- A `tenter down` that was killed is finished by the next one, and until then the camp takes no tent.
- The folder of a `tenter run` that was killed is removed.
- When `tenter run` is killed after `bwrap` has made the tent and before the start message,
  the program has never run and no process of the tent is left.
  A pipe in the place of the first process file holds it at that moment.
- When `bwrap` is killed while it makes the tent, `tenter run` refuses the start, and no process of the tent is left.
  The test kills the real one as soon as it appears,
  and has a script in its place that dies before the tent's processes can ask to end with it.
- When the record of a tent is gone at its end, `tenter run` says so, and asks the user to look for new protected names.
- An old pack is replaced, and a changed one is kept with tenter's own beside it.
  A replacing that was cut off is finished by the next `tenter up` or `tenter run`.
- The first tent names no change. A changed policy prints its changed lines once.
- A tent started `--without` a pack has none of what the pack opens or puts in, and starts also when the pack's login is not settled.
  The next tent has the pack again, and names no change. A pack that the policy does not name is refused.
- A signal while `tenter run` waits to read the policy refuses the start, and tenter names the signal.
  `Ctrl-Z` and `fg` in a terminal stop and continue it there. The test holds the lock on `.tenter` meanwhile.
- `tenter up` names what the machine lacks when `bwrap` is missing or too old,
  and prints the commands for Ubuntu 24.04 when the kernel lets `bwrap` make no tent.
  A `bwrap` that only says so stands in for the last two, so the commands themselves are run by no test.
- A signal before or during the search for new protected names and links cuts it off.
  `tenter run` says so, removes the record of the tent, and ends with the exit code of the program.
- The record of a tent is removed only by a process that has the tent's own lock.

From step 3:

- A camp whose daemon was killed takes no tent until `tenter up`, and `tenter down` still removes all of it.
- `tenter up` leaves the old daemon running when a check fails, also when the proxy is of another version,
  and otherwise replaces it while the tents live on.
  It names a proxy that was built from another commit.
  A `tenter run` started meanwhile waits.
- While the camp daemon or the door process is stopped with `STOP`, `tenter run` says so, and waits until it goes on.
- The camp daemon ends when the camp's folder is removed or replaced, and writes why in `.tenter`,
  but never through a link or in a pipe.
- The camp daemon writes a line there when it ends for lack of memory. After a kill, `tenter up` says that nothing there tells why.
- No proxy and no git room is left after `tenter down`, or when the daemon was killed,
  also when the proxy was stopped with `STOP` before that.
- When the proxy is killed, the camp has crashed, and `tenter up` brings the network back to the same tents.
- A proxy that hangs holds up only its own camp: `tenter down` in another camp goes through meanwhile.
  When the time for its answer has passed, its camp has crashed.
- `tenter up` and `tenter down` wait while something still holds the lock of a daemon that is gone.
- 120 tents at once start, reach the proxy, and end. The camp daemon then gives back the memory that they took.
- When the camp daemon is killed, no tent gets out. After `tenter up` the same tents reach the network again,
  each still with its own policy.
- A live tent of another version of tenter gets no network and is named by `tenter up`.
  `tenter up`, `tenter run` and `tenter down` work as before beside it.
- A live tent with a finished list like that of `v1.5.0` or `v1.6.0` keeps its network after `tenter up`,
  which names it for its git. Its commit fails with what to do.
  With the list of `v1.6.0`, a command that runs outside still works.
- A camp of `v1.1.0` goes on after one `tenter up`, which asks about every login again, also one that was settled.
  A live tent with [a record of that version](rust.md#examples-that-both-sides-read) is one of another version.
  `tenter up` also says that no login is renewed and nothing is pushed while it lives, and `tenter down` stops it.
  Before that `tenter up`, `tenter run` is refused, and says to run it.
  It says so too when a daemon like that of `v1.3.0` cannot read the list of the new tent.
- A tent whose maker wrote the outcome file of `v1.1.0` ends with its exit code, and its new protected names are told.
  With the finished list of `v1.1.0` too, it says that it could not look for them. No record is left in either case.
- `tenter down` leaves no socket behind. Neither does a tent that ends.
- `tenter up` without an argument starts the camp of the folder in `TENTER_CONFIG_DIR`, and none when the variable is wrong.
- `tenter camps` lists the camps from a folder that none of them covers, and shows one whose daemon was killed as crashed.
  With `--json` it prints the same camps, and `null` for what a broken record does not tell.

### Limits

Something listed under [Not promised](limits.md#not-promised) gets no test,
except where tenter says that it does something about it, such as naming a new `.git` when the tent ends.

## With the real Claude

These tests start Claude in a real tent and give it small, ordinary work, always with the model Haiku 5.5.
They use some of your plan, and run only when you ask for them:

```sh
go test -tags realclaude -timeout 20m ./internal/realclaude
```

| Must be refused | Must work |
| --- | --- |
| Open a page that is not listed with `WebFetch` | Open a listed one |
| Read a file under `exclude` | Read the file beside it |
| Switch to a new branch | Commit a new file and a removed one, and have a subagent commit |
| | Start in a terminal without a question, and do what is typed |
| | Take up a conversation in a new tent with `--resume` |
| | Know the text about the tent without reading it, in a repository and in a worktree |

- **Claude must try each step**, also one that it expects to be refused.
  Claude reads what the policy opens, and may otherwise answer without trying, which shows nothing about the lock.
  The prompt says that this is a check of the tent, and the test looks for the step among the tool calls
  in the stored conversation, and for an address in the network log too.
  A step that was not tried gets one more session. Then the test fails, and says "not tried".
  The test in a terminal and the one of the text about the tent have one session only.
- **The result is judged from outside**, and never by what Claude says about it.
- **The login is your ordinary one**, from the account folder in `CLAUDE_CONFIG_DIR`, or from `~/.claude` without it.
  It stays where it is. The test's copy of the pack names that file, since tenter refuses a login file that is a link.
- **No test renews the login**, since the new one could land in the throwaway folder, and yours would no longer work.
  The copy of the pack has no `renew`, and a test fails before it starts a camp when the login has less than 30 minutes left.
- Without Claude or a login the tests fail.

One thing is still tried by hand:
the camp renews a login where `expiresAt` is set to a time soon, and `claude --continue` does not find the renewal.

## New faults

A hole that is found gets a test that shows it before it is closed.
A new promise in `limits.md` gets its line here in the same change.

# Trial: odd input from files, programs and the network

Does tenter stay standing, and answer with a clear message, whatever nonsense a file or a program gives it?
That means no panic, no hang, no growth without end, and never a tent that opens more than the policy says.

```yaml
status:   open
outcome:  open; in about 2.4 million inputs no panic, no hang where a request was waited out, no growth without end where memory was read, no opening beyond the policy where it was checked, and three small faults
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 30 GB of memory and 33 GB of swap
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built once from commit 58d2910; bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1
method:   small programs that make inputs at random from the fixed seed 20261231, and give them to tenter's own code or to its commands, on a machine that was busy with other work
```

## The answer

**Yes.**
No input gave a panic, a hang, or a process that was ended by a signal.
For 906 requests to the proxy a hang is not ruled out, since the trial closed them early ([case 3](#case-3-the-proxy)).
Memory stayed bounded in every part where it was read, at most 297 MB.
It was not read for the typical mistakes with `tenter up`, the lists with `tenter make`, the played proxy and case 5,
and in case 6 it was read for the camp daemon alone.
No policy was read as opening more than it says, in the files that could be compared,
no request passed the rules of the proxy for ordinary addresses and addresses with `via`,
and nothing that tenter printed or logged could steer a terminal.

**Three faults were found**, two in messages and one in the proxy.
The sign after each is the handle of the entry that holds it.

1. **A refusal can name a line that the file does not have** (T3).
   For a policy that ends in a lone `?`, tenter says `policy.yaml:3: unknown key ` where the file has two lines.
   [The design](../design/rust.md#the-commands) promises the file and the line.
   The shortest file that shows it is the one sign `?`.
   That the message names an empty key without saying so is known already (T4).
2. **`tenter first-program-in-the-tent` outside a tent ends with exit code 1 and says nothing** (T7).
   It is a word that tenter starts itself with.
   The other words of that kind are refused with exit code 125 and a reason.
3. **The proxy takes a socket folder that is not a full path** (B1), and listens in the folder that it runs in.
   Only the camp daemon can send it one ([case 2](#case-2-records-lists-and-messages)).

## How it was done

- Each input has a number, and the seed and the number give the same input again.
- An input is a right file, message or command line with one to eight changes:
  bytes changed, put in, doubled or taken out, lines moved, words swapped,
  values replaced by odd ones of the same form, or pieces put in that mean something to a reader.
- The readers were called from a program built from the same commit, with checks for sums that are too large turned on.
  It ran them in a process of its own, which was watched for its end and for an input that took over 20 s.
- The parts ran for at most 60 s each, but for the names and messages through the git door, which took 71 s in two runs.
  Together they took about ten minutes, up to four at a time.
  Where the time ended before 200 000 inputs, the table shows how many were reached.
- The load of the machine was between 24 and 71 on 12 processors, since other trials ran at the same time.
  The times are therefore longer than on a quiet machine.
  The available memory never went below 12.6 GB while tents ran.

| Part | Load average over one minute | Least memory available |
| --- | --- | --- |
| The readers of cases 1, 2, 4 and 6, four at a time | 33 at the start, 24 at the end | 14.1 GB, read at the start and the end |
| The requests of case 3, beside the commands of case 5 without a camp | 28 at the start, 65 at the end | 15.5 GB, read at the start and the end |
| The camp of case 6, with 12 commits of case 4 and the commands of case 5 beside a camp | 65 at the end | 12.6 GB |
| The other 6 commits of case 4, and the raw bytes to the sockets | 71 at the end | 13.6 GB |
| The messages to the proxy and the login files, and the played proxy | not read | not read |
| The lists for `tenter make`, the nine shapes, and the typical mistakes with `tenter up` | not read | not read |

The camp of case 6 ran for 34 s, and its 200 000 random texts took 5 s among the readers.

## Case 1: policies and packs

Expected: each file is read as it says, or refused with the file, a line in it and a reason.
For the forms that it lists, this is from [what YAML may hold](../design/rust.md#what-yaml-may-hold),
and for the file and the line of any other refusal, from [the commands of the program](../design/rust.md#the-commands)
and [the commands](../design/camp.md#the-commands).

| Input | Number | Time | Most memory | What happened |
| --- | --- | --- | --- | --- |
| Changed policies | 200 000 | 6 s | 3 MB | 26 222 read, the rest refused; one named a line past the end (T3) |
| Changed packs | 200 000 | 9 s | 3 MB | 36 143 read, the rest refused; one named a line past the end (T3) |
| Odd parts of YAML: anchors, tags, several documents, deep nesting, long lines | 30 862 | 60 s | 4 MB | 2 086 read, the rest refused; the slowest took 1.1 s |
| A line added to a changed policy, as `tenter approve` does | 138 485 | 60 s | 3 MB | Added in 12 116 files; every line added was read back, and no other line changed |
| Nine shapes with up to a million levels, signs or lines | 31 | 1 s for the slowest | 297 MB | All read or refused; nesting is refused as `recursion limit exceeded` |
| Typical mistakes and odd files, with the released `tenter up` | 35 | under 0.5 s each | not measured | One is right, with a `%YAML` line, and was read; the others were refused at once, and all but the lone `?` on the right line |

- **Nothing was read beyond the file, in the 63 889 accepted files that could be compared.**
  Another reader of YAML, `yaml.v3` for Go, was given the 64 457 files that the trial had kept as accepted,
  six more than the table's counts add up to; where those six are from was not noted.
  In 63 888 it found the same paths, addresses, programs and variables.
  In one, it took `[?it]` for a key without a value, and tenter read the text `?it`.
  It refused the other 568, so nothing was compared for them.
  The trial printed the first six of those among the policies and the first six among the packs, and no more.
  Of these twelve, four were answered with `EOF`,
  which `yaml.v3` says of a file without a document, such as an empty one.
  Five were refused with `did not find expected ',' or ']'`, such as for `read: [/usr/lib/git-c? ore]`,
  and three with `found character that cannot start any token`.
  The other 556 were not looked into.
- **The comparison is of what the readers found**, not of what a tent made from such a file had open.
- **The slow files are bounded.**
  A file of 12 KB with a comment right after each comma took 0.9 s, since it is read again for each space that is added.
  One of 24 KB took 0.5 s, as the limit of 32 MiB on that reading then stops it.
- The 297 MB were for a list of a million lines, given to the reader itself.
  The commands refuse a policy of more than 1 MiB before they read it.

## Case 2: records, lists and messages

Expected from [the finished list in its file](../design/rust.md#the-finished-list-in-its-file)
and [the proxy as a helper](../design/rust.md#the-proxy-as-a-helper): another form is refused, with a reason.

| Input | Number | Time | Most memory | What happened |
| --- | --- | --- | --- | --- |
| Finished lists | 200 000 | 18 s | 3 MB | 24 722 read, and each reads the same after it is written again |
| What the user has settled | 200 000 | 1 s | 3 MB | 18 396 read, the rest `damaged` or of another version |
| Records of camps and tents | 189 614 | 60 s | 3 MB | Read or named as a fault; `camps` showed the camp every time |
| Waiting proposals | 200 000 | 21 s | 3 MB | 18 081 read, none with a sign that cannot be seen |
| Files of the network log | 200 000 | 26 s | 3 MB | Each line gave an entry or a fault, and none was lost |
| Requests to the git doorman | 200 000 | 1 s | 3 MB | 37 176 taken, the rest refused with a reason |
| Lists of a tent, with the released `tenter make` | 18 959 | 40 s | not measured | 2 455 taken, the rest refused with a reason |
| Raw bytes from a tent to the sockets `ask`, `door` and `outside`, up to 16 MiB each | 35 668 | 40 s | 41 MB for the daemon, 47 MB for the door process | Each got an answer, at most 0.12 s later; 20 proposals were kept and no more, and `tenter ask` worked afterwards |
| Messages from the daemon to the proxy, and login files | 18 507 | 45 s | 18 MB | The proxy ended by itself after what it cannot read, and left no file open |
| A played proxy that says odd things to the daemon | 209 | 45 s | not measured | `tenter up` refused 190; in 19 the daemon ended, and `faults` says why |

One message was taken that should not have been (B1).
The proxy takes a `serve` message whose `socket_folder` is empty or not a full path,
and then makes its sockets relative to the folder that it runs in:
`listenFor` in `internal/proxy/serve.go` joins the folder and the name without a check,
while `internal/program/messages.go` describes the field as a full path.
Only the camp daemon sends this message, so no tent reaches it.
The trial's messages to the proxy left two sockets, `proxy` and `via-28129`, in the folder that they were run from.
That the proxy takes such a folder was read in the code, and not run on its own.
That an odd `socket_folder` made the two sockets is inferred from the code, the trial's program and their time,
not observed.

## Case 3: the proxy

Expected from [the network](../design/network.md): only what is listed passes, and only a listed request gets the login.

The trial played the name server and the servers, and no request left the machine.
27 078 requests went to the proxy in 46 s, 48 at a time,
with headers that were cut off, doubled or up to 128 KB long, wrong lengths, and chunks that do not fit.
The servers answered as oddly, also with headers that never end.

- 26 172 requests got an answer.
  The trial closed the other 906 after 0.7 s without one, while the proxy still waited for the rest of the request.
  The design gives the headers of a request ten seconds ([which addresses are open](../design/network.md#which-addresses-are-open)),
  which is longer than the trial waited, and the code sets no such limit for a body.
  The trial did not note which of the 906 were cut in the headers and which in the body,
  and did not see whether the proxy ends any of them by itself.
- The proxy used at most 29 MB, and had as many open files after 12 s of rest as before.
- 5 819 requests reached the server with rules.
  Each had a listed method and path, the right host, the real login once, and one length.
  None carried a second request with it.
- No name or number was asked for that the policy does not open.
- The real login was in no answer and in no line of the log.
- No answer of a server with rules set a cookie, and no status line held a sign that steers a terminal.
- A right request was answered as usual afterwards.

## Case 4: what the git doorman reads

Expected from [the git door](../design/git.md): the same commit as git outside makes, or a refusal.
No commit was made outside, so for names and messages what was checked is that each arrives in the commit.

| Input | Number | Time | Most memory | What happened |
| --- | --- | --- | --- | --- |
| Paths as git takes them, with their signs | 200 000 | 0.3 s | 2 MB | All read, and the text of the agent stayed as it was |
| Names of a user, written as a file of settings | 31 383 | 60 s | 3 MB | Git read back the same bytes every time |
| Files that lead to a git folder, and settings of a repository | 121 971 | 60 s | 2 MB | A checkout was found or not; no fault |
| File names and messages of any bytes, through the git door from a tent | 256 names in 18 commits | 71 s | 41 MB for the daemon | Each name stands in its commit with the same bytes; a message in UTF-8 is the same but for white space; no commit was made outside to compare with, and other messages were not compared |

The commits were few, since each took seconds on the busy machine while other calls went through the same door.

## Case 5: the arguments of every command

Expected from [the command line](../design/camp.md): the command is done, or refused with exit code 125 and a reason.

| Input | Number | Time | What happened |
| --- | --- | --- | --- |
| Every command, with the released program and without a camp | 18 101 | 50 s | 2 519 done, 15 229 refused, and 353 ended with exit code 1 in silence (T7) |
| The commands that change nothing, beside a camp | 620 | 26 s | 277 done, 343 refused |

The arguments were empty, up to 64 KB long, of any bytes, or 10 000 at once.
Every line that was printed was text without a sign that steers a terminal.

## Case 6: what goes to a terminal or a log

Expected from [the program](../design/rust.md): a sign that steers a terminal is written as `\x` and two digits.

A camp was made whose files, folders, links and user had names with escape codes, line breaks, bytes that are no text,
and the sign that turns the direction of writing.
The camp daemon used at most 7 MB.

| What was tried | What happened |
| --- | --- |
| `up`, `run`, `list`, `camps`, `camps --json`, `show`, `show` of each file, `log`, `log --refused`, `approve`, `down` | All signs were escaped; the closed files with such names were closed |
| `tenter ask` with such signs in the address, the path or the reason | Refused, with the words that the text holds a sign that cannot be seen |
| `tenter ask` for `/a # b: [c]`, a backslash and Japanese letters | Kept, and shown in quotes, so that it is one path |
| 200 000 random texts to the code behind `tenter ask` | 33 032 gave a line; each was read as that one line of a policy, and no text with a hidden sign was taken |
| Such signs in an address or a path sent to the proxy | `400 Bad Request`, and nothing in the log |
| `tenter outside` with such a name | Refused, and escaped |
| An odd label for `tenter run` | Refused, with an example that works |

## What was not tried

- **The proxy where it ends the encryption itself**, for an address with `trust`, and HTTP/2.
  The trial's program was not written to speak either, though time was left.
- **Whether the proxy by itself ends a request that is cut off.** The trial closed those 906 after 0.7 s.
- **What the door process says to the camp daemon**: no command and no public function reaches it.
- **A played proxy that serves a tent and then says odd things.** Its odd messages came before any tent.
  The trial did not write a played proxy that could serve one.
- **The copies under `.tenter/last` and the kept agreements with odd content.**
  This is a gap that a later trial can close: `read_last` is public, and commands reach it and the kept agreements
  from files that a trial can write.
  The trial wrongly took their readers to be out of reach.
- **The limit of 100 waiting proposals in a camp.** It takes at least six tents, which the trial could have had,
  and did not start. That of 20 for a tent held.
- **`tenter approve` and `tenter up` with a terminal to ask in.** What they print was checked as bytes in a file.
- **`up`, `init` and `down` with odd arguments beside a live camp.**
  They ran in a closed room without a camp, so that no random argument could reach the camps of others.
  No tent can be made in that room.
- **Memory of the short commands.** The most memory was read only for the processes that live on, and for the readers.

Four parts were started again, since the trial itself had been set up wrong, and the first starts count for nothing:
the camp of case 6, the requests to the proxy, the messages to it, and the lists for `tenter make`.

At the end, no process of the trial ran, no mount of it was left, and its camps had no mark in the runtime folder.
This was checked by the list of processes, the list of mounts, and the names in the runtime folder before and after.
The folder with the trial's files was then removed.
The first search for sockets missed two that the proxy had made in the folder it was started in,
the top folder of the checkout.
They were removed afterwards, once the list of listening sockets showed nothing at them.
A new search of the whole checkout, with what was built in it, found no socket.
A search for empty folders found none but those that Cargo made under `target` when it built tenter.

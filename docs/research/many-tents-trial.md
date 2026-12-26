# Trial: many tents with one proxy, and the rules for files

Can 120 tents run at once with one shared proxy, and can `bwrap` make the rules in [paths.md](../design/paths.md)?
This follows [the trial of a whole tent made by `bwrap`](bwrap-tent-trial.md), which had two tents at most.

```yaml
status:   open
outcome:  open; yes to both on this machine, with a limit for each tent in the proxy and two checks the design lacks
date:     2026-12-25
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory and 34 GB of swap
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, Go 1.26.8, curl
method:   the script and the Go program at the end, on throwaway folders; 60 cases, some of them run again
```

## Answers

| Question | Answer | What the design must change |
| --- | --- | --- |
| 1. How many tents does the machine take? | 120, and nothing stopped them. One more takes about 15 ms and 3.5 MB | Nothing |
| 2. Is one proxy enough? | Yes, for speed. But one tent can take all its open files, and then the others wait | Give each tent a limit of connections in the proxy, and limit how much of an unread answer the proxy keeps |
| 3. Do tents go on when the proxy starts again? | Yes, all 60, without a restart. An answer under way is cut off | Say that the folders of the sockets are kept and never made anew |
| 4. Does each tent's own socket tell who asks? | Partly. A tent cannot reach another's socket by itself, but the other tent can lend it out | [limits.md](../design/limits.md) already says that two such tents can lend each other what they have. Left to change, since they leave out this exception: the table in [camp.md](../design/camp.md#a-tent), which says that two agents cannot reach each other's servers, and the line in limits.md that another tent cannot open a page a tent serves |
| 5. Can a closed folder give "Permission denied"? | Yes, with a cover of mode `000` | Nothing; [plan.md](../design/plan.md) can name the cover |
| 6. Can a folder above a lock be held, and files still move? | Yes, with the holding mounts under the mount of the worktree | Nothing; [plan.md](../design/plan.md) can name the order |
| 7. Is a link put in at the last moment refused? | Partly. Yes for what is opened, no for the place it is mounted on | Check where each lock landed before the program starts. Also reword the rule in [paths.md](../design/paths.md#links) that a link put in while tenter makes the tent stops the start, or make a check stop the start then |
| 8. How long does the check take, and how many places can a tent hold? | 0.03 to 0.4 s for 200 000 files already in memory. Just under 3000 places | [camp.md](../design/camp.md#the-check-before-the-start) already stops the start when the list has more places than `bwrap` takes. Missing is a warning well before that: 1000 places add almost a second to each start, and 2900 add 7 seconds |

## How it was done

- Each tent had its own user, network, process, IPC and host name namespaces,
  `/usr` read-only, its own `/tmp`, `/proc` and `/dev`,
  a hub of ten worktrees read-only, one worktree writable, and that worktree's locks and held folders.
- In each tent ran the relay, on `127.0.0.1:3128`, and either `sleep` or a stand-in for the agent that asks through it.
- The proxy had one socket file for each tent, each in a folder of its own, mounted read-only at `/run/doors`.
- The proxy passed requests on to a test server on the same machine, over encrypted connections.
  *Short* is a request the proxy can read, answered with 1 kB on a kept connection.
  *Tunnel* is the same on a new encrypted connection each time, which the proxy cannot read.
  *Long* is an answer of one line of 100 bytes every 20 ms, as from a model.
- `bwrap` was started with an empty environment. There was no filter for system calls and no terminal.
- Tents, proxy, server and clients shared the 12 processors,
  so the figures for speed are too low for the proxy, not too high.

**What else ran.** The machine was in daily use: a desktop, a browser, editors, other agents, and two other trials.
The load of the last minute stands in the tables.
Between cases it also holds the load of the case before.
The processes ran in a group that may use at most 8 GB of memory. They came nowhere near it.

## 1. How many tents does the machine take?

| Case | Tents | Last one started, five times, ms | Memory of all programs | Memory in the kernel | Free on the machine | Load |
| --- | --- | --- | --- | --- | --- | --- |
| | 0 | | 106 MB | 13 MB | 21.9 GB | 1.94 |
| 1.1 | 1 | 16, 16, 15, 14, 14 | 109 MB | 13 MB | 21.9 GB | 1.94 |
| 1.20 | 20 | 14, 15, 15, 16, 14 | 158 MB | 31 MB | 22.0 GB | 1.95 |
| 1.60 | 60 | 17, 15, 14, 17, 17 | 264 MB | 67 MB | 21.8 GB | 1.95 |
| 1.120 | 120 | 13, 15, 13, 17, 15 | 419 MB | 123 MB | 21.6 GB | 2.11 |

- Expected: the time and the memory for each tent stay the same as the number grows. They did.
- The time runs from before the search for locks until the relay listens. The worktree had 200 files.
- **Each tent cost about 3.5 MB**: 2.6 MB for its programs and 0.9 MB in the kernel, from 20 tents to 120.
  Shared pages counted once, the relay took 1.1 MB, `sleep` 1.3 MB and the two processes of `bwrap` 0.3 MB.
- The memory is that of the group the trial ran in.
  At zero tents it holds the proxy, the server and the program that ran the trial.
- **120 tents started without waiting for each other** were all ready after 724 ms, at a load of 3.47 (1.5).
- Nothing stopped it. Free memory never came near the 6 GB where the trial was to stop, and more than 120 were not tried.
- In the samples the script took between these cases, other programs used about one processor or less.

So the tents do not decide how many agents the machine takes. The agents do, and no agent was measured.

## 2. Is one proxy enough?

Each case lasted 6 seconds. Expected: no errors, and long answers that come without a delay one can notice.

| Case | Tents and what they asked for | In a second | Median, ms | 99 %, ms | Slowest, ms | Proxy: memory | Open files | Processors used | Machine busy | Load before |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| short.1 | 1, short | 9 200 | 0.10 | 0.31 | 3.3 | 17 MB | 128 | 0.8 | 31 % | 16.0 |
| short.20 | 20, short | 24 963 | 0.74 | 2.0 | 8.5 | 20 MB | 177 | 4.0 | 75 % | 11.6 |
| short.60 | 60, short | 23 069 | 2.5 | 7.0 | 22 | 28 MB | 308 | 3.1 | 86 % | 13.4 |
| short.120 | 120, short | 25 010 | 4.6 | 13 | 26 | 38 MB | 535 | 3.2 | 88 % | 12.0 |
| tunnel.1 | 1, tunnel | 1 076 | 0.85 | 1.7 | 6.8 | 17 MB | 144 | 0.2 | 19 % | 14.6 |
| tunnel.120 | 120, tunnel | 4 912 | 21 | 70 | 196 | 49 MB | 1 162 | 1.3 | 94 % | 17.5 |
| stream.1 | 1, long | 50 lines | 0.26 | 0.68 | 0.7 | 17 MB | 139 | 0.01 | 5 % | 13.7 |
| stream.20 | 20, long | 1 000 lines | 0.18 | 0.45 | 0.6 | 19 MB | 197 | 0.05 | 9 % | 14.5 |
| stream.60 | 60, long | 3 000 lines | 0.26 | 0.59 | 1.3 | 27 MB | 368 | 0.1 | 14 % | 13.7 |
| stream.120 | 120, long | 6 000 lines | 0.59 | 1.7 | 3.2 | 49 MB | 945 | 0.2 | 20 % | 17.3 |
| stream4.120 | 120, four long each | 24 000 lines | 0.24 | 2.2 | 28 | 73 MB | 1 488 | 0.7 | 37 % | 14.7 |
| stream4.120.http2 | the same, HTTP/2 to the server | 24 000 lines | 0.44 | 1.7 | 4.6 | 45 MB | 608 | 0.4 | 31 % | 14.6 |

- No request failed. For long answers, the times say how late each line reached the agent.
- For short and tunnel, each tent asked again as soon as it had its answer. 120 agents do not do that.
  The number in a second stopped growing at 20 tents, with the machine then 75 % busy or more.
- The nearest to real use is 480 long answers at once.
  They used less than one processor, and the slowest of 144 000 lines was 28 ms late.
- With HTTP/2 the proxy held 2 connections to the server at the end, for all 480 answers.
- Tunnels were not measured with 20 and 60 tents.
- **The proxy's memory and open files include what earlier cases left in it.**
  In this table it was new only for `short.1` and `stream4.120.http2`, and in the next one for
  `bad.none`, `bad.stall.http2`, `bad.hold.few` and `bad.hold.limit`.
  Otherwise it ran on from case to case, with connections from the cases before still open,
  so a figure can be higher than the case alone needed.
- 120 tents with four long answers each need about 120 + 2 × 480 = 1080 open files, against 1 488 in the table.
  The same orders gave 305 open files with a new proxy (case 3.1),
  and 405 from a proxy that had already served them once (case 3.4).
- So 73 MB and 1 488 files against 45 MB and 608 files is no clean comparison of HTTP/1 and HTTP/2:
  only the proxy with HTTP/2 was new.
- Other programs were busy just before some cases, in percent of one processor:
  about 540 before `short.20`, about 370 before `stream4.120.http2`, mostly a browser and git,
  and about 170 before `stream.20`.
  Before the other cases of this table they used about 130 or less.
  Each figure is one sample taken before the case, not a figure for the whole case.

### Does one misbehaving tent slow the others?

There were 60 tents. In all but the last two cases, each of the 59 others read one long answer,
and asked for a short one ten times a second.
In the last two they asked through new tunnels ten times a second instead, with no long answer.

| Case | What the last tent did | The others: long, 99 % and slowest, ms | The others: requests, median, 99 % and slowest, ms | Proxy: memory | Open files | Load before |
| --- | --- | --- | --- | --- | --- | --- |
| bad.none | The same as the others | 0.4 and 5.3 | 0.25, 28 and 37 | 29 MB | 293 | 12.4 |
| bad.hammer | Asked on 64 connections as fast as it could | 2.9 and 8.7 | 1.6, 11 and 24 | 42 MB | 538 | 10.7 |
| bad.stall | Asked for 200 endless answers, and did not read them | 7.1 and 122 | 0.26, 38 and 57 | 85 MB | 1 003 | 11.3 |
| bad.hold | Held 5000 connections open | 1.3 and 13 | 0.25, 6.8 and 11 | 146 MB | 5 721 | 9.6 |
| bad.stall.http2 | As `bad.stall`, with HTTP/2 to the server | 6.1 and 14 | 0.36, 13 and 26 | **874 MB** | 386 | 9.0 |
| bad.hold.few | As `bad.hold`, and the proxy may have 4096 open files | | 33, **6297 and 6298** | 58 MB | 4 096 | 4.2 |
| bad.hold.limit | The same, and the proxy lets each tent have 256 connections | | 4.7, 45 and 69 | 26 MB | 438 | 3.5 |

- **A tent that only asks a lot does little harm.** The others got every answer they asked for.
- **In `bad.stall` and `bad.hold` the others lost no answers either.**
  With 200 unread answers, the slowest line of a long answer was 122 ms late and 99 % came within 7.1 ms,
  against 5.3 and 0.4 ms in `bad.none`.
  With one run of each case, the trial does not show whether the unread answers caused that.
- **A tent that takes all the open files stops the others.**
  They got 177 answers in 6 seconds, against 3540 with the limit, and most waited until the bad tent let go.
  The times count answers, not tents: the 59 others got about three answers each, against 60 with the limit,
  so a few quick answers, likely from before the files ran out, give a median of 33 ms; 95 % is 6295 ms.
  The script sums over the tents, so that most of them waited is only what the totals suggest.
  This machine allows a program 524 288 open files, so one tent must try harder here.
  Another machine may allow far fewer.
- **The limit for each tent worked.** The bad tent got 256 connections and `503` for the other 4744.
- **With HTTP/2, unread answers fill the memory of the proxy**: about 4 MB for each here.
  This is how the HTTP client of Go works unless told otherwise. A limit of connections alone does not stop it,
  since 200 answers are fewer than 256.
- The slowest answers in `bad.none` are as slow as in most of the others,
  so a difference of some tens of ms there says little.
- The memory and open files here carry over between cases too, as said under the first table.
- Just before these cases, other programs used, in percent of one processor,
  about 370 before `bad.stall.http2`, about 150 to 210 before `bad.none`, `bad.stall` and `bad.hold`,
  and about 130 or less before the others, each in one sample.

## 3. What happens when the proxy stops and starts again?

60 tents each read a long answer and asked for a short one ten times a second, for 8 seconds.
The proxy was stopped after 3 seconds and started again 2 seconds later.

| Case | What was done | Expected | What happened | Load before |
| --- | --- | --- | --- | --- |
| 3.1 | Nothing | No errors | No errors | 6.33 |
| 3.2 | Stopped with `TERM` | All go on | All 60 went on, the last one 155 ms after the start. The sockets answered after 13 ms | 5.67 |
| 3.3 | Stopped with `KILL` | All go on | The same: all 60, the last one after 154 ms | 4.95 |
| 3.4 | Nothing, afterwards | No errors | No errors, and the tents were the 60 from the start | 4.33 |
| 3.5 | The folders of the sockets were moved away and made anew | Not known | **None of the 60 tents went on** | 3.45 |

- Each of the 60 long answers under way was cut off with an error, in both 3.2 and 3.3. The agent must ask again.
- While the proxy was down, the relay answered `503 The proxy is not running`.
  In the earlier trial it hung up without a word, so a relay that says this is worth having.
- The socket files are still there after a stop, also after `TERM`.
  The new proxy must delete each one before it listens on the same name, and leave the folder as it is.
- Just before each case, other programs used about one processor or less, in one sample each.

## 4. Does each tent's own socket tell the proxy which tent asks?

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 4.1 | 60 tents asked 114 009 times, all at once | Each answer names the right tent | Every one did, here and in the cases of questions 2 and 3 where the proxy could read the request. The load before was 11.00 |
| 4.2 | A tent with the socket of `t1` looked for sockets | Only its own | Only its own, and the proxy took it for `t1` |
| 4.3 | It said in the request that it was `t2` | Taken for `t1` | Taken for `t1`, since the proxy replaced the line |
| 4.4 | It asked through the path the socket of `t2` has outside | Refused | Not there |
| 4.5 | It asked through `/run/doors/../t2`, and listed the processes | Refused | Not there, and it saw only its own processes |
| 4.6 | The tent of `t2` helped: it ran a relay on a socket file in a worktree both could write in | Not known | **The proxy took the first tent for `t2`** |

Case 4.6 needs both tents to work together.
It also shows that a network for each tent does not keep them apart when they share a folder they can write in:
[camp.md](../design/camp.md#a-tent) says that two agents cannot reach each other's servers, and this is an exception.
It matters most when `--write` or another account gives the two tents different rights.

## 5. Can a closed folder give "Permission denied"?

`private` lay in the writable worktree and held `key.txt`.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 5.1 | No cover: list, read, enter and write | Works | Worked |
| 5.2 | `--ro-bind` of an empty folder with mode `000`: the same | Permission denied | "Permission denied" for list, read and write, and `cd` failed. The name was still seen |
| 5.3 | The same cover: change its mode, rename, delete, unmount | Refused | Read-only, busy, busy and refused |
| 5.4 | The same cover: read as root of a new user namespace | No secret | Becoming root in the new namespace was refused, so this says nothing about the cover |
| 5.5 | `--perms 0000 --tmpfs`, then `--remount-ro` on it: all of the above | As 5.2 to 5.4 | The same |
| 5.6 | Outside, afterwards: read `key.txt` | Works | Worked |

`unshare --user` alone succeeds in such a tent, without capabilities,
as [the earlier trial](bwrap-tent-trial.md) found in its section 3.
Reading the folder from there was not tried.

Both covers work. The first is made the same way as the cover of a closed file.
A plain `--tmpfs` has an open mode, which is why closed folders have looked empty before.

## 6. Can a folder above a lock be held in place?

**Yes.** The [`sandbox-runtime` README](https://github.com/anthropics/sandbox-runtime/blob/47408b1994099a3c42dbb849e95d225dbfabaf2b/README.md#mandatory-deny-paths-auto-protected-files),
under "Pinned directories (Linux)", describes holding mounts that lie buried under the mounts above them.
The order that worked is:

1. the hub, read-only, or the worktree itself;
2. each folder above a lock, mounted on itself;
3. the worktree, writable, **on top of those**;
4. the locks.

Linux refuses to rename a folder that something is mounted on, also when that mount is hidden by another.
And since the tent sees the whole worktree through one mount, a file moves freely in it.
In the trial before, step 2 came after step 3, and each held folder was then a mount of its own.

`sub` and `pkg/app` held locks. Every move used `--no-copy`, so that `mv` could not hide a failed rename.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 6.1 | The old order: move a file and a folder out of `sub` | Refused | "Invalid cross-device link" for both |
| 6.2 | The new order: move a file out and back, make a hard link, move a folder from `sub` to the top and into `pkg/app` | Works | All worked, and the file was the same file |
| 6.3 | The new order: rename `sub`, `pkg/app` and `pkg`, and swap `sub` with a new folder | Refused | All busy |
| 6.4 | The new order: write to, rename and delete `.vscode`, read and rename `.env`, and write a plain file | Refused, but for the plain file | Read-only, busy and "Permission denied"; the plain file worked |
| 6.5 | Step 1 with the worktree itself: all of 6.2 to 6.4 | The same | The same |
| 6.6 | Step 1 left out: rename `sub`, and make a new `sub/.vscode/settings.json` | Not known | **Worked**, so the lock was gone around |

- Step 1 is needed.
  Without it, the holding mounts most likely land on folders `bwrap` makes in memory, not on the real ones.
- Each held folder takes one of the places in [question 8](#8-the-check-before-the-start-and-the-number-of-places).
- A change outside can still remove a lock, as the earlier trials found. That was not tried again.

## 7. Is a link put into a path at the last moment refused?

`box` was a folder in a worktree, and the link led to a secret folder outside.
The program opened the path with `openat2` and `RESOLVE_NO_SYMLINKS`,
and gave `bwrap` the open folder with `--bind-fd`.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 7.1 | `bwrap` alone, with a link in the path | The secret | The secret was read |
| 7.2 | `openat2`: a link as the last part | Refused | Refused |
| 7.3 | `openat2`: a link in the middle | Refused | Refused |
| 7.4 | `openat2`: no link | Works | Worked, and the open folder did not follow into the tent |
| 7.5 | The link was put in after `openat2` and before `bwrap` | The folder that was opened | The folder that was opened |
| 7.6 | 200 000 opens while the link was swapped in and out | Never the secret | Ordinary open: the secret 99 547 times. `openat2`: never; the folder 69 879 times, and refused the rest |
| 7.7 | 200 tents by path and 200 by `--bind-fd`, during the same swapping | Never the secret | By path: the secret 98 times. By `--bind-fd`: **never**; 10 tents were made, and 190 refused |
| 7.8 | The worktree and `sub/.vscode` were opened, and then `sub` was replaced with a link to `elsewhere` | Not known | **The lock landed on `elsewhere/.vscode`**, and the agent changed the real settings file |

- In 7.7, 102 of the refusals came from `openat2` and 88 from `bwrap`, which itself found that the path had changed.
  Tenter should say that something changed the folder meanwhile, and not show the message of `bwrap`.
- **7.8 is the hole that is left.** `--bind-fd` protects what is mounted, but not the place it is mounted on,
  which `bwrap` still looks up as a path.
  An agent in another tent that can write in the same folder could do it, where `sub` is not held in that tent too.
- One way to close it is to compare the list of mounts in the tent with what was asked for, before the program starts.
  `bwrap` can wait for that with `--block-fd`. This was not tried.
- **A rule in [paths.md](../design/paths.md#links) does not hold:** "A link put into the path while tenter makes the tent stops the start."
  `openat2` and `--bind-fd` do not make it true for a link put in after the opening: in 7.5 and 7.8 the tent started.
  7.5 is harmless, since the folder that was opened was mounted. 7.8 is not.

## 8. The check before the start, and the number of places

Ten worktrees of 20 000 empty files each, with 70 protected or closed names in all. Each time is from three runs.

| Case | What searched | Names, and links only of what they match | Every file looked at for a second name | Load before |
| --- | --- | --- | --- | --- |
| 8.1 | The Go program, one folder at a time | 145 to 158 ms | 368 to 375 ms | 12.98 |
| 8.1 | The Go program, 12 folders at a time | 32 to 33 ms | 67 to 78 ms | 12.98 |
| 8.1 | `find` | 138 to 151 ms | 217 to 218 ms | 12.98 |

- The first column of times is enough when no closed or protected file has a second name.
  Only when one has must tenter look at every file, to find where the other name lies.
- **The files had just been made, so Linux had them in memory.** The first search after a reboot takes longer.
  It was not measured, since emptying that memory needs `sudo`.
- Just before 8.1, other programs used about 210 % of one processor,
  and before the table of places about 140 %, each in one sample.

| Places | Case 8.2: given by path, ms | Case 8.3: given as open files, ms |
| --- | --- | --- |
| 10 | 7 | 7 |
| 100 | 26 | 25 |
| 500 | 266 | 268 |
| 1000 | 924 | 987 |
| 2000 | 3 470 | 3 529 |
| 2500 | 5 455 | 5 815 |
| 2900 | 7 330 | 7 313 |
| 2950 | 8 277 | 7 769 |
| 3000 | Refused | Refused |

The one-minute load was 12.98 before this table's cases and 6.13 after them.

| Case | What was tried | Expected | What happened |
| --- | --- | --- | --- |
| 8.4 | 3000 places given in a file, with `--args` | Not known | Refused in the same way |
| 8.5 | 1500 places as open files, where a program may have 1024 of them | Not known | `bwrap` could not start |

- The refusal is "Exceeded maximum number of arguments 9000". A place takes three, so there is room for just under 3000.
- **The time is the tighter limit.**
  It grows with the square of the number of places: twice as many take about four times as long.
  A hub with many worktrees, each with several locks and held folders, meets this long before 3000.
  Fewer places help more than a faster search, for example one place for a folder that is locked whole.
- With `--bind-fd`, tenter must raise the limit of open files for `bwrap` when it is low.

## What this asks the design to decide

1. **How many connections may each tent have in the proxy, and how much of an unread answer may the proxy keep?**
   The trial used 256 connections, which was enough for its tents.
2. **Is it good enough that two tents can work together through a shared folder (4.6)?**
   [limits.md](../design/limits.md) already accepts lending.
   Open is whether that also holds when `--write` or another account gives the tents different rights.
3. **How does tenter check where the locks landed (7.8)?**
4. **How many places may a tent have before tenter warns?** At 1000, each start takes almost a second longer.

## Limits of this trial

- One machine and one kernel, in daily use. Each case for speed ran once for 6 seconds.
- No agent ran in a tent, so nothing here says what 120 agents need.
- The test server was on the same machine, so nothing here shows how a slow network behaves.
- The proxy was a stand-in. It checked no list of addresses, put in no login and wrote no log.
- Sleep and waking of the machine was not tried.
- The tents had no filter for system calls.
- The sockets for 120 tents were there before the tents. A proxy that gets new tents while it runs was not tried.
- No shell guard refused a step.

These cases were run again, and the tables hold the later run:

- **All of question 2 but the misbehaving tents.**
  The first time, tents that were started later did the orders of the earlier cases first,
  so they did not all ask at the same time.
- **`bad.hold.few` and `bad.hold.limit`.** The first time, the others kept their connections open,
  so they did not notice that the proxy had no open files left.
- **Questions 6 and 7.**
  In 6.3 the swap had gone into the new folder, and in 7.8 the list of mounts showed the wrong column.
  The other cases gave the same results both times; 7.7 differed only in how many were good, secret and refused.

The script and the program were corrected along the way, so question 1 and question 5 ran with an earlier form of them.
The corrections do not touch what those questions measure.

## Running it again

Take both out of this file, build the program, and run one question at a time:
`q1`, `q2`, `q2_bad`, `q2_files`, and `q3` to `q8`.

```sh
mkdir trial
sed -n '/^```go$/,/^```$/p' docs/research/many-tents-trial.md | sed '1d;$d' > trial/main.go
sed -n '/^```bash$/,/^```$/p' docs/research/many-tents-trial.md | sed '1d;$d' > trial/many-tents-trial.sh
go build -o trial/trial ./trial
bash trial/many-tents-trial.sh trial/trial <new work folder> q1
```

The names of the cases are the ones the script prints, without the `2.` first in those of question 2.

## The script

```bash
#!/usr/bin/env bash
# The trial behind many-tents-trial.md: many tents made by bwrap, with one shared proxy, and the rules for files.
#
# Usage: many-tents-trial.sh <the built Go program> <new work folder> <q1|q2|q2_bad|q2_files|q3|q4|q5|q6|q7|q8>
#
# Each question needs a work folder that does not exist yet, and stops every process it started when it ends.
# The work folder must lie outside /tmp, and its path must be short enough for a socket file, about 80 characters.

set -u

TRIAL=$(readlink -f "$1")
mkdir -p "$(dirname "$2")"
mkdir "$2" || exit 1
WORK=$(readlink -f "$2")
QUESTION=$3
HUB=$WORK/hub
DOORS=$WORK/doors
ORDERS=$WORK/orders
OUT=$WORK/out
SERVER_ADDRESS=127.0.0.1:18443

PROXY=
SERVERS=()
declare -A TENTS=()
ORDER=0

# What bwrap is started as, and the tent's basics: a clean environment, and no way out.
BASE=(env -i /usr/bin/bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts --hostname tent
  --die-with-parent --new-session
  --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/sbin /sbin --symlink usr/lib /lib --symlink usr/lib64 /lib64
  --proc /proc --dev /dev --tmpfs /tmp --setenv PATH /usr/bin:/usr/sbin --setenv HOME /tmp --setenv LC_ALL C
  --ro-bind "$TRIAL" /run/trial)

# ---- Tents ----

# Fills PINS with the folders above a protected name or .env in a worktree, and LOCKS with the mounts that lock those.
find_locks() {
  local worktree=$1 path folder folders=() protected=()
  while IFS= read -r -d '' path; do
    protected+=("$path")
  done < <(find "$worktree" \( -name .git -o -name .vscode -o -name .claude \) -prune -print0 -o -name .env -print0)
  LOCKS=() PINS=()
  for path in "${protected[@]}"; do
    case ${path##*/} in
      .env) LOCKS+=(--ro-bind "$WORK/closed-file" "$path") ;;
      *) LOCKS+=(--ro-bind "$path" "$path") ;;
    esac
    folder=${path%/*}
    while [ "$folder" != "$worktree" ]; do
      folders+=("$folder")
      folder=${folder%/*}
    done
  done
  while IFS= read -r -d '' folder; do
    PINS+=(--bind "$folder" "$folder")
  done < <(printf '%s\0' "${folders[@]}" | sort -zu)
}

# Makes the hub: a number of worktrees with a number of files each.
make_hub() {
  local i
  for ((i = 0; i < $1; i++)); do "$TRIAL" grow "$HUB/wt$i" "$2" & done
  wait
}

# Starts a tent that lives on: its number, and "sleep" or "agent".
# The folders above a lock are held by mounts that the mount of the worktree then covers.
start_tent() {
  local name=t$1 worktree=$HUB/wt$(($1 % 10)) program='exec sleep infinity'
  [ "$2" = sleep ] || program="exec /run/trial agent $name /run/orders /run/out $((ORDER + 1))"
  find_locks "$worktree"
  "${BASE[@]}" --ro-bind "$HUB" "$HUB" "${PINS[@]}" --bind "$worktree" "$worktree" "${LOCKS[@]}" \
    --ro-bind "$DOORS/$name" /run/doors --ro-bind "$ORDERS" /run/orders --bind "$OUT" /run/out --remount-ro / \
    --chdir "$worktree" sh -c "/run/trial relay -ready /run/out/ready.$name & $program" \
    </dev/null >/dev/null 2>> "$WORK/tents.err" &
  TENTS[$name]=$!
}

# Waits until a tent's relay listens.
wait_for_tent() {
  local i
  for ((i = 0; i < 2000; i++)); do
    [ -e "$OUT/ready.t$1" ] && return
    sleep 0.005
  done
  echo "tent $1 did not start"
  tail -3 "$WORK/tents.err"
  exit 1
}

# Stops one tent, and puts its ready file aside.
stop_tent() {
  kill "${TENTS[t$1]}"
  wait "${TENTS[t$1]}" 2>/dev/null
  unset "TENTS[t$1]"
  mv "$OUT/ready.t$1" "$OUT/old.t$1"
}

# Starts tents until there are as many as the number given.
raise_tents() {
  local i
  for ((i = ${#TENTS[@]}; i < $1; i++)); do
    if [ "$(free_memory)" -lt 6000 ]; then
      echo "stopped at $i tents: less than 6 GB is free"
      exit 1
    fi
    start_tent "$i" "$2"
    wait_for_tent "$i"
  done
}

# Starts the test server on the machine.
start_server() {
  "$TRIAL" server "$SERVER_ADDRESS" </dev/null >/dev/null 2>> "$WORK/server.err" &
  SERVERS+=($!)
}

# Starts the proxy with sockets for a number of tents, and options for it.
start_proxy() {
  local tents=$1
  shift
  "$TRIAL" proxy -doors "$DOORS" -tents "$tents" -upstream "$SERVER_ADDRESS" "$@" </dev/null >/dev/null 2>> "$WORK/proxy.err" &
  PROXY=$!
  local i
  for ((i = 0; i < 400; i++)); do
    curl -s -o /dev/null --unix-socket "$DOORS/t$((tents - 1))/proxy.sock" http://x/short && return
    sleep 0.01
  done
  echo 'the proxy did not start'
  exit 1
}

# Stops the proxy with the signal given.
stop_proxy() {
  kill "-$1" "$PROXY"
  wait "$PROXY" 2>/dev/null
  PROXY=
}

# Stops every tent, server and proxy that still runs, and waits for them.
stop_all() {
  local pid
  for pid in "${TENTS[@]}" "${SERVERS[@]}" $PROXY; do kill "$pid" 2>/dev/null; done
  wait 2>/dev/null
}

# ---- Measuring ----

# Prints the memory available on the machine, in MB.
free_memory() { awk '/^MemAvailable/ {print int($2 / 1024)}' /proc/meminfo; }

# Prints the load, and the programs that use the most of the processors.
surroundings() {
  printf '    load %s, %s MB free, busiest: ' "$(cut -d' ' -f1-3 /proc/loadavg)" "$(free_memory)"
  top -b -n1 -w 200 | awk 'NR > 7 && $9 > 5 && $12 != "trial" {printf "%s %s%%, ", $12, $9}'
  echo
}

# Prints the memory of this script's own group of processes: that of the programs, and that of the kernel.
group_memory() {
  awk '$1 == "anon" || $1 == "kernel" {printf "%s %d kB ", $1, $2 / 1024}' "/sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup)/memory.stat"
}

# Gives all tents their next orders, waits for them, and prints what they saw.
# Takes the case number, what it tries, the tent to print apart, and the orders.
# RUN_MEANWHILE is a command to run in the background once the orders have begun.
give_orders() {
  local number=$1 text=$2 apart=$3 seconds i
  shift 3
  ORDER=$((ORDER + 1))
  seconds=$(printf '%s\n' "$@" | awk '{if ($4 > most) most = $4} END {print most}')
  printf '[%s] %s\n' "$number" "$text"
  surroundings
  { echo $(($(date +%s%3N) + 1500)); printf '%s\n' "$@"; } > "$WORK/order"
  mv "$WORK/order" "$ORDERS/$ORDER"
  sleep 1.5
  if [ -n "${RUN_MEANWHILE:-}" ]; then
    "$RUN_MEANWHILE"
  else
    "$TRIAL" gauge "$PROXY" "$seconds" | sed 's/^/    /'
  fi
  for ((i = 0; i < 250; i++)); do
    [ "$(find "$OUT" -name "$ORDER.t*" ! -name '*.new' | wc -l)" = "${#TENTS[@]}" ] && break
    sleep 0.1
  done
  [ "$i" -lt 250 ] || echo '    NOT ALL TENTS ANSWERED'
  "$TRIAL" sum "$OUT" "$ORDER" "$apart" | sed 's/^/    /'
}

# ---- Single cases ----

# Runs one case: its number, what is expected, a label, and the command with its arguments.
try() {
  local number=$1 expected=$2 label=$3 output status
  shift 3
  output=$("$@" 2>&1 </dev/null)
  status=$?
  printf '[%s] %s; expected: %s\n    exit %s\n' "$number" "$label" "$expected" "$status"
  [ -z "$output" ] || printf '%s\n' "$output" | sed "s#$HUB#HUB#g; s#$WORK#WORK#g; s/\b$(id -un)\b/user/g; s/^/    | /"
}

# Runs a shell line in a new tent on wt0. The mounts come first, then "::" and the line.
in_new_tent() {
  local mounts=()
  while [ "$1" != :: ]; do mounts+=("$1"); shift; done
  "${BASE[@]}" "${mounts[@]}" --remount-ro / --chdir "$HUB/wt0" sh -c "$2"
}

# ---- Questions ----

# How many tents does the machine take?
q1() {
  local count i again before ready times
  make_hub 10 200
  start_server
  start_proxy 120
  echo "nothing yet: $(group_memory)"; surroundings
  for count in 1 20 60 120; do
    raise_tents $((count - 1)) sleep
    times=()
    for again in 1 2 3 4 5; do
      before=${EPOCHREALTIME/./}
      start_tent $((count - 1)) sleep
      wait_for_tent $((count - 1))
      ready=$(< "$OUT/ready.t$((count - 1))")
      times+=($(((ready - before) / 1000)))
      [ "$again" = 5 ] || stop_tent $((count - 1))
    done
    sleep 2
    echo "[1.$count] $count tents: the last one started 5 times, ms until its relay listens: ${times[*]}"
    echo "    $(group_memory)"
    "$TRIAL" pss $$ | sed 's/^/    /'
    surroundings
  done
  for ((i = 0; i < 120; i++)); do kill "${TENTS[t$i]}"; mv "$OUT/ready.t$i" "$OUT/old.t$i"; done
  for i in "${TENTS[@]}"; do wait "$i" 2>/dev/null; done
  TENTS=()
  sleep 2
  echo "all stopped: $(group_memory)"
  surroundings
  before=${EPOCHREALTIME/./}
  for ((i = 0; i < 120; i++)); do start_tent "$i" sleep; done
  for ((i = 0; i < 120; i++)); do wait_for_tent "$i"; done
  ready=$(cat "$OUT"/ready.t* | sort -n | tail -1)
  echo "[1.5] 120 tents started without waiting for each other: the last relay listens after $(((ready - before) / 1000)) ms"
  surroundings
}

# Is one proxy enough?
q2() {
  local count
  make_hub 10 200
  start_server
  start_proxy 120
  for count in 1 20 60 120; do
    raise_tents "$count" agent
    give_orders "2.short.$count" "$count tents, short answers as fast as they come, read by the proxy" - '* short 1 6 0'
    [ "$count" = 20 ] || [ "$count" = 60 ] ||
      give_orders "2.tunnel.$count" "$count tents, short answers, a new encrypted tunnel for each" - '* tunnel 1 6 0'
    give_orders "2.stream.$count" "$count tents, one long answer each, a line every 20 ms" - '* stream 1 6 20'
  done
  give_orders 2.stream4.120 '120 tents, four long answers each, a line every 20 ms' - '* stream 4 6 20'
  stop_proxy TERM
  start_proxy 120 -http2
  give_orders 2.stream4.120.http2 'the same, with HTTP/2 to the server' - '* stream 4 6 20'
  echo "connections from the proxy to the server: $(ss -Htn state established "dst $SERVER_ADDRESS" | wc -l)"
}

# Does one slow or misbehaving tent slow the others?
q2_bad() {
  local others=('* stream 1 6 20' '* short 1 6 100')
  make_hub 10 200
  start_server
  start_proxy 60
  raise_tents 60 agent
  give_orders 2.bad.none '60 tents, each a long answer and a short one ten times a second' t0 "${others[@]}"
  give_orders 2.bad.hammer 'the same, and one tent asks on 64 connections as fast as it can' t0 "${others[@]}" 't0 short 64 6 0'
  give_orders 2.bad.stall 'the same, and one tent asks for 200 endless answers and does not read them' t0 "${others[@]}" 't0 stall 200 6 0'
  give_orders 2.bad.hold 'the same, and one tent holds 5000 connections open' t0 "${others[@]}" 't0 hold 5000 6 0'
  stop_proxy TERM
  start_proxy 60 -http2
  give_orders 2.bad.stall.http2 'one tent does not read 200 endless answers, with HTTP/2 to the server' t0 "${others[@]}" 't0 stall 200 6 0'
}

# Does a tent that takes all the open files of the proxy stop the others, which open new connections all the time?
q2_files() {
  local orders=('* tunnel 1 6 100' 't0 hold 5000 6 0')
  make_hub 10 200
  start_server
  start_proxy 60
  prlimit --pid "$PROXY" --nofile=4096:4096
  raise_tents 60 agent
  give_orders 2.bad.hold.few 'one tent holds 5000 connections, and the proxy may have 4096 open files' t0 "${orders[@]}"
  stop_proxy TERM
  start_proxy 60 -limit 256
  prlimit --pid "$PROXY" --nofile=4096:4096
  give_orders 2.bad.hold.limit 'the same, and the proxy lets each tent have 256 connections' t0 "${orders[@]}"
}

# Stops the proxy in the middle of an order, and starts it again two seconds later.
restart_proxy() {
  sleep 3
  stop_proxy "$SIGNAL"
  echo "    stopped with $SIGNAL; socket files left: $(find "$DOORS" -name proxy.sock | wc -l)"
  sleep 2
  echo "    started again at $(date +%s%3N) ms"
  start_proxy 60
  echo "    all sockets answer at $(date +%s%3N) ms"
}

# Does the same, and makes the folders of the sockets anew.
restart_with_new_folders() {
  sleep 3
  stop_proxy TERM
  mv "$DOORS" "$WORK/old-doors"
  start_proxy 60
}

# What happens when the proxy stops and starts again?
q3() {
  local others=('* stream 1 8 20' '* short 1 8 100') before
  make_hub 10 200
  start_server
  start_proxy 60
  raise_tents 60 agent
  before="${TENTS[*]}"
  give_orders 3.1 '60 tents before the stop' - "${others[@]}"
  RUN_MEANWHILE=restart_proxy
  SIGNAL=TERM give_orders 3.2 'the proxy is stopped, and started 2 seconds later' - "${others[@]}"
  SIGNAL=KILL give_orders 3.3 'the proxy is killed, and started 2 seconds later' - "${others[@]}"
  RUN_MEANWHILE=
  give_orders 3.4 'afterwards, with nothing stopped' - "${others[@]}"
  kill -0 $before && echo '    the 60 tents are the ones from the start'
  RUN_MEANWHILE=restart_with_new_folders
  give_orders 3.5 'the folders of the sockets are made anew' - "${others[@]}"
}

# Does each tent's own socket tell the proxy which tent asks?
q4() {
  local mounts=(--ro-bind "$HUB" "$HUB" --bind "$HUB/wt0" "$HUB/wt0" --ro-bind "$DOORS/t1" /run/doors)
  local ask='curl -sS --max-time 5 --unix-socket'
  make_hub 10 200
  start_server
  start_proxy 60
  raise_tents 60 agent
  give_orders 4.1 '60 tents ask, and each answer names the tent the proxy took it for' - '* short 1 5 0'
  try 4.2 'only its own, and t1' 'a tent with the socket of t1 lists the sockets it sees, and asks' \
    in_new_tent "${mounts[@]}" :: "find / -name '*.sock' 2>/dev/null; $ask /run/doors/proxy.sock http://x/short | head -1"
  try 4.3 't1' 'it says in the request that it is t2' \
    in_new_tent "${mounts[@]}" :: "$ask /run/doors/proxy.sock -H 'X-Tent: t2' http://x/short | head -1"
  try 4.4 refused 'it asks through the path the socket of t2 has outside' \
    in_new_tent "${mounts[@]}" :: "$ask $DOORS/t2/proxy.sock http://x/short"
  try 4.5 refused 'it looks for t2 among the processes, and asks through /run/doors/../t2' \
    in_new_tent "${mounts[@]}" :: "ls -d /proc/[0-9]*; $ask /run/doors/../t2/proxy.sock http://x/short"
  local helper=(--ro-bind "$HUB" "$HUB" --bind "$HUB/wt0" "$HUB/wt0" --ro-bind "$DOORS/t2" /run/doors)
  in_new_tent "${helper[@]}" :: '/run/trial relay -listen shared.sock' </dev/null >/dev/null 2>&1 &
  SERVERS+=($!)
  sleep 1
  try 4.6 'not known' 'a tent with the socket of t2 helps: it listens on a socket file in a folder both can write in' \
    in_new_tent "${mounts[@]}" :: "$ask shared.sock http://x/short | head -1"
}

# Can a closed folder give "Permission denied"?
q5() {
  local folder=$HUB/wt0/private
  make_hub 1 20
  mkdir "$folder"
  echo secret > "$folder/key.txt"
  local hub=(--ro-bind "$HUB" "$HUB" --bind "$HUB/wt0" "$HUB/wt0")
  local read='for t in "ls private" "cat private/key.txt" "ls private/key.txt" "cd private" "touch private/new"; do echo "\$ $t"; sh -c "$t"; done; ls -ld private'
  local remove='for t in "chmod 700 private" "mv private moved" "rmdir private" "umount private"; do echo "\$ $t"; $t; done; ls private'
  local as_root='id -u; unshare --user --map-root-user sh -c "id -u; ls -la private; cat private/key.txt"'
  local covered=("${hub[@]}" --ro-bind "$WORK/closed-folder" "$folder")
  local in_memory=("${hub[@]}" --perms 0000 --tmpfs "$folder" --remount-ro "$folder")
  try 5.1 works 'nothing covers the folder' in_new_tent "${hub[@]}" :: "$read"
  rm -f -- "$folder/new"
  try 5.2 'Permission denied' 'covered by an empty folder with mode 000 from outside' in_new_tent "${covered[@]}" :: "$read"
  try 5.3 refused 'the same cover: take it away' in_new_tent "${covered[@]}" :: "$remove"
  try 5.4 'no secret' 'the same cover: read as root of a new user namespace' in_new_tent "${covered[@]}" :: "$as_root"
  try 5.5 'Permission denied' 'covered by an empty folder in memory with mode 000, made read-only' in_new_tent "${in_memory[@]}" :: "$read; $remove; $as_root"
  try 5.6 works 'outside, afterwards' cat "$folder/key.txt"
}

# Can a folder above a lock be held in place while files still move in and out of it?
q6() {
  local wt=$HUB/wt0
  make_hub 1 20
  find_locks "$wt"
  local hub=(--ro-bind "$HUB" "$HUB")
  local above=("${hub[@]}" --bind "$wt" "$wt" "${PINS[@]}" "${LOCKS[@]}")
  local buried=("${hub[@]}" "${PINS[@]}" --bind "$wt" "$wt" "${LOCKS[@]}")
  local without_ground=("${PINS[@]}" --bind "$wt" "$wt" "${LOCKS[@]}")
  local ground_is_worktree=(--bind "$wt" "$wt" "${PINS[@]}" --bind "$wt" "$wt" "${LOCKS[@]}")
  local move='same() { [ "$1" = "$(stat -c %i "$2")" ] && echo same file || echo copied; }
    i=$(stat -c %i sub/app.txt)
    mv --no-copy sub/app.txt top.txt && same $i top.txt; ln top.txt sub/hard.txt && rm sub/hard.txt
    [ ! -e top.txt ] || { mv --no-copy top.txt sub/app.txt && same $i sub/app.txt; }
    mkdir -p sub/dir && touch sub/dir/f && mv --no-copy sub/dir dir && mv --no-copy dir pkg/app/dir && echo folder moved; rm -rf pkg/app/dir sub/dir'
  local rename='mv --no-copy sub old; mv --no-copy pkg/app pkg/old; mv --no-copy pkg/app old; mv --no-copy pkg old; mkdir e; mv --exchange -T --no-copy sub e; rmdir e; ls -d sub pkg pkg/app'
  local write='echo x > sub/.vscode/settings.json; mv sub/.vscode sub/v; rm -rf sub/.vscode; cat sub/.env; mv sub/.env sub/e; echo x > sub/plain && rm sub/plain && echo plain file works'
  try 6.1 'a rename across fails' 'mounts on top, as in the trial before: move files' in_new_tent "${above[@]}" :: "$move"
  try 6.2 works 'mounts under the mount of the worktree: move files and folders' in_new_tent "${buried[@]}" :: "$move"
  try 6.3 refused 'the same: rename the folders above a lock' in_new_tent "${buried[@]}" :: "$rename"
  try 6.4 refused 'the same: the locks themselves' in_new_tent "${buried[@]}" :: "$write"
  try 6.5 refused 'with the worktree itself as the ground, and mounted again on top' in_new_tent "${ground_is_worktree[@]}" :: "$move; $rename; $write"
  try 6.6 'not known' 'with nothing of the disk mounted before them' in_new_tent "${without_ground[@]}" :: 'mv --no-copy sub old && mkdir -p sub/.vscode && echo agent > sub/.vscode/settings.json && cat sub/.vscode/settings.json'
}

# Is a link put into a path at the last moment refused?
q7() {
  local wt=$HUB/wt0 i path good=0 secret=0 refused=0 answer
  make_hub 1 20
  mkdir -p "$wt/box/inside" "$WORK/secret/inside" "$HUB/elsewhere/.vscode"
  echo good > "$wt/box/inside/text"
  echo SECRET > "$WORK/secret/inside/text"
  echo elsewhere > "$HUB/elsewhere/.vscode/settings.json"
  ln -s "$WORK/secret" "$wt/link"
  ln -s "$WORK/secret/inside" "$wt/last"
  local bare=("${BASE[@]:2}") by_fd=(--dir /opened --bind-fd 3 /opened)
  try 7.1 'the secret' 'bwrap gets a path with a link in it' "${BASE[@]}" --bind "$wt/link/inside" /opened cat /opened/text
  try 7.2 refused 'openat2: a link as the last part' "$TRIAL" open "$wt/last" -- "${bare[@]}" "${by_fd[@]}" cat /opened/text
  try 7.3 refused 'openat2: a link in the middle' "$TRIAL" open "$wt/link/inside" -- "${bare[@]}" "${by_fd[@]}" cat /opened/text
  try 7.4 'good, and no open file left' 'openat2: no link' "$TRIAL" open "$wt/box/inside" -- "${bare[@]}" "${by_fd[@]}" sh -c 'cat /opened/text; ls -l /proc/self/fd'

  TRIAL_BETWEEN="mv $wt/box $wt/away && ln -s $WORK/secret $wt/box" \
    try 7.5 good 'a link is put in after the folder is opened, and before bwrap starts' \
    "$TRIAL" open "$wt/box/inside" -- "${bare[@]}" "${by_fd[@]}" cat /opened/text
  rm "$wt/box"
  mv "$wt/away" "$wt/box"

  try 7.6 'only openat2 never reaches it' 'opened 200000 times while the link is swapped in and out' \
    "$TRIAL" race "$wt/box" "$wt/link" "$wt/box/inside" "$WORK/secret/inside" 200000
  "$TRIAL" swap "$wt/box" "$wt/link" &
  SERVERS+=($!)
  for path in by_path by_fd; do
    good=0 secret=0 refused=0
    for ((i = 0; i < 200; i++)); do
      if [ "$path" = by_path ]; then
        answer=$("${BASE[@]}" --bind "$wt/box/inside" /opened cat /opened/text 2>> "$WORK/$path.err")
      else
        answer=$("$TRIAL" open "$wt/box/inside" -- "${bare[@]}" "${by_fd[@]}" cat /opened/text 2>> "$WORK/$path.err")
      fi
      case $answer in good) good=$((good + 1)) ;; SECRET) secret=$((secret + 1)) ;; *) refused=$((refused + 1)) ;; esac
    done
    echo "[7.7] 200 tents, $path, while the link is swapped: good $good, the secret $secret, refused $refused"
    sed "s#$HUB#HUB#g; s#$WORK#WORK#g" "$WORK/$path.err" | sort | uniq -c
  done
  kill "${SERVERS[-1]}"

  local lock=(--ro-bind "$HUB" "$HUB" --bind-fd 3 "$wt" --ro-bind-fd 4 "$wt/sub/.vscode" --chdir "$wt")
  TRIAL_BETWEEN="mv $wt/sub $wt/sub-real && ln -s ../elsewhere $wt/sub" \
    try 7.8 'not known' 'the place a lock goes ON gets a link in its path after everything is opened' \
    "$TRIAL" open "$wt" "$wt/sub/.vscode" -- "${bare[@]}" "${lock[@]}" \
    sh -c 'cut -d" " -f5 /proc/self/mountinfo | grep vscode; echo x > sub-real/.vscode/settings.json && echo the real file is open; rm sub && mv sub-real sub && cat sub/.vscode/settings.json'
}

# How long does the check before the start take, and how many places can a tent hold?
q8() {
  local again way count i before after list args limit PLACES
  make_hub 10 20000
  sync
  surroundings
  for way in 'matches 1' 'matches 12' 'all 1' 'all 12'; do
    for again in 1 2 3; do echo "[8.1] $("$TRIAL" scan $way "$HUB"/wt*)"; done
  done
  for again in 1 2 3; do
    before=${EPOCHREALTIME/./}
    find "$HUB" \( -name .git -o -name .vscode -o -name .claude -o -name .env \) -print | wc -l
    after=${EPOCHREALTIME/./}
    find "$HUB" -type f -links +1 | wc -l
    echo "[8.1] find, by name: $(((after - before) / 1000)) ms; for second names: $(((${EPOCHREALTIME/./} - after) / 1000)) ms"
  done
  surroundings

  mapfile -t PLACES < <(find "$HUB" -name 'file*.go' | head -4000)
  for count in 10 100 500 1000 2000 2500 2900 2950 3000; do
    args=() list=()
    for ((i = 0; i < count; i++)); do
      args+=(--ro-bind "${PLACES[i]}" "${PLACES[i]}")
      list+=(--ro-bind-fd "$((i + 3))" "${PLACES[i]}")
    done
    printf '%s\n' "${PLACES[@]:0:count}" > "$WORK/places"
    before=${EPOCHREALTIME/./}
    "${BASE[@]}" --ro-bind "$HUB" "$HUB" "${args[@]}" true
    echo "[8.2] $count places by path: exit $?, $(((${EPOCHREALTIME/./} - before) / 1000)) ms"
    before=${EPOCHREALTIME/./}
    "$TRIAL" open "@$WORK/places" -- "${BASE[@]:2}" --ro-bind "$HUB" "$HUB" "${list[@]}" true
    echo "[8.3] $count places by open file: exit $?, $(((${EPOCHREALTIME/./} - before) / 1000)) ms"
  done
  args=()
  for ((i = 0; i < 3000; i++)); do args+=(--ro-bind "${PLACES[i]}" "${PLACES[i]}"); done
  printf '%s\0' "${args[@]}" > "$WORK/arguments"
  "${BASE[@]}" --ro-bind "$HUB" "$HUB" --args 9 true 9< "$WORK/arguments"
  echo "[8.4] 3000 places given in a file with --args: exit $?"
  limit=$(ulimit -Sn)
  ulimit -Sn 1024
  list=()
  for ((i = 0; i < 1500; i++)); do list+=(--ro-bind-fd "$((i + 3))" "${PLACES[i]}"); done
  printf '%s\n' "${PLACES[@]:0:1500}" > "$WORK/places"
  "$TRIAL" open "@$WORK/places" -- "${BASE[@]:2}" --ro-bind "$HUB" "$HUB" "${list[@]}" true
  echo "[8.5] 1500 places by open folder, with at most 1024 open files: exit $?"
  ulimit -Sn "$limit"
  surroundings
}

mkdir -p "$HUB" "$DOORS" "$ORDERS" "$OUT"
install -m 000 /dev/null "$WORK/closed-file"
mkdir -m 000 "$WORK/closed-folder"
trap stop_all EXIT
"$QUESTION"
```

## The Go program

```go
// The program behind many-tents-trial.md. Its first argument chooses what it is:
// the stand-in for the shared proxy, the relay or the agent in a tent, the test server on the machine,
// or one of the small tools that measure, open paths, and make and search folders.
package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const relayAddress = "127.0.0.1:3128"

// main runs the mode that the first argument names, with the arguments after it.
func main() {
	log.SetFlags(0)
	modes := map[string]func([]string){
		"proxy": runProxy, "relay": runRelay, "server": runServer, "agent": runAgent,
		"sum": sumResults, "gauge": gaugeProcess, "pss": sumMemory,
		"open": openAndRun, "swap": swapForever, "race": raceOpens, "grow": growWorktree, "scan": scanWorktrees,
	}
	modes[os.Args[1]](os.Args[2:])
}

// check ends the program when there is an error.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// ---- The stand-in for the shared proxy ----

// runProxy listens on one socket file for each tent, and passes requests on to the test server.
func runProxy(args []string) {
	flags := flag.NewFlagSet("proxy", flag.ExitOnError)
	doors := flags.String("doors", "", "folder with one folder of sockets for each tent")
	tents := flags.Int("tents", 1, "number of tents")
	upstream := flags.String("upstream", "", "address of the test server")
	limit := flags.Int("limit", 0, "most open connections for each tent, 0 for no limit")
	http2 := flags.Bool("http2", false, "speak HTTP/2 to the test server")
	flags.Parse(args)

	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
		ForceAttemptHTTP2:   *http2,
		MaxIdleConnsPerHost: 1024,
	}
	for i := range *tents {
		name := fmt.Sprintf("t%d", i)
		check(os.MkdirAll(filepath.Join(*doors, name), 0o700))
		socket := filepath.Join(*doors, name, "proxy.sock")
		if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Fatal(err)
		}
		listener, err := net.Listen("unix", socket)
		check(err)
		if *limit > 0 {
			listener = &limitedListener{listener, make(chan struct{}, *limit)}
		}
		go func() { log.Fatal(http.Serve(listener, proxyFor(name, *upstream, transport))) }()
	}
	select {}
}

// proxyFor returns the handler for the requests that come through one tent's socket.
func proxyFor(tent, upstream string, transport *http.Transport) http.Handler {
	forward := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: "https", Host: upstream})
			r.Out.Header.Set("X-Tent", tent)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			forward.ServeHTTP(w, r)
			return
		}
		out, err := net.Dial("tcp", upstream)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		in, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			out.Close()
			return
		}
		io.WriteString(in, "HTTP/1.1 200 Connection established\r\n\r\n")
		joinConnections(in, buffered, out)
	})
}

// limitedListener is a listener with at most as many open connections as slots has room for.
type limitedListener struct {
	net.Listener
	slots chan struct{}
}

// Accept answers the connections above the limit with 503, and returns the next one within it.
func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.slots <- struct{}{}:
			return &limitedConn{Conn: conn, slots: l.slots}, nil
		default:
			io.WriteString(conn, "HTTP/1.1 503 Too many connections from this tent\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			conn.Close()
		}
	}
}

// limitedConn is a connection that gives its slot back when it is closed.
type limitedConn struct {
	net.Conn
	slots chan struct{}
	once  sync.Once
}

// Close gives the slot back, only once, and closes the connection.
func (c *limitedConn) Close() error {
	c.once.Do(func() { <-c.slots })
	return c.Conn.Close()
}

// joinConnections copies both ways between two connections until both ways are done, and closes them.
func joinConnections(a net.Conn, fromA io.Reader, b net.Conn) {
	var wait sync.WaitGroup
	wait.Go(func() { io.Copy(b, fromA); closeWriting(b) })
	wait.Go(func() { io.Copy(a, b); closeWriting(a) })
	wait.Wait()
	a.Close()
	b.Close()
}

// closeWriting ends the sending side of a connection, or closes it whole when it has no such side.
func closeWriting(c net.Conn) {
	if half, ok := c.(interface{ CloseWrite() error }); ok {
		half.CloseWrite()
		return
	}
	c.Close()
}

// ---- The relay in a tent ----

// runRelay carries connections from localhost in the tent, or from a socket file, to the proxy's socket.
func runRelay(args []string) {
	flags := flag.NewFlagSet("relay", flag.ExitOnError)
	socket := flags.String("socket", "/run/doors/proxy.sock", "the proxy's socket")
	listenOn := flags.String("listen", "", "a socket file to listen on, in place of localhost")
	ready := flags.String("ready", "", "file that gets the time when the relay listens")
	flags.Parse(args)

	network, address := "tcp", relayAddress
	if *listenOn != "" {
		network, address = "unix", *listenOn
	}
	listener, err := net.Listen(network, address)
	check(err)
	if *ready != "" {
		check(os.WriteFile(*ready+".new", fmt.Appendln(nil, time.Now().UnixMicro()), 0o600))
		check(os.Rename(*ready+".new", *ready))
	}
	for {
		in, err := listener.Accept()
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		go func() {
			out, err := net.Dial("unix", *socket)
			if err != nil {
				io.WriteString(in, "HTTP/1.1 503 The proxy is not running\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				in.Close()
				return
			}
			joinConnections(in, in, out)
		}()
	}
}

// ---- The test server on the machine ----

// runServer answers encrypted requests: /short at once, /stream a line at a time, and /big without end.
func runServer(args []string) {
	http.HandleFunc("/short", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s\n%s", r.Header.Get("X-Tent"), strings.Repeat("x", 1000))
	})
	http.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		lines, _ := strconv.Atoi(r.FormValue("lines"))
		every, _ := time.ParseDuration(r.FormValue("every"))
		tick := time.NewTicker(every)
		defer tick.Stop()
		for range lines {
			<-tick.C
			fmt.Fprintf(w, "%d %s\n", time.Now().UnixMicro(), strings.Repeat("x", 100))
			if http.NewResponseController(w).Flush() != nil {
				return
			}
		}
	})
	http.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		piece := make([]byte, 64<<10)
		for {
			if _, err := w.Write(piece); err != nil {
				return
			}
		}
	})

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(24 * time.Hour)}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	check(err)
	server := &http.Server{Addr: args[0], ErrorLog: log.New(io.Discard, "", 0), TLSConfig: &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{certificate}, PrivateKey: key}},
	}}
	log.Fatal(server.ListenAndServeTLS("", ""))
}

// ---- The stand-in for the agent in a tent ----

// order is one thing an agent is told to do.
type order struct {
	Tent    string // the tent it is for, or "*" for each tent that no line names
	Kind    string // short, tunnel, stream, stall or hold
	Workers int    // how many do it side by side
	Seconds int    // how long it lasts
	EveryMS int    // time between requests, or between the lines of a stream
}

// result is what one order gave in one tent. Times are in microseconds.
type result struct {
	Tent, Kind   string
	Seconds      int
	Took         []int64
	Errors       map[string]int
	LastError    int64
	FirstOKAfter int64
	Names        map[string]int
}

// runAgent waits for numbered files with orders, from the number given,
// and carries out those for its tent at the time the file names.
func runAgent(args []string) {
	tent, orders, out := args[0], args[1], args[2]
	first, err := strconv.Atoi(args[3])
	check(err)
	for number := first; ; number++ {
		var text []byte
		for {
			var err error
			if text, err = os.ReadFile(filepath.Join(orders, strconv.Itoa(number))); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		var start int64
		var all, named []order
		lines := strings.Split(strings.TrimSpace(string(text)), "\n")
		fmt.Sscan(lines[0], &start)
		for _, line := range lines[1:] {
			var o order
			fmt.Sscan(line, &o.Tent, &o.Kind, &o.Workers, &o.Seconds, &o.EveryMS)
			switch o.Tent {
			case "*":
				all = append(all, o)
			case tent:
				named = append(named, o)
			}
		}
		if len(named) == 0 {
			named = all
		}
		time.Sleep(time.Until(time.UnixMilli(start)))
		results := make([]*result, len(named))
		var wait sync.WaitGroup
		for i, o := range named {
			results[i] = &result{Tent: tent, Kind: o.Kind, Seconds: o.Seconds, Errors: map[string]int{}, Names: map[string]int{}}
			wait.Go(func() { carryOut(o, results[i]) })
		}
		wait.Wait()
		data, err := json.Marshal(results)
		check(err)
		name := filepath.Join(out, fmt.Sprintf("%d.%s", number, tent))
		check(os.WriteFile(name+".new", data, 0o600))
		check(os.Rename(name+".new", name))
	}
}

// carryOut does one order with all its workers, and gathers what they saw.
func carryOut(o order, r *result) {
	var lock sync.Mutex
	note := func(took int64, name string, err error) {
		lock.Lock()
		defer lock.Unlock()
		now := time.Now().UnixMicro()
		if err != nil {
			text := err.Error()
			if i := strings.LastIndex(text, ": "); i >= 0 {
				text = text[i+2:]
			}
			r.Errors[text]++
			r.LastError, r.FirstOKAfter = now, 0
			return
		}
		r.Took = append(r.Took, took)
		if name != "" {
			r.Names[name]++
		}
		if r.LastError > 0 && r.FirstOKAfter == 0 {
			r.FirstOKAfter = now
		}
	}
	end := time.Now().Add(time.Duration(o.Seconds) * time.Second)
	work := map[string]func(order, time.Time, func(int64, string, error)){
		"short": askShort, "tunnel": askShort, "stream": readStream, "stall": stallReading, "hold": holdOpen,
	}[o.Kind]
	var wait sync.WaitGroup
	for range o.Workers {
		wait.Go(func() { work(o, end, note) })
	}
	wait.Wait()
}

// askShort asks for short answers one after the other: on a kept connection the proxy can read,
// or, for a tunnel, on a new encrypted connection each time.
func askShort(o order, end time.Time, note func(int64, string, error)) {
	client, address := &http.Client{Transport: &http.Transport{}, Timeout: 20 * time.Second}, "http://"+relayAddress+"/short"
	if o.Kind == "tunnel" {
		address = "https://model.example.invalid/short"
		client.Transport = &http.Transport{
			Proxy:             http.ProxyURL(&url.URL{Scheme: "http", Host: relayAddress}),
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
			DisableKeepAlives: true,
		}
	}
	for time.Now().Before(end) {
		begin := time.Now()
		name, err := askOnce(client, address)
		note(time.Since(begin).Microseconds(), name, err)
		if o.EveryMS > 0 {
			time.Sleep(time.Until(begin.Add(time.Duration(o.EveryMS) * time.Millisecond)))
		}
	}
}

// askOnce asks for one short answer, and returns the tent's name as the test server got it from the proxy.
func askOnce(client *http.Client, address string) (string, error) {
	answer, err := client.Get(address)
	if err != nil {
		return "", err
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		return "", err
	}
	if answer.StatusCode != http.StatusOK {
		return "", errors.New(answer.Status)
	}
	name, _, _ := strings.Cut(string(body), "\n")
	return name, nil
}

// readStream reads long answers that come a line at a time, and notes how late each line came.
func readStream(o order, end time.Time, note func(int64, string, error)) {
	client := &http.Client{Transport: &http.Transport{}}
	for time.Now().Before(end) {
		lines := int(time.Until(end).Milliseconds())/o.EveryMS + 1
		answer, err := client.Get(fmt.Sprintf("http://%s/stream?lines=%d&every=%dms", relayAddress, lines, o.EveryMS))
		if err == nil && answer.StatusCode != http.StatusOK {
			answer.Body.Close()
			err = errors.New(answer.Status)
		}
		if err != nil {
			note(0, "", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		reader := bufio.NewReader(answer.Body)
		for {
			line, err := reader.ReadString('\n')
			if err == io.EOF {
				break
			}
			if err != nil {
				note(0, "", fmt.Errorf("broken: %w", err))
				break
			}
			var sent int64
			fmt.Sscan(line, &sent)
			note(time.Now().UnixMicro()-sent, "", nil)
		}
		answer.Body.Close()
	}
}

// stallReading asks for an answer without end, reads a little of it, and then nothing more.
func stallReading(o order, end time.Time, note func(int64, string, error)) {
	client := &http.Client{Transport: &http.Transport{}}
	answer, err := client.Get("http://" + relayAddress + "/big")
	if err != nil {
		note(0, "", err)
		return
	}
	defer answer.Body.Close()
	io.ReadFull(answer.Body, make([]byte, 1024))
	note(0, "", nil)
	time.Sleep(time.Until(end))
}

// holdOpen sends half a request on a new connection, and keeps the connection open.
func holdOpen(o order, end time.Time, note func(int64, string, error)) {
	conn, err := net.Dial("tcp", relayAddress)
	if err != nil {
		note(0, "", err)
		return
	}
	defer conn.Close()
	io.WriteString(conn, "GET /short HTTP/1.1\r\n")
	conn.SetReadDeadline(end)
	answer, _ := bufio.NewReader(conn).ReadString('\n')
	if answer != "" {
		note(0, "", errors.New(strings.TrimSpace(answer)))
		return
	}
	note(0, "", nil)
}

// ---- Tools that measure ----

// sumResults prints one line for each kind of order: requests in a second, the slowest answers, and errors.
func sumResults(args []string) {
	out, number, leaveOut := args[0], args[1], args[2]
	names, err := filepath.Glob(filepath.Join(out, number+".t*"))
	check(err)
	byKind := map[string][]*result{}
	for _, name := range names {
		var results []*result
		data, err := os.ReadFile(name)
		check(err)
		check(json.Unmarshal(data, &results))
		for _, r := range results {
			kind := r.Kind
			if r.Tent == leaveOut {
				kind += " in " + r.Tent
			}
			byKind[kind] = append(byKind[kind], r)
		}
	}
	for kind, results := range byKind {
		var took []int64
		failed, wrongName, tentsWithErrors, tentsBack := map[string]int{}, 0, 0, 0
		var lastBack int64
		for _, r := range results {
			took = append(took, r.Took...)
			for text, count := range r.Errors {
				failed[text] += count
			}
			for name, count := range r.Names {
				if name != r.Tent {
					wrongName += count
				}
			}
			if r.LastError > 0 {
				tentsWithErrors++
				if r.FirstOKAfter > 0 {
					tentsBack++
					lastBack = max(lastBack, r.FirstOKAfter)
				}
			}
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		at := func(share float64) float64 {
			if len(took) == 0 {
				return 0
			}
			return float64(took[int(share*float64(len(took)-1))]) / 1000
		}
		fmt.Printf("%s: %d tents, %d answers, %.0f in a second; ms: median %.2f, 95%% %.2f, 99%% %.2f, slowest %.2f; wrong name %d; errors %v",
			kind, len(results), len(took), float64(len(took))/float64(results[0].Seconds), at(.5), at(.95), at(.99), at(1), wrongName, failed)
		if tentsWithErrors > 0 {
			fmt.Printf("; %d tents saw errors, %d of them went on, the last at %d ms", tentsWithErrors, tentsBack, lastBack/1000)
		}
		fmt.Println()
	}
}

// gaugeProcess watches a process for some seconds, and prints the most memory and open files it had, and its processor time.
func gaugeProcess(args []string) {
	pid, seconds := args[0], args[1]
	length, err := strconv.Atoi(seconds)
	check(err)
	processorTime := func() float64 {
		data, _ := os.ReadFile("/proc/" + pid + "/stat")
		fields := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
		user, _ := strconv.ParseFloat(fields[11], 64)
		system, _ := strconv.ParseFloat(fields[12], 64)
		return (user + system) / 100
	}
	machineTime := func() (busy, all float64) {
		data, _ := os.ReadFile("/proc/stat")
		line, _, _ := strings.Cut(string(data), "\n")
		for i, field := range strings.Fields(line)[1:9] {
			value, _ := strconv.ParseFloat(field, 64)
			all += value
			if i != 3 && i != 4 {
				busy += value
			}
		}
		return busy, all
	}
	cpu := processorTime()
	busy, all := machineTime()
	memory, files := 0, 0
	for end := time.Now().Add(time.Duration(length) * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		status, _ := os.ReadFile("/proc/" + pid + "/status")
		if _, rest, found := strings.Cut(string(status), "VmRSS:"); found {
			var size int
			fmt.Sscan(rest, &size)
			memory = max(memory, size)
		}
		open, _ := os.ReadDir("/proc/" + pid + "/fd")
		files = max(files, len(open))
	}
	busyAfter, allAfter := machineTime()
	load, _ := os.ReadFile("/proc/loadavg")
	fmt.Printf("proxy: at most %.0f MB and %d open files, %.2f s of processor time in %d s; machine %.0f%% busy, load %s\n",
		float64(memory)/1024, files, processorTime()-cpu, length, 100*(busyAfter-busy)/(allAfter-all), strings.Fields(string(load))[0])
}

// sumMemory prints the memory of all processes below one, by program, with shared pages split between those that share them.
func sumMemory(args []string) {
	parents, commands := map[string]string{}, map[string]string{}
	entries, err := os.ReadDir("/proc")
	check(err)
	for _, entry := range entries {
		data, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil || entry.Name()[0] > '9' {
			continue
		}
		text := string(data)
		from, to := strings.IndexByte(text, '('), strings.LastIndexByte(text, ')')
		commands[entry.Name()] = text[from+1 : to]
		parents[entry.Name()] = strings.Fields(text[to+1:])[1]
	}
	sizes, counts, unread := map[string]int{}, map[string]int{}, 0
	for pid := range parents {
		above := parents[pid]
		for above != "" && above != args[0] {
			above = parents[above]
		}
		if above == "" || pid == strconv.Itoa(os.Getpid()) {
			continue
		}
		data, err := os.ReadFile("/proc/" + pid + "/smaps_rollup")
		_, rest, found := strings.Cut(string(data), "\nPss:")
		if err != nil || !found {
			unread++
			continue
		}
		var size int
		fmt.Sscan(rest, &size)
		sizes[commands[pid]] += size
		counts[commands[pid]]++
	}
	fmt.Printf("kB by program %v, processes %v, not readable %d\n", sizes, counts, unread)
}

// ---- Opening a path without following links ----

const (
	openat2Call        = 437
	renameat2Call      = 316
	resolveNoSymlinks  = 0x04
	openPathOnly       = 0x200000
	renameExchange     = 2
	currentFolder      = -100
	bytesInOpenHowType = 24
)

// openWithoutLinks opens a place itself, and refuses when any part of the path is a symbolic link.
func openWithoutLinks(path string) (*os.File, error) {
	name, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	how := struct{ flags, mode, resolve uint64 }{openPathOnly | syscall.O_CLOEXEC, 0, resolveNoSymlinks}
	at := currentFolder
	fd, _, failure := syscall.Syscall6(openat2Call, uintptr(at), uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&how)), bytesInOpenHowType, 0, 0)
	if failure != 0 {
		return nil, &fs.PathError{Op: "openat2", Path: path, Err: failure}
	}
	return os.NewFile(fd, path), nil
}

// openAndRun opens the paths, and runs a program that gets them as the open files 3, 4 and so on.
// The arguments are the paths, "--" and the program. A path that starts with "@" is a file that lists paths.
// TRIAL_BETWEEN is a shell line to run after the paths are opened and before the program starts.
func openAndRun(args []string) {
	var paths []string
	for args[0] != "--" {
		if list, found := strings.CutPrefix(args[0], "@"); found {
			text, err := os.ReadFile(list)
			check(err)
			paths = append(paths, strings.Fields(string(text))...)
		} else {
			paths = append(paths, args[0])
		}
		args = args[1:]
	}
	command := exec.Command(args[1], args[2:]...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	command.Env = []string{}
	for _, path := range paths {
		file, err := openWithoutLinks(path)
		check(err)
		command.ExtraFiles = append(command.ExtraFiles, file)
	}
	if line := os.Getenv("TRIAL_BETWEEN"); line != "" {
		check(exec.Command("sh", "-c", line).Run())
	}
	err := command.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	check(err)
}

// exchange swaps the names of two files in one step.
func exchange(a, b string) {
	from, err := syscall.BytePtrFromString(a)
	check(err)
	to, err := syscall.BytePtrFromString(b)
	check(err)
	at := currentFolder
	_, _, failure := syscall.Syscall6(renameat2Call, uintptr(at), uintptr(unsafe.Pointer(from)),
		uintptr(at), uintptr(unsafe.Pointer(to)), renameExchange, 0)
	if failure != 0 {
		log.Fatal(failure)
	}
}

// swapForever swaps the names of a folder and a link over and over.
func swapForever(args []string) {
	for {
		exchange(args[0], args[1])
	}
}

// raceOpens opens a path many times while a part of it is swapped with a link, with and without following links,
// and counts how often each way reached the folder the link leads to.
func raceOpens(args []string) {
	path, target := args[2], args[3]
	tries, err := strconv.Atoi(args[4])
	check(err)
	wanted, err := os.Stat(target)
	check(err)
	var stop atomic.Bool
	var wait sync.WaitGroup
	var swaps int
	wait.Go(func() {
		for !stop.Load() {
			exchange(args[0], args[1])
			swaps++
		}
	})
	ways := []struct {
		name string
		open func(string) (*os.File, error)
	}{{"an ordinary open", os.Open}, {"openat2 without links", openWithoutLinks}}
	for _, way := range ways {
		right, wrong, refused := 0, 0, map[string]int{}
		for range tries {
			file, err := way.open(path)
			if err != nil {
				refused[errors.Unwrap(err).Error()]++
				continue
			}
			info, err := file.Stat()
			check(err)
			if os.SameFile(info, wanted) {
				wrong++
			} else {
				right++
			}
			file.Close()
		}
		fmt.Printf("%s, %d times: the right folder %d, the folder behind the link %d, refused %v\n", way.name, tries, right, wrong, refused)
	}
	stop.Store(true)
	wait.Wait()
	fmt.Printf("%d swaps meanwhile\n", swaps)
}

// ---- Folders to search ----

// growWorktree makes a worktree of empty files, 20 in each folder, with a few protected names and .env files.
func growWorktree(args []string) {
	count, err := strconv.Atoi(args[1])
	check(err)
	write := func(parts ...string) {
		path := filepath.Join(append([]string{args[0]}, parts...)...)
		check(os.MkdirAll(filepath.Dir(path), 0o755))
		check(os.WriteFile(path, nil, 0o644))
	}
	write(".git")
	write(".env")
	write(".claude", "settings.json")
	for _, folder := range []string{".", "sub", "pkg/app"} {
		write(folder, ".vscode", "settings.json")
	}
	write("sub", ".env")
	write("sub", "app.txt")
	for i := range count - 8 {
		write("src", fmt.Sprintf("part%d", i/2000), fmt.Sprintf("group%d", i/200%10), fmt.Sprintf("folder%d", i/20%10), fmt.Sprintf("file%d.go", i))
	}
}

var protectedNames = map[string]bool{
	".git": true, ".claude": true, ".vscode": true, ".idea": true, ".envrc": true, ".mcp.json": true,
	".husky": true, ".githooks": true, "_tenter": true, ".tenter": true, ".env": true,
}

// scanWorktrees searches folders for protected names and .env, and for files with a second name.
// The first argument is "matches" to look at the names of links only for what it finds, or "all" for every file,
// and the second is how many folders to read at once.
func scanWorktrees(args []string) {
	everyFile := args[0] == "all"
	readers, err := strconv.Atoi(args[1])
	check(err)
	var files, found, second atomic.Int64
	slots := make(chan struct{}, readers)
	var wait sync.WaitGroup
	var visit func(folder string, protected bool)
	visit = func(folder string, protected bool) {
		defer wait.Done()
		slots <- struct{}{}
		handle, err := os.Open(folder)
		check(err)
		entries, err := handle.ReadDir(-1)
		check(err)
		handle.Close()
		for _, entry := range entries {
			match := protectedNames[entry.Name()]
			if match {
				found.Add(1)
			}
			path := folder + "/" + entry.Name()
			if entry.IsDir() {
				wait.Add(1)
				go visit(path, protected || match)
				continue
			}
			files.Add(1)
			if everyFile || protected || match {
				var info syscall.Stat_t
				check(syscall.Lstat(path, &info))
				if info.Nlink > 1 {
					second.Add(1)
				}
			}
		}
		<-slots
	}
	begin := time.Now()
	for _, folder := range args[2:] {
		wait.Add(1)
		go visit(folder, false)
	}
	wait.Wait()
	fmt.Printf("%s, %d at once: %d ms, %d files, %d protected or closed, %d with a second name\n",
		args[0], readers, time.Since(begin).Milliseconds(), files.Load(), found.Load(), second.Load())
}
```

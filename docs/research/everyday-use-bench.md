# Measurement: what tenter costs in everyday use

| What you do | Outside | In a tent |
| --- | --- | --- |
| Start Claude, until you can type | 0.23 s | 0.25 s |
| `git status` in a repository of 200 files, and of 5 000 | 3 ms, 14 ms | 4 ms, 22 ms |
| `git add` and `git commit` of one file, in 200 files and in 5 000 | 0.01 s, 0.04 s | 0.12 s, 0.27 s |
| Search 5 000 files with `grep` | 33 ms | 56 ms |
| `go build` and `go test` of a small module | 0.4 s | 0.4 s |
| Open a new https connection | 3 ms | 5 ms |
| Have Claude write a small function with a test, and commit it | 8.5 s | 11.7 s |
| Memory for each agent | Claude: about 31 MB of its own, and about 115 MB of files that all Claudes share | Claude: the same at the prompt. tenter adds 1.1 MB of its own, and 1.4 to 4 MB with its share of files |
| Memory for the camp, which all the agents share | | 11 MB with no tent, and 18 MB with ten agents that have sent nothing. With one agent that has worked, 18 to 20 MB. Shared files count whole |

**The programs an agent runs are not noticeably slower in a tent: the largest cost is 0.1 to 0.23 s for each commit.**
What could be noticed was that Claude first read the text about the tent.
In five short sessions the tent went with about two more turns and 2.6 s more waiting for the model,
but part of both came from the bench, whose list of allowed commands refused a call in four of the five tent sessions.
Five sessions do not show how much is left for tenter.

```yaml
status:   open
outcome:  open; a commit takes 0.1 to 0.23 s more in a tent, other commands up to about 25 ms, and each agent 1.4 to 4 MB more. Claude used more turns in a tent, partly because the bench's list of allowed commands refused calls, and five sessions do not show how much is left for tenter
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory, ext4 on an NVMe disk, processor governor powersave
tools:    tenter and tenter-proxy built from commit 56f1d21 as the README says; bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1, Claude Code 2.1.358 with the model Haiku 5.5
method:   the same work in a tent and outside, by turns, in throwaway projects and camps, on a machine that was busy with other work
```

Times are medians. "Slowest" is the slowest of all the runs of that row.
The packs are `claude` and `git`, and `go` too where Go is used.

**The machine was very busy**, with a load average of 15 to 65 on 12 processors.
Both places had the same load, since they took turns, so compare the two columns with each other.
The times themselves are longer here than at a lower load:
[an earlier measurement](tent-start-time-rust.md) had 56 to 62 ms for a start with only the pack `default`,
in rounds at loads of 5 to 7,
and 77 to 78 ms for a small `git add` and `git commit` in a repository of 300 files.

## 1. Start

| What | Runs | Outside | Tent | Difference | Slowest outside | Slowest in a tent |
| --- | --- | --- | --- | --- | --- | --- |
| `true`, and `tenter run true` | 20 | 1.3 ms | 102 ms | 100 ms | 4.7 ms | 256 ms |
| Claude in a terminal, until its prompt | 10 | 229 ms | 253 ms | 24 ms | 295 ms | 292 ms |
| `tenter up` for a new camp | 10 | | 58 ms | | | 76 ms |

- **Claude reached its prompt in both places** with a made-up login.
- **Claude is only 24 ms later in a tent, though a tent takes longer than that to make.**
  So Claude itself comes faster to its prompt there. The cause was not looked for.
  One known difference is that the proxy refuses a request that Claude sends at each start,
  straight to `api.anthropic.com` and not the way the pack gives it. Outside, that request goes out.
- `tenter run true` holds the end of the tent too, and the start of Claude does not.

## 2. Work without a model

In a repository of 200 text files:

| What | Runs | Outside | Tent | Difference | Slowest outside | Slowest in a tent |
| --- | --- | --- | --- | --- | --- | --- |
| `git status` | 20 | 3.0 ms | 3.8 ms | 0.7 ms | 5.1 ms | 6.0 ms |
| `git diff` | 20 | 2.3 ms | 3.2 ms | 0.8 ms | 3.7 ms | 5.5 ms |
| `git add`, 1 file | 20 | 2.7 ms | 58 ms | 55 ms | 4.1 ms | 73 ms |
| `git commit`, 1 file | 20 | 6.4 ms | 60 ms | 54 ms | 30 ms | 133 ms |
| `git add`, 20 files | 20 | 6.0 ms | 64 ms | 58 ms | 9.3 ms | 97 ms |
| `git commit`, 20 files | 20 | 7.5 ms | 59 ms | 52 ms | 14 ms | 112 ms |
| `grep` through all files | 20 | 2.3 ms | 3.0 ms | 0.7 ms | 3.4 ms | 6.5 ms |
| Write 200 files of 1 kB | 20 | 3.2 ms | 3.6 ms | 0.3 ms | 5.9 ms | 5.4 ms |

In a repository of 5 000 text files:

| What | Runs | Outside | Tent | Difference | Slowest outside | Slowest in a tent |
| --- | --- | --- | --- | --- | --- | --- |
| `git status` | 20 | 14 ms | 22 ms | 8 ms | 88 ms | 64 ms |
| `git diff` | 20 | 8.4 ms | 14 ms | 6 ms | 25 ms | 31 ms |
| `git add`, 1 file | 20 | 11 ms | 115 ms | 104 ms | 45 ms | 239 ms |
| `git commit`, 1 file | 20 | 27 ms | 167 ms | 140 ms | 70 ms | 400 ms |
| `git add`, 20 files | 20 | 26 ms | 142 ms | 116 ms | 119 ms | 278 ms |
| `git commit`, 20 files | 20 | 20 ms | 99 ms | 79 ms | 83 ms | 292 ms |
| `grep` through all files | 20 | 33 ms | 56 ms | 23 ms | 106 ms | 190 ms |
| Write 200 files of 1 kB | 20 | 4.3 ms | 5.4 ms | 1.2 ms | 22 ms | 14 ms |

- **The two git commands that go through [the git door](../design/git.md#the-git-door) cost the most.**
  `git add` and `git commit` of one file take 118 ms together in the small repository against 9 outside,
  and 269 ms in the large one against 42.
  Each of these four is the median of the two times added for each run,
  so they can differ from the sums of the medians in the table.
- **The door costs more in a large repository:** 52 to 58 ms for each command with 200 files, and 79 to 140 ms with 5 000.
  [A later measurement](git-door-large-repository.md) shows where that time went, and what was cut.

A small Go module of two packages:

| What | Runs | Outside | Tent | Difference | Slowest outside | Slowest in a tent |
| --- | --- | --- | --- | --- | --- | --- |
| `go build`, one package changed | 5 | 218 ms | 195 ms | -22 ms | 255 ms | 252 ms |
| `go test`, one package changed | 5 | 178 ms | 223 ms | 45 ms | 234 ms | 284 ms |
| `go build`, nothing changed | 5 | 179 ms | 157 ms | -22 ms | 283 ms | 232 ms |
| `go test`, nothing changed | 5 | 142 ms | 165 ms | 23 ms | 252 ms | 221 ms |

Two of the four are faster in the tent, so with five runs at this load, Go shows no difference that can be trusted.

## 3. Network

| A small request over https | Runs | Outside | Tent | Difference | Slowest outside | Slowest in a tent |
| --- | --- | --- | --- | --- | --- | --- |
| On a new connection | 100 | 2.9 ms | 5.1 ms | 2.2 ms | 9.2 ms | 16 ms |
| On a kept connection | 100 | 0.21 ms | 0.41 ms | 0.20 ms | 2.1 ms | 4.5 ms |

**How the proxy was allowed to reach the server:** the real proxy refuses every address on this machine.
For this part alone, `tenter-proxy` was built from the same code with another first function.
It looked one made-up name up as a public number, and connected to the test server in place of that number.
The policy listed that name and its port. All other code of the proxy was the ordinary one.
No name was looked up over the network in either place, so the figures leave that out.

## 4. A whole session with the real Claude

Claude wrote a Go function and a table test, ran the test, and committed. There were five sessions in each place, in seconds:

| | Outside, median | Tent, median | Difference | Outside, each | Tent, each |
| --- | --- | --- | --- | --- | --- |
| From the start to the result | 8.5 | 11.7 | 3.2 | 7.4, 10.2, 8.5, 8.0, 9.2 | 10.0, 9.3, 13.9, 13.3, 11.7 |
| Waiting for the model, by Claude's own result | 7.5 | 10.0 | 2.6 | 6.5, 7.5, 7.5, 6.6, 8.5 | 8.6, 7.7, 11.0, 11.8, 10.0 |
| **The rest** | **1.0** | **1.6** | **0.5** | 0.9, 2.7, 1.0, 1.5, 0.7 | 1.4, 1.6, 2.9, 1.4, 1.7 |
| Of the rest, while a tool ran | 0.6 | 1.2 | 0.5 | 0.6, 2.1, 0.6, 1.2, 0.4 | 1.2, 1.1, 2.6, 1.0, 1.4 |
| Turns | 7 | 9 | 2 | 7, 7, 7, 6, 8 | 9, 7, 9, 9, 8 |

- **All ten sessions ended well**, each with one commit that holds both files.
- **The rest is half a second longer in a tent.**
  It holds the start of the tent, the commit through the git door, and the tools of the extra turns.
- **Most of the difference is time with the model, and part of it came from tenter.**
  The pack then told Claude to read `/etc/tenter` before it started, and all five sessions did.
  [The pack now takes the text in from the start](../design/claude.md#the-files-the-pack-puts-in),
  and these figures are from before that.
  Two of them also tried to read the policy, and that try seems to have been refused as well.
- **In four of the five, the first try to read `/etc/tenter` was refused**,
  not by the tent but by the bench's own list of allowed commands.
  Each of those tries also ran `go version`, which is not on the list.
  The second try of three sessions still joined `cat /etc/tenter` with other commands, and seems to have gone through.
  Trying again cost another turn, which a user who lets Claude run commands freely does not have.
  One session outside had a command refused by the same list.
  Which call was refused is read from the order of the calls and the number of refusals,
  since the result files do not say it.
- **The refused calls** in each session, in the order of the table, were 0, 0, 0, 0, 1 outside
  and 1, 1, 2, 2, 0 in the tent.
  The turns less the refused calls have the median 7 in both places:
  7, 7, 7, 6, 7 outside and 8, 6, 7, 7, 8 in the tent.
  The one tent session with nothing refused had 8 turns, 10.0 s with the model and 11.7 s in all.
- The model's own time differs much from one session to the next, so five sessions show the direction and not the exact cost.

## 5. Memory

`RssAnon` is what a process holds for itself.
`Pss` also counts the files it runs from, each shared between all that use it.
Other Claudes ran on the machine and took a share of Claude's files,
so `Pss` for Claude would be higher with fewer of them.
The figures are in MB of 1000 kB, as sums over all the processes of the row, for rounds 1 and 2.

| At the prompt | 1 agent, `RssAnon` | `Pss` | 4 agents, `RssAnon` | `Pss` | 10 agents, `RssAnon` | `Pss` |
| --- | --- | --- | --- | --- | --- | --- |
| Claude outside | 32.6, 30.6 | 38.9, 37.9 | 123, 125 | 143, 149 | 309, 311 | 355, 357 |
| Claude in tents | 31.1, 30.6 | 36.9, 37.9 | 125, 125 | 149, 149 | 311, 302 | 356, 347 |
| `tenter run` | 0.44, 0.44 | 2.00, 2.00 | 1.76, 1.76 | 3.83, 3.83 | 4.42, 4.42 | 6.63, 6.64 |
| `bwrap`, two processes for each tent | 0.41, 0.40 | 0.39, 0.38 | 1.61, 1.61 | 1.26, 1.32 | 4.33, 4.09 | 3.48, 3.20 |
| The first program in the tent | 0.24, 0.24 | 1.45, 1.45 | 0.97, 0.96 | 2.58, 2.58 | 2.40, 2.39 | 4.13, 4.12 |
| **tenter for each agent** | **1.1, 1.1** | **3.8, 3.8** | **1.1, 1.1** | **1.9, 1.9** | **1.1, 1.1** | **1.4, 1.4** |
| The camp daemon | 0.57, 0.57 | not readable | 1.64, 1.61 | not readable | 4.54, 4.26 | not readable |
| The proxy | 1.81, 1.84 | not readable | 2.30, 2.32 | not readable | 3.10, 3.08 | not readable |

- **Claude holds as much in a tent as outside.**
  By `Pss`, what tenter adds for each agent is 4 % of Claude's with ten agents, and 10 % with one.
  By `RssAnon` it is about 4 % with one agent and with ten.
- **The camp:** the kernel does not give `Pss` for the daemon and the proxy, since they
  [give no core dumps](../design/camp.md#the-camp-daemon).
  All that is resident, with shared files counted whole, is the most it can be:

| All that is resident in the camp, in MB | Round 1 | Round 2 |
| --- | --- | --- |
| No tent | 10.7 | 10.8 |
| 1 agent | 12.7 | 12.8 |
| 4 agents | 14.4 | 14.4 |
| 10 agents | 18.1 | 17.8 |

**After a session of part 4**, with Claude still alive, read two seconds after its result:

| | `RssAnon` | `Pss` |
| --- | --- | --- |
| Claude outside, five sessions | 37.0 to 40.6 | 46.2 to 49.7 |
| Claude in a tent, five sessions | 27.1 to 28.2 | 36.2 to 37.5 |
| tenter for that agent | 1.2 | 3.4 to 3.9 |
| The camp daemon | 0.6 to 1.5 | not readable |
| The proxy | 6.6 to 7.1 | not readable |

- **All that is resident in the camp**, the daemon and the proxy together with shared files counted whole,
  was 18.5 to 19.7 MB in the tent sessions, each with one tent.
  The last four tent sessions used one camp after each other.
- **The proxy grew from 1.8 to about 7 MB** once Claude had talked with the model through it.
- Claude outside held more here, and not at the prompt.
  In part 4 it had the operator's own account folder, and in the tent a new one.
  That is a likely cause, and it was not checked.
- These Claudes ran without a terminal, so do not compare them with those at the prompt.

## 6. A camp at rest

Two camps side by side for five minutes, one with no tent and one with a Claude idle at its prompt:

| | Processor time in five minutes | `RssAnon`, start and end |
| --- | --- | --- |
| No tent, the daemon | 10 ms | 0.22 and 0.22 MB |
| No tent, the proxy | 29 ms | 1.27 and 1.28 MB |
| One idle tent, the daemon | 12 ms | 0.58 and 0.58 MB |
| One idle tent, the proxy | 30 ms | 1.74 and 1.74 MB |

**That is about 0.01 % of one processor**, and the memory did not grow.

## How it was measured

### The load

| Part | Load average over one minute, start and end | Claudes running, start and end | Build processes, start and end |
| --- | --- | --- | --- |
| 1, `true` | 17.5 and 18.9 | 16 and 16 | 7 and 5 |
| 1, `tenter up` | 17.8 and 17.8 | 16 and 16 | 7 and 7 |
| 1, Claude | 17.8 and 16.9 | 16 and 17 | 7 and 6 |
| 2, 200 files | 16.0 and 15.5 | 15 and 15 | 6 and 6 |
| 2, 5 000 files | 15.5 and 20.6 | 15 and 14 | 6 and 9 |
| 2, Go | 24.4 and 23.9 | 15 and 15 | 5 and 1 |
| 3 | 18.9 and 18.9 | 16 and 16 | 4 and 4 |
| 4, the first session in each place | 23.9 and 30.6 | 15 and 17 | 1 and 4 |
| 4, the other four | 64.0 and 38.1 | 16 and 17 | 15 and 1 |
| 5, round 1 | 41.3 and 34.0 | 20 and 17 | 5 and 10 |
| 5, round 2 | 33.0 and 64.7 | 17 and 16 | 12 and 21 |
| 6 | 30.9 and 42.4 | 17 and 21 | 4 and 6 |

The other runs were agents at work, with builds of Rust, Go or .NET. Only their number was noted.
The parts ran one after the other, part 6 before part 5 and between the first session of part 4 and the rest.
At least 12.8 GB of memory was available at each start and end, so nothing was stopped at four agents.

### The two places

- **The same:** the programs, a throwaway home folder, the Go caches in it, the variables that both were started with,
  and the variable that turns off Claude's reports and updates.
  Each place had a repository or module of its own with the same content.
- **Who went first** changed each time, but in part 5 outside always did.
  In parts 1 to 3, one untimed run of each kind went before the timed ones.
- **In parts 2 and 3**, a small Go program ran in one tent for the whole part, and the same program ran outside.
  Each timed its own work, so the start of the tent is in none of those figures.
  The 200 files were written by that program itself.
- **The changes** for `git status` and `git diff` were one line in one file. The Go change was a constant in one package,
  and that `go test` ran with `-count=1`, so that the test was run and not only looked up.
- **Claude in a terminal** counts from right before the start until the sign `❯` was written, on a terminal of 40 lines.
  Nothing was typed. The screen was looked at once in each place, and the sign stood only at the line to type in.
- **The folders above the project** exist outside, and Claude looks for instructions there. In the tent they are not there.
- **Processor time** is the sum of what the kernel says for each living thread of the process.

### The sessions

- **The same:** the job, the model, at most 20 turns, `--no-session-persistence`, `--strict-mcp-config`
  and a list of allowed tools: reading and writing files, `go test`, and five git commands.
  Claude got the job as a message and stayed alive after its result, so that its memory could be read.
- **In the tent:** a new account folder, and the real login outside it, put in by the proxy.
  The pack named the real login file, and had no line for renewing it.
- **Outside:** the operator's own account folder where it lies, with `--safe-mode` and `--setting-sources project`,
  which leave out hooks, plugins, skills, `CLAUDE.md` and the user's settings.
- **The login** had more than two hours left at the start of each run. Nothing renewed it.
- **"The rest"** is the time from the start to the result, less `duration_api_ms` in Claude's result.
  "While a tool ran" is from the line where Claude asks for a tool to the line with what it gave back.

## What was not tried

- A quiet machine.
- Long sessions, large builds, and Claude with subagents.
- Another model than Haiku 5.5, and more than five sessions in each place.
- Requests over the internet: the time for looking up a name through the proxy is in no figure of part 3.
- The packs `dotnet` and `go` with large caches of their own.
- Several agents at work at the same time. In part 5 they were idle.
- Another system, kernel or disk.

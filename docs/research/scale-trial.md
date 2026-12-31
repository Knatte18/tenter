# Trial: tenter with up to 120 agents, gates and merges at the same time

Does tenter hold when one program starts up to 120 agents,
each in a tent of its own, in many worktrees of one repository?
What fails first, and what gets slow?

```yaml
status:   open
outcome:  open; tenter holds at 120 tents on this machine, but the git door is very slow there, and one fault can block the commits of a worktree
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory and 34 GB of swap
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit 77a9790; bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1
method:   stand-ins for the agents and for the program that starts them, in one throwaway camp, on a machine that was busy with other work
```

## The answer

**tenter holds at 120 agents on this machine.**
Every tent started, the locks at the top of each agent's own worktree held, no commit was lost,
and the network and the commands outside stayed fast.

**The git door gives way first.**
With 120 tents that each open all 31 checkouts, a `git add` took 28.6 s in the median and 57.9 s at most.
That time holds the wait for a turn: the door takes one command at a time in each worktree, and four tents shared each.
[Its limit of 60 s](../design/git.md#the-git-door) counts only from when a command has its turn.
With `tenter run --write .`, so that each tent can change only its own worktree,
the same 120 tents had 1.7 s in the median and 9.7 s at most, in a later run with a camp daemon started anew.
A program that starts many agents over many worktrees should use it.

**One fault is serious at any number of tents:** a git command that is cut off at the wrong moment
can block all later commits in its worktree, without a limit in time, until someone runs `tenter up`.
It is [the first fault](#the-faults) below.

| Part | Result | Took | Load average over one minute |
| --- | --- | --- | --- |
| 1. 10, 40, 80 and 120 tents | Holds. The git door slows down from 40 tents on | 6 min 44 s | 31 to 69 |
| 1 again, 120 tents with `--write .` | Holds, with a median `git add` that is 17 times faster | 1 min 30 s | 32 to 64 |
| 2. 14 gates at once beside 40 agents | Each gate gave the same answer as alone. Git commands of the agents took 20 s meanwhile | 3 min 32 s | 19 to 71 |
| 3. 200 short tents beside 40 agents | The locks that were asked about held, and the held folders were kept and removed as described | 4 min 58 s | 48 to 101 |
| 4. Things that go wrong | All came back with one `tenter up`, but for the blocked worktree and the tents of a removed one | 5 min 21 s | 48 to 93 |
| 5. `tenter down` | Took 1.0 s, and left two processes of the first fault | 16 s | 39 to 45 |

With the short trials of the faults, all took about 24 minutes.

## The faults

1. **A git command that is cut off while its room is made can block its worktree.**
   Every later command of the git door there then hangs, for each tent, also a new one.
   In part 3 this happened once by itself, when 40 agents were ended in the midst of their work.
   In part 4, a `git add` in that worktree waited 76 s, until the camp daemon was killed for another reason.
   Neither the agent, the user nor the file `faults` was told anything.

   The shortest way to show it, in a tent with the pack `git`, hung after fewer than 50 rounds:

   ```bash
   echo a > cut.txt
   for i in $(seq 1 100); do
     git add cut.txt 2>/dev/null & p=$!
     sleep 0.0$((RANDOM % 90 + 10)); kill -9 $p 2>/dev/null; wait $p 2>/dev/null
   done
   timeout 12 git add cut.txt; echo $?     # 124: it hangs
   ```

   - The doorman kills the program that makes the room, and the outer process of `bwrap` dies with it.
     The inner one lived on without a parent, in a read of an eventfd that nobody else had left to write to.
     It holds the pipes of the room, so the doorman waits for them, and keeps the turn of the worktree.
   - After a kill, the doorman waits without a deadline,
     and [the wait for a turn](../design/git.md#the-git-door) has none either.
   - `tenter up` frees the worktree. The left process stays, also after `tenter down`.
     `TERM` did not end it, and `KILL` did.
2. **Removing a worktree makes git commands fail in the tents of other worktrees.**
   The git room holds the places of every checkout that the tent opens,
   and is refused when one goes away while it is made.
   31 commands failed within 3.5 s of one removal beside 40 agents. The same command works when it is run again:

   ```text
   tenter: error: the git doorman could not run git: the mount of <camp>/wt/w05/.claude cannot be checked: No such file or directory (os error 2)
   ```

   To show it, run `git add` in a loop in a tent, and `git worktree remove --force` on another worktree outside.
   Three removals made three commands fail.

Three more things are no faults against the design, but cost something at this scale:

- **The git rooms mount far more than git needs**, which [part 1](#why-the-git-door-gets-slow) explains.
- **`tenter up` after the end of the door process alone replaces the camp daemon too**, which was healthy.
  So the repair cuts off every long answer and every git command that is under way, and the fault itself did not.
- **The camp daemon keeps most of the memory that it once needed**, as [part 5](#part-5-what-is-left) shows.

## Part 1: steps in scale

Each step started its tents ten at a time, and then ran for 60 s,
at 80 and 120 tents for 6 and 7 s more, until the orchestrator had done its last round.
Meanwhile the stand-in for the orchestrator fetched, merged a branch, made and removed a worktree,
and ended one agent and started another, about every two seconds at 10 tents and every eleven at 120.

Times are in milliseconds, as median, 95 % and slowest. All but the first row are from that time.

| | 10 tents | 40 | 80 | 120 | 120 with `--write .` |
| --- | --- | --- | --- | --- | --- |
| Start of a tent, ten at once | 2825, 2944, 2944 | 3662, 9826, 9905 | 2181, 6499, 7051 | 6985, 11 425, 12 691 | 1994, 4247, 5130 |
| Start of a tent, one at a time | 561, 1929, 2932 | 676, 5874, 10 375 | 5554, 9731, 9731 | 11 830, 13 294, 13 294 | 540, 1404, 1639 |
| `git add`, through the door | 735, 2172, 2341 | 2082, 10 930, 12 849 | 12 529, 24 100, 28 903 | 28 589, 47 230, 57 936 | 1678, 5861, 9695 |
| `git commit`, through the door | 785, 2030, 2148 | 2386, 7786, 11 678 | 10 726, 24 105, 25 392 | 26 337, 45 975, 55 413 | 2114, 6638, 10 237 |
| `git status`, in the tent | 20, 413, 730 | 12, 28, 240 | 13, 32, 59 | 18, 40, 56 | 27, 68, 112 |
| `tenter outside` | 8, 19, 20 | 8, 21, 33 | 10, 30, 46 | 17, 29, 36 | 23, 59, 97 |
| A short request on a new connection | 8, 26, 77 | 5, 17, 32 | 6, 18, 70 | 8, 20, 42 | 12, 40, 153 |
| How late a line of a long answer came | 0.4, 5, 35 | 0.4, 3, 26 | 0.5, 3, 28 | 0.9, 5, 43 | 1.6, 10, 104 |
| `git worktree add`, outside | 71, 126, 265 | 63, 134, 136 | 65, 188, 188 | 81, 256, 256 | 116, 350, 726 |
| `git merge`, outside | 4, 45, 49 | 26, 57, 88 | 35, 87, 87 | 41, 130, 130 | 62, 150, 304 |
| All tents started after | 3 s | 21 s | 23 s | 86 s | 26 s |
| Commands through the door in a second | 0.9 | 3.2 | 3.3 | 2.2 | 9.5 |

- **The figures at 120 are too low for the git door.** A command counts when it ends within the step,
  and some that had waited up to 56 s were cut off when the step ended.
  Their wait and their work were not timed apart.
- **The agents committed far more often than real ones do**, each about every 20 s when the door was fast.
  At 120 tents, half of the commands that ended had ended before the last tent was started.
- `git status` and `git diff` do not go through the door, and stayed fast at every step.
- One agent at a time was started by the orchestrator, so the second row has only 6 to 32 starts in a step.

**Errors.** No tent was refused, no request failed, and no call of `tenter outside` failed or got another tent's answer.
Every error of the agents was one of these:

- `signal: terminated` for a `git add` or `git commit` that ran when its own tent was ended:
  3 at 10 tents, 8 at 40, 63 at 80, 107 at 120, and 7 with `--write .`.
  `tenter run` passes `TERM` on to the program and all in its process group, so the git of an agent ends with it.
- `open files/d98/f10.txt: no such file or directory`, and the same from `grep`:
  7 writes and as many calls of `grep` at 120 tents, 21 of each with `--write .`, and none in the other steps.
  This is a mistake in the stand-in, which looked in two folders that were never made.

### What the programs of the camp use

The most in each step. Memory is what a process holds for itself, `RssAnon`.
Processor use is in processors, over the time of the step, with that of the children that had ended.

| | 10 tents | 40 | 80 | 120 | 120 with `--write .` |
| --- | --- | --- | --- | --- | --- |
| **Camp daemon**: memory | 37 MB | 156 MB | 213 MB | 254 MB | 192 MB |
| Open files, threads | 120, 38 | 556, 152 | 1116, 314 | 1622, 471 | 1262, 408 |
| Processes of the git rooms and the proxy | 25 | 125 | 163 | 175 | 100 |
| Processors | 0.05 | 0.26 | 0.37 | 0.34 | 1.07 |
| **Proxy**: memory | 8 MB | 15 MB | 24 MB | 32 MB | 33 MB |
| Open files, threads | 50, 10 | 170, 14 | 330, 16 | 488, 19 | 492, 21 |
| Processors | 0.01 | 0.04 | 0.06 | 0.07 | 0.08 |
| **Door process**: memory | 5 MB | 17 MB | 29 MB | 41 MB | 28 MB |
| Open files, threads | 30, 14 | 100, 43 | 179, 84 | 262, 124 | 259, 124 |
| Processors | under 0.01 | 0.01 | 0.02 | 0.02 | 0.06 |
| Least available memory on the machine | 10.2 GB | 10.8 GB | 10.5 GB | 10.8 GB | 9.0 GB |

- **The proxy is one process**, counted with the git rooms under the camp daemon.
  No process was seen under the proxy or under the door process, at looks that were one second apart.
- **Memory is not what limits the number of tents here**, and nothing came near the 4 GB where a step was to stop.
- The limit on open files was 524 288 for every process.
  The door process has [the usual limit](../design/doors.md#the-door-process), which is 1024 on many systems.
  It held about two for each tent, so 120 agents fit there too, as long as few of them call at once.

### Why the git door gets slow

**With 40 tents, the rooms mostly waited in the kernel, and did not compute.**
In part 4, every process under the camp daemon was looked at once a second.
No such look was taken with 80 or 120 tents that open all checkouts.
Of the `bwrap` processes in an uninterruptible wait, two of three stood in `m_start`, which reads the list of mounts,
and one of ten in `do_lock_mount`, which adds one. For a quarter, the kernel named no place.
Both take a lock that all mounts on the machine share.
In parts 3 and 4 the whole trial used at most 2.3 processors.

**The number of mounts seems to decide.**
A tent that opens all 31 checkouts has 284 mounts, and one with `--write .` 101.
A git room gets the places of its tent, but for the programs:
also the locks and the closed files of checkouts that the command cannot touch.
One tent alone, with nothing else in the camp, took 190 to 340 ms for an `add` with all checkouts,
and 90 to 170 ms with `--write .`.
At 120 tents, that difference of two became one of 17 in the median `git add`.
The load and the new camp daemon also differ between those two runs, so the 17 is not the effect of the mounts alone.
Both runs had the queue for each worktree,
which can turn a smaller difference in the time of one command into a larger one in the median.

**Part of the time is the wait for a turn.**
At 120 tents, 2.2 commands a second ended without an error,
and at most 30 can run at once, one for each worktree with tents.
By those two figures, a command ran for about 14 s on average at most once it had its turn,
so most of a median of 28.6 s was waiting.
This is worked out, and not measured.

[The earlier measurement](git-door-bench.md) had commands of many seconds with 40 tents,
before the programs were left out of the rooms, and with no wait for a turn.

## Part 2: gates at the same time

Each gate ran `go build -p 1` and `go test -p 1 -count=1`, with `GOMAXPROCS=1`,
for 20 small packages in a tent with `--without git`.
In 4 of the 14 worktrees, a test or the build was broken on purpose.
Each gate ran once alone, and then twice with all 14 at once beside 40 agents.

**No gate gave another answer than alone**, by its exit code and what it wrote to its output, without the times.
A gate took 5.5 s alone (6.9 at most) and 29.8 s with the others (41.3 at most).

| What the agents noticed, in ms: median, 95 % and slowest | 30 s before | During | 30 s after |
| --- | --- | --- | --- |
| `git add` | 677, 2233, 2818 | 20 657, 27 469, 33 501 | 16 822, 29 739, 32 253 |
| `git commit` | 733, 2663, 2821 | 20 809, 36 780, 37 228 | 16 865, 38 777, 39 763 |
| `git status` | 11, 30, 57 | 32, 225, 402 | 27, 51, 55 |
| `tenter outside` | 8, 22, 26 | 23, 54, 87 | 20, 34, 53 |
| A short request | 4, 16, 27 | 13, 37, 279 | 12, 32, 115 |
| A line of a long answer | 0.3, 3, 21 | 1.1, 8, 34 | 1.3, 8, 49 |

- Nothing failed. Only the git door was slow enough to be noticed.
- **The gates may not be the whole cause**: the load stayed at 66 to 71 in the 30 s after they had ended,
  and the git door stayed slow with it.
  How much of the load came from the trial, and how much from other work, was not measured in this part.

## Part 3: coming and going

- **All 200 short tents started**, at most 20 at a time, beside 40 agents.
  A start took 20.4 s in the median and 33.4 s at most, at a load between 48 and 101.
  The trial used 1.6 of the 11.9 processors that were busy.
  That small share does not show that other work made the starts slow,
  since a process that waits for a lock uses no processor.
- **The locks of the living tents held.** Each agent asked the kernel, at every other round of its work,
  whether `.git` and the six held names at the top of its worktree were still read-only.
  All 622 answers in this part were yes, those of the short tents included, and so were all those of parts 1 and 2.
  In part 4, only the two agents in the worktree that was removed got another answer.
  The locks in other checkouts and the closed `.env` were not asked about.
- **Tents in one worktree that start and end at the same moment** did no harm.
  In this part the starts took so long that the two of a pair ended 0.1 to 7.2 s apart.
  So 20 more pairs ran at the start of part 4, which waited until both were ready:
  they ended 29 to 167 ms apart, and every held folder was still there.
- **The held folders are left and removed as [paths.md](../design/paths.md#protected-folders-that-are-missing) says:**

| When | Held folders, of 31 checkouts with 6 names each |
| --- | --- |
| Before the first tent | 0 |
| 40 agents live | 186 |
| After 200 short tents, 40 agents live | 186 |
| All tents ended, the last 40 at once | 0 |

The limit of 20 checkouts holds for one tent. The next tent takes ten more, so all 31 were held once two tents lived.
The first tents of each step were told that they left out ten,
and they have no lock on the missing names there for as long as they live.

## Part 4: things that go wrong

40 tents ran. After each kill of a program of the camp, nothing was done for 15 s, to see what comes back by itself.

| What was done | What the other tents lost | What came back by itself | What a user must do |
| --- | --- | --- | --- |
| `KILL` to ten `tenter run` at once | Nothing. All 41 processes of the ten were gone after 0.2 s, and all held folders stayed | | Start the ten again |
| `KILL` to the proxy | The network, and 40 long answers cut off. The camp daemon ends too, so `git add` and `git commit` are refused. `tenter outside` works | Nothing | `tenter up`, 0.6 s |
| `KILL` to the door process | `tenter outside`: 27 calls refused. Git and the network work, and new tents start | Nothing | `tenter up`, 1.2 s. It also cut off 40 long answers and 9 git commands |
| `KILL` to the camp daemon | As for the proxy: 40 long answers and 20 git commands cut off, and new ones refused | Nothing | `tenter up`, 1.0 s |
| A worktree with two live tents removed | 31 git commands failed within 3.5 s, by [the second fault](#the-faults) | The other tents, at once | Start the two tents again |
| `tenter up` with one address more in the policy | 40 long answers and 35 git commands cut off | All, 2.7 s after the start of `tenter up` | Nothing. New tents have the address |

- **After each `tenter up`, all 40 tents had their network back within half a second**, without being started again.
- What the agents were told says what to do:

  ```text
  tenter: error: the git doorman does not answer: someone outside the tent must run tenter up
  tenter: error: the git doorman gave no answer: look with git status and git log at whether the command was done, and when it was not, try again
  503 Service Unavailable: tenter's proxy outside this tent does not answer, so the tent has no network. Someone outside the tent must run tenter up.
  tenter: error: the command was not run outside: the camp does not answer: someone outside the tent must run tenter up, and start a new tent if that does not help
  ```

- One second after the kill of the daemon, `tenter camps --json` said `crashed` for the camp,
  and one second after that of the door process, it said so for its `door`.
  One second after the kill of the proxy it still said `running`, and at the next look, after 15 s, `crashed`.
- **The two tents in the removed worktree do not come back**, also when a worktree is made at the same path again.
  Their programs stand in a folder that is gone: `fatal: Unable to read current working directory: No such file or directory`.
  Their network goes on.

## Part 5: what is left

`tenter down --yes` with 40 live tents took 1.0 s.
Against a list taken before the camp was first started, this was left:

| Kind | Left |
| --- | --- |
| Processes | Two `bwrap`, both from [the first fault](#the-faults), each with a mount namespace of its own |
| Mounts, sockets, marks in the runtime folder, lock files, held folders | None |
| Records | `.tenter` with the network log, `faults` and the last policy, and an empty `agreed-checksums` in the home folder |

**The commits.** In parts 1 to 4, agents were told of 1164 commits that were made, 708 of them in part 1.
Each was there afterwards, with the content that the agent had written.
`git fsck --full` ended with 0 and named only objects that nothing refers to, as cut-off commands leave.

**Memory and open files.** From part 1 to part 3 no program grew without end,
but the camp daemon kept most of its memory:

| Own memory, in MB, at the end of each step with no tent left | Camp daemon | Proxy | Door process |
| --- | --- | --- | --- |
| A new camp | 2 | 2 | 1 |
| After 10 tents | 34 | 7 | 2 |
| After 40 | 137 | 15 | 6 |
| After 80 | 173 | 23 | 11 |
| After 120 | 207 | 31 | 16 |
| After part 2, with 40 agents and 14 gates | 202 | 18 | 16 |
| After part 3, with 40 agents and 200 short tents | 207 | 18 | 15 |

The rows are from one camp daemon, one proxy and one door process, which ran from part 1 to part 3.
While the gates of part 2 ran one at a time, the daemon held at most 164 MB, less than after the 120 tents.
The second run of 120 tents came after part 4 and before part 5, so it is not in the table.

Open files came back: the camp daemon had 15 before part 2, as in the new camp.
In part 4 all three were started anew, so it says nothing about growth.

## How many agents the figures speak for

- **120 at once is what was tried**, four in each of 30 worktrees, in one camp. More were not tried.
- With `--write .`, nothing in the figures at 120 points to a limit close by.
- Without it, **about 40 tents is where the git door begins to be noticed**, with some 30 checkouts in the camp.
  That depends on how often the agents commit, on the number of checkouts, and on the load of the machine.

## How it was run

- **The repository** had 1950 text files and a Go module of 20 packages, with 30 worktrees beside its main checkout.
  Each worktree had an ignored `.env`, which the policy closed.
- **The proxy** refuses every address on this machine, so `tenter-proxy` was built with another first function.
  It leads two made-up names to the test server, and all its other code is the ordinary one.
- **The policy:**

  ```yaml
  path:     ..
  write:    [.]
  read:     [<folder with the stand-in>]
  exclude:  [.env]
  packs:    [git, go]
  outside:
    note: {doorman: note}      # a script that prints the label of the tent and what it was given
  network:
    - pages.trial.example
    - address: model.trial.example
      via:     TRIAL_MODEL
      allow:   [GET /long]
  ```

- **Four tents that share a worktree** each committed files of their own, with `git commit -m <text> -- <file>`.
- **Once a second** the available memory, the load and the three programs of the camp were read.
  The number of open files is the size that the kernel gives for the folder `fd` of a process,
  since what lies in it cannot be read for the daemon and the proxy.
- **The second run of 120 tents** was the one repeat of part 1, since a `git add` of half a minute was hard to believe.
  It had `--write .`, and a camp daemon that had been started anew. The rest was the same.
  The machine was about as loaded: 11 of 12 processors were busy in both.
- **What else ran:** a desktop, a browser, editors, about 15 coding agents, and builds and tests of other work.
  They took most of the machine in every part, so the times are longer than on a quiet one.
  Compare the columns of a table with care, since the load was not the same in all of them.

## What this trial cannot say

- What the model's own programs use. The stand-in is a small Go program, and an agent such as Claude
  [holds some 30 MB of its own](everyday-use-bench.md#5-memory), and more while it works.
  120 of them need several GB that this trial did not use.
- How long a command at 120 tents runs once it has its turn.
- How it goes over hours or days. The longest life of a camp daemon here was 21 minutes.
- How a quiet machine, another kernel, another disk or another version of `bwrap` does.
- How a login that is renewed, or a real server on the internet, behaves at this scale.
- Whether a `tenter run` that is killed while its tent is being made leaves a process as the first fault does.
- How large repositories do with many tents. This one had 2000 files.

## The stand-ins

The code that started the tents, broke things on purpose, read the kernel's files and counted is left out.

**The agent**, which runs in each tent:

```go
// Command agent is the stand-in for an agent. It works in its tent until TERM, and writes one JSON line for each thing it did.
// With the first argument "short" it only looks at the locks, and ends at the time given.
package main

import (
	"bufio"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type record struct {
	T    int64     `json:"t"`
	Kind string    `json:"k"`
	Ms   float64   `json:"ms"`
	Err  string    `json:"e,omitempty"`
	X    string    `json:"x,omitempty"`
	List []float64 `json:"l,omitempty"`
}

var writing sync.Mutex

func say(one record) {
	one.T = time.Now().UnixMilli()
	if len(one.Err) > 500 {
		one.Err = one.Err[:500]
	}
	line, _ := json.Marshal(one)
	writing.Lock()
	defer writing.Unlock()
	os.Stdout.Write(append(line, '\n'))
}

func since(start time.Time) float64 { return float64(time.Since(start).Microseconds()) / 1000 }

// timed runs a program and records how long it took. A want that is not empty must be what it prints.
func timed(kind, want, x string, words ...string) bool {
	start := time.Now()
	out, err := exec.Command(words[0], words[1:]...).CombinedOutput()
	one := record{Kind: kind, Ms: since(start), X: x}
	if err != nil {
		one.Err = fmt.Sprintf("%v: %s", err, out)
	} else if want != "" && string(out) != want {
		one.Err = fmt.Sprintf("answered %q and not %q", out, want)
	}
	say(one)
	return one.Err == ""
}

// locks asks the kernel whether each protected name at the top of the worktree is read-only here. It writes nothing.
func locks() {
	var loose []string
	for _, name := range []string{".git", ".claude", ".codex", ".vscode", ".idea", ".husky", ".githooks"} {
		if err := syscall.Access(name, 2); err != syscall.EROFS {
			loose = append(loose, fmt.Sprintf("%s: %v", name, err))
		}
	}
	say(record{Kind: "locks", Err: strings.Join(loose, ", ")})
}

// hold keeps one long answer open, and records how late each line came.
func hold() {
	for {
		answer, err := http.Get(os.Getenv("TRIAL_MODEL") + "/long")
		if err == nil && answer.StatusCode != 200 {
			text, _ := io.ReadAll(answer.Body)
			err = fmt.Errorf("%s: %s", answer.Status, text)
		}
		if err == nil {
			say(record{Kind: "long-open"})
			var late []float64
			lines := bufio.NewScanner(answer.Body)
			for lines.Scan() {
				sent, _ := strconv.ParseInt(lines.Text(), 10, 64)
				late = append(late, float64(time.Now().UnixMicro()-sent)/1000)
				if len(late) == 50 {
					say(record{Kind: "long", List: late})
					late = nil
				}
			}
			if err = lines.Err(); err == nil {
				err = io.EOF
			}
		}
		say(record{Kind: "long-cut", Err: err.Error()})
		time.Sleep(500 * time.Millisecond)
	}
}

func main() {
	if os.Args[1] == "short" {
		locks()
		end, _ := strconv.ParseInt(os.Args[2], 10, 64)
		time.Sleep(time.Until(time.UnixMilli(end)))
		return
	}
	id := os.Args[1]
	seed, _ := strconv.ParseInt(os.Args[2], 10, 64)
	dice := rand.New(rand.NewSource(seed))
	ended := make(chan os.Signal, 1)
	signal.Notify(ended, syscall.SIGTERM)
	say(record{Kind: "ready"})
	go hold()
	own := filepath.Join("agents", id)
	os.MkdirAll(own, 0o755)
	// Each short request takes a new encrypted connection.
	web := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment,
		DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	for n := dice.Intn(6); ; n++ {
		select {
		case <-ended:
			say(record{Kind: "ended"})
			return
		case <-time.After(2*time.Second + time.Duration(dice.Intn(4000))*time.Millisecond):
		}
		start := time.Now()
		for range 5 {
			os.ReadFile(fmt.Sprintf("files/d%02d/f%02d.txt", dice.Intn(100), dice.Intn(20)))
		}
		known := fmt.Sprintf("files/d%02d/f%02d.txt", seed%100, dice.Intn(20))
		err := os.WriteFile(known, fmt.Appendf(nil, "%s %d\n", id, n), 0o644)
		one := record{Kind: "files", Ms: since(start)}
		if err != nil {
			one.Err = err.Error()
		}
		say(one)
		timed("grep", "", "", "grep", "-rlc", id, "files/"+fmt.Sprintf("d%02d", seed%100))
		start = time.Now()
		answer, err := web.Get("https://pages.trial.example/short")
		one = record{Kind: "short"}
		if err == nil {
			_, err = io.ReadAll(answer.Body)
			answer.Body.Close()
		}
		if one.Ms = since(start); err != nil {
			one.Err = err.Error()
		} else if answer.StatusCode != 200 {
			one.Err = answer.Status
		}
		say(one)
		if n%2 == 0 {
			timed("status", "", "", "git", "status", "--short")
			timed("diff", "", "", "git", "diff", "--stat")
			locks()
		}
		if n%3 == 0 {
			word := fmt.Sprintf("%s-%d", id, n)
			timed("outside", fmt.Sprintf("%s says %s\n", id, word), "", "tenter", "outside", "note", word)
		}
		if n%5 == 0 {
			path := filepath.Join(own, fmt.Sprintf("%d.txt", n))
			text := fmt.Appendf(nil, "%s %d %x\n", id, n, dice.Int63())
			os.WriteFile(path, text, 0o644)
			if timed("add", "", "", "git", "add", path) {
				message := fmt.Sprintf("%s %d", id, n)
				timed("commit", "", fmt.Sprintf("%s|%s|%x", message, path, sha256.Sum256(text)),
					"git", "commit", "-q", "-m", message, "--", path)
			}
		}
	}
}
```

**The orchestrator**, which runs outside until the step is over.
`must` and `do` run a command, `note` records how long it took, and `agent` and `end` start and end a tent:

```go
// orchestrate does the git work outside, and ends and starts agents, until the context is done.
func orchestrate(ctx context.Context, prefix string, all []*tent) {
	timed := func(kind, folder string, words ...string) {
		began := time.Now()
		_, err := do(folder, words...)
		note(kind, began, err, "")
	}
	for n := 0; ctx.Err() == nil; n++ {
		if n%4 == 0 {
			must(root+"/colleague", "git", "commit", "-q", "--allow-empty", "-m", fmt.Sprintf("%s colleague %d", prefix, n))
			must(root+"/colleague", "git", "push", "-q", "origin", "HEAD:side")
		}
		timed("o-fetch", mainTree, "git", "fetch", "-q", "origin")
		extra := fmt.Sprintf("%sx%d", prefix, n)
		timed("o-worktree-add", mainTree, "git", "worktree", "add", "-q", "-b", extra, camp+"/wt/"+extra)
		timed("o-merge", mainTree, "git", "merge", "-q", "--no-edit", fmt.Sprintf("w%02d", n%30+1))
		timed("o-worktree-remove", mainTree, "git", "worktree", "remove", "--force", camp+"/wt/"+extra)
		if len(all) > 0 {
			i := n * 7 % len(all)
			all[i].end()
			all[i] = agent(fmt.Sprintf("%sr%03d", prefix, n), i)
			<-all[i].ready
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}
```

**The test server**:

```go
// serve runs the test server until the program ends.
func serve() {
	pair, err := tls.LoadX509KeyPair(root+"/bin/root.pem", root+"/server.key")
	check(err)
	address, err := os.ReadFile(root + "/bin/server")
	check(err)
	listener, err := tls.Listen("tcp", string(address), &tls.Config{Certificates: []tls.Certificate{pair}})
	check(err)
	answer := func(to http.ResponseWriter, asked *http.Request) {
		if asked.URL.Path != "/long" {
			to.Write(bytes.Repeat([]byte("x"), 1000))
			return
		}
		for asked.Context().Err() == nil {
			fmt.Fprintln(to, time.Now().UnixMicro())
			to.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}
	go (&http.Server{Handler: http.HandlerFunc(answer)}).Serve(listener)
}
```

**The proxy's first function:**

```go
// Command proxy is tenter-proxy with one change: the two names of the trial lead to the test server on this machine.
package main

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/tenter/internal/carry"
	"github.com/Knatte18/tenter/internal/program"
	"github.com/Knatte18/tenter/internal/proxy"
)

func main() {
	if len(os.Args) != 3 {
		os.Exit(125)
	}
	socket, err := program.BecomeHelper()
	if err != nil {
		os.Exit(125)
	}
	own, _ := os.Executable()
	server, _ := os.ReadFile(filepath.Join(filepath.Dir(own), "server"))
	root, _ := os.ReadFile(filepath.Join(filepath.Dir(own), "root.pem"))
	outside := proxy.Real()
	outside.Roots = x509.NewCertPool()
	outside.Roots.AppendCertsFromPEM(root)
	outside.LookUp = func(_ context.Context, host string) ([]netip.Addr, error) {
		if !strings.HasSuffix(host, ".trial.example") {
			return nil, fmt.Errorf("the trial has no name %s", host)
		}
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	outside.Connect = func(ctx context.Context, _ netip.AddrPort) (carry.Connection, error) {
		connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", string(server))
		if err != nil {
			return nil, err
		}
		return connection.(*net.TCPConn), nil
	}
	place := program.Place{CampFolder: os.Args[1], Records: os.Args[2]}
	os.Exit(proxy.Run(socket, place, outside, program.Commit()))
}
```

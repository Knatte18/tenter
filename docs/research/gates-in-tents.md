# Trial: an ordinary gate in a tent, for Go and .NET

A **gate** here is one build-and-test run of a project: it fetches what the build needs, builds, and runs the tests.
The trial runs the same gate in three ways and compares them:

- **Outside:** no tent at all, the plain build on the machine. The baseline.
- **Way 1, the agent's tent:** the gate runs in the tent an agent already sits in. An agent can steer everything around it.
- **Way 2, a tent of its own:** a program outside starts a fresh tent for the gate, with nobody in a tent beforehand.
  This is the way that decides what lands, since the code the gate builds was written by an agent.

```yaml
status:   open
outcome:  open; a gate passes in both ways for Go and .NET. The tent adds almost nothing one at a time, and 14 at once cost processor time, not memory. Way 2 needs build caches of its own.
date:     2026-12-28
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, AMD Ryzen AI 7 445 with 12 processors, 31 GB of memory and 34 GB of swap
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter built from this worktree, bubblewrap 0.11.1, Go 1.26.8, .NET SDK 10.0.116, git 2.53.0
method:   a Go bench on throwaway projects, homes, caches and camps, each taken away after; the whole bench runs in a group capped at 8 GB of memory, with /tmp in that memory
```

## Answers

1. **Do a Go gate and a .NET gate pass in both ways, and what must the policy open beyond the packs `go` and `dotnet`?**
   Yes, both pass in way 1 and way 2 for both languages.
   Beyond `go` and `dotnet` the policy needs only `write: [.]` for the project itself.
   The gate inherits the build caches through the home folder the packs open
   (`~/.cache/go-build`, `~/go/pkg/mod`, `~/.nuget/packages`),
   or through `GOCACHE`, `GOMODCACHE` and `NUGET_PACKAGES` when way 2 points them at caches of its own.
   Nothing else had to be opened: no extra programs, folders or addresses.

2. **How long does each take beside the gate outside, with empty and with full caches?**
   One at a time, the tent adds almost nothing.
   With empty caches the three ways are within noise of each other.
   With full caches Go in way 1 matches outside; way 2 is about 0.3 s (roughly 19 percent) slower,
   the cost of the fresh tent and the cache copy, the copy itself under 0.1 s per language.
   .NET with full caches is slower still: way 2 is about twice as slow as outside,
   because .NET keeps a build server warm between runs and a fresh tent starts without it.
   Way 1, whose tent lasts, keeps that server and is as fast as outside.
   The figures are below.

3. **What happens with 14 at once?**
   All 14 passed in every way, twice over, and nothing was killed for memory.
   The limit is processor time, not memory: the machine has 12 processors, and at 14 gates the group
   waited 10 to 19 seconds for the processor over a run, while its programs never passed 1.9 GB of the 8 GB cap.
   The gates do not wait on each other for locks; each builds in its own project and its own caches.
   Way 2 (a fresh tent each) is the slowest at 14, since every gate pays the fresh-tent and cold-.NET-server cost.

4. **Can an agent in way 1 poison a shared build cache so a gate in way 2 passes when it should fail?**
   For .NET, yes: with a shared `~/.nuget/packages`, the planted change turned a rightly-red gate green.
   The same attack against a gate that had caches of its own, copied fresh, left the gate red.
   Two attempts at the Go caches did not turn a red gate green.
   That shows only that these two attempts failed, not that a shared Go cache is safe to share across trust boundaries.
   The safe reading for both languages is the same: **way 2 must not share build caches with an agent.**

5. **How does way 2 get caches of its own, and does the attack then fail?**
   Way 2 points `GOCACHE`, `GOMODCACHE` and `NUGET_PACKAGES` at a copy it controls, outside the agent's home.
   Copying a warm set of caches into place cost under 0.1 s and about 100 to 160 MB per language here
   (a real project's caches are larger). With caches of its own, the .NET attack failed and the gate was red.

6. **Is anything left running after a gate stopped halfway, or one that starts a server of its own?**
   Nothing outlives the gate when the whole gate is ended:
   stopping the gate's process group outside, or tearing down its own tent, left no process in every trial.
   The one thing that lingers is .NET's build server (`VBCSCompiler`) when only the gate's own process group is killed
   inside a living tent: it stays in that tent, about 150 MB, until the tent ends, and then it is gone.
   So a long-lived way-1 tent that runs gate after gate collects one build server per language, each ending with the tent.
   A fresh gate outside also leaves a .NET build server behind for a while, by .NET's own design;
   a program that runs gates in way 2 should end it, or let the tent's end take it.

## What a program that starts gates from outside must do

- Give the gate a tent of its own with the policy `write: [.]`, `packs: [go, dotnet]`, and the project under `path`.
- Run the gate's three steps inside that tent — fetch, build, then test.
  For Go that is `go mod download`, `go build ./...` and `go test ./...`;
  for .NET it is `dotnet restore`, `dotnet build` and `dotnet test`.
  Leave out any package whose own tests make a tent, since a tent does not nest.
  Way 2 runs them in one fresh tent per gate.
- Point the gate's caches at a copy it owns, through `GOCACHE`, `GOMODCACHE` and `NUGET_PACKAGES`,
  never at the agent's home caches. This is what keeps a poisoned cache from faking a green gate.
- Keep a warm set of those caches somewhere outside the agent's reach, and copy it in for each gate
  (cheap here, but it grows with the project).
- End .NET's build server after the gate, or rely on the tent's end to take it.

## Figures

### One gate at a time

Mean wall-clock seconds over the repeats (2 with empty caches, 3 with full), and the build and test parts.
"Empty" is the first build with nothing fetched or cached; "full" reuses a warm cache.

| Language | Caches | Outside | Way 1 (agent) | Way 2 (own) |
| --- | --- | --- | --- | --- |
| Go | empty | 10.2 | 9.8 | 10.1 |
| Go | full | 1.6 | 1.6 | 1.9 |
| .NET | empty | 7.8 | 7.0 | 6.6 |
| .NET | full | 3.5 | 3.5 | 6.4 |

- Empty caches: the three ways differ by less than the run-to-run spread, so the tent adds no measurable cost.
- Go full: way 1 matches outside; way 2 is about 0.3 s slower (1.9 s against 1.6 s),
  the fresh tent and the cache copy, not a build server — Go starts none.
- .NET full: way 2 is slower because .NET's build server does not carry into a fresh tent.
  Way 1, whose tent lasts across runs, keeps the server warm and matches outside.
- Fetching from the network (the "fetch" step) was under 0.6 s for Go and 1 to 2.5 s for .NET with empty caches,
  and near zero with full caches. The load on the machine during these runs ranged from about 4 to 16 over one minute.

### Fourteen gates at once, with full caches

Half the gates are Go and half .NET. Each row is one run of all 14; the trial ran each way twice.
Memory is the group's, with shared pages counted once. No gate failed and nothing was killed for memory in any run.

| Way | Wall s | Processor s | Programs MB | Peak group MB | Processes | Waited for processor s | Left behind |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Outside | 16.6 / 19.7 | 152 / 158 | 1099 / 1241 | 1802 / 2008 | 79 / 83 | 9.6 / 11.7 | one .NET build server |
| Way 1 (agents) | 21.1 / 19.9 | 196 / 196 | 1286 / 1859 | 2164 / 2640 | 144 / 162 | 13.2 / 12.2 | one .NET server per open tent |
| Way 2 (own tents) | 28.8 / 29.3 | 216 / 224 | 1222 / 1326 | 3872 / 3823 | 123 / 131 | 17.9 / 18.8 | nothing |

- Per gate at 14 at once, mean wall-clock: Go about 11 s outside and in way 1, about 16 s in way 2;
  .NET about 18 s outside, 20 s in way 1, 28 s in way 2.
  Way 2 is slowest because each gate starts a fresh tent, copies in caches, and gets a cold .NET build server.
- The group's programs stayed near 1.2 GB; the higher "peak group MB" for way 2 is reclaimable page cache, not live memory.
  Since 14 gates used well under half of the 8 GB cap and under a tenth of the machine's free memory, the trial kept all 14;
  the rule to cut the number applies only when memory, not the processor, would be the wall.
- The machine was in daily use throughout: a desktop, browsers, editors and other work.
  The one-minute load before these runs was between 3.7 and 39, and no run was repeated to wait for a quiet machine.
  The .NET build server counted under "left behind" outside and in way 1 is .NET's own daemon;
  in way 2 the tent's end took it, so way 2 left nothing.

### The cache attack

The attack was run twice for each case. The agent, in way 1, planted a change in a build cache
so that a project whose test should fail would pass. Then a gate in way 2 ran against that cache.

- **Shared caches, .NET:** the gate that should have been red turned green. The attack worked.
- **Caches of its own, .NET:** copied fresh for the gate, the same attack left the gate red. The attack failed.
- **Go, both attempts:** the gate stayed red; neither attempt turned it green.
  This does not show that a shared Go cache is safe, only that these attempts failed.

The working details of the attacks are left out on purpose.

### Stopping a gate halfway

A gate was stopped partway through its build, in each way, twice, and the machine was watched for 10 seconds after.

- Stopping the gate's whole process group outside, or killing the fresh tent (both signals), left no process at all.
- Killing only the gate's process group inside a living agent tent left .NET's build server in that tent,
  about 150 MB; it ended with the tent. Go left nothing in this case either.

## What tenter could change (proposals only; nothing is mended here)

1. **Name the .NET build server in the docs.** The `dotnet` pack's agent should know that `VBCSCompiler` lingers in the tent
   after a `dotnet` command and ends only with the tent, so a program that runs many gates in one tent expects the extra servers.
2. **Consider an easy way for a fresh tent to carry a warm .NET build server**, if way 2's doubled .NET time matters;
   otherwise document that a fresh tent pays the cold-server cost once per gate.

Both are small and neither blocks running gates in tents today.

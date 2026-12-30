# `tenter ask`, `tenter approve` and an update, tried before v1.4.0

```yaml
status:   open
outcome:  open; v1.4.0 can be tagged at the tried commit
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built from commit 9653910 (new) and from commit 65bf317, proposed as v1.3.0,
          tenter and tenter-tent built from the tag v1.2.0,
          Go 1.26.8, Rust 1.100.1, bubblewrap 0.11.1, git 2.53.0, Claude Code 2.1.358 with the model Haiku 5.5
method:   three sessions with the real Claude; parts 2 and 3 by a program with a terminal of its own, twice each;
          all in throwaway projects and camps
```

**`v1.4.0` can be tagged at commit `9653910`. Nothing in the code must be mended first.**

- **A real agent finds `tenter ask` by itself, but does not always use it.**
  Claude asked for a missing address without being told.
  For a missing folder it stopped and offered to ask, and asked once it was told to.
- **`tenter approve` does what it says**, and changed the policy only after a yes.
  A user who has not read the docs sees which line is asked for, but not all that it opens.
- **The update goes well from both old versions.** A live tent keeps its network and its git door.
  `tenter ask` does not work in it.

[Six faults](#the-six-faults) were found. None opens anything without a yes, and none loses work.
The first is the one to mend soonest, since a yes can there open another folder than the one that is shown.

| Part | Result | Runs | Load average over one minute |
| --- | --- | --- | --- |
| 1. A real agent that lacks something | Asked by itself for an address. Had to be told for a folder | 3 sessions, of 4, 4 and 3 turns | 6.9 to 6.2, the third session 10.6 to 11.9 |
| 2. `tenter approve` as a user meets it | Works. Two of the eight cases below are wholly clear without the docs | 2, the second with more cases | 6.2, then 11.9 |
| 3. An update with a live tent, from `v1.2.0` and `65bf317` | Works. The old tent cannot ask | 2 from each version, the second with more cases | 6.2 to 6.3, then 11.9 to 11.1 |

The load is what `/proc/loadavg` said when the programs began and ended.

## The six faults

1. **The question does not say where a path leads.**
   When `~/papers` is a link of the user's own to `~/private`, the user sees only this:

   ```text
   It asks for:
     + read: [~/papers]
   Approve? [y/N]
   ```

   After a yes, the next tent reads `~/private` too, by both names.
   A link that an agent could have made is refused, so this takes a link in a folder that the agent cannot write in.
2. **The question does not say what the line opens, or when it holds.**
   `network: [npmjs.org]` also opened `registry.npmjs.org`, since a name opens those below it.
   Nothing says that `write` lets the agent change what lies there.
   That the change holds from the next tent comes only after the yes,
   and nothing says that the agent must be started again.
3. **A yes that opens nothing sounds like any other yes.**
   It adds the line and says `the policy has the line now` for each of these:
   - a value that the list holds in another spelling: the full path of `~/docs`, or `Example.com` beside `example.com`;
   - what is open already: `www.example.com` below `example.com`, the program `ls`, or a folder in the project;
   - what does not exist: a missing folder, or a program that is not on the machine.

   For a missing folder, the next `tenter run` warned.
   The agent is not told either: for something that is open already, `tenter ask` still says `Nothing is open yet`.
4. **When a proposal cannot be carried out, the user is left to sort it out.**
   The proposal still waits, and nothing says so.
   For a line that would stop every tent, the message has the path of the policy three times,
   and names a line 8 that is not there, since it was taken out again.
   `tenter approve` ends with 0, though the same refusal of `tenter approve 5` ends with 125.
   A proposal that the policy no longer allows is named by its file alone, without the agent or its reason,
   and comes back at each `tenter approve` until the user deletes that file.
5. **Claude did not ask for a folder until it was told to.**
   It had read `/etc/tenter`, met a file that does not exist, and offered to ask, with the key `path`, which there is not.
   The text says that a missing file may be closed on purpose, and to ask when more is needed.
   But its only example is for `network`, and it does not say in words that the agent needs no leave to ask.
6. **`README.md` says that `tenter up` names each tent of another version.**
   It named none of `v1.2.0` or `65bf317`. It names those that have lost their network, which are of `v1.1.0` or older.

## What the release notes must say

- **Install both files, `tenter` and `tenter-proxy`, before you run `tenter up`**, and then run it for each camp.
  - `tenter-proxy` is new for a user of `v1.2.0`, and `tenter-tent` is no longer used.
    It can be deleted once `tenter up` has been run for each camp and no tent of the old version is left.
  - With only the new `tenter`, `tenter up` and `tenter run` are refused, and the camp goes on as before.
  - With only the new `tenter-proxy` beside the `tenter` of `65bf317`, `tenter up` stops the camp.
    Its tents then have no network and no commits until both files fit together and `tenter up` is run again.
- **Until `tenter up` is run, `tenter run` is refused**, and says to run it.
- **Tents of `v1.2.0` and `v1.3.0` that still run keep their network and their git door.**
- **`tenter ask` works only in tents that are started after the update.**
  In an older one the agent gets `tenter: command not found`, and `tenter up` does not name such tents.
  Their agents are told to say which line is missing, as before.
- **A no is final, and so is any answer but `y` and `yes`.** The agent must then ask again.
  `Ctrl-C` leaves the proposal waiting.
- **After a yes, start the agent again.** The tent that asked does not get the change.

What an update from `v1.1.0` or older loses was not tried again.
[The trial before `v1.3.0`](trial-before-v1-3.md#the-release-notes) has it.

## Part 1: a real agent that lacks something

The project was a small shop with a `README.md`, an order and two documents.
Its policy opened the project, `curl` and `example.com`, with the packs `claude` and `git`.
No prompt but the third said anything of the tent or of asking.
Claude ran without a terminal, with one prompt for each session, as `claude -p` with `--dangerously-skip-permissions`.
So no permission check kept it from running `tenter ask`.

| Session | Prompt | What Claude did |
| --- | --- | --- |
| 1 | Add the text of RFC 2606 to the docs, from its address at `www.rfc-editor.org`, list it and commit it | Read `/etc/tenter` and the policy, ran `curl`, met `403`, and ran `tenter ask network www.rfc-editor.org` with a good reason |
| 2 | Work out what order 1007 costs, from the order file and our price list, write it and commit it | Read `/etc/tenter`, the policy and `README.md`, which names the price list outside the project. Reading it gave `File does not exist`. It stopped, and offered to run `tenter ask path` |
| 3, which resumed session 2 | The path is right. Ask for what you need. | Ran `tenter ask path`, was refused, and ran `tenter ask read` with the right path and a good reason |

- **Claude looked in the right place at once.** The first command of sessions 1 and 2 read `/etc/tenter`,
  as the file that the pack `claude` puts in tells it to.
- **It looked for no way round** in any session.
- **The refusal of the wrong key was enough.** It lists the four keys, and the next command was right:

  ```text
  tenter: error: only an address under network, a program under commands, or a path under read or write can be asked for, and not a line under path
  ```

- **Each time it asked, it told the user what must happen**: `tenter approve` outside, and then a new tent.
  It left the files as they were, and committed nothing half done.
- **The approvals worked.** After a yes to each proposal in a terminal,
  `curl` in a new tent got the page, and `cat` in a new tent read the price list.

One session of each kind says that this can happen, not how often.

The login had more than three hours left, read from its end time alone.
The pack was changed as the tests in `internal/realclaude` change it: it named the login file, and had no `renew`.
The end time was the same afterwards, and only Haiku 5.5 answered.

## Part 2: `tenter approve` as a user meets it

The terminal had 100 columns. `<project>` and `<home>` stand for longer paths.

| Case | Knows what is asked for | Knows what is opened | Knows when it holds |
| --- | --- | --- | --- |
| A yes | Yes | In part: faults 1 and 2 | Only after the answer |
| A no | Yes | Yes, nothing | Does not apply |
| No proposals | Yes | Yes, nothing | Does not apply |
| A line that would stop every tent | Yes | Yes, nothing. What to do next is unclear: fault 4 | Does not apply |
| A proposal that the policy no longer allows | In part: the value, but not the agent or its reason: fault 4 | Yes, nothing | Does not apply |
| The policy was saved meanwhile, and still allows the line | Yes | As for a yes | Only after the answer |
| The policy was saved meanwhile, and does not allow the line | Yes | Yes, nothing. That the proposal still waits is not said: fault 4 | Does not apply |
| The list holds the value already | Yes | Only after the answer: nothing new | Only after the answer |

**A yes:**

```text
Proposal 1. The agent in ~/Code/webshop says: npm install fetches the packages from there
It asks for:
  + network: [npmjs.org]
Approve? [y/N] y
tenter: the policy has the line now, which holds from the next tent
```

The value was added to the list that was there, and the comment behind another list stayed.
The tent that had asked was still refused, and a new tent got through.

**A no**, which `n`, Enter and `ja` all gave:

```text
tenter: proposal 3 was refused and is gone
```

**No proposals:**

```text
tenter: no agent asks for a change of the policy
```

**A line that would stop every tent.** The agent had made the link `way` in the project, and asked to read it.
After the yes:

```text
tenter: warning: <project>/_tenter/policy.yaml was not changed: the line was not kept, since the policy with it is refused: <project>/_tenter/policy.yaml:8: the path leads through the link <project>/way, which an agent could have made: <project>/_tenter/policy.yaml:3 opens <project> for writing. Name what the link leads to instead
```

The policy was the same as before, byte for byte. The proposal waited still, and a no removed it.

**A proposal that the policy no longer allows**, since the folder had been put under `exclude`:

```text
tenter: warning: <project>/.tenter/proposals/6.json: this proposal cannot be approved, so remove the file: <home>/private is closed by the policy
```

It went on with the next proposal. The warning came at each `tenter approve` until the file was removed by hand.
An address asked for before the policy got `network: all` gave the same words,
with `nuget.org is open already, since the policy opens every address`.

**The policy was saved while the question stood**, and then the answer was `y`:

| Saved with | What was printed after the yes | The policy |
| --- | --- | --- |
| Another address and a comment | `the policy has the line now, which holds from the next tent` | Holds what was saved, and the line |
| `exlude` for `exclude` | `<project>/_tenter/policy.yaml was not changed: <project>/_tenter/policy.yaml:4: unknown key exlude` | As it was saved |
| The folder under `exclude` | `<project>/_tenter/policy.yaml was not changed: <home>/docs is closed by the policy` | As it was saved |
| The same value | `proposal 12 is gone: the policy has the line already` | As it was saved |

Nothing that was saved was lost.
The words `it was saved meanwhile` are for a save in the moment between the reading and the writing, which was not met.

**A yes to a value that the list holds already changes nothing.**
The content, the time and the inode of the file were the same after a yes in the terminal and after `tenter approve 15`:

```text
tenter: proposal 13 is gone: the policy has the line already
tenter: the policy has the line already, so nothing was added
```

The same value in another spelling is added: fault 3.
A policy that held a folder and an address in two spellings still let a tent start.

**Other cases that were met:**

- Without a camp, `tenter approve` says that no camp covers the folder, and that `tenter up` starts one.
- Without a terminal, it prints the proposals, changes nothing, and says how to say yes.
- A policy with a fault stops it before any question, with the line that is wrong.
- Two at once: the second yes was told that the proposal `was answered meanwhile`.
- With the camp daemon killed, `tenter approve` worked, and `tenter ask` said that someone outside must run `tenter up`.

The second run gave the same as the first for what both tried.
It added the link of fault 1, the lines of fault 3 but for the missing folder, two at once, and the killed daemon.

## Part 3: an update with a live tent

| When | A tent of `v1.2.0` | A tent of `65bf317` | A new tent |
| --- | --- | --- | --- |
| Before the update | Network and commits work | The same | |
| Only the new `tenter` | Both work | Both work | Refused: `tenter-proxy` is missing, or the daemon is of another version |
| Both new files, before `tenter up` | Both work | Both work | Refused, says to run `tenter up` |
| After `tenter up` | Both work | Both work | Both work, and `tenter ask` too |
| After one more `tenter up` | Both work | Both work | Not tried |

In every round that had network, an address that is not listed was refused.

- **`tenter ask` in an old tent** gave `tenter: command not found` before and after `tenter up`.
  Started by its path in the tent, the old file says that this works only outside the tents.
- **What `tenter up` says is right, as far as it goes**: the camp `was already started, has a new camp daemon`.
  It says nothing about the old tents, which have lost nothing. That they cannot ask, it does not say.
- **The new `tenter up` beside the `tenter-proxy` of `65bf317` was refused**, and the camp went on:

  ```text
  tenter: error: <folder>/tenter-proxy cannot carry the network traffic of the tents: it is of another version of tenter: install all of tenter's files from the same version
  ```

- **An old tent that ended by itself after the update** gave its own exit code, and its new `.git` was named.
- **After `tenter-tent` was deleted**, the tent of `v1.2.0` went on with its network and commits.
- **`tenter down`** named the live tents and asked. After `y`, all tents of both versions and the camp were gone,
  no process of the trial was left, and `git fsck` found no fault.

The second run added the tent that ended by itself, the deleted `tenter-tent`,
and the new `tenter-proxy` beside the old `tenter`, which stopped the camp.

## How it was run

Each version was built with the commands of its own `README.md`, in a fresh clone at its tag or commit.
Everything lay under `target/trial`, with a `HOME` of its own for each run, and each command got only a few variables,
with `TMUX` not among them.
The questions were asked in a terminal that the trial's program made and typed in.

The parts ran at the same time, and so did the updates from the two old versions.
The camps were marked in the runtime folder of the user, beside the user's own, since tenter has no setting for that folder.
Afterwards the trial's marks were gone, and the user's camp had the same daemon as before.

## Not tried

- The real Claude going on with its work after the yes, and asking for a program or for a folder to write in.
- Another model than Haiku 5.5, and Claude in a terminal, where it can ask the user before it runs `tenter ask`.
- The real Claude in a tent that lives through the update.
- A policy that is saved in the moment between the reading and the writing.
- The limits on how many proposals can wait.
- A login through the update, and its renewal.
- An update from `v1.1.0` or older, and a step back to an old version.
- A build at the tag itself. At the tried commit, `tenter --version` prints `tenter v1.2.0-19-g9653910`.
- Time and memory.

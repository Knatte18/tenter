# Trial: do the tests catch a mistake

If someone broke tenter by mistake tomorrow, would its tests tell?

```yaml
status:   open
outcome:  open; the tests caught 9 of 20 mistakes made on purpose; every promise has a test,
          but 22 rules of the locks have none, and others are shown only in part
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, 12 processors, 31 GB of memory
tools:    tenter at commit 7ad0d53, bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Rust 1.100.1
method:   tests read against the design, 20 mistakes made one at a time in a worktree of their own,
          and three runs of all tests on the unchanged code
```

## The answer

**Often, but not always: 9 of 20 mistakes were caught, and 11 passed every test.**
A mistake in a main wall is caught.
One in a limit, in a rule for a rare case, or in a lock that stands behind another one mostly is not.

What held:

- **Each of the eight promises in [limits.md](../design/limits.md#promised) has a test that shows it.**
- **A mistake in the system call filter is caught at once.** One test compares the whole filter with the agreed one.
- **Four of the five mistakes in the filter and Landlock were caught**, and three of the five in the proxy and the logins.
- **Three runs of all tests gave the same answer for each of the 445 tests and rows**, on a loaded machine.

### The faults

The name in brackets is that under which the fault is followed up.

1. **Three mistakes in what is mounted passed every test** (`B1`, `mounts-lack-tests`),
   and two rules of [paths.md](../design/paths.md) have no test.
2. **A room for git's questions can lose its Landlock rules unseen** (`B2`, `room-landlock-lacks-test`),
   on a Linux with Landlock from version 9.
3. **All five mistakes in the git doorman passed every test** (`B3`, `git-door-lacks-tests`),
   and ten rules of [git.md](../design/git.md) have no test.
4. **Two mistakes in the proxy and the renewal of logins passed every test** (`B4`, `proxy-lacks-tests`),
   and ten rules of [network.md](../design/network.md) have no test.
   One of the two leaves out a range of numbers that is not on the public internet.
5. **Two tests failed once each, in runs with a mistake that does not explain it** (`B5`, `tests-fail-by-chance`).
   One has a race in the tests' own cleaning up. Why the other failed was not found.

Faults 1 to 4 are no hole in tenter:
as read from the code, it is right today, and what is missing is the test that would keep it so.
For `TestRunFromATerminal` in fault 5, it is open whether the test or tenter lost the typed line after `fg`,
so a fault in tenter is not ruled out there.

## The cases

| Case | What was done | Expected, and from where | What happened |
| --- | --- | --- | --- |
| 1. Promises against tests | Each promise and lock in the four documents was looked up in the tests, by reading them | Each has a test that shows it, the question | All 8 promises do. 22 rules of the locks have none: 2 in paths.md, 10 in git.md and 10 in network.md. Further rules are shown only in part. Faults 1, 3 and 4 |
| 2. Twenty mistakes | Each was made alone. The narrowest tests ran, and all tests when those passed | A test fails, the question | 7 were caught by the narrow tests, 2 only by the run of all, and 11 by none. Faults 1 to 4 |
| 3. Failing by chance | All tests three times on the unchanged code, with nothing taken over from an earlier run | The same answer each time, the question | The same each time: all passed. Fault 5 came up in case 2 |

## Case 2: the twenty mistakes

"All" in the last column means that only the run of all tests caught it.

One of the 11 mistakes that passed, that of the link which cannot be read, changed the message
and in practice not what is refused:
a test of what is refused could catch it only with an old link of the same name that itself holds `/proc`.
This was read from the code.

### What is mounted

| Mistake | File | Narrow tests | Caught by |
| --- | --- | --- | --- |
| The check of a mount no longer compares whether it is read-only | `rust/src/places/check.rs` | `places.rs` | None |
| A file with two names is passed over: `< 2` became `< 3` | `rust/src/decide/second_names.rs` | `deciding.rs` | `refuses_lines_with_file_and_line`, `locks_or_opens_the_repositories_of_worktrees` |
| A locked file under one that `files` puts in no longer counts as locked | `rust/src/decide/second_names.rs` | `deciding.rs` | None |
| The root of the tent is not made read-only | `rust/src/tent/plan.rs` | `fixed_tent.rs` | All: `TestFilesPutInAreCopies`, `TestListedNameWinsOverAProgramAndCannotBeTaken`, `TestGitThatAnswersTheDoormanCanOnlyReadWhatTheTentCan` |
| A socket in a locked folder is not covered | `rust/src/places/covers.rs` | `places.rs` | None |

### The filter and Landlock

| Mistake | File | Narrow tests | Caught by |
| --- | --- | --- | --- |
| `vfork` is left out of the filter that refuses new processes | `rust/src/filter.rs` | `filter.rs` | `each_kind_of_tent_gets_the_agreed_filter`, `a_filter_refuses_what_can_harm_the_tent` |
| The Landlock rules of a program in a room are never set | `rust/src/rooms/alone.rs` | `rooms.rs` | None |
| The rule for the whole tent allows sockets in place of moving files | `rust/src/first/sockets.rs` | `TestSocketsOutsideAnswerOnlyUnderSockets` | The same test: a socket made after the start answered |
| The first program can be read by those that it starts | `rust/src/first/mod.rs` | `TestGitThatAnswersTheDoormanCanOnlyReadWhatTheTentCan` | The same test |
| The room for a git command gets the filter of an ordinary tent | `rust/src/filter.rs` | `filter.rs` | `each_kind_of_tent_gets_the_agreed_filter` |

### The git doorman

The files lie in `rust/src/doors/git_door/doorman`.

| Mistake | File | Narrow tests | Caught by |
| --- | --- | --- | --- |
| Turned: which read-only places of another running tent count as locks | `reach.rs` | `TestACommandIsRefusedWholeOverAFileThatItCannotChange` | None |
| A tent can have 160 commands at once, not 16 | `serve.rs` | `doorman.rs` | None |
| After a kill, a lock file made later than the command is removed too | `locks.rs` | `doorman.rs` | None |
| The refusal of its own for a new link whose content cannot be read is left out | `links.rs` | `TestNoLinkThatLeadsOutIsStored` | None |
| `core.fsmonitor` is no longer turned off | `settings.rs` | `TestNothingPlantedStartsOrLeaksThroughTheDoor` | None |

### The proxy and the logins

| Mistake | File | Narrow tests | Caught by |
| --- | --- | --- | --- |
| `100.64.0.0/10` is left out of the refused ranges | `internal/proxy/number.go` | `internal/proxy` | None |
| A tent can have 2560 connections, not 256 | `internal/proxy/limits.go` | `TestFullTentLeavesTheOthersTheirNetwork` | The same test |
| A login file can hold 16 MiB, not 1 MiB | `internal/login/login.go` | `internal/login` | `TestOnlyWholeOrdinaryFilesAreRead` |
| Turned: a folder that holds a file open for writing leaves the `PATH` of `renew` | `rust/src/decide/renewal.rs` | `renewal.rs` | None |
| Turned: under `trust`, another name in the handshake is refused | `internal/proxy/trust.go` | `TestTrustEndsOnlyTheEncryptionOfItsOwnAddress` | All: `TestWholeEntriesGetTheirKeyFromPolicyToServer` |

### What the uncaught ones would cost

- **Nothing stands behind these**, as far as the code shows:
  - the refused range, for a name that is open and leads there;
  - the folder in the `PATH` of `renew`, where an agent could put a program that then runs beside the real login;
  - the second name of a locked file, through which the agent could change it;
  - the limit of 16 commands;
  - the lock file, which can be that of a git outside;
  - the places of another tent, whose read-only file could be replaced.
- **Another lock stands behind these**, so that the mistake alone opened nothing on this machine:
  - the check of a mount, which only finds what `bwrap` did wrong;
  - the socket in a locked folder, which Landlock refuses from its version 9;
  - Landlock in a room, behind which are the filter, a first program that cannot be read,
    and from Landlock's version 9 the lock on sockets:
    `follow` in `rust/src/first/mod.rs` calls `close_those_outside` before it serves a room,
    so every git in a room is under Landlock rules already,
    and is shut off by them from the room's first process;
  - `core.fsmonitor`, since the filter lets git start no program;
  - the link that cannot be read:
    `targets_of` in `rust/src/doors/git_door/doorman/links.rs` gives such a link the target `/proc`,
    which leads out of every tent,
    so `refuse_new`, at the end of `refuse_what_is_new`, still refuses the command, with another message.
    Only an old link of the same name that itself holds `/proc` gets past it.

These were read from the code. No attack was made on the changed programs.

`TestGitThatAnswersTheDoormanCanOnlyReadWhatTheTentCan` in `internal/roomtest/question_test.go` expects,
wherever Landlock exists, that git cannot see what an open file of the room's first process is.
On versions 1 to 8, only the rules in `rust/src/rooms/alone.rs` give that,
so the test should fail there without them.
This was read from the code and not run.

## Case 1: the promises and the tests

### The promises in limits.md

| The agent | Test |
| --- | --- |
| Reads and changes only what is opened | `TestNoAttackGetsPastTheLocksOnFiles`, `attacks_that_work_outside_fail_in_a_tent` |
| Connects only to what is opened | `TestEachTentReachesOnlyWhatItsOwnPolicyOpens`, `TestTentIsCutOffFromTheMachine` |
| Never sees a real login | `TestRealLoginIsUsedAndNeverSeen`, `TestPackClaudeWorksWithAStandIn` |
| Cannot change a `.git` | `TestNoAttackGetsPastTheLocksOnFiles`, `TestTheDoorRefusesWhatTheTentDoesNotOpen` |
| Cannot change a protected name, or make a missing folder | `TestNoAttackGetsPastTheLocksOnFiles`, `TestProtectedFoldersThatAreMissingCannotBeMade` |
| Cannot change a `_tenter` | `TestNoAttackGetsPastTheLocksOnFiles`, `refuses_lines_with_file_and_line` |
| Cannot see or stop what runs outside | `TestTentIsCutOffFromTheMachine` |
| Starts only listed and agreed commands outside | `TestListedCommandsRunOutside`, `TestUserSettlesWhatRunsOutside` |

### The locks in paths.md

| Lock | Test |
| --- | --- |
| Which line wins, bare names, `*`, scripts, caches, links under `exclude` | `takes_the_most_precise_and_then_the_strictest_line` |
| Wrong lines, bare names under `write`, variables that are missing | `refuses_a_wrong_line_with_file_and_line` |
| Places that no line can name, links that an agent could have made, protected names, second names (a rule of [camp.md](../design/camp.md#the-check-before-the-start)) | `refuses_lines_with_file_and_line` |
| Folders inside each other, and what is closed | `TestNestedRegionsHold`, `TestNoAttackGetsPastTheLocksOnFiles` |
| Sockets | `TestSocketsOutsideAnswerOnlyUnderSockets`, `a_socket_outside_answers_only_in_a_sockets_place` |
| A link put in during the start, and a mount that lands wrong | `TestLinkPutInWhileTheTentIsMadeStopsTheStart`, `a_folder_swapped_for_a_link_while_the_tent_is_made_stops_the_start`, `a_mount_of_tenters_own_that_lands_wrong_stops_the_start` |
| Missing folders that are made or skipped | `makes_or_skips_missing_folders` |
| Missing protected folders, and their limits | `holds_the_protected_folders_that_are_missing_at_the_top_of_a_checkout`, `holds_only_so_many_checkouts_that_are_not_around_the_start_folder` |
| The repository of a worktree | `locks_or_opens_the_repositories_of_worktrees` |
| `_tenter`, `.tenter` and the runtime folder | `TestNoAttackGetsPastTheLocksOnFiles` |

**Without a test:**

1. A variable in a path is never read from a `.env` file.
2. `exclude: [_tenter]` closes the policy folder.

**Shown in part:**

- `/etc/group` is not tried as a line.
- A socket in a locked folder is covered:
  `a_socket_outside_answers_only_in_a_sockets_place` has no locked folder,
  and the mistake in `covers.rs` passed.
- A place for reading that lands writable stops the start: the mistake in `check.rs` passed.
- The second name of a locked file under one that `files` puts in:
  the mistake that no longer counts such a file as locked passed.

### The locks in git.md

| Lock | Test |
| --- | --- |
| Commands, options and folders that the tent does not open | `TestTheDoorRefusesWhatTheTentDoesNotOpen`, `takes_only_the_requests_that_it_knows`, `finds_the_checkout_that_the_tent_may_change` |
| A room only reads what the tent can, and git starts nothing there | `TestGitThatAnswersTheDoormanCanOnlyReadWhatTheTentCan`, `TestGitInARoomReadsWhatTheTentOpensAndNothingClosed` |
| A question without an answer refuses | `TestQuestionWithoutAnAnswerRefusesTheCommand` |
| Hooks, filters, signing and other planted programs | `TestNothingPlantedStartsOrLeaksThroughTheDoor`, `TestNothingPlantedStartsOrLeadsOutWhenFilesChange`, `TestNothingPlantedStartsOrLeadsOutWhenBranchesChange` |
| Closed, put-in and other repositories' files are left out | `TestTheDoormanLeavesOutWhatItCannotTakeAndTakesTheRest`, `covers_the_other_repositories_in_the_checkout` |
| Links that lead out | `TestNoLinkThatLeadsOutIsStored` |
| A command is refused whole | `TestACommandIsRefusedWholeOverAFileThatItCannotChange`, `TestACommandOnBranchesIsRefusedWholeWhenItCannotDoItAll` |
| The git folder is out of reach while git writes files | `keeps_a_git_that_attacks_in_the_rooms_where_it_changes_files` |
| A stopped command, and the lock files it leaves | `TestNothingIsLeftOfAStoppedCommand`, `clears_up_after_a_killed_doorman_and_nothing_else`, `removes_no_lock_while_a_room_can_still_start_git` |
| Nobody replaces the program that makes the rooms | `TestNoAgentCanReplaceTheProgramThatMakesTheRooms`, `refuses_a_maker_that_an_agent_could_replace` |
| Your own doorman | `TestDoormanOfTheUserTakesThePlaceOfTheGitDoorman` |
| A `.git` file is followed only for a real worktree | `knows_only_what_git_made`, `locks_or_opens_the_repositories_of_worktrees` |

**Without a test:**

1. At most 16 commands of one tent at once.
2. The time that a command waits for its turn does not count.
3. `core.fsmonitor`, `merge.autoStash` and git's own clean-up are turned off.
   Tests plant the first two, and would pass without the rule.
4. `submodule.recurse` is turned off. It is planted only where there is no submodule.
5. A file that is locked, and not closed, in another running tent is kept.
6. A file that is only read in the asking tent, or that a line opens by a path of its own, refuses the command.
7. An empty folder that holds a missing protected name counts as locked for the door.
8. The refusal over a link tells nothing about links that the tent cannot see.
9. A `.git` file is not followed when its folder in `worktrees` is open for writing.
10. The listed programs are not in the rooms.

**Shown in part:**

- Of the commands that can never be listed, only `config` is tried.
- The limit of 60 seconds is tried with another value.
- After a kill, only lock files made while the command ran are removed:
  `clears_up_after_a_killed_doorman_and_nothing_else` has a lock from before the command and none from after it,
  and the mistake in `locks.rs` passed.
- Git in a room can attach to no other process there, where Linux has Landlock:
  the mistake in `alone.rs` passed, on a Linux with Landlock from version 9.

### The locks in network.md

| Lock | Test |
| --- | --- |
| Addresses, names and numbers that are refused | `TestAddressesAreJudgedBeforeTheyAreReached` |
| Each request on a connection | `TestEachRequestOnAConnectionIsJudgedByItself` |
| Each tent has its own list | `TestEachTentReachesOnlyWhatItsOwnPolicyOpens` |
| One tent cannot use up the proxy | `TestFullTentLeavesTheOthersTheirNetwork` |
| Methods, paths, headers and false keys | `TestRequestsToAnAddressWithRulesAreJudged` |
| `trust` | `TestTrustEndsOnlyTheEncryptionOfItsOwnAddress`, `TestWholeEntriesGetTheirKeyFromPolicyToServer` |
| Login files | `TestOnlyWholeOrdinaryFilesAreRead`, `reads_only_whole_ordinary_login_files`, `refuses_lines_with_file_and_line` |
| Settling a login | `TestOnlySettledLoginsAreUsed`, `TestAYesToALoginLastsOverARebootUntilDown` |
| Renewing a login | `starts_no_program_that_an_agent_could_replace`, `takes_folders_that_lead_to_an_agent_out_of_the_search_path`, `TestTwoCampsRenewTheirLoginOnce`, `TestOnlyASettledLoginOfTheNewestTentIsRenewed` |
| The log | `TestRequestsAreWrittenOnceThenCounted`, `TestLogLosesNoCountAndKeepsNoOldFile` |

**Without a test:**

1. Thirteen of the 18 refused IPv4 ranges, such as `172.16.0.0/12` and `100.64.0.0/10`,
   and all four of the refused IPv6 ranges inside `2000::/3`.
2. A request over plain `http` to an address with `trust` is refused.
3. The proxy checks the certificate of the server.
4. The headers of an answer can take 64 KiB.
5. The proxy tries for ten seconds to connect.
6. When many connections more than the limit come at once, some are closed without an answer.
7. A folder that holds a file open for writing is taken out of the `PATH` of `renew`.
8. So is one with a link in a ring, one that leads to a name inside a file, or one with too long a path.
9. `tenter up` fails when the `tent.json` of a live tent of its own camp is damaged.
10. The `renew` command gets no input, and what it writes is thrown away.

## Fault 5: the tests that failed by chance

- **`TestDaemonEndsWithTheFolderOfItsCamp`, row `replaced`**, failed with `no such process` at `tenttest.go:97`.
  The code had the mistake in the check of a mount, which can only let more through.
  The same test with the same mistake passed when it was run once more.
  As read from the code and not reproduced:
  the test itself waits for the daemon's lock with `Flock` and gets it,
  in the loop of `TestDaemonEndsWithTheFolderOfItsCamp` in `internal/cli/program_test.go`,
  so the daemon has let go of it before the clean-up.
  The test then only closes its file and does not unlock it.
  A process that a parallel test is starting can hold a copy of that open file for a moment,
  as the comment in `WaitForLock` in `internal/tenttest/program.go` says, and the lock lives on with the copy.
  `endProcess` then finds the lock taken and signals a daemon that is gone, which gives `no such process`.
  Only the row `replaced` leaves a `program.json` for the clean-up to find,
  since the other rows remove the camp's folder.
- **`TestRunFromATerminal`** failed after 31 seconds: after `fg`, the terminal showed `typed`, and never `<typed>`.
  The code had the mistake of a root that is not read-only, and nothing found in the test depends on that.
  It was not run again, so that it failed by chance is likely and not shown.

Both failures came while the load was between 25 and 90 on 12 processors.

## How it was run

| Part | Time | Load | Least memory available |
| --- | --- | --- | --- |
| All tests, first run | 191 s, with a first build | 11.1 to 42.9 | 13214 MiB |
| All tests, second run | 55 s | 24.1 to 41.7 | 13922 MiB |
| All tests, third run, Go and Rust side by side | 43 s | 26.9 to 33.8 | 13581 MiB |
| The mistakes | 76 minutes, most of it waiting for a turn | 25.1 to 89.4 | 12239 MiB |

- **The runs took 40 minutes together**, of the 45 allowed.
  Waiting is not counted, and two runs side by side are counted as two.
- Memory was read each second. A part was to end below 4 GB, and none came near it.
- Other trials and test runs of tenter ran on the machine all the time and made much of the load.
  Up to 590 processes of `bwrap` ran at once on the whole machine, those of others included.
- **The tests started more than 20 tents at once**, since one of them makes 120 by itself.
  The trial made no tent beside those of the tests.
- The tests built `tenter` and `tenter-proxy` from commit 7ad0d53, or from it with one mistake.
  No other build was made.
  They use folders and a `HOME` of their own, so nothing was put in a folder for the trial.
- Each mistake was made alone, in a worktree of its own, and undone before the next. None was committed.
- One result was hard to believe and was repeated once: the failure under the first mistake.

**What was left:** the worktree is removed, and `git worktree list` does not name it.
No process had its program or its folder there, by `/proc/*/exe` and `/proc/*/cwd`,
and neither `/proc/self/mounts` nor `/proc/net/unix` named it.
The unchanged worktree of the trial had no new file but this report, beside what a build leaves in `target`.
The runtime folder of tenter held two camps, whose records name folders of others. They were not touched.

## Ideas

- A tool that makes such mistakes by itself, one after another, could be run now and then.
- A test that goes through every line of the refused ranges would cost little,
  since the proxy judges a number without a network.

## What was not tried

- **Other mistakes.** Twenty say where tests are missing, and not how many mistakes in a hundred are caught.
  They were chosen by reading the code, and some were chosen since they looked likely to pass.
- **An attack on a program with a mistake in it**, to show what an agent would gain.
- **A repeat of `TestRunFromATerminal`** with and without the mistake, and many runs of either test that failed once.
- **A Linux without Landlock, or with a version before 9**, where the uncovered socket in a locked folder would answer.
  With versions 1 to 8, `TestGitThatAnswersTheDoormanCanOnlyReadWhatTheTentCan`
  should also fail without the Landlock rules of a room.
- **The tests against the real Claude**, which need a real login.
- **Whether each test in the tables of case 1 fails without its lock.**
  They were matched by reading, and only the twenty mistakes were tried.

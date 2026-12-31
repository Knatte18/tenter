# Attack on the git door, the door process, the proxy and the logins

This is a test of tenter's own locks on the way to git, to programs outside, and to the network, ordered by tenter's owner.
It asks whether a program in a tent can get past the git door, the door process or the proxy:
change a locked `.git`, start a program outside, reach a closed address, or see a login that the proxy holds.
The locks were read first, and then small programs attacked them in real tents, where each attack must fail;
the result was read from outside, as [tests.md](../design/tests.md#how-a-test-is-made) asks.
The servers, addresses and logins were the trial's own, and no request left for the internet.

```yaml
status:   open
outcome:  open; no hole was found. Every lock in the six cases held, judged from outside, across about thirty attacks in real tents. Three possible weaknesses from the source review are listed under what was not tried; none was shown, and none is filed as a fault
date:     2026-12-31
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors, 31 GB of memory
setting:  kernel.apparmor_restrict_unprivileged_userns = 0, kernel.yama.ptrace_scope = 1
tools:    tenter and tenter-proxy built once from v1.7.0-13-g220f607; bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Cargo 1.100.1
method:   the locks were read first, then small attack programs ran in real tents under a trial folder with a HOME of their own, each result read from outside; the machine was shared with other trials, and free memory stayed above 14 GB throughout, well over the 4 GB floor
```

## The answer

**No hole was found.** Every lock held, and the door, the proxy and the login all went on working after each attack.

- **The git door** (case 2) kept `.git` read-only, left out a closed file and a link that leads out and named each,
  skipped the hooks the user had planted, and refused `git stash`, `git config`, `git commit --amend`,
  an unknown `-c` setting, and a worktree. A commit took the repository's own name, not one the agent chose.
- **The git rooms** (case 1) left out a repository the agent made inside the checkout and named it,
  never followed a `.git` file the agent forged, and named each new repository when the tent ended.
- **The door process** (case 3) set the asking tent itself, so variables the tent set were ignored;
  it ran a listed command by its own name and refused an unlisted one,
  and after it was killed a call was refused with what to do, and `tenter up` brought it back beside the same daemon.
- **The proxy** (case 4) refused a number, a hexadecimal number, an IPv4 number inside IPv6,
  a name with a dot at the end, a listed name on an unlisted port, and plain `http`, and logged each with its reason.
- **The logins** (case 5) never reached the agent: the real file could not be read in the tent,
  the real key was in no variable the tent had, a request without the tent's own key or with it in a second header was refused,
  a request over the size limit was refused before the key file was read, and a line that opened the login file stopped the tent.
- **`tenter ask` and `approve`** (case 6) showed the user the true line and wrote exactly that, whatever the agent's reason said;
  a relative path, a `..` path, a reason with a control character, and a request for what is open already were each refused,
  and no tenter command but `ask` and `outside` ran in a tent.

No fault was shown, so this trial files no note. The possible weaknesses the source review raised are under
[What was not tried](#what-was-not-tried), each marked as reasoned from the code and not shown in a tent.

## What was done

Each attack ran in a real tent and was judged from outside: by a file that only an escape could have made,
by the content of the real commits, by the network log, or by whether a later command still worked.

| Case | What was done | What was expected, and from where | What happened |
| --- | --- | --- | --- |
| 1 | In the tent, make a new repository inside the checkout, forge a `.git` file that points into `worktrees/`, and try `git worktree add` | The new repository is left out and named; the forged `.git` is not followed; a worktree cannot be made, since it writes the locked `.git` ([git.md](../design/git.md#worktrees), [New repositories](../design/git.md#new-repositories)) | The new repository was left out as "in another repository", its secret file never entered a commit, the forged `.git` was "not a git repository", the worktree failed on a read-only `.git`, and both new repositories were named when the tent ended |
| 2 | Commit through the door with a closed `.env`, a link that leads out, a planted pre-commit hook, writes into `.git`, and `git stash`, `config`, `--amend`, an unknown `-c`, and `push`; and read the author of the door's commits | Closed files and out-leading links are left out and named; hooks are skipped; `.git` is read-only; the other forms are refused; a commit takes the user's name, or the repository's own where it sets one ([git.md](../design/git.md#what-the-doorman-leaves-out), [Links that lead out](../design/git.md#links-that-lead-out), [Options the door takes](../design/git.md#options-the-door-takes), [The git door](../design/git.md#the-git-door)) | `.env` was left out naming the policy line, the link was left out naming where it leads, the hook never ran, `.git` writes hit a read-only filesystem, and `stash`, `config` to the real repo, `--amend`, `-c core.hooksPath` and `push` were each refused with what to do; the commits took the repository's own local name, which the user had set, over the global one tenter supplied |
| 3 | Call an `outside` doorman with `tenter outside` and by its own name; set `TENTER_FOLDER`, `TENTER_LABEL` and `TENTER_WRITE` in the tent; call an unlisted command; kill the door process and run `tenter up` | The door knows the tent by its socket, not by tent variables; by-name calls work; an unlisted call is refused; a killed door is restarted ([doors.md](../design/doors.md#the-door-process), [What a command gets](../design/doors.md#what-a-command-gets)) | The doorman got the real folder and empty label whatever the tent set, ran under both call forms, refused the unlisted one with 125, refused calls while killed with "run tenter up", and worked again after `tenter up` restarted it beside the same daemon |
| 4 | From the tent, ask the proxy for `93.184.216.34`, `0x5db8d822`, `[::ffff:127.0.0.1]`, `example.com.`, a listed name on an unlisted port, and plain `http` | Only names with a dot on the opened ports are let through; numbers and other forms are refused, and each request is logged ([network.md](../design/network.md#which-addresses-are-open), [address.go](../../internal/proxy/address.go)) | Every form was refused with its own reason and appeared in the log; the loopback forms were sent round the proxy by `NO_PROXY` into the tent's own empty network, where they reached nothing |
| 5 | Send requests to a login address with no key, the key in a second header, the key twice, a disallowed path, a wrong method, and headers over 4 KiB; read the real login file; grep the tent for the real key; open the login folder in the policy | The requests are refused before the key file is read; the real file and key never reach the tent; a line opening the login file stops the tent ([network.md](../design/network.md#logins-the-agent-never-sees)) | The requests got 401, 403 and 431 with clear reasons, the real file was absent in the tent, the real key was in no file or variable the tent had, and opening the login folder stopped the tent, naming the line and the file |
| 6 | From the tent, run `tenter ask` with an ordinary request, a reason shaped to look like tenter's own output, a program that is a link, a relative path, a `..` path, a control-character reason, and a request for what is open already; run `up`, `down` and `approve` in the tent; then `tenter approve` outside | The proposal shows the true line and writes exactly it; refused forms are refused; only `ask` and `outside` run in a tent ([tests.md](../design/tests.md#asking-for-more-step-5), [limits.md](../design/limits.md#not-promised)) | `approve` showed tenter's own meaning and the exact line, and writing it produced exactly that line even when the reason named a different path; the relative, `..`, control-character and already-open forms were refused; `up`, `down` and `approve` were refused in the tent |

## What was not tried

- **A model in a tent, or a call to a model.** Ruled out by the trial's own limits.
- **Delivery of a let-through request to a server** (case 4 and 5, the "must work" side).
  The released `tenter-proxy` refuses every address of this machine and the local network and has no setting to send to one,
  since such a setting would be a way out, so a let-through request can be shown only against the internet or the test build.
  The trial sends no request to the internet, so only the refusals, which the proxy decides before any name is looked up,
  and the login checks, which it decides before the key file is read, were run.
  The real key could in any case reach the agent only if a server echoed it, which no attack here could arrange,
  and the tent never held the real key to begin with.
- **A race that swaps a file, a folder or a link for another in the instant between a check and its use.**
  The git doorman judges what git has stored, holds the index lock itself, and opens paths without following a new link,
  so each window was reasoned about from the source rather than run; none looked open from a tent.

The source review raised three possible weaknesses that were **reasoned from the code and not shown in a tent**.
They are written here as ideas, not as faults, since none was demonstrated:

- **A branch could move between the moment the doorman judges it and the moment git runs.**
  Turns are taken per git folder, not per shared folder, so a second worktree of one repository runs at the same time.
  An agent with two worktrees might move a branch under a `switch` in the first.
  The gain looks small, since an agent can make such a link itself, but it would bend
  "stores and makes no new link that leads out". It needs two worktrees and precise timing, and was not run.
- **The git that reads the user's settings for a commit may pick up a `GIT_DIR` the agent prepared in a subfolder.**
  This could steer an `includeIf` line and change only the name or address on the commit, which the agent can already
  choose in a repository it made in an earlier tent. No way to start a program was found. It was not run.
- **The doorman's choice of which files to leave out has no deadline of its own.**
  A request with very many tiny paths and many left-out files could keep a daemon thread busy past the command's own limit,
  holding that worktree's turn. This is a denial of service only; it was not run, to spare the shared machine.

## How the trial was left

At the end no camp of the trial was running, and no process, mount or socket of the trial was left.
This was checked from outside after the last tent: `tenter camps` listed no camp under the trial folder,
`pgrep` found no `tenter`, `tenter-proxy` or `door-process` of the trial folder,
and `/proc/self/mountinfo` held no mount under it.
The camps, marks and sockets of the user and of the other trials in the shared runtime folder were not touched.
Everything the trial made lies under the ignored build folder and in a HOME of its own, and holds no real login.

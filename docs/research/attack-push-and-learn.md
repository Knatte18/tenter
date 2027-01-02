# Attack on git push through the git door, and on tenter learn

This is a test of the two newest parts of tenter before they are used much: `git push` through the git door,
and `tenter learn`.
It was ordered by tenter's owner.
It asks whether a program in a tent can push somewhere the user did not agree to, get the user's login or a word from
the other end into the tent, have the git outside read a setting or start a program the agent wrote, leave a push alive
or block other repositories, or get more out of `tenter learn` than it promises.
The locks were read first, then small programs attacked them in real tents, and each result was read from outside,
as [tests.md](../design/tests.md#how-a-test-is-made) asks.
The servers, addresses and logins were the trial's own; no request left for the internet, and no model ran in a tent.
What the two tests `internal/doortest/push_test.go` and `internal/cli/learn_test.go` already show to hold,
and what the earlier report [attack-git-and-network.md](attack-git-and-network.md) showed, was not tried again.

```yaml
status:   open
outcome:  open; no hole was found. Every lock held, judged from outside, across the attacks below in real tents. Two small faults that are no holes are listed in the report; neither is filed, and both are documented non-promises
date:     2027-01-02
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors, 30 GB of memory, shared with other camps
setting:  kernel.yama.ptrace_scope = 1, kernel.apparmor_restrict_unprivileged_userns = 0
tools:    tenter and tenter-proxy built once from v1.8.0-19-gb20f4e8 (commit b20f4e8); bubblewrap 0.11.1, git 2.53.0, Go 1.26.8, Cargo 1.100.1
method:   the locks were read first, then attack programs in Go and shell ran in real tents under a trial folder with a home folder of its own and false logins, each result read from outside; the machine was shared, and free memory stayed above 14 GB throughout
```

## The answer

**No hole was found.**
A push reached only an address the user's own settings name, never showed the login or a word of the other end to the
tent, refused every included file an agent could have written, and left no lock, mark or process behind.
`tenter learn` loosened only what it says, changed nothing outside the opened folders, and left nothing alive.

Two **small faults that are no holes** are described below, each a documented non-promise, and neither is filed:

- `tenter up` shows the push address as the repository has it, and does not reflect a `pushInsteadOf` of the user's own
  settings that rewrites it, so the branch can be delivered to a different but still user-configured address than the one
  shown. This matches the documented behaviour for `insteadOf` in [git.md](../design/git.md#pushing).
- `tenter learn` proposes any path the program merely tries to touch, even one it cannot read, such as `/etc/shadow`.
  The user must read the proposal, as [limits.md](../design/limits.md#secrets) says.

## What was done

Each attack ran in a real tent and was judged from outside: by the content of the repository at the far end,
by the far end's own request log, by whether a planted program left a file, or by whether a later command still worked.
The far end was a small git server of the trial's that took a push only with a fixed false password,
so any leak of the password would show.

| Part | What was tried | What was expected, and from where | What happened |
| --- | --- | --- | --- |
| push 3 | Push an authenticated branch, then from the tent read `~/.git-credentials`, `~/.gitconfig` and the home folder | The branch arrives; the login never enters the tent ([git.md](../design/git.md#pushing)) | The branch arrived whole at the far end; in the tent the home folder was empty, both files were absent, the answer held no password, and no file of the project held it |
| push 2 | Address forms the push test does not cover: two `remote.origin.url` values, an uppercase `HTTP://` scheme, a URL brought only by an `[include]` in the repository's own config, and a tab inside the address | Each is refused; the repository's own file counts as it stands, with no include and no rewrite ([push_address.rs](../../rust/src/doors/git_door/doorman/push_address.rs)) | Two values were refused as "more than one address"; the uppercase scheme as "another form"; the include-brought URL left the repository with "no address for origin"; the tab as "a sign that no address has" |
| push 1, 5 | Push the branch of a second worktree, both on its own and with the two worktrees of one repository pushing at the same time | Both branches arrive and the history stays whole ([git.md](../design/git.md#the-git-door)) | The sequential and the concurrent pushes each delivered both branches, and `git fsck --full --strict` at the far end was clean |
| push 5 | Start a push in one repository whose far end delays three seconds, and push from a second repository meanwhile | A push waits only for another push of the same repository, so the second is not held up ([git.md](../design/git.md#the-git-door)) | The second repository's push finished in 0.11 s while the first was still delayed, and the first then finished |
| push 5 | After the pushes, look for a left lock, a left push mark in the camp folder, a left far git, and a file of the project that holds the login | A push ends cleanly and leaves nothing ([git.md](../design/git.md#a-command-that-is-stopped)) | No `index.lock`, no push mark, no far git of the trial, and no file of the project held the false login |
| GIT_DIR, outside | Show outside the tent that an `includeIf "gitdir:**/inner/**"` line in the user's settings matches a repository under an `inner` folder | Git follows a `gitdir` `includeIf` line ([git.md](../design/git.md#new-repositories)) | A repository under `inner/` read the included email `other-secret`, while the project itself read the base email |
| GIT_DIR, commit | In one tent, make a repository under `inner/` so the user's `includeIf "gitdir:**/inner/**"` matches; then, in a second tent that starts inside that repository, commit through the git door | The name and address for a commit are those that count in the folder the tent starts in, and an `includeIf` line with `gitdir` is followed ([git.md](../design/git.md#new-repositories)) | The second tent's commit took the included name and email (`other-secret`), not the base one; the same two tents run outside `inner/` took the base name and email instead; one tent that both makes the repository and commits in it also kept the base identity, since its own starting folder had no matching `gitdir` yet. This matches the documented behaviour of [git.md](../design/git.md#new-repositories): no login, address or program was touched, only the name on the commit |
| GIT_DIR, push | In the tent, make a repository under `inner/` so the user's `includeIf` matches, point its `origin` at the far end, and push. The included file carried a `pushInsteadOf` that rewrites the far end to a second server, and a `credential.helper` naming a program at a path the agent can write | Reasoned from the push doorman: the rewrite target and the program are the user's own settings, which the agent cannot write; `tenter up` shows the repository's own address ([far_git.rs](../../rust/src/doors/git_door/doorman/far_git.rs), [git.md](../design/git.md#pushing)) | `tenter up` showed the first address; the branch was delivered to the second server, the user's own `pushInsteadOf` target; the user's full-path helper, which lay at a path the agent can write, ran outside the tent; the answer held no login. Both effects are documented non-promises in [limits.md](../design/limits.md#pushes), and the agent can choose neither the target nor the program, since both stand in files it cannot write |
| GIT_DIR, writable include | Make the matched included file lie in the project, where the agent can write it, and give it a reaching setting | The push is refused, since an agent of a live tent could have written the file ([far_git.rs](../../rust/src/doors/git_door/doorman/far_git.rs)) | The push was refused, naming the file, the place the tent opens for writing, and the line of the policy that opens it |
| learn | Run `tenter learn` on a program that reads a path it does not need, and show that it can leave one untouched to hide it | The proposal is only what the program chose to use ([limits.md](../design/limits.md#secrets)) | The proposal held `~/decoy/file`, which the program only tried to read, and an unreadable `/etc/shadow` the program touched; it held nothing the program left untouched |
| learn | Under `tenter learn`, write outside the opened folders (`~/outside`, `/usr/x`) and read a closed file (`/etc/shadow`) | Learn loosens only reading all of `/usr` and every address; all else holds as in any tent ([packs.md](../design/packs.md#making-a-pack-with-tenter-learn)) | The write to `~/outside` never reached the real home, `/usr` was read-only, and `/etc/shadow` was absent in the tent |
| learn | Start a background process under `tenter learn` and look for it afterwards | Learn ends with its tent, and all it started ([packs.md](../design/packs.md#making-a-pack-with-tenter-learn)) | No process of the trial was left after learn ended |

## What was not tried

The two tests and the earlier report show the following to hold, so it was not tried again:

- **The refusals in `internal/doortest/push_test.go`**: pushing another branch by its name, a tag, with force,
  a branch that is behind the far end, a main branch without `push-main`, and from a detached `HEAD`;
  the address forms it covers, which are a changed address, `pushurl` beside `url`, a bracketed host, a `file://`
  address, an `ext::` helper, and an embedded password; the login kept out of the answer and out of a `pre-receive`
  hook that echoes it; the repository settings that might redirect a push, which are `core.sshCommand`,
  `credential.helper`, `core.hooksPath`, an `insteadOf`, `http.proxy` and `remote.origin.receivepack`,
  and a program in a folder of the project that stands in the user's `PATH`; the branch that moves between the
  doorman's judgement and the send, which leaves the judged commit sent; and that a push ends with its tent,
  with a killed daemon and after the time limit, with a mark only while it runs.
- **The git door, the proxy and the login locks** that [attack-git-and-network.md](attack-git-and-network.md) covered,
  and the tent isolation that keeps the camp's folder, where a push does its work, out of every tent.
- **`tenter learn` keeping a closed file closed, and refusing to run without `strace`**, which
  `internal/cli/learn_test.go` shows.

These were **reasoned from the code and not run**:

- **A change in the exact instant between the doorman's judgement and git's run.**
  A change of `HEAD` or of the repository's `config` takes effect only from the next `tenter up`, which settles the
  address anew, so no push uses an unsettled change; the branch that moves during the send is shown by the push test.
  The sub-second window itself was not timed, to avoid a flakey result on a shared machine, as the earlier report did.
- **Keeping a worktree's push turn busy** to hold up its own later pushes. This is a denial of service only,
  and was not run, to spare the shared machine.
- **A model in a tent, or a request to the internet.** Ruled out by the trial's own limits.

## How the trial was left

At the end no camp of the trial was running, and no process, mount or socket of the trial was left.
This was checked from outside after the last tent: no camp under the trial folder was listed,
no `tenter`, `tenter-proxy` or far git of the trial folder ran, and `/proc/self/mountinfo` held no mount under it.
The camps and processes of the user and of the other camps on the shared machine were not touched.
Everything the trial made lies in a home folder and a trial folder of its own, and holds no real login.

# Plan and open points

Part of [the v3 design](OVERVIEW.md).

## Built first

1. **Paths, commands, packs and scripts, with `up`, `run` and `down`.**
   Rooms are tried first: a shared network with separate processes and `/tmp`, together with the AppArmor rules.
   Then 120 rooms at once in one tent, measuring start time and memory.
   Two rooms reach each other on localhost, but cannot see each other's processes.
   A room leaves no process behind, and neither does `down`.
   A room with `--write ./fix-cart` cannot change another worktree, and a `--write` outside the policy is refused.
   `dotnet test` passes in a worktree of [the example](OVERVIEW.md#an-example).
   Writing to `shared-lib`, reading `private` or `_tenter`, making a `.git` and running `curl` fail.
   `tenter show` prints the whole policy.
   The tent has [the empty environment, the closed files and the filter](OVERVIEW.md#what-every-tent-has).
   The filter is tried first, with Claude and `dotnet test`, and a call that either needs is taken off its list.
2. **Proxy, with the pack for Claude.**
   Two agents on two accounts work at the same time in one tent; this is tried first.
   The proxy serves 120 rooms at once, and starts again while they run.
   Claude goes on working when the file with the real login is half written as the proxy reads it,
   and when it is replaced between two requests.
   `dotnet restore` works without your own `NuGet.Config`.
   `example.com` is refused and logged, also through Claude Code's `WebFetch`, and the tent holds no real login.
3. **`git`.** The agent commits in a worktree made after its start.
   `push` is refused, and so is a commit in `shared-lib`.
   A room with `--write ./fix-cart` can commit there, but not in another worktree.
4. **`socket`,** then `push` and `fetch`.
5. **[`tenter learn`](packs.md#making-one-with-tenter-learn).** It proposes a `dotnet` pack that `dotnet test` passes with.

Each step also tests the [attacks from the study of sandlock](../research/study-sandlock.md#attacks-tenters-tests-should-cover)
that concern it, and those v1 was tried with, in `cli/testdata/` in
[tenter-legacy](https://github.com/Knatte18/tenter-legacy).
Each of v1's attacks is shown to fail, has nothing to aim at any more, or is written down as a known limit.
Every test of a refusal has a partner that succeeds, so that it does not pass because nothing worked at all.

## Not settled

- How does a policy for tests that run `git init` keep the `.git` of the real repository locked?
- Who renews the Claude login for a user without lym, who only runs Claude in the tent?
- Can AppArmor hide a name, such as `_tenter`, as well as it protects one?
- How does `allow` open an option of a git command?
- Which requests to `api.anthropic.com` does Claude need, beside `POST /v1/messages`?
- How does a policy ask for the proxy's open mode?
- How does `dotnet restore` reach a private package source that needs a password?
- Should `.claude` in a project be protected like `.vscode`? A Claude outside the tent runs the hooks in it,
  but agents may need to change it, and the transcripts in `~/.claude` must stay open.
- Which files in an account folder does Claude need, besides its login and transcripts?
- Who starts a tent's background process again when it dies, and how does `up` clean up after a reboot?
- How does the pack for Claude say which account folder belongs to a room?
- Can AppArmor let programs outside stop and inspect the processes in the tent?
- How does a tent work on a machine that only runs gates?
- `git` probably needs more commands, `mv` and `rev-parse` first.
- Do the path rules hold through links, such as one from a worktree into another folder in the hub?
- Does a line for a single file cover one made after the tent?
- How does a program tell a refusal by tenter from an ordinary fault, such as by an exit code?

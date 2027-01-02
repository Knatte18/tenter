# What tenter promises, and what it does not

Part of [the design](README.md).

## Promised

These hold with the limits listed under [Not promised](#not-promised).

- The agent reads and changes only the files the policy and its packs open.
- It connects only to the addresses they open.
  With `push` in the policy, its commits also go to [the addresses that you said yes to](git.md#pushing).
- It never sees a real login that a pack leaves to [the proxy](network.md#logins-the-agent-never-sees), such as Claude's,
  nor the one that a push is made with.
- It cannot change a `.git` that lay in an opened folder when its tent started, but for one in
  [a cache of a pack](packs.md#caches).
  Nor can it change [the git folder that a `.git` file or link there leads to](git.md#worktrees).
  Commits, and the other commands that the policy lists, go through the git door,
  or to [a doorman of your own](#commits).
- It cannot change another protected name that lay in a folder the policy opens, unless the policy opens that name.
  Nor can it make a [protected folder](paths.md#protected-folders-that-are-missing), such as `.vscode`,
  that is missing at the top of a checkout, within the limits given there.
- It cannot change a `_tenter` that lay there when its tent started, and no policy can open one for writing.
  In a cache this holds only for the camp's own,
  and for those in what the policy, or a pack under `write` or `read`, opens there.
- It cannot see or stop what runs outside its tent.
- It starts nothing outside but the commands that the policy and its packs list under `outside` and that you said yes to,
  and the git of a push, with the programs that your own settings name for it.
- When the policy has [the line `memory`](packs.md#a-limit-on-memory),
  the programs in a tent use no more memory together than the line says.

## Not promised

### Secrets

- **A closed file, such as `.env`, that is made or replaced while a tent runs can be read.**
  Many editors replace the file when they save.
  A name that is missing at the start is not closed either when it is made later.
  Keep secrets outside the folders a policy opens; there they do not exist for the agent.
- **What is closed only through a link is not closed for good.**
  An agent that can remove the link can read the target in the next tent. Tenter names the link at the start.
- **What the agent can read, it can send** to any open address.
- **A tent with Claude in it cannot keep a secret the agent can read.**
  A request to Claude can make Anthropic's servers fetch any address, such as `https://example.com/?d=<a file>`,
  and the proxy sees only an ordinary request.
- **An open site may give access to others.** Many sites share the servers of one large provider,
  and an agent can sometimes reach another of them. The log shows only the open one.
- **An address where anyone can get a name below it, such as `github.io`, opens places an attacker can own.**
- **A secret that was once committed can be read** from `.git`. Whoever commits one must clean it out.
- **A password in `.git/config` can be read**, such as a key in the address of a remote.
  Let git's credential helper keep it instead.
- **A key in Claude's `settings.json` can be read**, such as one under `env`, since the agent can read your Claude setup.
- **An address with a login can give the login to the agent.**
  It does so when it sends back what stands in the key's own header, or when the answer to a listed request holds a login.
  Never list such a request under `allow`.
- **The length of a real key can be measured** at a server that refuses headers smaller than
  [the 4 KiB that the proxy takes](network.md#logins-the-agent-never-sees) and the real key together.
- **An address with rules can be asked for more than `allow` shows.**
  The proxy passes on other headers and what follows `?`.
  A server that takes the method from a header, such as `X-HTTP-Method-Override`, can be asked for another method,
  and one that takes a login from another header or from what follows `?` can be given another account's.
- **With `network: all`, an address with rules can be reached past its rules**, by its number,
  or by another name that leads to the same server.
  Your login is not sent that way, but the agent can bring another one.
- **A login no pack in the tent names is an ordinary file.**
  A line that opens the folder around it, such as that of another Claude account, lets the agent read it.
- **Claude's transcripts of `webshop/hub` and `webshop-hub` lie in one folder**, so a tent in one can read both.
  This happens only when two paths differ in nothing but such signs.
- **The policy holds no secrets**, since the agent can read it.
- **`tenter learn` opens every address and all of `/usr`** while it runs.
  A test an agent wrote can then send what the policy opens to any address, and the variables under `env` too.
- **What `tenter learn` proposes is what the program chose to use.**
  One that an agent wrote can use a path or an address only to have it proposed, or hide one.
  Read the pack before you use it.
  A program that is a debugger itself cannot be watched, and what it uses can then be missing.
- **`tenter learn` takes the addresses from [the network log](network.md#the-log) when the program ends.**
  An address whose line or count is written only after that is not proposed,
  such as one that had not yet failed to answer.
- **A company network several steps away can be reached** when it uses public numbers and its address is open.
  Your machine has no address of its own in such a network, so the proxy takes it for the internet.
  The same holds for your router by its public number,
  and for a local IPv4 number written inside an IPv6 prefix that your network has chosen itself.

### What runs outside later

- **The agent can make a new `.git`, `.envrc` or `.mcp.json`** where there was none.
  It can make any other protected name too, such as `.vscode`, deeper down than the top of a checkout,
  in a folder that is no checkout, and in a checkout past [the limits](paths.md#protected-folders-that-are-missing).
  Tenter names it [when the tent ends](camp.md#a-tent), but not when `tenter run` is killed.
  When the record of the tent is gone by then, tenter only asks you to look yourself.
- **An agent can push checkouts past those limits for later tents**,
  by making checkouts and protected names of its own. `tenter run` then says that some are left out.
  It can never do so to a checkout around the start folder.
- **A folder that holds a missing name loses its lock when it is removed or replaced**,
  and the agent can then make the name.
  Tenter names what it made when the tent ends. This is how it can come about:
  - A program outside does it. `git clean -fd` does, and so does `git clean -f` with a path around the folder,
    and `git switch` to a commit with files in it and back.
  - An agent in another tent does it, or fills the folder,
    when that tent can write at the top and has no lock on the folder.
    Its policy may list the name bare under `write`, or close `.git`, so that the folder is no checkout there.
    Only a pack may open the top there.
    The tent may have started before the folder was made, and left it out by the limits or had no such checkout yet.
    It may have lost its own lock by a change outside, or run a `tenter` of an older version.
  - A tent that ends does it, when it cannot see the one that still needs the folder:
    one of another user, or one whose record is gone, as after a logout without `enable-linger`.
- **A submodule you have not fetched can be filled by the agent**,
  and `git status` in your own project can then start what it left there.
- **A worktree's record can be open to the agent**, the folder in `worktrees/` that its `.git` file leads to,
  when the repository lies outside the opened folders and a line opens that record for writing.
  The agent can then lead git outside to another repository.
  [git.md](git.md#worktrees) says why tenter does not follow such a file.
- **A folder can be a git repository without a `.git` in it.**
  `git config --global safe.bareRepository explicit` makes git leave such folders alone.
- **A Claude outside the tent obeys what the agent wrote** in a transcript, a `CLAUDE.md` or a `CLAUDE.local.md`.
  Read them first, or run Claude in a tent.
- **A link the agent leaves in place of a file, in a folder it can write in, can lead a program outside astray.**
  Writing by the old name then changes the file the link leads to, also one that the agent cannot reach.
  Tenter names [the links that lead out](paths.md#links-that-lead-out) when a tent starts and when it ends,
  and does no more about them:
  - Nothing is stopped while the tent runs, and nothing is named when `tenter run` is killed.
  - A Claude outside writes in the agent's transcript when it resumes the conversation, and you are only warned.
    Whether it follows a link there has not been tried.
  - A link in [a cache of a pack](packs.md#caches) is not named.
- **A second name on git's object files**, the ones that hold the history, **does not stop the start**,
  since a `git clone` on the same machine makes such names itself.
  By one in a folder it can write in, an agent could damage the history, and tenter only [warns of it](camp.md#files-that-tools-share).
  By one of a closed object file, it could read the history, and tenter does not look for that.
- **A command under [`outside`](packs.md#commands-that-run-outside) runs with all your rights.**
  When it runs a file that the agent can change, such as a test script in the project,
  the agent can in practice do anything outside.
  With `tests: make -C /home/me/Code/shop test`, the agent changes the `Makefile` and calls `tests`.
  List a command that starts a tent of its own for such a file.
  `tenter up` refuses only a program that itself lies where a tent can write, and does not see what the program runs.
- **A command under `outside` can read what the policy closes.** One that prints a file the agent names gives it away.
- **An agent can have another tent ask for a command that its own lacks**, when they share files.
- **A process that such a command puts in a session of its own lives on** when the call, the tent and the camp have ended.
- **A command whose door process is killed in the moment between its start and its mark is not found again.**
  The same holds for a [push](git.md#pushing) whose camp daemon is killed at that moment.
- **What [renews a login](network.md#renewing-a-login) can start what an agent wrote** in these cases:
  - It lies in a folder of the `PATH` that only a tent which has ended could write in,
    or one that starts while the command runs.
  - It is a second name, a hard link, in such a folder for a file that an agent can write in.
  - The command starts it by a full path of its own, or a file that the command reads in your home folder names it.
- **An agent that can write in `~/.tenter` can give itself
  [a yes to a login, a command or an address to push to](network.md#settling-a-login)**
  when it can also write in the project's `.tenter`, and `tenter up` after a reboot then does not ask.
  This takes a line that opens your home folder for writing, and a `~/.tenter` that was made or replaced while the tent ran,
  or your home folder in [a cache](packs.md#caches).
  Such an agent can also change what your shell starts, so never open your whole home folder for writing.
- **It can change a build script** that you run yourself.
- **It can change a package in the shared package folders**, and the change reaches your other projects and tents.
  With the pack `rust`, the folder is `~/.cargo/registry`, which holds the crates and cargo's index.
  Cargo does not notice a change in a crate that is unpacked there,
  and a build outside then compiles it and runs its build script with all your rights.
  The agent can also change `config.json` under `~/.cargo/registry/index`,
  which names the address that crates are downloaded from.
  A cargo outside can then download from a server the agent chose, until cargo updates its index.
  Remove `~/.cargo/registry` when you doubt it, and cargo fetches the crates anew.
  With the packs `python` and `node`:
  - `~/.cache/uv-tents` holds unpacked packages, and uv installs a changed one without noticing.
    Only tents use this folder, unless you set `UV_CACHE_DIR` to it outside.
    An ordinary uv outside therefore shares nothing with the tents, and a package is fetched once for each.
  - An npm outside shares `~/.npm/_cacache` with the tents.
    It compares a package with its checksum, but that can come from the same cache, where the agent can change it too.
    One in `package-lock.json` holds as long as the agent cannot change that file.
  - With [links in place of copies](packs.md#links-in-place-of-copies-for-uv), a changed package in `~/.cache/uv-tents`,
    or in the `.venv` of one project, is changed at once in every `.venv` that links there, also outside the tents.
  - Remove either folder when you doubt it, and its packages are fetched anew.
    With such links, every `.venv` is then broken until you run `uv sync --reinstall` in a tent in its project.
- **`.venv` and `node_modules` in the project hold programs that the agent can change**,
  and you start them outside with `uv run`, `npm test` or `npx`, or when an editor does it for you.
  Remove both folders and install anew outside before you trust them, after a look at what the agent has changed in the project.
- **Through a `.venv` that uv made outside, the agent can change your other projects and your installed tools.**
  uv gives a file in its cache, in every `.venv` and in `uv tool install` several names, as hard links,
  so a change of `.venv/bin/ruff` in the project also changes the `ruff` you have installed for yourself.
  `pnpm` links the files of its store into `node_modules` in the same way.
  This needs no pack, only that the policy opens the project for writing.
  Tenter [warns of it at the start](camp.md#files-that-tools-share) and stops nothing.
  It does not see a link that a program outside makes while the tent runs, and does not say where the other name is.
  When a mount shows a single file at a second path that the tent opens,
  that path can count as the file's other name, and then no warning comes.
  A name in or below a folder of another user's, such as `/usr/share`, that a pack opens and the policy does not,
  is not looked for, and counts as outside.
  Set `UV_LINK_MODE=copy` outside, and make each `.venv` from before that anew.
  One made in a tent has files of its own, unless the policy chooses [links](packs.md#links-in-place-of-copies-for-uv).
- **A `.git`, `_tenter` or `.tenter` in [a cache of a pack](packs.md#caches), such as `~/.cargo/registry` or `~/.npm/_cacache`, is open to the agent.**
  It can change one that lies there, and tenter does not name one that it makes.
  Nobody should work in such a folder,
  and an agent that can write in it can already leave false packages and build files there.
  Never run git or start a camp in one.
- **A commit can hold something the git doorman would have left out**, such as a new repository,
  when the agent changes files while git works. You see it in the commit before you push,
  but not when the agent [pushes itself](#pushes).
  A new link that leads out is not among this, since the doorman judges links by what git has stored.
  It can also hold a file with a closed name that was made while the tent ran,
  and what an agent staged itself in a repository that it made in an earlier tent.
- **What it commits can run on a build server** once it is pushed, such as a file in `.github/workflows`.
- **The protected names are the common ones, not all.** A `*.code-workspace` file can also start something in an editor.

### Commits

- **Tenter checks nothing of what [a git doorman of your own](git.md#a-doorman-of-your-own) does.**
  With an entry named `git` under `outside`, the commands that change a locked `.git` go to that program,
  and so does whatever the agent gives `tenter outside git`.
  The program runs with all your rights.
  It can commit a closed file or a link that leads out, start a hook or a program that an agent has named in a repository,
  and change files that are locked in another tent.
- **The git door takes no command in a checkout whose git folder lies apart**, as after `git init --separate-git-dir`.
  [git.md](git.md#worktrees) says why. Someone outside must commit there.
  A doorman of your own gets the commands there all the same.
- **A link that the git door let through can lead out in another place.**
  The doorman judges it by where the checkout lies and by what the asking tent opens.
  In a checkout elsewhere, or for a policy that opens less, the same link can lead out.
  So can one that goes through another link, once that one is changed on the disk.
- **A new file in an open folder inside a closed one can be missed** by `git add`.
  Git finds it only when the command names that file and no other.
- **The git doorman can remove a lock that is not its own**, after it has killed a git, when git itself crashes,
  or when the camp daemon was killed.
  It is a lock that another git made while the command ran and still holds:
  one of your own git in the same worktree, or one in the folder that the worktrees share.
- **An agent can move a branch that is not its own** when its tent has `reset`, and `switch` or `checkout` too.
  It checks the branch out and resets it, also one that you have made, when no worktree has it checked out.
  The old commit is still in the repository, and `git reflog` finds it.
- **An agent can delete work that is in no commit** with `git reset --hard`, `git clean -f`, `git restore`
  and the `-f` of `git switch` and `git checkout`, when its tent has them. Nothing brings that work back.
- **A command that changes files, such as `git restore` or `git switch`,
  can remove a lock in a tent that starts while the command runs**,
  when that tent locks or closes a file that the older one can write in, as after a change of the policy.
  The same holds for a live tent whose record or list the camp daemon cannot read, such as one of another version.
- **Such a command can stop halfway** when the agent changes files while git works,
  when the command is stopped, and when git itself fails, as on a full disk.
- **You must remove a lock yourself** when the machine stops during a commit,
  or when `/run/user` is emptied, as after a logout without `enable-linger`.
  The same holds after `tenter down` when a killed git [could not be ended](git.md#a-command-that-is-stopped),
  for the locks of every command that was cut off.
  It also holds when you delete the folder of a camp whose record cannot be read, as tenter advises,
  and its camp daemon was killed during a git command.
- **A `bwrap` can be left behind when the camp daemon or `tenter run` is killed with `KILL`** while it makes a room or a tent.
  The daemon leaves one in the same way when it ends with any other signal than `TERM`, `INT` and `HUP`, such as `QUIT`.
  The same holds when the git doorman must kill the program that makes a room,
  since it has not ended two seconds after it was asked to.
  The doorman then looks for what is left of the room, and writes a line in the file of faults only when it finds something,
  with the process ids, or when it cannot tell.
  A left `bwrap` waits for ever, does nothing, and holds up no later command. Only `KILL` ends it.
  In a tent with [the line `memory`](packs.md#a-limit-on-memory), its group stays for as long as that `bwrap` does.
  `ps -ewwo pid,ppid,args` tells it from the `bwrap` of live tents and of other programs:
  its arguments hold `first-program-in-the-tent`, as only those of tenter do,
  and its parent runs neither `tenter` nor `bwrap`, as that of each live tent does.
- **A killed program that makes a git room can hold its worktree up**, when it cannot end, as on a network disk that is gone.
  The next git command of the worktree waits until it does.
- **Your own commit can be taken for the agent's**, when you make it with the same message while the agent's commit fails.
  The agent is then told that its commit was made.
- **An agent can choose the name on its commits** in a repository that it made in an earlier tent,
  since the settings of the repository go before yours.
- **An `includeIf` line with `hasconfig` in your settings does not count**, so a commit can get another address than outside.
- **An ignore file or an attributes file that the repository names itself does not count** when the tent does not open it.
  The answer of `git add` and `git commit` names such an attributes file, but no answer names the ignore file.
- **`git status` in a tent can still warn that it cannot open `.tenter`**:
  with `--ignored`, in a repository that names an ignore file of its own,
  in one whose `.gitignore` or `.git/info/exclude` takes the folder back in, as the line `!*/` does,
  where the tent opens a settings file of yours, such as `~/.gitconfig`, that names an ignore file,
  and in a tent without [the ignore file](git.md#new-repositories) that hides the folder.
  The list of files is right all the same, except where the tent does not open the file that your settings file names:
  the list then also has the files that you ignore.
- **Your other git settings do not count behind the git door**, only your name, your address and your ignore file.
  A commit can therefore differ from one that you make outside when you have set one of these for yourself:
  `core.autocrlf`, `core.attributesFile` or a `~/.config/git/attributes`, `core.fileMode`, `i18n.commitEncoding`
  or `merge.conflictStyle`.
  Set what the project needs with `git config` in the repository, or in its `.gitattributes`, where it counts for the door too.
  `commit.cleanup` never counts, also not from the repository.
- **A skipped hook that the tent cannot read is not named**, since the answer would tell the agent that it is there.
- **A fault in git could let an agent take over the git that answers the doorman**, through a file that it has prepared.
  That git can write nothing, start nothing and reach no network, and it is gone when the command is over.
  On a Linux without [Landlock](plan.md#landlock-for-sockets),
  that it can start nothing rests on `kernel.yama.ptrace_scope` being 1 or more,
  which keeps it from a process beside it that can start programs.
  It can still do three things:
  - read what the asking tent can read itself, also in the other repositories in the checkout,
    and your own ignore file;
  - end the program that starts it, or answer wrongly, but only for the agent's own command;
  - use a socket that a program outside makes in an opened folder while the doorman asks its questions.
    The doorman looks for sockets to cover once, before the first question.
    A Linux with version 9 or later of [Landlock](plan.md#landlock-for-sockets) refuses this one too.

### Pushes

These hold when the policy lists [`push`](git.md#pushing):

- **What the agent pushes is out before you have seen it**, and a push cannot be taken back.
  It can hold whatever the agent can read.
- **Others can read it in a public repository**, also once the branch is deleted there.
- **A build server can run what the agent wrote**, such as a file in `.github/workflows`, with the rights and secrets that it has.
  Have the other end ask for a yes before it runs a branch, where it can.
- **Your own commits on the same branch go along**, and so do all those that the branch builds on and the other end lacks.
- **Your login can do more than the door lets through.** The lock is the door alone, so protect the main branch at the other end too.
- **The other end is asked which its main branch is.** One that lies, or that was changed a moment ago, gets the push.
- **A push over `ssh` uses your `~/.ssh/config`**, with what it starts.
  A connection that it keeps open for later lives on when the tent has ended.
- **What gives the login can start what an agent wrote** when your own settings name it by a full path in a folder
  that an agent can write in, or in the other cases that hold for [what renews a login](#what-runs-outside-later).
- **A file of your settings that only a tent which has ended could write in counts**, as such a folder of your `PATH` does.
  A push is refused only for a file that an agent of a live tent could have written.

These pushes do not work, and someone outside must do them:

- **To a path on this machine**, a `file://` address, or through a helper for another kind of address.
- **With a login that is set in the repository itself**, such as its own `credential.helper` or `core.sshCommand`.
  Set it in your own settings, for one folder with `includeIf "gitdir:…"`. An `includeIf` with `hasconfig` does not count.
- **With a login that needs a question or a window**, such as a passphrase that no `ssh-agent` holds, or a host that `ssh` does not know yet.
- **Of more than 256 MiB at once**, or from a shallow clone.
  When the branch forks from a commit at which no known branch of the other end stands,
  the files of that commit count too.
- **Of files in Git LFS.** The commits are sent, but not the files behind them, since the hook that sends those is skipped.

A push sets no tracked branch, also with `-u`, and does not move `origin/<branch>` in the repository.
`git status` therefore goes on comparing with what someone last fetched outside.

The answer never shows what the other end said, such as why it refused a branch or the address of a new pull request.

### Other

- **Programs outside see the empty folders** that [hold the missing names](paths.md#protected-folders-that-are-missing)
  while a tent runs. A plain `mkdir .vscode` says that the folder exists.
  A plain `mv real .vscode` puts the folder inside the held one, as `.vscode/real`, and reports no error.
  `mv -T real .vscode` takes its place, and lifts the lock in the live tents.
- **Such empty folders can be left behind** in these cases:
  - `tenter run` is killed, or a signal cuts its start off.
  - The end of a tent cannot read what the tent was started with.
  - You step back to `v1.7.0` or an older version while a tent lives.
    A tent [ends with the `tenter` that is installed then](rust.md#how-tenter-run-makes-a-tent),
    and those versions do not know such folders.

  The end of the next tent that can write there removes them, after a step back the next one of the new version.
- **A start can be refused because of such folders:**
  - One is missing in a checkout of yours that the policy opens for writing and that you have no right to write in.
    An agent can bring this about for later tents by taking the right away.
    `chmod u+w` on the checkout, or opening it only for reading, helps.
  - The list is already close to the most arguments that `bwrap` takes, or the most open files that a tent can have.
    `--write` gives fewer places.
- **An agent outside the tents can change the policy**, and do all else you can.
- **An agent in a tent can talk an agent outside into a change**, by the reason in its `tenter ask`
  or by text in a file, such as a `_tenter` it made in a new folder.
  Tell an agent outside what it may say yes to. What it changes stands in git, and `tenter run` prints it.
- **The answers of `tenter ask` tell a little about what lies outside the tent.**
  An agent can learn whether a path there can be looked up, which one that goes through a file cannot,
  and whether it goes through a link to a place that cannot be asked for, but never what a file holds.
- **An agent in another tent can make tenter leave something on the real disk**
  by swapping a folder for a link while a tent is made.
  It can be an empty file or folder, or a link the tent was to hold, in any place you can write.
  Nothing already there is changed.
- **A socket that goes away while a tent is made can leave an empty file in its place**, in a folder under `write`.
  A program that wants to make its socket there again may have to remove the file first.
- **An agent can make its own run look refused.**
  A program can end with 125 and write `tenter: error: ` itself.
  Whoever started the run cannot tell that from a real refusal.
  It can do so only for its own run.
- **`tenter run` reads its input as soon as the program runs**, as `ssh` does.
  In a loop that reads a file, it takes the rest of the file.
  Piped to a program that also reads the terminal, such as `less`, it shares the keys with it.
  `</dev/null` on `tenter run` avoids both.
- **Without `enable-linger`, a tent that outlives your last login is known to no command.**
  Linux then removes the folder where the camp is marked, and the camp daemon ends.
  Such a tent ends only with its own `tenter run`.
- **The camp daemon and the door process end when systemd stops the scope or service that `tenter up` was run in**,
  and [are under its limits](camp.md#the-camp-daemon), such as on memory.
- **Tenter limits neither processor time nor the number of processes.**
  An agent can keep every processor busy, or start as many processes as your user may have.
- **[A limit on memory](packs.md#a-limit-on-memory) counts only what runs in the tent.**
  The git doorman, the proxy and the commands under `outside` work outside it, and what they use is not counted.
  An agent that may use the socket of your systemd or session bus, by a line under `sockets`,
  can start programs outside the tent, and so outside the limit.
- **Two commands can renew one login at the same time**, and one can then lose what the other fetched.
  It happens when the small process that runs the first is killed:
  the command goes on, without a time limit and without a lock.
  It can also happen after a logout without `enable-linger`, since the lock is gone with the folder it lies in.
- **You cannot open a web page that a program in a tent serves**, such as with `dotnet run`,
  since the tent's network leads nowhere.
- **The agent cannot reach a server on your machine**, such as a database for tests.
  One that has a socket file can be reached,
  through [a pack that lists its folder under `sockets`](packs.md#a-program-outside-the-tent).
  A command under `outside` can use the others for the agent.
- **Agents in different tents can overwrite each other's files**, in folders both can write in.
  They can also talk there, through files and pipes, and lend each other what their tents have, such as an open address.
  Through a socket they can do so only where Linux cannot refuse a socket made after the start.
  This holds also when `--write` or another account gives them different rights.
- **`dotnet restore` outside the tents can collide with one inside** that fetches the same new package.
  Set `NUGET_SCRATCH` outside too, as [the pack](packs.md#examples) does, and they wait for each other.
- **A pack can have empty files made outside**, by [`lock-files`](packs.md#lock-files).
  They lie only beside a folder that the pack lists under `cache`, and they stay when the tent ends.
  A program that reads a file of that name then finds an empty one, so read the line in a pack from somebody else.
  A file that is there is never emptied, but the line opens it for writing, so the agent can change it.
- **Cargos that fetch at once can break each other's fetch**
  when [cargo's lock files](packs.md#examples) are removed while a tent runs,
  or when your own changed copy of the pack has no `lock-files` line and the files were missing at the start.
  Running the fetch again helps.
- **An agent can make every cargo outside wait**, by holding cargo's lock for as long as its tent lives.
- **Some files under `read` can be changed by a second name, a hard link, in a folder under `write`.**
  Tenter [refuses the start](camp.md#the-check-before-the-start) for most such files, but not for these:
  - One that [a tool or git seems to share](camp.md#files-that-tools-share). Tenter warns of it.
    A file that you linked by hand can look the same, such as one in two folders named `docs`,
    one with a third name elsewhere, or one linked into a cache.
  - One whose second name a program outside makes while the tent runs. The agent cannot make such a name itself.
  - One whose second name lies in or below a folder of another user's, such as `/usr/share`,
    that a pack opens and the policy does not. Tenter does not look there, to keep the start short.
  - One that a mount of that single file shows in a folder under `read`. Tenter does not look for such a mount.
- **`read` stops changes to files, not talk through a pipe.**
  The agent can use a named pipe that lies in any folder the tent opens, and so reach the program at its other end.
- **An older Linux leaves some sockets outside open** in the folders under `write` and `read`.
  Tenter always covers those it finds at the start.
  The rest are refused only by a Linux with version 9 or later of [Landlock](plan.md#landlock-for-sockets).
  Without it, the agent can use:
  - a socket that is made after the start, also by a program that starts again;
  - one that Linux lists by a wrong name, since its folder was renamed or the program gave a relative path;
  - one that Linux lists by a path you cannot follow, such as through a folder of another user,
    when it can also be reached by a path that you can;
  - one whose program has a network of its own, such as in a container or another tent, since Linux does not list it.
- **A line inside a folder under `sockets` does not close the sockets below it.**
  Only `exclude` does.
  Under a `write` line there, and in a folder that is opened again inside an excluded one,
  the sockets that lie there at the start are covered, but one that is made there later is open.
  `exclude` too holds for what lies there at the start:
  when a program outside removes an excluded socket file or folder and makes it anew, the new one is open.
  When a socket lies in a folder of its own below the `sockets` folder, exclude that folder and not the socket file,
  since the folder usually stays.
- **A change outside can remove a lock.**
  When a program outside replaces or deletes a locked file, the new one is not locked until the next tent.
  With `_tenter`, the agent could then change the policy for the next tent,
  which prints the changed lines when it starts.
  When `.tenter` has lost its lock too, the agent can hide even that.
  It still cannot say yes for you, since [that takes a checksum in `~/.tenter`](network.md#settling-a-login),
  except for a camp whose `_tenter` lies directly in your home folder, since its `.tenter` is `~/.tenter` and holds the checksum too.
  Stop the tents before you switch branches or run `git clean`.
- **Claude cannot save a permission you give it in a tent**, since `.claude` is locked.
  Write it in `.claude/settings.local.json` outside the tent.
- **Text from the tent can put something on your clipboard** in some terminals. Look before you paste into another one.
  What tenter itself prints and logs holds only ordinary characters.
- **The network log can lack names, and some requests are not even counted.**
  This happens for a tent that floods [the log](network.md#the-log),
  and for every tent of the camp for the rest of the day once the file of that day is full.
  When the proxy or the camp daemon is killed, the counts of the last minute are lost,
  and so are those since the file was full or could not be written.
  When the machine stops while a line is written, that line can be cut off, and what it tells is lost.
  A full disk can also leave a line cut off, and its requests are then only counted.
  A request whose headers take more than 64 KiB, are cut off or have the wrong form is refused without a line or a count.
  An agent outside the tents can change or remove the log.
- **A tent can see counts for the whole machine** in `/proc/stat`, such as how many processes have started.
  It can also read how the machine was started, in `/proc/cmdline`, and where it swaps, in `/proc/swaps`.
  These can hold a path from outside, such as that of a disk.
  It sees no name, number, command line or file of a process outside.
- **A crash in a tent is noted outside it** where Linux hands core dumps to a program, such as `systemd-coredump` on Ubuntu.
  The kernel starts that program outside the tent, and an agent can bring this about as often as it likes.
  Programs in a tent have [a limit of 0 on core dumps](camp.md#what-every-tent-has), so `systemd-coredump` stores no memory.
  It still writes the command line, the folder and the environment variables of the crashed program in the journal.
  These can hold a secret that the program was given, or whatever the agent likes.
  Where Linux starts another program than `systemd-coredump`, that one may not heed the limit,
  and can then store the memory too.
  `cat /proc/sys/kernel/core_pattern` shows what your machine starts, after a `|`.
- **`git diff` fails where a closed file is in git.** The agent cannot read it.
- **Chrome works only with its own sandbox turned off.**
- **A fault in the kernel can open a tent.** Only a virtual machine protects against that.

# Git

Part of [the design](README.md).

The agent uses `git` as usual.
It can look at the history and the changes.
When [the policy lists the commands for it](#the-commands-of-the-door), it can also commit in the repositories it can write in,
remove, move and restore files with git, make and check out branches, make tags,
take over, take back and drop commits, and [push the branch that is checked out](#pushing).
It cannot change the project's `.git` in any other way. No policy can open it for writing.
The policy must list the pack `git`.

## What happens to a command

In the tent, `git` is a small program of tenter's, the git shim, in place of the real one:

| The agent runs | What happens |
| --- | --- |
| A command [that its tent has](#the-commands-of-the-door), such as `git add`, where `.git` is locked | The shim sends it out to the git doorman |
| The same where the agent can write in `.git`, such as in a repository it has just made | The shim becomes the real git, in the tent |
| What only asks, such as `git status`, `git diff` and `git log` | The shim becomes the real git, in the tent |
| Everything else, such as `git stash`, an alias, or a command that its tent does not have | The shim starts the real git, in the tent, and waits for it |

A command that must change a locked `.git`, such as `git stash`, fails in the tent.
This lock is what protects the repository.
The shim is the file of [`tenter`](rust.md#the-git-shim) itself,
mounted over the file that the name `git` leads to, such as `/usr/bin/git`.
The real git lies at `/run/tenter/git`, and an agent that starts it there gains nothing, since the lock is the same.

When a command that the shim waited for fails and `.git` is locked,
the shim adds one line that says so, names the commands that this tent has, and says what to do instead.
It passes on the exit code of git, and `Ctrl-C` and `Ctrl-Z` reach both.

- When the policy can let the command in, the line also names the pack `git` and gives the line `git`,
  which together do so and keep what the tent has already. For `add` or `commit`, that line has both.
- `git config` that ends with 1 gets no line, since that is its answer when a setting is not there.
- An alias, such as one for `commit`, does not reach the doorman. The line then says to write the command out.
- `git branch` and `git tag` that only list something, such as `git branch --merged`, run in the tent too.
- With `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `--git-dir` or `--work-tree`, the shim always becomes the real git.
- The doorman gets none of the agent's variables.
  With a variable that changes what a path means, such as `GIT_LITERAL_PATHSPECS`, the shim refuses the command.
  It says in one line that a `GIT_AUTHOR_NAME` or another variable for the name or time of a commit or tag is not used,
  and what the commit or tag has instead.
- When nothing answers at the doorman, the shim says to try again in a few seconds,
  and that someone outside must run `tenter up` when that does not help.
- With [a doorman of your own](#a-doorman-of-your-own), the shim sends the command there and not to the doorman.

The [text for the agent](camp.md#what-every-tent-has) names the commands that its tent has, those that the policy can add,
and what the agent can do itself where one is missing:

- Without `restore`, `git checkout -- <file>` undoes a change, and without `checkout` too, `git show HEAD:<file> > <file>`.
- Without `rm` or `mv`, the plain `rm` or `mv`, and then `git add -A`, does the work of `git rm` or `git mv`.

Without `switch`, `checkout` or `branch`, you make the branch before the agent starts.

## The commands of the door

The line `git` of the policy lists the commands that go through the git door where `.git` is locked:

```yaml
packs: [git]
git:   [add, commit, restore, switch, cherry-pick]
```

| Word | What it lets in |
| --- | --- |
| `add` | `git add`, and `git stage`, which is the same command |
| `commit` | `git commit` |
| `rm` | `git rm` |
| `mv` | `git mv` |
| `restore` | `git restore`, and the forms of `git reset` and `git checkout` that do the same: `git reset [-q] [<commit>] [--] <paths>` and `git checkout [-q] [<commit>] -- <paths>` |
| `reset` | `git reset`, with paths and with a commit. **`git reset --hard` deletes changes that are in no commit** |
| `checkout` | `git checkout`, with paths and with a branch or commit |
| `switch` | `git switch` |
| `branch` | `git branch`, to make a branch |
| `tag` | `git tag`, to make a tag |
| `revert` | `git revert`, of one commit |
| `cherry-pick` | `git cherry-pick`, of one commit |
| `clean` | `git clean`. **It deletes files that are in no commit** |
| `merge` | `git merge --ff-only`, which moves the branch forward and makes no commit |
| `push` | `git push` of the branch that is checked out, but for [a main branch](#pushing). **What is pushed is out before you have seen it** |
| `push-main` | No command of its own. Beside `push`, it opens the main branch too |

- **A tent has the commands that the line lists, and no others.**
  Without the line, or with `git: []`, git can only read where `.git` is locked.
  [`tenter add git`](packs.md#adding-a-pack) writes the pack and the line `git: [add, commit]`.
- `tenter up` says so when the policy lists the pack `git` and has no line `git`. `git: []` silences it.
- With `-f`, `git switch` and `git checkout` delete changes that are in no commit too,
  and so do `git restore` and `git checkout` with paths.
- **An agent with both `switch` and `reset` can move any branch that no worktree has checked out**, and so can one
  with `checkout` in place of `switch`: it checks the branch out, and resets it. This is accepted.
  Where another worktree has the branch, git refuses to check it out, and the doorman takes no option that gets past that.
- The line counts only with the pack `git`, and is refused without it. A pack cannot have the line.
  When [`--without git`](camp.md#fewer-packs-for-one-run) leaves the pack out of a tent that holds `git` all the same,
  such as by the pack `claude`, the line still says what the door takes.
- `tenter up` refuses a command that the door does not know, and names those that it takes.
- `config`, `remote`, `submodule`, `worktree`, `bisect`, `filter-branch`, `gc` and others like them are refused,
  whatever the policy says, since such a command can change what runs outside the tent.
- What only asks, such as `git status`, needs no line.
- `tenter show` names the commands, and says so when there are none. A changed line holds from the next tent.

## The git door

![The agent runs git commit in the tent, and the git shim sends it out to the git doorman. The doorman runs git in the room for questions and then in the room for the command, which writes the commit in the real .git. The agent itself can only read .git](figures/commit.svg)

The git door is the whole way out of the tent for [these commands](#the-commands-of-the-door), and has three parts:

- **The git shim** stands where `git` is in the tent, and sends the commands out.
- **The git doorman** is the part outside, in [the camp daemon](camp.md#the-camp-daemon).
  It judges each command and carries it out.
  It is the doorman for git that tenter ships, and gets its calls through
  [the same code](rust.md#the-door-process) as the commands under `outside`.
- **A git room** is a small tent that the doorman runs git in.
  The [`tenter`](rust.md#the-git-rooms) that the daemon was started from makes it.

**The doorman makes two rooms for each command but [a push](#pushing)**, and both are gone when the command is over:

- **In the room for questions**, git answers all that the doorman asks about the repository, one question after the other.
  Nothing can be written there, not even in `/tmp`.
- **In the room for the command**, one git does the command itself.
  It can write in the repository's git folder, or for [some commands](#commands-that-change-files) in the project's files.
  For [a few](#commands-on-branches-and-commits) it can write in both, and then has the git folder at a path that no agent knows.

Making a room takes far longer than a question, so the questions share one.

**When `bwrap` cannot make a room, the doorman makes it once more**, and only once.
A system update can replace a file, such as `/etc/ld.so.cache`, at the moment when it is mounted.
Git was never started then, [which the doorman knows for sure](rust.md#the-git-rooms), so no command runs twice.
When the second try fails too, the answer says to run the command again, or what the machine lacks.

**It also makes the room anew when a place of it has gone away meanwhile**, without that place.
Someone outside can remove a worktree that the room has a place in, while the room is made.
Each such try has fewer places than the one before, so the tries come to an end.

**A room that was made can still be killed before git does the command**, as when memory runs out.
The answer then says that the command was not carried out, and to run it again.

A room is not one of the camp's tents, and no agent runs in it.
It has the files of the tent that asks, with the same files closed, and only for reading where nothing else is said,
but without the listed programs and the links that lead to them.
Git can start none of them, and each would take time to mount.
A program stays when it lies in a folder that the tent opens or in the repository's checkout,
or when the policy opens it by its path. Git itself stays too.
There is no network.

**A room does not have the other checkouts that the tent opens**, only the one that the command works in and its git folders.
Each of the others would take time to mount, and could be removed meanwhile.
Where a folder around one of them is open, a closed folder lies over it.
One closed folder lies over a whole folder that holds nothing but two or more such checkouts,
and the command's own checkout is then opened inside it when it lies there too.
A folder that holds anything else keeps one closed folder for each checkout.
So does one without the command's own checkout when the repository records a worktree by a relative path,
since git could then not name that worktree in its answers.
And when the command names a full path that does not lie in its own checkout,
each folder keeps one closed folder for each checkout, so that git says the same about that path.
When the repository borrows objects, through `objects/info/alternates`,
the room keeps the lender's folder of objects and nothing else of the lender.
So it does for a repository that lends to the lender. Each stays only where the asking tent can read it.
Two things keep the other checkouts in the room:

- The settings of the repository include a file, or name an ignore file, an attributes file or an order file for diffs.
  The doorman does not work out which file that is, so the room then keeps every checkout.
- Git itself lies in the checkout. Then only that one is kept.

A checkout inside the command's own checkout or its git folders stays too,
and the room for the command covers each inner repository, as described further down.
A checkout without a place of its own in the tent's list stays visible through an open folder around it,
since it takes no mount.

Git can start programs that a repository's settings name,
and an agent may have written those settings in an earlier tent.
Such a program would be shut in, but could still write where git can.
The filter on system calls that every git in a room runs under therefore refuses to start a new process.
Git can then start no program, whatever the agent changes in the project while git works.
This filter is the lock. [The trial](../research/trial-git-door.md) tried it, and no program got past it.

In the room for questions, tenter's own first program starts each git, and puts that filter on it before git runs.
Git cannot attach to that program, read its memory or see its open files.
Where Linux has [Landlock](plan.md#landlock-for-sockets), it can do so to no other process in the room either,
and so cannot have one start a program for it.
It can end the first program, and the doorman then refuses the command,
since a question without an answer never counts as an answer.

The doorman also takes away what would make git try, so that an ordinary commit does not fail:

- It turns off the settings that start a program, such as `core.fsmonitor`, `tag.gpgSign`, `merge.autoStash`
  and the filters that files are sent through, and git's own clean-up, which is left to the git commands you run yourself.
- It turns off `submodule.recurse`, so that no command reaches into a submodule,
  and `branch.autoSetupMerge`, so that a new branch writes nothing in `.git/config`.
- It sets `commit.cleanup` to `whitespace`, also where the repository sets another,
  since it sends git [empty lines before the message](#links-that-lead-out).
- It turns off your own attributes file. One that the repository names in `core.attributesFile` counts,
  but for the filters in it.
  When the tent does not open that file, the answer of `git add` and `git commit` says that it is not used.
  [limits.md](limits.md#commits) names more of your settings that do not count.
- The git that does the command sees no repository but the one it works in.
  Each submodule, a repository inside the repository, is covered with an empty folder, and so is every new repository.
  When a folder with a `.git` also holds files of the project, only the `.git` is covered,
  since the files would otherwise count as deleted.
  A commit therefore does not notice changes inside a submodule.
  The room for questions has no such covers, since git itself tells there which repositories to cover.
- Git hooks are skipped. The answer names those that git would have run, by the repository's own `core.hooksPath`,
  and says nothing of hooks when there are none, or when the tent cannot read them.
  Git 2.54 also runs hooks that the settings name, and the doorman turns each of them off by its name.
- A file that needs a filter, as with Git LFS, is left out, or [stops the command](#commands-that-change-files).
  The doorman asks git which files do before it takes any.
  Only a filter that some settings describe counts: the repository's, yours or those of the machine.
  Git itself takes a file as it is when none do, and so does the door.
  When the doorman cannot read your settings or the machine's, each filter that a file names counts.
  So does each when they hold an `includeIf` line with `hasconfig`, whose file the doorman does not read.

To turn the filters off for the command,
the doorman lays a copy of the repository's `info/attributes` over the file in its room.
The copy needs a file to lie on,
so the doorman makes an empty `info/attributes`, and the folder `info`, in a git folder that lacks them.
The room for questions has the real file, which git needs to tell which files a filter is for.
There the doorman turns off by its name each filter that the settings describe.

The rest of its rules:

- **It knows [which tent asks](camp.md#what-every-tent-has).**
  That tent must be able to write in the top folder of the repository or worktree,
  since a commit takes all that is staged there.
- **It judges by the list the tent was started with**, also which commands the tent has.
  A policy that has changed since counts from the next tent.
  When the repository or a closed place is no longer as that list says, the doorman refuses, and says to start a new tent.
- **It works only where `.git` is locked** for the tent that asks.
- **It follows a `.git` that points to another place only for [a real worktree](#worktrees)** or submodule.
- **It never adds a closed file or a new repository.** It leaves it out, adds the rest, and names it.
  A file that `files` puts in the checkout counts as closed there.
- **It stores and makes no new link that leads out** of what the tent opens, as [below](#links-that-lead-out).
- **It refuses an option it does not know**, and [a list](#options-the-door-takes) holds those it knows.
- **It refuses a commit, and every [command on branches and commits](#commands-on-branches-and-commits)
  but `git branch` and `git tag`, when a merge has set changes aside**, since git would start a program to bring them back.
  Someone must conclude such a merge outside the tent.
- **It starts no editor and asks no questions.**
  A commit or a `git tag -a` without a message is refused, and the answer says to use `-m`.
  With `-F <file>`, the shim reads the file in the tent and sends the text.
- **A commit or tag gets your own name and address**, and your own ignore file counts.
  The doorman reads both outside the tent.
  A name, an address or an ignore file that the repository itself sets goes before yours.
- **It never signs a commit or a tag** with your key.
- **It takes at most 16 commands of one tent at once**, those that wait included, and refuses one more.
- **It takes one command at a time in each worktree**, and the next one waits. Different worktrees do not wait for each other.
  A push changes nothing in the repository, so it waits only for another push from the same repository,
  and no other command waits for it.
  Your own git and other camps do not wait with them: when one of those holds a lock, the agent gets git's own message.
- **It stops a command after 60 seconds**, a push after ten minutes, and [leaves no lock behind](#a-command-that-is-stopped).
- **It looks at whether a commit was made**, and not only at how git ended.
  Git can make the commit and then fail, as in a repository that lacks an object.
  The answer then has the exit code 0, git's errors and a line that says the commit was made.
- **Its answer says which line of the policy refused**, when one did.

Without `push` in the policy, you push from an ordinary terminal, after looking at what was committed.

### A command that is stopped

Git makes lock files while it works, such as `index.lock`, and a lock that is left makes every later commit fail.
The doorman stops a command when its 60 seconds are over, when nobody waits for the answer any longer,
and when the tent or the camp daemon ends. The time that a command waits for its turn does not count.

A [push](#pushing) has ten minutes instead.
Its git outside is asked to end, is killed when it has not after one second, and leaves no lock in the repository.
Any other command is stopped like this:

1. It asks git to end, with the signal `TERM`. Git then removes its own locks.
2. A git that is left after two seconds is killed, with its room.
3. After a kill, or when git itself crashes, the doorman removes the locks that the commands of the door take,
   but only those that were made while the command ran, and none that a link leads to.
   They are the locks of the worktree's own git folder, on the checked-out branch, on a branch or tag that the command makes,
   on `packed-refs` and in `reftable`.

A command [that changes files](#commands-that-change-files) can have changed some of them when it is stopped.
The index is then as it was before.
A stopped `switch`, `checkout` of a branch or commit, `reset --hard`, `merge`, `cherry-pick` or `revert`
can have changed some of the files, and the index, before `HEAD` or the branch has moved.

A command can also be stopped while one of its rooms is being made.
The program that makes the room then ends all that it has started of it, and is killed when it has not ended after two seconds.
A [`bwrap` can then be left](limits.md).
The doorman notes what the program has started before it asks it to end or kills it,
and looks afterwards whether any of that is left.
Only then it writes a line in the file of faults, which names the process ids.
When it cannot tell, as when something else killed the program, the line says how to know a left `bwrap` from those of live tents.
When something still holds the room for questions five seconds after the stop, the doorman gives it up,
lets the next command of the worktree go on, and writes such a line too.
The doorman still waits for the program that makes the room,
so a killed one that cannot end, as on a network disk that is gone, holds the worktree up until it does.

When the camp daemon is asked to end, the doorman stops its commands in this way first.
The daemon can be killed too, and the kernel then kills each room that is made.
The doorman therefore keeps a note of each command that may write, in the camp's folder, for as long as the command runs.
The next `tenter up` or `tenter down` kills what is left of a command with a note, and removes its locks and the note.
A room that is still being made when the daemon is killed [can leave a `bwrap`](limits.md).

A process that was killed can still take long to end, as on a network disk that is gone.
When it is not gone after five seconds, the doorman removes no lock of its command, and tenter says so.
A `tenter up` or `tenter down` that meets such a process removes no lock of any noted command,
since two commands can share a folder.
The notes stay for a later `tenter up` to try again, but `tenter down` removes them with the camp's folder.

### What the doorman leaves out

`git add`, and `git commit` with `-a`, `-i`, `-o` or paths, leave out closed files, files that need a filter,
[links that lead out](#links-that-lead-out) and other repositories.
The rest is taken, and the answer names what is left out,
with the line that closes it, the name of the filter or where the link leads.
For a filter, it says that someone outside must run the command.

- What tenter closes by a rule of its own, such as `.tenter`, is named only when the command names it.
- A closed file that git ignores too, such as an `.env` in `.gitignore`, is named only when the command names it or has `-f`.
- When a folder that git ignores holds something that git knows and the doorman leaves out,
  such as a closed file, a submodule or a file that needs a filter,
  `git add -A` stages all the rest, but ends with 1.
  Git then advises to use `-f`, which would also stage the other ignored files.
- The answer names at most 50 files for each reason, and then how many more there are.
- When all that the command names is left out, nothing is added or committed, and the exit code is 1.
  `git commit -i` then still commits what is staged.
- What is staged already is committed as it is, but a new link that leads out stops the commit.
  With paths and without `-i`, git reads the named files again,
  so a staged file that would be left out is not committed, and stays staged.
- In an open folder inside a closed one, git finds a new file only when the command names that file and no other.

### Links that lead out

A link leads out when it leads to a place that the asking tent does not open, by [the rule for paths](paths.md#links-that-lead-out).
Such a link in a commit would be made on the real disk by a later checkout.
The doorman therefore refuses a command that would store or make a new one.
The answer names the link and where it leads, and the files, the index and the branch are as before.
When the command would make the link, the answer also says that someone outside can run the command,
or, when the policy can open the place under `read`, list it there for the next tent.
An agent can therefore leave a branch that has such a link, and needs someone outside to come back to it.

| Command | What is judged |
| --- | --- |
| `git add` | The links in the index that git has written, before that becomes the real one |
| `git commit` | The links in the index that git makes the commit from, before git gets the message |
| `git cherry-pick`, `git revert` | The links in the files that come of it, before git does the command |
| `git mv`, and what writes files, such as `git restore` and `git switch` | Each link that git would make, from its new place |

- **For the first three rows, what git has stored counts**, and not what lies in the checkout.
  An agent that swaps a file for a link while git works gains nothing.
- A link that led out before the command, in the index for `add` and in the last commit for the others, stops nothing.
  One that did not, and leads out when the command has changed another link on its way, stops it.
- Such an old link is not [left out](#what-the-doorman-leaves-out) either when it is made anew with the same target.
  It is compared with the last commit for a `git commit` with paths and without `-i`, and else with the index.
- A link that lies in the checkout already, and that git would write the same again, stops nothing.
- `git mv` judges both what the index has and what lies on the disk before git moves it.
  A swap on the disk while git works is not caught.
- A command that changes only the index from a commit, such as `git restore --staged` or `git reset` without `--hard`,
  is not judged, and the commit that would store the link is.
- A merge that was begun outside and brings such a link must be concluded outside.
- The answer follows only the links that the tent can see, so it tells nothing about those outside.

The git that commits stores its files first, and then reads the message.
The doorman sends it more empty lines than the pipes on the way can hold, which git leaves out of the message.
Once git has taken them, the files are stored, and the doorman looks at the links.
Then it sends the message, or none, and without a message git makes no commit and removes its locks.

### Commands that change files

`rm`, `mv`, `restore` and `clean` change the project's files, and so does `checkout` with paths.
They, and `reset` with paths, get a room for the command where git can write in the files of the checkout,
in exactly those that the asking tent can write in.
The git folder is only for reading there, so a link that an agent has made leads git to no hook and no setting.

Git works on a copy of the index. The doorman holds the lock on the real one meanwhile, `index.lock`, as git itself does,
and puts the copy in its place when git is done.

**The doorman first works out which files the command would change**,
and refuses the whole command when it cannot change one.
The answer names the file, and nothing is changed. It is refused over a file that:

- is closed, locked or open only for reading in the asking tent, or that a line opens by a path of its own;
- is closed or locked in another running tent of the camp, since a new file in its place would not be locked there;
- needs a filter, when git would write its content;
- would get a content that the repository lacks, as [in a partial clone](#partial-clones);
- lies in a submodule or another repository;
- lies behind a link, when the command would remove or move it;
- would be moved by `mv` between two folders that the policy opens for writing apart,
  as when one of them lies in a closed or read-only folder;
- lies outside the repository;
- would become a [link that leads out](#links-that-lead-out).

`add` and `commit` [leave such files out](#what-the-doorman-leaves-out) instead.

`git clean` removes only files that git does not know and does not ignore.
Without paths, it leaves alone a folder that holds nothing else. With the path of such a folder, it removes the files there.
It is then refused when something in the folder that git does not ignore cannot be removed.
It never removes anything in another repository. With `-n` it only names what it would remove.

**An empty folder that holds [a missing protected name](paths.md#protected-folders-that-are-missing) counts as locked.**
In a checkout without a `.vscode`, these are therefore refused, also in the other tents of the camp:

- a command that would put a file in `.vscode` or take a tracked one out of it,
  such as `git switch` to a branch that has files there, or `git restore .` when you have deleted them;
- `git clean -f` with a path that covers the folder, such as `git clean -f -- .`, since git names empty folders too then.
  Without a path it works.

A link to something in such a folder is one that [leads out](#links-that-lead-out).

### Partial clones

A partial clone, as from `git clone --filter=blob:none`, lacks the content of files until git needs it.
Outside, git then fetches it. A git room has no network, so the door fetches nothing.
Git would remove a file before it finds that the new content is missing,
so the doorman asks for each content that a command would write, and refuses the command when one is not there.
The answer names a file, and says that someone outside must run the command, or fetch what is missing.
What git has fetched once is there for the door too.

In a sparse checkout, `git switch`, `git checkout` of a branch or commit and `git reset --hard`
write nothing outside it that is not on the disk, so they need no content there.

A clone made with `--filter=tree:0` lacks the folders of old commits too.
Git then fails while the doorman works out the files,
and the answer adds to git's words that the repository is a partial clone, and who can help.

`git add` and `git commit` need no content but that of the files in the checkout, and work as in any other repository.

### Repositories that borrow objects

A repository from `git clone --shared` or `--reference` lacks the objects that its lender has.
tenter does not open a lender by itself, since it can lie anywhere and hold the history of another project.
Where the tent does not open it, git fails in the tent and behind the door alike.
`tenter run` therefore warns about each lender that the tent does not open, with the `read` line that would open it.
The line names the lender as `alternates` does, so that it also opens the links on the way,
with each `..` taken out where that names the same place.
After a command that failed in such a repository, the doorman names lenders in the same words,
but only by what the tent itself can see:
it names each one that the tent cannot read, whether or not it is there,
and does not look at what that one borrows from.

### Commands on branches and commits

| Command | What git can write in |
| --- | --- |
| `git switch`, `git checkout` of a branch or commit, `git reset --hard`, `git merge`, `git cherry-pick`, `git revert` | The files of the checkout, as [above](#commands-that-change-files), and the git folder |
| `git reset` without `--hard`, `git branch`, `git tag`, and `--quit` | The git folder |

**In the room where git can write in both, the git folder that it writes in lies at a path that is made at random for the command.**
At its own path it is only for reading.
A link that an agent makes in the project while git works therefore leads to no hook and no setting that git can write,
and what is closed in the git folder is closed at both paths.
Git's answer has the folder's own path in the place of the other.

The doorman looks up each name itself, and gives git the full name of a commit or the name of a branch that is there:

- A name is that of a branch when there is one, and else that of a commit. `-` and `@{-1}` are the one checked out before.
- `git switch topic` makes the branch when only one remote has it, as git does, but notes no branch to follow.
- `git switch` goes to a commit only with `--detach`.
- A new name is refused when git has no room for it, or could take it for an option.

**The files come only from the commit that the doorman judged**, also when another git moves the branch meanwhile.
Where git takes the name of a commit, it gets the full one. This holds for `HEAD` too, as in `git restore --staged`.
Before the first commit there is none to give, so `git restore --staged` and `--detach` without a commit are refused there,
and `git checkout -f -b <new>` runs without `-f`.
To go to a branch, git needs its name, and would look up the commit again.
So for `git switch <branch>` and `git checkout <branch>`, the room has a copy of the branches
in the place of `refs/heads`, in which the branch names the judged commit.
When the branch has moved once git is done, `HEAD` is on it all the same, with the files of the judged commit,
and the answer says so.

- In a repository that keeps its branches in tables (`reftable`), the room has a copy of the tables.
  The doorman holds their lock while it copies them, and refuses the command when the branch has moved by then.
- In the main checkout of such a repository, `HEAD` lies in the same tables.
  The doorman therefore holds the lock until git is done, and then puts the changed tables in the place of the old.
  Another git that changes a branch of that repository meanwhile fails, and says that the tables are locked.

**The doorman refuses the whole command, as [above](#commands-that-change-files), when it cannot change one of the files.**
The files that differ between the checked-out commit and the target decide it,
so a closed file that git ignores and only the target holds counts too.
With `-f` or `--hard`, the files with changes that are in no commit count as well.
For `cherry-pick` and `revert`, the doorman first has git work out the files that would come of it.
Without `-n`, it refuses one whose change is already there, since git would start another git to say so.
A submodule may get another commit, but none may come or go.
Git keeps the folder of a submodule as it is, and `git status` then shows it as changed.

**When the change of a `cherry-pick` or `revert` does not fit**, git leaves both sides in the files, and ends with 1.
The answer says how to go on: `git commit -m` once the files are staged,
or `git reset --hard` to give it up, when the tent has `reset`.
`--continue`, `--abort` and `--skip` are refused, since git starts another git for them.
`--quit` forgets the commit, and leaves the files as they are.

A merge has no one parent to compare with, so `-m` is refused, and so is a `cherry-pick` or `revert` of a merge.
The answer says to have it done outside the tent.

**A merge that would need a commit is refused**, since git starts another git for it.
The answer says to have it done outside the tent.
The agent can still go on with a merge that was begun outside.
The refusal of `--continue` says to use `git commit -m` once the files are staged.
That of `--abort` names `git reset --hard` when the tent has `reset`, and says that it drops other changes too.

`git rebase`, `git stash` and `git commit --amend` do not go through the door.

### Pushing

With `push` in the policy, `git push`, `git push origin <branch>` and `git push -u origin <branch>` send
the branch that is checked out to the same name at the address of `origin`. Every other form is refused.

- **It sends no other branch, no tag and no submodule.**
- **It never pushes with force and never deletes.**
  When the branch there has commits that the one here lacks, the push is refused, and someone must fetch them outside.
- **It does not push to a main branch**, unless the policy lists `push-main` too.
  That is the branch which the other end names as its own, and always `main` and `master`.
  When the other end names none, as an empty repository does, every branch is refused without `push-main`.
- **It sends the commit that was judged**, by its full name, also when the branch moves meanwhile. The answer then says so.
- **It writes nothing in the repository.** `-u` is taken, since agents write it, and the answer says that no tracked branch was set:
  the door writes nothing in `.git/config`, which can name programs to start. `git push` does the same without it.
  `origin/<branch>` in the repository moves only when someone fetches outside.
- **The user says yes to the address once.** `tenter up` shows the repository and its address, and asks,
  [as for a login](network.md#settling-a-login). All worktrees of the repository share that yes.
  A push to an address that is new or changed is refused, and the answer says to run `tenter up`.
- **The address is the one in the repository's own `config`**: `remote.origin.pushurl`, or else `remote.origin.url`.
  It must begin with `https://`, `http://` or `ssh://`, or have the form `host:path`.
  A path on this machine is refused, since git would run the hooks that lie there, and an agent may have made them.
  So are an address that starts a program of its own, such as `ext::`, one that holds a password, and two addresses.
- **The agent never sees the login, and no word that the other end said, or git while it talked to it**,
  since those can repeat it.
  The answer says in the doorman's own words what went wrong, and that someone outside sees the rest with `git push`.

**A push runs in two parts**, so that the repository has as little to say as possible:

1. In a room for questions, git tells which branch is checked out and packs the commits that the other end lacks.
   The room has no network, and its git starts no program.
2. Outside, a git of the doorman's sends the pack.
   It works in an empty repository that the doorman makes in the camp's folder and removes afterwards.
   It never opens the agent's repository. That gives only objects, which git checks, the name of the branch,
   and the address, which must be the settled one.

No setting of the repository therefore counts, such as `core.sshCommand`, `credential.helper`, `core.hooksPath`,
`url.<base>.insteadOf` or `http.proxy`. The answer names those that it has, and [the hook](#the-git-door) `pre-push`.
These settings of your own, and of the machine, do count:
`credential.*`, `http.*`, `url.*.insteadOf`, `url.*.pushInsteadOf`, `core.sshCommand`, `core.gitProxy` and `ssh.variant`.
So do your `~/.ssh`, your `ssh-agent` and the variables that `tenter up` was run with, such as `HTTPS_PROXY`.
A push is refused when an agent of a live tent could have written a file of yours or of the machine
that gives one of these settings or includes another file, such as a file in the project that your `~/.gitconfig` includes.
Where a `pushInsteadOf` of yours or of the machine turns the repository's `url` into another address,
the main branch is asked for there too, and no `insteadOf` then counts.
An address that an `insteadOf` of yours or of the machine turns into another is shown in `tenter up`
as the repository has it.

The git outside also follows these rules:

- It never asks for a password: it has no terminal, and every variable and setting that names a program to ask with is taken out.
- The `PATH` leaves out [each folder that a live tent can write in](network.md#renewing-a-login).
  While a live tent does not say where its agent can write, nothing is pushed.
- It ends with its tent, with the camp daemon and after ten minutes, with all that it has started.
  A mark in `pushes` in the camp's folder names it, and the next `tenter up` or `tenter down` ends one that a killed daemon left.

The repository that it works in holds only the new commits and the ones they build on, as a shallow clone does.
So git itself can still tell that the push is no forced one.
At most 256 MiB are sent at once, since the camp's folder lies in memory.
When the branch forks from a commit at which no known branch of the other end stands,
the files of that commit are sent too, and count.

**Two other ways were weighed, and not chosen:**

- **A git room with network.** Git there would read the agent's settings and start programs beside them.
  The room would also need your login, or the sockets and programs that give it, and git could tell the agent of it.
- **The camp's proxy putting in the login**, as it does for Claude. It covers only `https`, and not `ssh`.
  The proxy would also have to know how each host takes a login and where you keep it, which git's own helpers know.
  And an open address with a login takes every push that an agent can write, so the proxy would have to read what is pushed.

### Options the door takes

| Command | Options |
| --- | --- |
| `git add` | `-A` `--all`, `-u` `--update`, `-f` `--force`, `-n` `--dry-run`, `-v` `--verbose`, `-N` `--intent-to-add`, `--chmod=+x`, `--chmod=-x` |
| `git commit` | `-m` `--message`, `-F` `--file`, `-a` `--all`, `-i` `--include`, `-o` `--only`, `-q` `--quiet`, `-s` `--signoff`, `-n` `--no-verify`, `--no-gpg-sign`, `--allow-empty`, `--dry-run` |
| `git rm` | `-r`, `-f` `--force`, `-q` `--quiet`, `-n` `--dry-run`, `--cached` |
| `git mv` | `-f` `--force`, `-k`, `-n` `--dry-run`, `-v` `--verbose` |
| `git restore` | `-S` `--staged`, `-W` `--worktree`, `-s` `--source`, `-q` `--quiet` |
| `git reset` with paths | `-q` `--quiet`, and one commit before the paths |
| `git reset` | `--soft`, `--mixed`, `--hard`, `-q` `--quiet`, and one commit |
| `git checkout` with paths | `-q` `--quiet`, and one commit before the `--` |
| `git checkout` | `-b`, `-f` `--force`, `--detach`, `--no-track`, `-q` `--quiet`, and one branch or commit |
| `git switch` | `-c` `--create`, `-f` `--force`, `--detach`, `--no-track`, `-q` `--quiet`, and one branch or commit |
| `git branch` | `--no-track`, a name and one commit. In the tent, `-l` `--list`, `-a` `--all`, `-r` `--remotes`, `-v` `--verbose`, `--show-current`, `--contains` |
| `git tag` | `-a` `--annotate`, `-m` `--message`, `-F` `--file`, a name and one commit. In the tent, `-l` `--list`, `-n` |
| `git revert` | `--no-edit`, `-n` `--no-commit`, `--quit`, and one commit |
| `git cherry-pick` | `-x`, `-n` `--no-commit`, `--quit`, and one commit |
| `git clean` | `-f` `--force`, `-n` `--dry-run`, `-q` `--quiet` |
| `git merge` | `--ff-only`, which must be there, `-q` `--quiet`, and one branch or commit |
| `git push` | `-u` `--set-upstream`, and `origin` with the branch that is checked out |
| Those that take paths | Paths, `--` |
| `add`, `commit`, `rm` and `restore` | `--pathspec-from-file`, `--pathspec-file-nul` |
| Before the command | `-C <folder>`, `--no-pager`, `-P`, `-c commit.gpgsign=false` |

- Short options can be joined, as in `git rm -rq`.
- A long option must be written out. Git itself also takes a shortened one.
- `-p` is refused, since git would ask questions. The answer says to take whole files.
- With `restore` alone, `reset` and `checkout` need paths, and `checkout` the `--` too.
  The refusal of another form names what is missing.
- The door moves, renames and deletes no branch or tag by its name:
  `-m`, `-d`, `-D` and `-f` of `git branch`, `-d` and `-f` of `git tag`,
  `-B` of `git checkout` and `-C` of `git switch` are refused, and so is `--ignore-other-worktrees`.
- `git clean` takes neither `-d` nor `-x`, and `-f` only once.
- An option that changes the settings of the repository, such as `--track`, is refused.
- Every command but `mv` refuses a path with an `attr:` word, such as `:(attr:-filter)`,
  since git would match it by other attributes when it does the command than when the doorman asks about it.
  The answer says to name the files.
- `--amend` is refused, since it takes away a commit that may be yours or already pushed.
  The agent makes a new commit instead.
- `--author` is refused, since it puts another name on the commit.
- The doorman writes git's command line itself, and passes on no word of the agent's as an option.

## A doorman of your own

A program of yours can take the place of tenter's git doorman,
with an entry named `git` under [`outside`](packs.md#commands-that-run-outside):

```yaml
packs: [git]
git:   [add, commit]
outside:
  git: {doorman: my-git}
```

- **Tenter then checks nothing of what a command does.** None of the rules of [the git door](#the-git-door) holds:
  no git room, no closed file left out, no hook skipped. `tenter up` says so when it asks for your yes.
  [doors.md](doors.md#a-doorman-for-git) says what such a program must look out for.
- The agent writes `git commit` as before.
  The shim sends a command whose name [the line `git`](#the-commands-of-the-door) lets in, where `.git` is locked.
  The agent can also reach the program with any words, as `tenter outside git`:
  see [a doorman for git](doors.md#a-doorman-for-git).
- The program gets the words as the agent wrote them, also those before the command, such as `-C <folder>`,
  and the agent's input. The shim refuses none of them.
  It reads the input at once, also when the program does not,
  so a loop that reads a list needs `git add "$file" < /dev/null`.
- The program gets none of the agent's variables.
  The shim names in one line those that are set and change what a path means, such as `GIT_LITERAL_PATHSPECS`,
  or give the name or time of a commit or tag, such as `GIT_AUTHOR_NAME`.
- `.git` stays locked in the tent, and tenter's git doorman does not listen for it.
- The entry must have the form with `doorman`: a fixed command with the name `git` is refused.
- In `v1.6.0`, an entry named `git` was reached only by `tenter outside git`, and `git commit` still went through the git door.
  A yes from then does not count for a doorman, so `tenter up` asks again. Give the entry another name to keep the git door.
- It holds for each tent that has the entry, so one in a pack is gone with `--without` that pack.
  Tenter's own is then back.

## New repositories

`git init` works in the tent's `/tmp`, and in a new folder in the project, and the agent can commit there.
Tests that make repositories therefore work.
Tenter gives a tent that holds `git` an `/etc/gitconfig` with your name and address, so that these commits have a name.
The file also names an ignore file with the lines of your own,
so that `git status` in the tent leaves out what it does outside.
A last line there hides every `.tenter`, so that git does not [warn that it cannot open that folder](limits.md#commits).
Git still warns about a folder that the policy closes.
The settings hold nothing else, and these rules hold for both files:

- The names and addresses are those of `user.name`, `user.email`, `author.name`, `author.email`,
  `committer.name` and `committer.email` that you have, as they count in the folder the program starts in.
  An `includeIf` line with `gitdir` or `onbranch` is followed, and one with `hasconfig` is not.
  Where `.git` is a link, or a file that tenter does not follow, such as one from `git init --separate-git-dir`,
  these lines count as if the repository were not there.
- Your ignore file is the one that `core.excludesFile` names, as it counts in that folder, or else `~/.config/git/ignore`.
  Its lines lie at `/run/tenter/ignore`, as they were when the tent started.
  Tenter takes no file that is reached through a link which an agent can change, and `tenter run` says so.
- `tenter run` has git read them outside the tent, from `~/.gitconfig` and `~/.config/git/config`,
  or from the file that `GIT_CONFIG_GLOBAL` names. What the repository sets itself is not among them.
  A file of yours that may not be read is left out, and `tenter run` says so.
  The tent's ignore file then has no lines of yours.
- An agent may have made the git folder that git then looks in.
  `tenter run` therefore first checks that the files git reads there are ordinary ones, and ends git after five seconds.
  When either stops it, the tent is started without both files, and `tenter run` says why.

The next tent finds the new `.git` in the project and locks it, and commits there then go through the git door.

Be careful with a repository an agent has made: git can start a script that lies in it, also from `git status`.
Tenter names the new ones [when the tent ends](camp.md#a-tent).

## Worktrees

A worktree holds only a small `.git` file, which points to a folder in the repository it belongs to.
An agent can make such a file too, and point it at a repository the policy does not open.
Tenter therefore follows a `.git` file only when both of these hold, with links looked up first:

- The folder it names lies directly in `worktrees/` of the very repository that is then used,
  which is the one that folder's own file `commondir` names.
  For a submodule, it lies in `modules/` of a repository that is already open,
  or in `modules/` of the folder a real worktree has there.
- That folder points back: in a worktree its file `gitdir` names the `.git` file,
  and in a submodule `core.worktree` in its `config` names the folder the `.git` file lies in.

An agent cannot put a folder there, since that repository is locked or not in its tent.
Every other `.git` file is locked, but not followed.

**The git folder that such a file leads to is locked too when it lies in an opened folder**,
as after `git init --separate-git-dir`, or when a worktree was moved by hand.
This opens nothing, so an agent gains nothing by a false `.git` file.
No tent starts when a link on the way that the file writes lies in a folder open for writing,
since an agent could put a git folder of its own in its place.
When the git folder was open for writing, tenter names it in one line at the start.
The git door takes no command in such a checkout:
nothing shows that the two belong together, and an agent could otherwise commit in a repository of its choice.
When the file writes the way to that git folder without a link,
the refusal says to have the command run outside the tent.

**The same holds for a `.git` that is itself a link**, to a git folder or to a `.git` file:
the git folder it leads to is locked when it lies in an opened folder, and nothing is opened for the link.
A `.git` file that the link leads to is locked too when it lies in an opened folder.
No tent starts when the link, or another one on the way to the git folder, lies in a folder open for writing.
The link can therefore lie only where the agent cannot write, such as in a folder under `read`,
and the git door takes no command there.

An agent can make a whole false repository, with its worktree, in a folder it can write in.
What counts as a repository therefore only locks a folder, and never leaves a name in it open that a line closes.

- When the repository lies outside the opened folders, the pack `git` opens its git folder for reading,
  and tenter names it in one line at the start.
  Other worktrees that lie in that git folder stay closed.
  Tenter does not follow the `.git` file when a line opens the folder in `worktrees/` for writing,
  since an agent could then have made it.
- When it lies in an opened folder, it is locked, also when it is called something else than `.git`.
- When `exclude` closes the worktree's `.git`, a repository in an opened folder is still locked,
  but the pack `git` opens none outside them.
- An agent cannot make a worktree, since that changes the repository's `.git`.
- When you make a worktree while a tent runs, the agent there cannot commit in it. The next tent can.

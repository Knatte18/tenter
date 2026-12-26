# Git

Part of [the design](README.md).

The agent uses `git` as usual.
It can look at the history and the changes, and commit in the repositories it can write in.
It cannot push, and it cannot change the project's `.git` in any other way. No policy can open it for writing.
The policy must list the pack `git`.

## What happens to a command

In the tent, `git` is a small program of tenter's, a stand-in for the real one:

| The agent runs | What happens |
| --- | --- |
| `git add`, `git commit` where `.git` is locked | The stand-in sends it to the git door |
| `git add`, `git commit` where the agent can write in `.git`, such as in a repository it has just made | The stand-in starts the real git, in the tent |
| Everything else, such as `git status`, `git diff` and `git log` | The stand-in starts the real git, in the tent |

A command that must change a locked `.git`, such as `git merge` or `git switch`, fails in the tent.
This lock is what protects the repository.
The stand-in takes the place of `/usr/bin/git` too, but an agent that searches can find the real git and start it.
It gains nothing by that, since the lock is the same.

When the lock stops a command, the stand-in says why, and to ask you to run it outside the tent.
The [text for the agent](camp.md#what-every-tent-has) names what it can do itself:

- `git show HEAD:<file> > <file>` undoes a change.
- `rm` or `mv`, and then `git add -A`, does the work of `git rm` and `git mv`.

You make the branch before the agent starts.

## The git door

The door is a program of tenter's that runs outside the tent and does two things: `add` and `commit`.

**It runs git in a small tent of its own**, made for that one command and gone when it ends.
It is not one of the camp's tents, and no agent runs in it.
It has the files of the tent that asks, only for reading and with the same files closed.
Only the repository's git folder can be written there, and there is no network.

Git can start programs that a repository's settings name,
and an agent may have written those settings in an earlier tent.
Such a program would be shut in, but could still write in the repository's git folder.
The filter on system calls in the small tent therefore refuses to start a new process.
Git can then start no program, whatever the agent changes in the project while git works.
This filter is the lock. [The trial](../research/trial-git-door.md) tried it, and no program got past it.

The door also takes away what would make git try, so that an ordinary commit does not fail:

- It turns off the settings that start a program, such as `core.fsmonitor` and the filters that files are sent through,
  and git's own clean-up, which is left to the git commands you run yourself.
- Git sees no repository but the one it works in.
  Each submodule, a repository inside the repository, is covered with an empty folder, and so is every new repository.
  When a folder with a `.git` also holds files of the project, only the `.git` is covered,
  since the files would otherwise count as deleted.
  A commit therefore does not notice changes inside a submodule.
- Git hooks are skipped, and the answer says so.
- A file that needs a filter, as with Git LFS, is refused. The door asks git which files do before it adds any.

The rest of its rules:

- **It knows [which tent asks](camp.md#what-every-tent-has).**
  That tent must be able to write in the top folder of the repository or worktree,
  since a commit takes all that is staged there.
- **It works only where `.git` is locked** for the tent that asks.
- **It follows a `.git` that points to another place only for [a real worktree](#worktrees)** or submodule.
- **It never adds a closed file or a new repository.** It leaves it out, adds the rest, and names it.
- **It refuses an option it does not know.**
- **It starts no editor and asks no questions.** A commit without a message is refused, and the answer says to use `-m`.
  With `-F <file>`, the stand-in reads the file in the tent and sends the text.
- **A commit gets your own name and address**, and your own ignore file counts. The door reads both outside the tent.
- **It never signs a commit** with your key.
- **It takes one command at a time in each worktree**, and the next one waits. Different worktrees do not wait for each other.
- **It stops a command after 60 seconds**, and removes the `index.lock` that command left,
  since every later commit would otherwise fail.
- **Its answer says which line of the policy refused**, when one did.

You push from an ordinary terminal, after looking at what was committed.

## New repositories

`git init` works in the tent's `/tmp`, and in a new folder in the project, and the agent can commit there.
Tests that make repositories therefore work.
Tenter gives the tent an `/etc/gitconfig` with your name and address and nothing else,
so that these commits have a name.

The next tent finds the new `.git` in the project and locks it, and commits there then go through the door.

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

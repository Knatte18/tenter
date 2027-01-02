# Glossary

Part of [the design](README.md).

| Word | What it is | Read more |
| --- | --- | --- |
| **Agent** | The program that works in the tent, with all it starts, such as `claude` | |
| **Camp** | What the tents of one project share while work goes on | [camp.md](camp.md#the-camp) |
| **Tent** | The closed area one agent runs in | [camp.md](camp.md#a-tent) |
| **Policy** | The file that says what the tents of a project open | [packs.md](packs.md) |
| **Pack** | A file that opens what one tool or purpose needs | [packs.md](packs.md) |
| **Cache** | A folder with what a tool fetched or built, or a lock file beside it, which a pack opens for writing and tenter does not search | [packs.md](packs.md#caches) |
| **Protected name** | A name in tenter's own list, such as `.git` or `.vscode`, that is locked by itself | [paths.md](paths.md#names-tenter-protects) |
| **Camp daemon** | The program that runs outside the tents for as long as the camp, starts the proxy and holds the git doorman | [camp.md](camp.md#the-camp-daemon) |
| **Proxy** | The program `tenter-proxy`, which the camp daemon starts, and which lets network traffic through or stops it | [network.md](network.md) |
| **Door process** | The program that runs the commands listed under `outside`, one for each camp that has such commands | [doors.md](doors.md#the-door-process) |
| **Doorman** | What stands outside the tent and says yes or no to a call. It may be a script or a program, such as one of yours that the policy lists under `outside` | [doors.md](doors.md) |
| **Git door** | The whole way for `git add`, `git commit` and the other commands that the policy lists out of the tent: the git shim, the git doorman and the git rooms | [git.md](git.md#the-git-door) |
| **Git shim** | The part in the tent, which stands where `git` is and sends the commands of the door out | [git.md](git.md#what-happens-to-a-command) |
| **Git doorman** | The part outside, in the camp daemon, which judges a command and carries it out. It is the doorman for git that tenter ships, and [one of your own](git.md#a-doorman-of-your-own) can take its place | [git.md](git.md#the-git-door) |
| **Git room** | A small tent that the git doorman runs git in. Each command has two, gone when it is over | [git.md](git.md#the-git-door) |
| **False login** | What the agent has in place of a real login, such as Claude's | [network.md](network.md#logins-the-agent-never-sees) |
| **Filter** | The list of system calls every tent refuses | [camp.md](camp.md#what-every-tent-has) |
| **Script** | An executable file of your own that `tenter run` starts by name | [packs.md](packs.md#scripts) |
| **Socket** | A file two programs on the same machine talk through. One of a program outside is open only under `sockets` | [packs.md](packs.md#a-program-outside-the-tent) |
| **`_tenter`** | The folder with the policy and the packs | [packs.md](packs.md#where-the-files-lie) |
| **`.tenter`** | The folder with what tenter writes for itself, such as the log | [camp.md](camp.md#where-things-lie) |

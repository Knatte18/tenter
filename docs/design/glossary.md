# Glossary

Part of [the v3 design](OVERVIEW.md).

| Word | What it is | Example |
| --- | --- | --- |
| **Tent** | The closed area agents run in, made from a policy. Many agents can share one | `M` |
| **Run** | One program started in a tent with `tenter run` | `tenter run M -- claude` |
| **Room** | What each run has to itself in the tent: processes, `/tmp`, environment and Claude account. It can have less than the tent, never more | `--write ./fix-cart` |
| **Agent** | The program that works in the tent, with all it starts | `claude` |
| **Policy** | The recipe for a tent: a file that lists files and folders, and packs. It can give several tents | `webshopT.yaml` |
| **Pack** | Something the agent can do in the tent | `dotnet`, `git`, `network` |
| **General pack** | A pack you fill in right in the policy: `commands`, `scripts`, `network` or `env` | `commands: [jq]` |
| **Ready-made pack** | A pack filled in beforehand in a file of its own, for use in many policies | `dotnet.yaml`, `news.yaml` |
| **Door** | A type of pack, where the agent asks for work done outside | `git.yaml`, `lym.yaml` |
| **Command door** | A door to a program tenter knows. Tenter checks the command and runs the program outside | `git.yaml` |
| **Socket door** | A door where tenter only opens the way to a program outside. That program checks what it is asked for | `lym.yaml` |
| **Proxy** | The firewall for network traffic from the tent. Nobody writes a file for it | |
| **`allow`** | A setting on a door or an address: what may pass there. All else is refused | `[status, diff]` |
| **False login** | What the agent has in place of a real login. It is worth nothing outside the tent | |
| **Filter** | The fixed list of system calls every tent refuses. A system call is how a program asks the kernel for something | mounting a disk |
| **Command** | A program that exists in the tent, listed under `commands` | `jq` |
| **Script** | An executable file of your own, in a folder listed under `scripts` | `cart` |
| **`_tenter`** | The folder the policy and the project's own packs lie in. Always hidden in the tent | `_bolt/_tenter/` |

"Tool" is not a word of its own.
A tool is a name in the `commands` pack, or a ready-made pack when it needs more than that.

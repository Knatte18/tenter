# The pack `claude`

Part of [the design](README.md).

Tenter itself knows nothing about Claude. All that is special for Claude lies in this pack,
and uses lines that every pack can use, so another agent gets a pack of its own in the same way.
When Claude changes, you change the pack, and not tenter.

```yaml
# claude.yaml: Claude Code with a false login, and the ordinary programs it uses beyond the pack default.
# The real login stays outside the tent. The proxy puts the real key in each request that goes out.
commands: [claude, git, jq, pgrep, which, file, less, pdftoppm]
env:
  - CLAUDE_CONFIG_DIR
  - CLAUDE_CODE_PROJECT_DIR_NAME=${folder-as-name}
  - CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
write:
  # the conversations of the folder that the tent is started in
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/projects/${folder-as-name}"
exclude:
  # A Claude outside the tent would obey what an agent wrote here.
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/projects/${folder-as-name}/memory/"
  # Claude puts a stand-in for rm here first in PATH, and it does not work in a tent.
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/rm-guard"
read:
  # your own setup of Claude
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/settings.json"
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/CLAUDE.md"
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/skills"
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/plugins"
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/agents"
  - "${env:CLAUDE_CONFIG_DIR:-~/.claude}/commands"
  # what git needs
  - /usr/lib/git-core
  - /usr/share/git-core
  # what file knows the types of files by
  - /usr/lib/file
  - /usr/share/misc
  # the fonts of pdftoppm, and what it needs for Chinese, Japanese and Korean text
  - /etc/fonts
  - /usr/share/fonts
  - /usr/share/fontconfig
  - /usr/share/poppler
network:
  - address: api.anthropic.com
    via:     ANTHROPIC_BASE_URL
    allow:   [POST /v1/messages]
    login:
      file:    "${env:CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json"
      key:     claudeAiOauth.accessToken
      expires: claudeAiOauth.expiresAt
      renew:   claude --safe-mode --no-session-persistence -p ok
files:
  "${env:CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json": false-login.json
  "${env:CLAUDE_CONFIG_DIR:-~}/.claude.json":              start.json
  /etc/claude-code/CLAUDE.md:                              tent-text.md
  /etc/claude-code/managed-settings.json:                  settings.json
```

[network.md](network.md#logins-the-agent-never-sees) explains the lines under `network`,
and [packs.md](packs.md#files-a-pack-puts-in-the-tent) those under `files`.
The last variable turns off updates and reports, which the proxy refuses anyway and which would fill the log.

[The trial of Claude in a tent](../research/trial-claude-in-tent.md) shows that Claude works this way.

The pack lists the ordinary programs that Claude uses beyond those in [`default`](packs.md#the-default-pack),
and the folders they need, so it works without other packs.
`curl` and `gh` are left out: the first is a network tool, and the second needs a login.
Fonts in other places, such as `/usr/local/share/fonts` or your home folder, are not opened.
`pdftoppm` leaves out text that it has no font for, and still ends with 0.

## The login

Claude's login file holds two keys: one that goes with each request and lasts some hours,
and one that Claude uses to fetch a new one.
`renew` starts the ordinary Claude outside the tents with a tiny request,
and Claude then renews its file as it always does.
`--safe-mode` leaves out your hooks and plugins, which would otherwise run each time.
`--no-session-persistence` saves no conversation.
Each renewal would otherwise leave one among those of the tent's folder, where `claude --continue` picks the newest.
Without that flag, the line was tried on 2026-12-26, also with a key that had expired almost four hours before,
as after a night when the machine slept.
With the flag it [has not been tried](plan.md#to-try).
Tenter never touches the second key.

`false-login.json` has the form of the real file, but holds the false key, nothing to renew it with,
and an end date many years ahead, so that the Claude in the tent does not try to renew it.

When the second key has expired too, you must log in again outside the tent, as without tenter.
Logging in from inside cannot work.

`CLAUDE_CONFIG_DIR` says which account folder Claude uses, and can differ from one tent to the next.
A tent gets files only from the folder of its own account,
so an agent cannot read another account's files or spend its usage.

## The account folder

The pack opens only this in it:

- **Read and change: the transcripts of the folder you start the tent in.**
  Transcripts are the files where Claude keeps its conversations. Those of other folders are not in the tent.
  They lie where Claude always puts them, so you find them all in one place outside the tents.
  - Not so for a start folder with a path of more than 200 characters: Claude cuts the name there and adds a checksum,
    as a test in another project says, which was not tried here, and tenter never cuts it.
    Up to 255 characters the pack opens another folder than Claude's own,
    so without `CLAUDE_CONFIG_DIR` the conversation is lost when the tent ends, going by the code and not tried;
    above 255, Linux takes no such name, and a tent with this pack does not start.
  - A script may go to another folder before it starts Claude.
    `CLAUDE_CODE_PROJECT_DIR_NAME` then keeps the transcripts with those of the folder you started in.
    It works only when `CLAUDE_CONFIG_DIR` is set. Without that, such a conversation is gone with the tent.
  - Claude gives `webshop/hub` and `webshop-hub` the same name, so a tent in one can read the transcripts of the other.
- **Only read: your own setup**, which is `settings.json`, `CLAUDE.md`, `skills`, `plugins`, `agents` and `commands`.
  An agent that could change it could leave something that runs the next time you start Claude outside the tent.
  A program that a hook or a plugin starts must be in the tent too, by [the usual rule](packs.md#programs).
- **Not Claude's memory folder.** A Claude outside the tent would obey what an agent wrote there.
  To open it, take the line out of the pack.
- **Not the folder `rm-guard`.** Claude puts a script there first in the `PATH` of the shell commands it runs.
  The script takes the place of `rm`, checks the paths, and starts the next `rm` in `PATH`, which a tent does not have.
  With the line, a tent that is started from such a command [gets the real `rm`](packs.md#programs).
  The script still guards what Claude runs outside the tent.

What else Claude writes there is gone with the tent.

`claude --resume` works outside the tent too, but resume an agent's session in a tent: `tenter run claude --resume`.
The agent can write in its own transcript, and a Claude outside would take that as said by you.

## The files the pack puts in

- `start.json` says that Claude has been started before and that you trust `${repository}`,
  so that Claude does not ask at every start.
  Claude keeps its trust for each repository, so start the tent from inside the one Claude shall work in.
  A script that goes to another repository first makes Claude ask whether you trust that one.
  Your own `.claude.json` can hold keys, and is not in the tent.
  Your personal MCP servers therefore do not come along. Those in the project's `.mcp.json` do.
  - It also approves, for that repository, the files outside it that a `CLAUDE.md` takes in with a line such as `@/etc/tenter`.
    Without that, Claude asks about them in a terminal, and leaves them out with `claude -p`.
    It holds for the lines in the project's own `CLAUDE.md` too, which reach only what the tent opens.
- `tent-text.md` takes in [the text for the agent](camp.md#what-every-tent-has) with the line `@/etc/tenter`,
  so Claude has it from the start and spends no turn on reading it.
  In the tent it is `/etc/claude-code/CLAUDE.md`.
  The original has another name, since a Claude outside the tent also obeys a `CLAUDE.md` in a folder where it opens files.
- `settings.json` allows `Read(//etc/tenter)`.
  `tent-text.md` tells Claude to read the file when the text is left out, as in a repository that `start.json` does not name,
  and `claude -p` is otherwise refused.
  It also turns on `skipWebFetchPreflight`, which the next section explains,
  and `enableAllProjectMcpServers`, so that Claude does not ask about the servers in `.mcp.json` at every start.
  They run in the tent, and reach no more than the agent does.

In the tent, the last two lie where Claude looks for files for the whole machine.
When your machine has such files already, copy what you need from them into those of the pack.

**Claude in a tent cannot save a permission in the project**,
since the project's `.claude` is [locked](paths.md#names-tenter-protects).
In a checkout without a `.claude` it cannot either:
[an empty, locked folder](paths.md#protected-folders-that-are-missing) holds the place.

## Claude's web tools

- A search runs at Anthropic, so the proxy does not see it.
- `WebFetch` fetches the page from your machine, through the proxy, and so only from open addresses.
  Before each page it asks Anthropic whether the site is safe.
  The pack turns that question off, since the proxy already decides which sites are open.

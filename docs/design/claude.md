# The pack `claude`

Part of [the design](README.md).

Tenter itself knows nothing about Claude. All that is special for Claude lies in this pack,
and uses lines that every pack can use, so another agent gets a pack of its own in the same way.
When Claude changes, you change the pack, and not tenter.

```yaml
# claude.yaml, without the lines for your own setup
commands: [claude]
env:
  - CLAUDE_CONFIG_DIR
  - CLAUDE_CODE_PROJECT_DIR_NAME=${folder-as-name}
  - CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
write:    ["${env:CLAUDE_CONFIG_DIR:-~/.claude}/projects/${folder-as-name}"]
exclude:  ["${env:CLAUDE_CONFIG_DIR:-~/.claude}/projects/${folder-as-name}/memory/"]
network:
  - address: api.anthropic.com
    via:     ANTHROPIC_BASE_URL
    allow:   [POST /v1/messages]
    login:
      file:    "${env:CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json"
      key:     claudeAiOauth.accessToken
      expires: claudeAiOauth.expiresAt
      renew:   claude --safe-mode -p ok
files:
  "${env:CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json": false-login.json
  "${env:CLAUDE_CONFIG_DIR:-~}/.claude.json":              start.json
  /etc/claude-code/CLAUDE.md:                              CLAUDE.md
  /etc/claude-code/managed-settings.json:                  settings.json
```

[network.md](network.md#logins-the-agent-never-sees) explains the lines under `network`,
and [packs.md](packs.md#files-a-pack-puts-in-the-tent) those under `files`.
The last variable turns off updates and reports, which the proxy refuses anyway and which would fill the log.

[The trial of Claude in a tent](../research/trial-claude-in-tent.md) shows that Claude works this way.

## The login

Claude's login file holds two keys: one that goes with each request and lasts some hours,
and one that Claude uses to fetch a new one.
`renew` starts the ordinary Claude outside the tents with a tiny request,
and Claude then renews its file as it always does.
`--safe-mode` leaves out your hooks and plugins, which would otherwise run each time.
This works also when the key has expired, as after a night when the machine slept: tried on 2026-12-26,
with a key that had expired almost four hours before.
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
  - A script may go to another folder before it starts Claude.
    `CLAUDE_CODE_PROJECT_DIR_NAME` then keeps the transcripts with those of the folder you started in.
    It works only when `CLAUDE_CONFIG_DIR` is set. Without that, such a conversation is gone with the tent.
  - Claude gives `webshop/hub` and `webshop-hub` the same name, so a tent in one can read the transcripts of the other.
- **Only read: your own setup**, which is `settings.json`, `CLAUDE.md`, `skills`, `plugins`, `agents` and `commands`.
  An agent that could change it could leave something that runs the next time you start Claude outside the tent.
  A program that a hook or a plugin starts must be in the tent too, by [the usual rule](packs.md#programs).
- **Not Claude's memory folder.** A Claude outside the tent would obey what an agent wrote there.
  To open it, take the line out of the pack.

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
- `CLAUDE.md` tells Claude to read [the text for the agent](camp.md#what-every-tent-has).
- `settings.json` allows that with `Read(//etc/tenter)`, since `claude -p` is otherwise refused.
  It also turns on `skipWebFetchPreflight`, which the next section explains,
  and `enableAllProjectMcpServers`, so that Claude does not ask about the servers in `.mcp.json` at every start.
  They run in the tent, and reach no more than the agent does.

The last two lie where Claude looks for files for the whole machine.
When your machine has such files already, copy what you need from them into those of the pack.

## Claude's web tools

- A search runs at Anthropic, so the proxy does not see it.
- `WebFetch` fetches the page from your machine, through the proxy, and so only from open addresses.
  Before each page it asks Anthropic whether the site is safe.
  The pack turns that question off, since the proxy already decides which sites are open.

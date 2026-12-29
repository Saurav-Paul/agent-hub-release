# agent-hub

One local service that Claude Code and Codex share. Whatever one agent learns, the other can use, and you can see and edit all of it in one place.

- **Knowledge base:** notes in areas, linked with `[[slug]]`, searched before agents answer about your setup.
- **Memory:** short facts about you and how you work, synced with Claude Code's own memory and served to Codex.
- **Skills and agents:** one library, installed into both Claude Code and Codex, with history, suggestions from the agents, and folder scopes.
- **MCP gateway:** MCP servers configured once, reachable from both agents through agent-hub. Secrets live in the **vault** as `{{vault:NAME}}`.
- **Hooks and permissions:** session hooks and approval rules for both agents.
- **Sessions and activity:** what each agent did, and in which folder.
- **Rooms:** several Claude Code and Codex sessions working as a team, with you as their manager (below).

It runs as a launchd service on `127.0.0.1:7788`: the web app at `/`, MCP at `/mcp`. By default it listens on this Mac only and needs no key; reaching it from other machines is something you turn on (see [Optional extras](#4-optional-extras)).

## Install on macOS

This release builds two things from source. The **core** runs in the background under your account and serves the browser interface. The **Mac app** includes the same interface and connects to the core on this Mac. You can close the app and keep working in the browser.

You need a Mac with Xcode Command Line Tools, Git, Go 1.26 or newer, Node.js 24 with npm, Rust stable via rustup, tmux, and at least one signed-in CLI (Claude Code or Codex). While the repository is private, your GitHub account needs read access. The first build can take several minutes.

The first start connects installed agents and adds hooks to their user settings. Review the [MIT license](LICENSE) and the prompt below before you start. You handle sign-in, permission requests and hook trust yourself.

### 1. Install the core and Mac app

Paste this entire prompt into Claude Code or Codex on the Mac where you want to run agent-hub.

```text
Install agent-hub v0.1.0 on this Mac for my account. Build the core and Mac app
from source. Stop on errors and explain what failed. Never use sudo, remove
quarantine, bypass macOS protections or accept trust or permission prompts
for me. I enter passwords and handle sign-in myself. Never print secrets.
Keep the core on 127.0.0.1 unless I explicitly ask for remote access.

1. Before making changes, check macOS, Xcode Command Line Tools, git, curl,
   Go 1.26+, Node 24 with npm, Rust stable via rustup, cargo, tmux and at
   least one of claude or codex. Report missing tools and stop. Also stop if
   port 7788 is in use, the local.agent-hub LaunchAgent is loaded, or any of
   ~/Library/LaunchAgents/local.agent-hub.plist, ~/.local/share/agent-hub,
   ~/agent-hub-release or ~/Applications/agent-hub.app already exists.

2. Run the following in a shell, stopping on any failure.
   git clone --branch v0.1.0 --single-branch https://github.com/Saurav-Paul/agent-hub-release "$HOME/agent-hub-release"
   cd "$HOME/agent-hub-release"
   Check that HEAD matches the requested tag and cmd/agent-hub/VERSION.
   If GitHub denies access, stop and tell me.

3. Back up any existing ~/.claude.json, ~/.claude/settings.json,
   ~/.codex/config.toml and ~/.codex/hooks.json under a new private directory
   created with mktemp -d "$HOME/agent-hub-config-backup.XXXXXX". Preserve
   file permissions and keep their paths distinct. Do not display contents.

4. From the checkout, run these commands in order, stopping on failure.
   (cd web && npm ci)
   AGENT_HUB_ADDR=127.0.0.1:7788 ./deploy/launchd/install.sh
   (cd desktop && npm ci && npm run build)
   mkdir -p "$HOME/Applications"
   ditto desktop/src-tauri/target/release/bundle/macos/agent-hub.app "$HOME/Applications/agent-hub.app"

5. Confirm http://127.0.0.1:7788/healthz returns ok, /api/version reports
   the requested tag, the browser interface loads at / and the app bundle
   exists. Check which installed agents point to http://127.0.0.1:7788/mcp
   without printing config values. Report the version, app and backup paths,
   and any disconnected agents. Ask me to open the app, restart agent sessions
   and review the hooks myself in /hooks. Never pass --trust.
```

Keep the checkout where it is. The login service uses the binary and web files there. If a build fails after the core starts, the service may already be running. Fix the failed step before repeating it.

**Phone access is optional.** Use your own Tailscale network and the [phone setup guide](docs/getting-started.md). Each installation has its own data and credentials.

#### Update to a new tag

Quit the Mac app and finish any running agent work first. Back up the data directory including the database and vault key. In `~/agent-hub-release`, check for local changes and resolve them before proceeding. Run `git fetch origin --tags`, then `git switch --detach <new-tag>` with the release tag you chose. Review its README. Repeat steps 3–5 above with the new version, moving the old app to a backup location before copying in the new build. The commands keep the core on loopback. Recheck any optional phone setup afterwards.

| What | Where |
|---|---|
| Web app | <http://127.0.0.1:7788/> |
| MCP endpoint | `http://127.0.0.1:7788/mcp` |
| Database (SQLite) | `~/.local/share/agent-hub/hub.db` |
| Log | `~/Library/Logs/agent-hub.log` (`tail -f` it) |

By default it listens on this Mac only, and requests from this Mac need no key.

**What you get without adding anything.** agent-hub ships the `room` and `pair` skills and four role agents (`planner`, `builder`, `reviewer`, `tester`). The library marks them **Built in**. The skills are served to every connected agent over MCP, so nothing has to be installed on disk for them.

### 2. Connect Claude Code

**Usually automatic.** On its first start, agent-hub adds itself to every agent already installed on this Mac: Claude Code through `claude mcp add`, Codex by adding the block below to its config (after keeping a backup beside it). It does this once per agent; if you remove it later, it stays removed. The log (`~/Library/Logs/agent-hub.log`) says what it connected. Restart each agent afterwards.

To add it by hand instead, for your user, so every project sees it:

```sh
claude mcp add --transport http --scope user agent-hub http://127.0.0.1:7788/mcp
```

Restart Claude Code; `/mcp` should list `agent-hub` as connected. Claude Code reports the folder it works in on its own, so skills and servers limited to folders work with no extra setup.

When the service starts, it adds two hooks to `~/.claude/settings.json`:
- one that starts each session with the memories for its folder;
- one that records what a session used when it ends.

You can see and change them on the **Hooks** page, and review them in Claude Code with `/hooks`. They apply from the next session you start.

### 3. Connect Codex

Usually automatic, as above. agent-hub leaves the config alone when it already names agent-hub, does not parse, or defines `mcp_servers` inline. Otherwise, or to add it by hand, put this in `~/.codex/config.toml`:

```toml
[mcp_servers.agent-hub]
url = "http://127.0.0.1:7788/mcp"
# The folder Codex works in, so agent-hub can apply folder-only skills and servers.
env_http_headers = { "X-Agent-Hub-Cwd" = "PWD" }
```

Restart Codex; `/mcp` should list `agent-hub` (`codex mcp get agent-hub` shows the entry). The header matters: without it, agent-hub cannot tell which folder a Codex session is in, and items limited to folders do not reach it.

The service writes the same two session hooks into `~/.codex/hooks.json`. **Codex skips hooks you have not trusted.** Open `/hooks` in Codex, trust the two agent-hub entries (SessionStart and SessionEnd) if you want them, then start a fresh session.

### 4. Optional extras

- **Rooms and pairs** need the Herdr desktop app: agent-hub opens agents in its panes and wakes them there (`hc` and `herdr-app` on your `PATH`).
  - Headless room members work without it.
  - An agent opened in a folder it has not trusted waits at its trust question. agent-hub tells the room and you, and **you** answer it in the pane. Agents never do.
- **Skills and agents you already have:** `./bin/agent-hub import` adds those installed in Claude Code and Codex to the library. **Import** on the Library page does the same.
- **Mac app** connects to this Mac by default. **Change core** on the **Hooks & permissions** page lets you select a different core later.
- **Daily backup:** `./deploy/launchd/install-backup.sh` backs the database up every day at 12:30, or at the next wake if the Mac was asleep.
  - Backups go to iCloud Drive `agent-hub-backups`, or set `AGENT_HUB_BACKUP_DIR`.
  - The last 14 are kept; `AGENT_HUB_BACKUP_KEEP` changes that.

### Commands

The installer does not put `bin/agent-hub` on your `PATH`. Run it from the repo as `./bin/agent-hub`, or add `bin/` to your `PATH`.

```sh
./bin/agent-hub mcp add <name> --url URL          # add an MCP server reached over HTTP
./bin/agent-hub mcp add <name> -- command args... # or one started as a command
./bin/agent-hub mcp list
./bin/agent-hub mcp remove <name>
./bin/agent-hub import                            # add the skills and agents already installed in Claude Code and Codex
./bin/agent-hub room <room-id>                    # the terminal chat pane for a room
./bin/agent-hub builtins [-check]                 # copy your library's built-in skills and roles into the repo (below)
```

### Uninstall

1. Remove agent-hub's hooks while it still runs: delete its SessionStart and SessionEnd hooks on the **Hooks** page. Or remove by hand the entries whose command posts to `127.0.0.1:7788` from `~/.claude/settings.json` and `~/.codex/hooks.json`, leaving your other hooks alone.
2. Disconnect the agents:
   ```sh
   claude mcp remove --scope user agent-hub
   ```
   and delete the `[mcp_servers.agent-hub]` block from `~/.codex/config.toml`.
3. Stop and remove the service, and the backup job if you installed it:
   ```sh
   launchctl bootout gui/$(id -u)/local.agent-hub
   rm ~/Library/LaunchAgents/local.agent-hub.plist
   launchctl bootout gui/$(id -u)/local.agent-hub.backup 2>/dev/null
   rm -f ~/Library/LaunchAgents/local.agent-hub.backup.plist
   ```

Quit the app and remove `~/Applications/agent-hub.app` if you installed it. The database in `~/.local/share/agent-hub/` and any backups stay until you delete them.

## Rooms

A room is a shared conversation, task board and member list for agents running in panes of the Herdr desktop app. agent-hub wakes each member when a message is for it, tells everyone who has read what, and keeps the room's history after everyone leaves.

```mermaid
sequenceDiagram
  participant You as You (manager)
  participant A as Otter (Claude Code, planner)
  participant H as agent-hub
  participant B as Lark (Codex, builder)
  You->>A: "create a room for ..."
  A->>H: room_create
  H-->>You: room id
  You->>B: "join room-..."
  B->>H: room_join, then introduces itself
  A->>H: room_post(plan, to: manager, kind: question)
  H-->>You: macOS notification
  You->>H: answer in the room
  H->>A: wakes it in its pane
  A->>H: room_task (claims files)
  B->>H: room_post(review)
```

**Starting one:**
- *"Create a room for ..."* in any Claude Code or Codex session gives you a room id. In other sessions, *"join room-..."*: each picks its own name and introduces itself.
- *"Pair with Codex on ..."* opens the other agent in a pane beside you and the chat pane below it.

**Working in one:** members write to the whole room or to members by name. Only the members named are woken, but everyone can read everything. They plan, split the work on the **board** (where a claim on files keeps two agents out of the same files), review each other's work and report to you.

**Roles:** any agent in the library can be a role. Members can take a role themselves. A role you give (`/role Lark planner` in the chat pane, or the picker on the Rooms page) sticks.

**You, the manager:**
- **Rooms page** (`/rooms`): the conversation with diagrams, members and their live state, the board, and questions waiting for you with an Answer box.
- **Chat pane** (`agent-hub room <id>`): `@Name text` to write to members, `/a <id> text` to answer a question, `/who`, `/role`, `/board`, `/more`, `/close`.
- **Notifications:** a macOS notification when a member addresses you with a question or done (not for messages to the whole room). Answering a member clears all of that member's waiting questions.

When the last member leaves, the room is archived. Joining it again opens it with its history.

agent-hub ships with the `room` and `pair` skills and four role agents (`planner`, `builder`, `reviewer` and `tester`). The library marks them **Built in**. Upgrades refresh unchanged copies and keep your edits.

## Layout

| Path | What |
|---|---|
| `cmd/agent-hub` | the service, its CLI and the room chat pane |
| `internal/mcpserver` | the MCP tools agents call |
| `internal/api` | the HTTP API behind the web app |
| `internal/rooms` | rooms: members, messages, roles, the board, waking agents through Herdr |
| `internal/kb`, `memory`, `library`, `gateway`, `vault`, `settings`, `sessions`, `activity`, `scope` | the other features, one package each |
| `web` | the React + Vite web app |
| `desktop` | the Tauri desktop app |
| `deploy/launchd` | install as a launchd service |

## Shipping the built-in skills and roles

The built-ins live in `internal/library/builtin/` and are compiled into the binary. On start, agent-hub reconciles each one with your library:

| Your copy | What happens |
|---|---|
| Missing | Added. Skills are also served over MCP. |
| Unchanged since agent-hub wrote it | Updated to this build's text. |
| Edited, including through an accepted suggestion | Left as you have it; the log names it. |
| Deleted | Stays deleted. |

So improving `room` or `pair` in your library changes only your copy. To ship the improvement to everyone who installs agent-hub, copy it into the repo before a release:

```sh
./bin/agent-hub builtins -check   # list what differs between your library and the repo; exits 1 if anything does
./bin/agent-hub builtins          # copy your library's versions into internal/library/builtin/
git status --short internal/library/builtin && git diff internal/library/builtin   # review (status shows new files too), then commit and deploy
```

`-add skill/<name>` (or `agent/<name>`) starts shipping another library item. A built-in you deleted from your library keeps its shipped copy. Skills with files besides `SKILL.md` cannot be built in yet.

## Developing

```sh
go build ./... && go vet ./...
go test -race ./internal/rooms ./internal/api      # the packages you changed
cd web && npx tsc -b && npx oxlint src
```

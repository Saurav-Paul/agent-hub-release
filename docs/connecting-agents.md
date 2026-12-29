---
title: "Connecting agents"
order: 2
summary: "Connect Claude Code, Codex and Claude Desktop to the local MCP server."
---

Open **Settings → Access & devices** on the host. Find the client, choose **Connect**, check the confirmation and restart that client. The core also tries to connect installed Claude Code and Codex clients on first start. Claude Desktop requires an explicit connection.

Connected clients can request personal data and use tools. Review the client and its model provider before connecting. For a first check, ask it to list the built-in manual with `get_docs()`.

## Claude Code

Start a fresh session and open `/mcp`. If the local entry is missing, use **Connect** or register it manually.

```sh
claude mcp add --transport http --scope user agent-hub http://127.0.0.1:7788/mcp
```

Claude Code can report its working folder through MCP roots. Use a session opened in the intended project when testing folder-specific tools.

## Codex

Check `codex mcp get agent-hub` or open `/mcp`. To configure manually, back up `~/.codex/config.toml` and add this block only if it is missing.

```toml
[mcp_servers.agent-hub]
url = "http://127.0.0.1:7788/mcp"
env_http_headers = { "X-Agent-Hub-Cwd" = "PWD" }
```

The header identifies the working folder for scoped skills and servers. If the config already defines the server or uses an inline server table, review it before editing.

## Session hooks

The core registers **SessionStart** for relevant memories and **SessionEnd** for usage and suggestions. Review the commands in **Hooks & permissions**. In Codex, open `/hooks` and review both entries yourself. Only trust commands you recognize. Start a new session after changing trust. A connected MCP server and a trusted hook are separate checks.

## Claude Desktop

Use **Connect** for Claude Desktop or run `agent-hub mcp add claude-desktop` with the installed binary. The connector backs up an existing config before changing it. The configuration is in `~/Library/Application Support/Claude/claude_desktop_config.json`.

The entry launches the installed executable by its absolute path with arguments `["mcp", "stdio"]`. This bridge talks to the existing local core on port 7788. Keep the core running. Quit Claude Desktop fully and reopen it after changes. If you moved the binary, check the saved command path.

## Read the manual from an agent

- `get_docs()` lists page slugs and summaries.
- `get_docs(query="rotate key")` searches the built-in pages.
- `get_docs(page="settings-and-access")` returns one Markdown page. Follow a link such as `schedules.md` by requesting the slug `schedules`.

HTTP clients can read `GET /api/docs`, `GET /api/docs?q=backup` and `GET /api/docs/getting-started`. The usual [access rules](settings-and-access.md#access-and-devices) apply. Use `search_knowledge` for the user's own setup or earlier fixes.

## Disconnect

Run `claude mcp remove --scope user agent-hub` for Claude Code. For Codex remove only the `[mcp_servers.agent-hub]` block. For Claude Desktop remove the agent-hub entry from `mcpServers`. Keep unrelated entries and restart the affected clients. For a complete removal, follow [Uninstall](getting-started.md#uninstall).

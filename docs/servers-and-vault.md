---
title: "MCP servers and Vault"
order: 8
summary: "Connect an external server, reference a secret and control headless tool access."
---

The gateway lets connected agents discover tools on other Model Context Protocol servers. Register a server once under **MCP servers**. It starts on first use and stops after five idle minutes.

## Add a server

1. Select **Add server**. Use a short name starting with a lowercase letter. Describe when an agent should use it.
2. Choose HTTP for an MCP endpoint or stdio for a program the host starts. Enter the endpoint or command and arguments. Confirm the executable is on the service's search path.
3. Set headers for HTTP or environment variables for stdio. Use [Vault references](#vault-references) for secrets.
4. Choose **Where it works**. Limit a project-specific integration to the folders that need it. Check **Enabled**, save and test the connection. A disabled server is hidden from agents.
5. Review the server's headless access separately. Start a fresh session in an allowed folder if an agent cannot see it.

## Call a tool

An agent calls `list_servers` to find available servers and `describe_server` to inspect tools and argument names. It then uses `call_tool` with the server, tool and arguments. Check the downstream action before approving it. A tool call can change data outside agent-hub.

Look in **Activity** to trace calls and failures. If a server works in your terminal but fails here, compare the service environment, working folder and installed program paths. See [Troubleshooting](troubleshooting.md#missing-server-or-tool).

## Headless approvals

Each server has a **Headless room agents** setting. Set the default for new servers and review existing servers individually.

| Choice | Effect |
| --- | --- |
| Off | Headless members cannot discover or call the server |
| Ask me | A call waits for a decision in the room |
| Allow | Headless members may call the server without a per-call prompt |

With **Ask me**, inspect the tool and arguments. Approval applies to that request. The agent retries the same call after approval. Changes to arguments or server settings can require a fresh decision. File access in a room and permission to use a server are independent.

## Vault references

Choose **Vault → Add secret**. Give the entry a name and enter its value in the Vault. Use a reference such as `{{vault:SERVICE_TOKEN}}` in a server variable or header. The gateway resolves the reference when connecting. Keep the actual value out of notes, commands, chat and documentation.

`list_vault` lets agents check names without receiving values. `save_vault_entry` can create an entry or fill an empty one. Manage replacement and removal in the Vault. If a reference is missing, the affected server cannot start.

The vault encryption key lives beside the database. Protect the matching key when [backing up](settings-and-access.md#backups). The remote access key and the vault key serve different purposes.

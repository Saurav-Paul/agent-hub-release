# Install agent-hub (core)

Open Claude Code or Codex in this folder and tell it: **"Follow installation-guide.md."** It installs agent-hub into a private folder of its own (`~/agent-hub` unless you name another) and leaves it running as a background service. You don't need git, Go or anything else.

This folder holds one program per kind of machine (`agent-hub-darwin-arm64`, `agent-hub-darwin-amd64`, `agent-hub-linux-amd64`, `agent-hub-linux-arm64`), their checksums in `SHA256SUMS`, and this guide. It is only the package: nothing is installed into it, and you can delete it afterwards. Once installed, agent-hub's folder holds your data and secrets, so never share that folder.

---

**For the agent.** Install agent-hub from the files in this folder (PKG) and leave it running, ready for its first use. Do every step yourself without asking me, unless a step says to stop. Never use sudo. agent-hub listens only on `127.0.0.1:7788`.

**Layout.** ROOT is `~/agent-hub` (expanded to an absolute path), or the folder I named. ROOT must not be PKG or inside it, nor in Downloads, a synced folder (iCloud Drive, Dropbox, OneDrive, Google Drive) or any folder shared with others. Everything goes inside ROOT:
- `ROOT/bin/agent-hub`: the program
- `ROOT/data`: the database `hub.db`, plus `llm/` and, once the vault is first used, `vault.key`, which agent-hub creates beside it
- `ROOT/agent-hub.log`: the service log
- `ROOT/config-backup`: copies of the agent configs from before the first start

**Steps**

1. **Check.** Change nothing until these checks pass.
   - Find the OS (macOS = `darwin`, Linux = `linux`) and the CPU architecture (`arm64`/`aarch64` = `arm64`, `x86_64` = `amd64`). If PKG has no `agent-hub-<os>-<arch>` for it, stop and tell me.
   - If ROOT exists and is not empty, stop and tell me what is in it.
   - Make sure `curl` exists, and the hash tool: `shasum` on macOS, `sha256sum` on Linux. If one is missing, stop and tell me.
   - Run `curl -s -m 2 http://127.0.0.1:7788/healthz`. If anything answers, stop and tell me: another agent-hub is already running.
   - Stop and tell me if an agent-hub service is already set up, even a stopped one:
     - macOS: `~/Library/LaunchAgents/local.agent-hub.plist` exists, or `launchctl print gui/$(id -u)/local.agent-hub` succeeds;
     - Linux: `~/.config/systemd/user/agent-hub.service` exists, or `systemctl --user cat agent-hub.service` succeeds.

2. **Check and place the program.**
   - Check the file's sha256 against its line in `PKG/SHA256SUMS` (`shasum -a 256` on macOS, `sha256sum` on Linux). If it does not match, stop and tell me. A match shows the file arrived intact; it does not show who made it.
   - Create `ROOT/bin` and `ROOT/data` with mode 700. Copy the file to `ROOT/bin/agent-hub.new`, `chmod 755` it, and run `ROOT/bin/agent-hub.new version`. It must print a version.
   - If macOS refuses to run it (a message that it cannot be opened or its developer cannot be verified, or the process is killed), stop. Do not remove the quarantine flag or change any security setting. Tell me: the file came from outside the Mac, so I should first make sure it really came from the person who built it. If I trust it, I approve it myself in System Settings, Privacy & Security, Open Anyway, and then ask you to continue.
   - Rename `ROOT/bin/agent-hub.new` to `ROOT/bin/agent-hub` (`mv`).

3. **Back up the agent configs.** On its first start, agent-hub connects Claude Code and Codex to itself by editing their configs. If `ROOT/config-backup` does not exist yet:
   - Create it with mode 700.
   - Copy in whichever of these exist, keeping permissions (`cp -p`): `~/.claude.json`, `~/.claude/settings.json`, `~/.codex/config.toml` and `~/.codex/hooks.json`.
   - Name each copy after its path, with the slashes replaced.

4. **Run it as a service.** The command is:
   `ROOT/bin/agent-hub serve -addr 127.0.0.1:7788 -db ROOT/data/hub.db -web=`
   - Use absolute paths.
   - The working directory is ROOT.
   - PATH must include `~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/usr/bin` and `/bin`, so that the service can find `claude` and `codex`. Expand `~` to the real home path.
   - stdout and stderr both go to `ROOT/agent-hub.log`.
   - **macOS:**
     - Write `~/Library/LaunchAgents/local.agent-hub.plist` with label `local.agent-hub`, RunAtLoad, KeepAlive and the PATH in EnvironmentVariables.
     - Run `launchctl bootstrap gui/$(id -u) <plist>`.
   - **Linux:**
     - Write `~/.config/systemd/user/agent-hub.service` with `Restart=always`, `RestartSec=3` and `WantedBy=default.target`.
     - Run `systemctl --user daemon-reload` and `systemctl --user enable --now agent-hub.service`.
     - If `loginctl show-user $USER -p Linger` says `no`, the service only runs while I am logged in. Tell me the command `sudo loginctl enable-linger $USER`, but do not run it.

5. **Verify.**
   - Wait up to 30 seconds for `curl -s http://127.0.0.1:7788/healthz` to return `ok`, then read `curl -s http://127.0.0.1:7788/api/version`.
   - Read the log. It should show the built-in skills and guide added, and usually a line such as `connected claude to agent-hub` for each agent it connected.
   - The config files are what count. Check that `~/.claude.json` has an `agent-hub` entry under `mcpServers` (if Claude Code is installed) and that `~/.codex/config.toml` has `[mcp_servers.agent-hub]` (if Codex is installed), and that each points at `http://127.0.0.1:7788/mcp`. agent-hub leaves an existing entry of that name alone, whatever it points at: if one points elsewhere, do not change it; report it to me as not connected to this install.
   - If the service fails to start, show me the last 30 lines of the log and stop.

6. **Report to me**, briefly:
   - where everything is, and the version;
   - which agents were connected;
   - where the config backup is;
   - that this package folder (PKG) is no longer needed.

   Then tell me what I still have to do myself:
   - Restart any open Claude Code or Codex session, so that it loads agent-hub.
   - In Codex, open `/hooks` and trust agent-hub's two hooks myself. Never trust them for me, and never pass `--trust`.

   Mention the Docs sidebar in the interface and `get_docs(page="getting-started")` for updates and removal from a connected agent.

**Update** (when I get a newer package): never replace or delete ROOT.
- Check the new file's checksum as in step 2, copy it to `ROOT/bin/agent-hub.new`, `chmod 755` it and run its `version`. If macOS refuses to run it, stop as in step 2.
- `mv -f ROOT/bin/agent-hub.new ROOT/bin/agent-hub`. Renaming is safe while the old one runs; copying over a running program can fail on Linux.
- Restart the service (`launchctl kickstart -k gui/$(id -u)/local.agent-hub` on macOS, `systemctl --user restart agent-hub.service` on Linux), then check that `/healthz` says `ok` and `/api/version` shows the new version.

**Limits**
- Change nothing outside ROOT except the service file and what agent-hub itself writes on its first start. Install nothing into PKG.
- Never print the contents of `vault.key` or any other secret.

---
title: "Getting started"
order: 1
summary: "Install the core on a Mac, open the interface and connect a phone or iPad."
---

The **core** runs on the computer that stores your data. The desktop app and browser are windows into that core. Install the core once. Connect more clients to the same core to share your rooms and notes.

## Install on a Mac

Choose one method. Both use the service name `local.agent-hub` and port `7788`. If a service already exists, [identify your installation](#find-your-installation) before making changes.

### From a release package

1. Open the **core** package folder in Claude Code or Codex. Ask it to follow `installation-guide.md`. That guide checks the platform, checksum and existing services before installing.
2. Choose a private folder outside the package and any synced folder. The default is `~/agent-hub`. Keep its `data` and `config-backup` folders.
3. Check that the service starts at login. The packaged service uses `-web=`. Its API, MCP tools and manual are available immediately. Install the separate desktop interface for a graphical reader.

### From a source checkout

Install Go 1.26 or newer and Node.js 22.12 or newer with npm. From the repository root, run the installer as your usual Mac user.

```sh
./deploy/launchd/install.sh
```

This builds the binary and web interface, installs the user LaunchAgent and starts it. Open [the local web app](http://127.0.0.1:7788/). Leave the checkout in place. The service runs from it.

## Verify the core

Run these checks on the host.

```sh
curl -fsS http://127.0.0.1:7788/healthz
curl -fsS http://127.0.0.1:7788/api/version
```

Expect `ok` and a version response. The interface opens on **Digest** on first use. Change the start page in **Settings → General**. [Connect your agents](connecting-agents.md) and ask one to call `get_docs()`. It should list this manual. Try creating a note in [Knowledge](knowledge-and-memory.md) and finding it by title.

## Desktop app

Open the interface package for your Mac, verify its checksum using its installation guide and move `agent-hub.app` to `~/Applications`. Open the app. It tries the local core first. If prompted for a remote connection, use the address and key from the host.

For a source build, install Rust and run the following from the repository root. The install step replaces the app in `~/Applications`. Quit any running copy first.

```sh
cd desktop
npm install
npm run install-app
```

The app carries its own interface. Update it when a release changes the sidebar or adds new screens.

## Phone or iPad

Ask your agent on the Mac to **set up my phone for Lock Screen alerts**. The agent can check the installation, set up private HTTPS and guide you through [the taps on your phone](settings-and-access.md#iphone-and-ipad-lock-screen). Keep any signed-in phone app until the new one works.

### For the setup agent

1. Run `agent-hub phone status --json` on the Mac. It checks Tailscale, the web interface, the private route and the subscription list. Use `--port PORT` on each command for a custom loopback port.
2. Run `agent-hub phone setup --json` to add the private route if needed. The command checks the per-user Tailscale socket first, then uses the standard app when the socket is absent. It leaves Shields Up and tailnet settings to the owner. Stop for sign-in or the [HTTPS approval](#enable-private-https-for-web-push) if requested. Never use Funnel.
3. Check `https` is true. Show the QR code in **Settings → Access & devices** on the Mac. Keep the key and QR image out of messages. If the owner is away, share just the HTTPS address and suggest using **Copy key** from an existing signed-in device.
4. Resume with `agent-hub phone status --json`. Identify the new device by its ID and creation time. After the owner locks the phone, send one agreed urgent test and check that device’s `last_ok` advanced. Only the owner can confirm the alert appeared.

The following sections cover prerequisites and manual troubleshooting.

### Connect the Mac to Tailscale

A phone browser needs the web interface. The package with `-web=` serves only the core. For browser access, use the source installation above. Leave agent-hub on `127.0.0.1:7788`. The following setup uses a separate Tailscale userspace daemon to reach the Mac over a private tailnet.

1. Install the command-line tools on the Mac with `brew install --formula tailscale`. Check for an existing Tailscale configuration before starting another daemon. The following instructions assume a fresh setup.
2. Create a private directory with `mkdir -p -m 700 ~/.local/share/agent-hub-tailscale`. The per-user daemon uses the socket at `~/.local/share/agent-hub-tailscale/ts.sock`.
3. Create a per-user LaunchAgent in `~/Library/LaunchAgents/local.agent-hub-tailscale.plist`. Use the label `local.agent-hub-tailscale`, enable `RunAtLoad` and `KeepAlive`, and put the following four values in its `ProgramArguments` array. Resolve the executable with `command -v tailscaled`. Expand each `~` to your absolute home directory before saving. Launchd does not expand shell expressions.

```text
tailscaled
--tun=userspace-networking
--statedir=~/.local/share/agent-hub-tailscale
--socket=~/.local/share/agent-hub-tailscale/ts.sock
```

4. Validate the plist, start the daemon and sign in through the browser. Restrict access to trusted devices in your tailnet policy. Incoming connections require Shields Up to be off for this node.

```sh
plutil -lint ~/Library/LaunchAgents/local.agent-hub-tailscale.plist
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.agent-hub-tailscale.plist
tailscale --socket="$HOME/.local/share/agent-hub-tailscale/ts.sock" up --shields-up=false --accept-dns=false --accept-routes=false
```

5. Install Tailscale on the phone or iPad, sign in to the same tailnet and connect. Keep the Mac awake and the core running.

### Enable private HTTPS for Web Push

On the Mac, check existing routes first. These commands use the userspace socket above. If you already use the standard Tailscale daemon, omit the `--socket` option.

```sh
tailscale --socket="$HOME/.local/share/agent-hub-tailscale/ts.sock" serve status
```

If HTTPS port 443 already serves agent-hub, use the full HTTPS address shown and skip to [phone setup](settings-and-access.md#iphone-and-ipad-lock-screen). If another app uses port 443, even on a different path, leave it in place. Resolve the conflict with the owner before continuing.

In the [Tailscale admin console](https://login.tailscale.com/admin/dns), open **DNS**, enable **MagicDNS** if needed, then choose **HTTPS Certificates → Enable HTTPS**. Issuing a certificate puts the Mac’s full DNS name in a [public certificate log](https://tailscale.com/docs/how-to/set-up-https-certificates).

Use [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve) to share the loopback core only within the tailnet. Leave Funnel off. With the default core port, run the following on the Mac.

```sh
tailscale --socket="$HOME/.local/share/agent-hub-tailscale/ts.sock" serve --bg --https=443 http://127.0.0.1:7788
tailscale --socket="$HOME/.local/share/agent-hub-tailscale/ts.sock" serve status
```

Check that the HTTPS address routes to `http://127.0.0.1:7788` and is limited to the tailnet. The phone still needs the core access key. Use the full HTTPS address from Serve for [installation and a Lock Screen test](settings-and-access.md#iphone-and-ipad-lock-screen).

**About the QR code.** The Mac’s **Settings → Access & devices → Show QR code** uses the private HTTPS address when it finds a dedicated Serve route to this core. Check that the address starts with `https://` before scanning for Lock Screen alerts. The HTTP fallback supports access while the app is open. The QR code contains the access key, so keep it private.

### Turn off the HTTPS route

Ask the agent to run `agent-hub phone off --json`. It checks the destination before removing the agent-hub route and refuses conflicting configurations. Existing subscriptions remain on the core.

To remove the route created above, append `off` to the same Serve command. Check the result with `serve status`. This leaves the local core running and preserves other Serve routes.

```sh
tailscale --socket="$HOME/.local/share/agent-hub-tailscale/ts.sock" serve --bg --https=443 --set-path=/ http://127.0.0.1:7788 off
tailscale --socket="$HOME/.local/share/agent-hub-tailscale/ts.sock" serve status
```

To stop alerts for just one device, [remove its subscription](settings-and-access.md#iphone-and-ipad-lock-screen) instead.

## Find your installation

Run `launchctl print gui/$(id -u)/local.agent-hub`. Check the program, working directory and arguments. Look for an explicit `-db` or `-web` override.

| Installation | Typical database | Service log |
| --- | --- | --- |
| Package | `~/agent-hub/data/hub.db` | `~/agent-hub/agent-hub.log` |
| Source | `~/.local/share/agent-hub/hub.db` | `~/Library/Logs/agent-hub.log` |

A custom install can use different paths. Keep the database, vault key and backups private.

## Update

Make a [backup](settings-and-access.md#backups) and record your current service options first.

- **Package**. Follow the new core package's update steps. Verify the matching binary and its version, then replace the executable by renaming the staged file. Preserve the installation folder and its data. Restart with `launchctl kickstart -k gui/$(id -u)/local.agent-hub`.
- **Source**. Review local changes, update the checkout and run the same installer with the same network options. Rebuild the desktop app separately if you use it.
- **Afterwards**. Check health and version again. Reload open pages and restart connected agent sessions to discover new tools.

## Uninstall

1. Decide which data to keep. Back up the database and matching vault key before removing files.
2. Remove only agent-hub's session hooks from **Hooks & permissions**. [Disconnect the clients](connecting-agents.md#disconnect).
3. Stop the service with `launchctl bootout gui/$(id -u)/local.agent-hub`. Remove `~/Library/LaunchAgents/local.agent-hub.plist` after confirming it belongs to this installation. If you installed the optional backup job, stop `local.agent-hub.backup` the same way and remove its plist.
4. If you created the optional Tailscale LaunchAgent solely for this installation, sign out that node, stop its job with `launchctl bootout gui/$(id -u)/local.agent-hub-tailscale` and remove its plist. Keep any shared network setup intact.
5. Quit and remove the desktop app if installed. Remove the program or checkout only after separating any data you want to keep. The package folder can contain the live database.
6. Review [remote devices](settings-and-access.md#access-and-devices) and stored browser credentials. Removing an app or service leaves separately stored data and backups behind.

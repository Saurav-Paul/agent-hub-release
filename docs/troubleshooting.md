---
title: "Troubleshooting"
order: 10
summary: "Diagnose connection failures, missing tools, delayed runs and upload problems."
---

Start with **Settings → About**. Check the core version and paths. Confirm that you are looking at the same host and database as the agent that reported the problem.

## The app cannot connect

Run `curl -fsS http://127.0.0.1:7788/healthz` on the host. If it fails, check `launchctl print gui/$(id -u)/local.agent-hub` and the [service log](getting-started.md#find-your-installation). Look for a port conflict, missing binary or inaccessible database before starting another copy.

If health works but the browser shows no site, check the service's `-web` option. An empty value is expected for a packaged core. Use the desktop interface or a [source installation](getting-started.md#install-on-a-mac) with web assets. If an updated core still shows an old page, reload the browser and reopen the Home Screen app. Update the desktop app separately.

## The phone cannot connect

Ask your agent to run `agent-hub phone status --json` on the Mac. Check that the host is awake, Tailscale is running and the phone is on the same tailnet. If the address is still HTTP, have the agent check [private HTTPS setup](getting-started.md#for-the-setup-agent) and reopen Settings after the route is ready. Check that Shields Up is off for the host and your tailnet policy permits this connection. Leave the core on loopback. Use the address shown on the host. A phone's loopback address points back to the phone. For an expired key, reconnect using **Settings → Access & devices** on the host. Do not send a QR screenshot to another person.

## No Lock Screen notification

Open **Settings → Alerts** from the [HTTPS Home Screen app](settings-and-access.md#iphone-and-ipad-lock-screen). Check **Notifications on this device**.

- **HTTPS or Home Screen required** — Open the full [Serve address](getting-started.md#enable-private-https-for-web-push) in Safari and add it to the Home Screen. An old HTTP icon or a browser tab cannot enable iPhone push.
- **Off** — Tap **Turn on**, allow notifications and wait for **On**. Check **Subscribed devices** for **This device**. A working banner alone does not confirm registration.
- **Blocked** — In the phone’s notification settings, allow notifications for the installed app and enable **Lock Screen**. Return to agent-hub and check again.
- **On** — Lock the phone before sending the test from another device. An active window can show a banner instead. Check Focus, the Mac’s power and network connection, and whether the core was started with `-notify=false`. **Last sent** means the push service accepted the alert. It cannot confirm what appeared on the phone.

**Key missing after switching to HTTPS?** HTTP and HTTPS keep separate sign-ins. A Home Screen app may also miss Safari’s one-time sign-in if the cookie did not transfer, 10 minutes elapsed, the core restarted or the key changed. In a signed-in Safari tab or the old signed-in app, open **Settings → Access & devices → Copy key**, then paste it into the new icon. Reload the old app if **Copy key** is missing. [Universal Clipboard](https://support.apple.com/en-us/102430) requires nearby devices. If the old app is gone and you have no other signed-in device, get the key from the Mac.

## Missing server or tool

1. Start a new agent session. Check the agent-hub connection with `/mcp` or ask it to call `get_docs()`.
2. If the core responds, check the server is enabled and allowed in the current folder. For Codex, check the [working folder header](connecting-agents.md#codex).
3. Test the server and inspect **Activity**. Verify that required executables and [Vault references](servers-and-vault.md#vault-references) exist.
4. For a headless member check **Off**, **Ask me** or **Allow** on the server. Review any waiting approval before trying again.

For Claude Desktop, check the command path and `mcp stdio` arguments. Restart the desktop client after reconnecting. If tools work but a new session has no memories, check [hook trust](connecting-agents.md#session-hooks).

## A room seems stuck

Open **Members** and inspect the latest turn, pending questions and approvals. A member can be waiting on a trust prompt in its pane. Check the message limit, task dependencies and file claims before restarting anything. A read receipt and a completed task are different signals.

For a hosted terminal, check that tmux and the agent executable are available to the service. Reopen the session from **Agents** before starting another one.

## A schedule seems missing

Look under **Schedules → Archived** for a finished one-off. Expand **Runs** and choose **Open room**. Check the date, time zone and host folder for a future run. A paused schedule or deleted template can prevent a repeating job from starting. Check that the schedule is enabled and its template still exists.

For a report, open **Digest → Scheduled results** and select **12h** or **24h**. Check **7d** for an older run. A browser alert requires an open page. Read the history before choosing **Run now** to avoid repeating work.

## An image did not arrive

Use the photo button next to the room or thread reply box on a phone. Clipboard support varies by browser. Try PNG or JPEG under 10 MiB. Wait for the upload to finish and check that the image reference appears in the draft before sending.

## A note will not save

Check the connection and save indicator. Preserve your draft if someone else changed the note. Read the newest version and merge their changes. An agent updating a note must include its current version. See [Knowledge and memory](knowledge-and-memory.md#share-context-with-agents).

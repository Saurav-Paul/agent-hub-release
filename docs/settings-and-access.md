---
title: "Settings and access"
order: 9
summary: "Manage defaults, remote devices, database backups and alerts."
---

Open **Settings** from the sidebar or the phone menu. On narrow screens, choose the section in the selector at the top.

## General

Choose the appearance and start page. Set defaults for Ask and open **Form defaults** to choose the starting folder, team and agent for new rooms and schedules. Inspect the next form before saving. Existing rooms and schedules keep their settings.

### Focus mode

Turn on **Focus mode** at the top of the sidebar or phone menu, or in **Settings → General**. On a keyboard press **⌘⇧F** (Ctrl+Shift+F on Windows or Linux). The choice stays in this browser or desktop app. Turn it off the same way.

Digest, Rooms, Ask, Agents and Schedules stay in view. Expand **More** for the other pages. Search and direct links still work. Digest keeps questions, approvals, scheduled results, alerts and failed runs. Choose **Show all** to see the rest for this visit. A room opens with its purpose folded. Expand it whenever you need the details.

## Notifications

Open the bell in the sidebar or the phone header to see the newest alerts first. The badge counts unread notifications. Tap a notification to mark it read and open its room when linked. **Mark all read** clears the badge on every device connected to this core. The list keeps your history.

Ask an agent to tell you when a task finishes. It can use `notify` for the result. Questions, approvals and scheduled results already notify you. Alerts appear as banners in open web windows and as system notifications on the Mac. Sound and vibration depend on your browser, device and settings.

For Lock Screen alerts, set up Web Push on each device. Without it, missed notifications wait in the bell.

### Urgent and info alerts

Each alert is **urgent** or **info**. Urgent alerts need you now: questions, approvals, failed turns, caps, failed schedules and system alerts. Info alerts carry results: finished work, scheduled results, the morning digest and reminders. The bell marks urgent alerts. An agent's `notify` is info unless it sets `level: "urgent"`.

Choose **Settings → Alerts → Alert levels** to change delivery for every device:

- **On the lock screen**: choose **All alerts** or **Urgent only**. With **Urgent only**, info alerts still show in open windows and on the Mac but are not pushed to phones.
- **Quiet hours**: between the two times, in the Mac's time zone, info alerts wait in the bell with no banner, sound, Mac notification or push. A window can run past midnight, such as 22:00 to 08:00. Urgent alerts always come through. **Send test notification** is urgent, so it always tests delivery.

To watch a VPN, type its name as macOS shows it in Network settings next to **VPN disconnected**, then choose **Save alerts**. The System page then shows the VPN, and you get an alert when it stays disconnected. Leave the name empty to watch none.

### iPhone and iPad Lock Screen

[Web Push](https://webkit.org/blog/13878/web-push-for-web-apps-on-ios-and-ipados/) on iOS and iPadOS 16.4 or later requires an HTTPS Home Screen app. Set it up separately on each device. If the old HTTP app is signed in, **keep its icon until the new app works**. You can copy its saved key even when you’re away from the Mac.

1. Ask an agent on your Mac to [set up phone alerts](getting-started.md#phone-or-ipad). Connect your phone to the same tailnet. Scan the **HTTPS** QR code in **Settings → Access & devices** on the Mac and open it in Safari. If you already have the HTTPS address, open it in Safari and sign in.
2. In Safari, choose **Settings → Access & devices → Set up this phone**. This prepares a single-use sign-in for 10 minutes. On iOS and iPadOS 17.2 or later, [Safari can copy cookies to new Home Screen apps](https://webkit.org/blog/14787/webkit-features-in-safari-17-2/). If the sign-in does not transfer, use **Copy key** below.
3. Tap [Share → Add to Home Screen](https://support.apple.com/guide/iphone/open-as-web-app-iphea86e5236/ios). Give the new icon a distinct name. If shown, enable **Open as Web App**, then tap **Add**.
4. Open the **new icon**. If it asks for a key, return to the signed-in Safari tab, old app or Mac and choose **Settings → Access & devices → Copy key**. Paste it into the new app and connect. Clear the clipboard by copying unrelated text. Keep the key out of messages, notes and screenshots.
5. In the new app, choose **Settings → Alerts**. Under **Notifications on this device**, tap **Turn on**, then **Allow**. Wait for **On** and check for **This device** under **Subscribed devices**.
6. Lock the phone. Ask your agent to send one urgent test when you’re ready, or choose **Settings → Alerts → Send test notification** on another device. Confirm whether you saw it. Tap the alert to open the app. A linked alert opens its room.

Once the test succeeds, you can remove the old HTTP icon. If it fails, see [Lock Screen troubleshooting](troubleshooting.md#no-lock-screen-notification).

Your browser’s push service (Apple, Google or Mozilla) carries the encrypted title, message and room link. Device notification previews may show this text on a locked screen. The Mac must be running to send alerts. Opening a room requires a connection to the core.

To stop delivery, choose **Remove** next to the device under **Subscribed devices**. Rotating the core access key also stops delivery to previously subscribed devices. Reconnect and turn on notifications again.

## Access and devices

The default core listens on the host's loopback address. For phone access, Tailscale Serve relays private HTTPS connections to that listener. Follow [Phone or iPad](getting-started.md#phone-or-ipad) before sharing access.

On the Mac, use **Reveal** to see the key, **Copy key** to paste it into another app or **Show QR code** to sign in on the phone. On a signed-in phone, **Copy key** copies the key saved by that app. **Forget key here** clears the saved key from that browser. Keep the key and QR code private.

**Recently seen devices** shows recent connections. Browsers sharing a network address may appear together. **Forget** removes the record. A device with the key can reconnect. To revoke access, choose **Rotate access key** on the host and confirm. This disconnects all remote clients. Reconnect trusted devices with the replacement key.

The same section connects [Claude Code, Codex and Claude Desktop](connecting-agents.md). Open **Hooks & permissions** in the sidebar for session hooks and command rules. A command rule matches a prefix. Inspect the entire prefix and the client it affects before allowing commands.

### Preview an app on your phone

Ask an agent on the Mac to open a worktree or another app under development on your phone. It uses the built-in **preview** skill: the core shares that app's UI and API on a private link of its own on your tailnet, such as `https://<mac>.<tailnet>.ts.net:8443/`, and posts the link. The link opens only on your own devices on the tailnet, closes after 2 hours unless the agent sets another time, and the agent can stop it sooner. agent-hub's own address does not change.

The core refuses to share while Tailscale has Funnel on, Shields Up is on or a device of another person can see this Mac. Before the first preview, check in the Tailscale admin console that only your devices can reach this Mac: a dev app often signs in with test users and no password. Share only apps with test data.

## Data and storage

Review database usage and free space. **Compact database** saves a copy in the `backups` folder beside the database before reclaiming unused space. Allow enough space for the copy. Under **Old rooms**, review eligible rooms inactive for over 60 days. Protected and linked rooms are excluded. Confirmation backs up the database and deletes selected rooms, including their messages.

## Backups

**Database backups** lists local backup files. The default keeps all of them. **Keep newest** previews a retention policy. Saving a number leaves files in place. Review the exact files marked for removal and confirm only when another usable copy exists.

For a separate snapshot, use the SQLite backup command with the actual database path and a new destination. A live database may have recent changes in its write-ahead log. A plain file copy can miss them. For the default source installation, choose an unused filename in a private folder and run the following.

```sh
cd ~/.local/share/agent-hub
sqlite3 hub.db ".backup 'before-update.db'"
sqlite3 before-update.db "PRAGMA integrity_check"
```

Expect `ok`. Preserve the matching `vault.key` securely if you use the Vault. The optional source script `deploy/launchd/install-backup.sh` schedules a separate daily backup. Review its destination first. The default uses iCloud Drive and includes the vault key. Anyone with both files can access the stored secrets.

## Alerts

Choose alerts for low disk space, battery, thermal conditions and waiting questions or tool approvals. Adjust the disk threshold and save. Check **System** for host status and **Digest** for active alerts. Schedule results appear separately under [Scheduled results](schedules.md#find-results).

## Mac

Set the default duration and charging preference for [Keep running](terminals-and-keep-running.md#keep-running). Start or stop the actual session from the sidebar.

## About

Check the running core version, uptime and paths. Compare these with the installation you intended to use before updating, backing up or investigating a missing database.

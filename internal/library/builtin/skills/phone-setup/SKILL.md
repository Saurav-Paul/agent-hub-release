---
name: phone-setup
description: 'Set up an iPhone or iPad (or another phone) for agent-hub with lock-screen notifications, end to end from the Mac running agent-hub. Use when the user asks to set up, connect, add or fix agent-hub on a phone or tablet, to get agent-hub alerts on the lock screen, or says notifications do not reach the phone. The agent runs the Mac side; the user only does the steps on the phone and the one Tailscale admin switch.'
---
# Phone setup with lock-screen notifications

agent-hub reaches a phone over the user's private Tailscale network. Lock-screen alerts (Web Push) need the phone to open agent-hub from an **https** address as a **Home Screen app**. You do everything on the Mac with `agent-hub phone`; the user does only what iOS and Tailscale reserve for a person.

Run every command on the Mac that runs the agent-hub core, from its repo (`bin/agent-hub`) or wherever `agent-hub` is installed.

## Rules

- **Never show the access key.** Not in chat, a room, a note, a file or a command's output. If the user needs it, put it on the Mac clipboard with `agent-hub key | tail -1 | pbcopy` and say so. The QR code holds the key too: tell the user to keep it private and hide it after scanning.
- **Private only.** Only `agent-hub phone setup` adds the route, and it serves the tailnet only. Never run `tailscale funnel`, never bind the core beyond loopback, never change Tailscale ACLs, DNS or other `serve` routes.
- **The user's steps are theirs.** Do not try to automate the phone, the Tailscale admin console or any permission prompt. Ask, then wait for their reply.
- **No surprise alerts.** Send one test notification, only after the user says the phone is locked and ready.

## 1. Check where things stand

```sh
agent-hub phone status --json
```

It answers with booleans for each step: `tailscale`, `shields_down`, `certificates`, `core`, `route`, `https`, `subscribed`, `push_accepted`. It also gives `url` (the https address), `devices` (id, label, created_at, last_ok), `next` (the step still to do) and, when something failed, `error`. `url` and a device's `last_ok` may be missing. A step that fails still prints the full JSON and exits nonzero: read `error` first, then the booleans. Status is safe to run any time. Start here, and come back to it after each step: it is how you resume a setup that stopped halfway.

## 2. Mac side

- **`tailscale` false:** Tailscale is not running or not logged in on the Mac. Tell the user what `error` says. Logging in opens a browser sign-in only they can complete.
- **`shields_down` false:** Shields Up blocks incoming connections on this Mac's Tailscale, so the phone cannot reach it. Do not change it yourself: tell the user and let them decide.
- **`core` false:** the agent-hub core is not answering on loopback with its web interface. Check the service and its log before anything else.
- **`certificates` false:** HTTPS certificates are off for the tailnet. Only a tailnet admin can switch them on. Ask the user to open the Tailscale admin console, **DNS**, and enable **MagicDNS** and **HTTPS Certificates**. Mention that a certificate puts the Mac's name in a public certificate log. Wait for their "done".
- **`route` or `https` false:** run `agent-hub phone setup --json`. It adds the private 443 route to the core, only if 443 is free or already points at it, then checks that the https page loads and that the API still requires the key. If it refuses because 443 serves something else, show `error` and ask the user. Never remove their route.

Then run status again. When `https` is true, give the user the `url`.

## 3. Phone side (the user)

Tell the user these steps in one message, adapted to what status says:

1. Install the Tailscale app on the phone, sign in to the same tailnet and connect.
2. On the Mac, open agent-hub **Settings → Access & devices → Show QR code** and scan it with the phone's camera. It opens the https address in Safari, signed in. Then hide the QR code. Without the Mac nearby, open the `url` in Safari instead and sign in with **Copy key** from a device that is already connected.
3. In Safari, choose **Settings → Access & devices → Set up this phone**. This prepares a single-use sign-in for the Home Screen app, valid for 10 minutes.
4. Tap **Share → Add to Home Screen**, then open the new icon. If it asks for the key, use **Copy key** in the signed-in Safari tab and paste it. Or offer to put the key on the Mac clipboard, which reaches the phone by Universal Clipboard when the phone is near the Mac.
5. In the new app: **Settings → Alerts → Notifications on this device → Turn on**, then **Allow**.

Wait for the user, then run status. `subscribed` true and a new entry in `devices` mean the phone is signed up. If not, see Troubleshooting.

## 4. Test on the lock screen

1. Ask the user to lock the phone and tell you when it is ready.
2. Note the device's current `last_ok` (it may be missing), then send one test: `notify` with `level: "urgent"` (so quiet hours cannot hold it), a short title such as "Lock-screen test", and the room you are in, if any.
3. Run status. If that device's `last_ok` changed (it has whole-second precision, so a change within the same second as your test counts), it means Apple's (or Google's) push service accepted it. It does not prove the banner showed.
4. Ask the user whether it appeared on the lock screen. Only their yes completes the setup.

## Troubleshooting

- **No device under `devices`:** the Turn on step did not finish. The app must be the Home Screen icon opened from the https `url`, not a Safari tab or an old http icon. If iOS Settings → Notifications → agent-hub is off, the user switches it on.
- **`last_ok` set but nothing on the lock screen:** check Focus modes, iOS notification settings for agent-hub (Lock Screen on), and **Settings → Alerts → Alert levels** (an info alert may be held by quiet hours or by "Urgent only").
- **`last_ok` not updated:** the core could not reach the push service, or the core runs with `-notify=false`. Check the agent-hub log for push errors.
- **The old http icon:** keep it until the new app works; then the user can delete it.
- **After rotating the access key:** each phone must sign in again and tap Turn on again.

To undo the https route: `agent-hub phone off`. It removes only agent-hub's own route.

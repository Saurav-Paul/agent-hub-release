---
name: preview
description: 'Share an app under development (a worktree''s web UI and API running on this Mac) on a private tailnet link, so the user can try it from their phone or another computer. Use when the user asks to open, test or try a worktree, branch or local app on their phone or remotely, to "preview" it, or to stop a preview. Not for agent-hub itself: phone-setup covers that.'
---
# Preview a dev app on a private link

`agent-hub preview` shares one running app on its own HTTPS port of the user's tailnet, such as `https://<mac>.<tailnet>.ts.net:8443/`. The core proxies that link to the app on loopback: paths under `/api/` (or the ones you name) go to the app's API and everything else to its UI. The page and its API share one origin, so the app needs no CORS change. Only the owner of this Mac gets through: Serve names the tailnet user of every request, and the preview refuses any other user and tagged devices. A preview closes by itself after 2 hours unless you set `--minutes`, up to 480.

Run every command on the Mac that runs the agent-hub core, with `agent-hub` (or `bin/agent-hub` in its repo).

## Rules

- **Check access first, every time.** Run `agent-hub preview check`. Share nothing unless it says **Ready**. It refuses when Tailscale is down, HTTPS certificates are off, Shields Up is on, Funnel is on anywhere on this Mac, or a peer belongs to another user or is shared in. A dev app often signs in with test users and no password, so anyone who can reach the link can act as them.
- **The first time on a tailnet, ask the user** to confirm in the Tailscale admin console (**Access controls**) that only their own devices can reach this Mac. `check` sees the peers, not the rules. Never change Tailscale ACLs, DNS, Funnel or another Serve route yourself.
- **Test data only.** Never preview an app connected to production data or real credentials. Never preview the agent-hub core itself; the core refuses its own port.
- **Share only what the user asked for,** and stop it when they are done.

## 1. Start the app for a preview

The UI must call its API by a relative path (`/api/...`), not `http://localhost:<port>`: on the phone, localhost is the phone. Start a separate UI process for the preview rather than changing the one the user already uses:

- Find how the project starts its dev UI (its README, `CLAUDE.md`, `package.json` scripts, a dev tool such as devctl) and the API's port.
- Start the UI on a free port with its API base URL set to empty, for Vite usually `VITE_API_URL='' <the project's vite command> --host 127.0.0.1 --port <free port> --strictPort`. Keep the project's own mode and env files. Bind `127.0.0.1` explicitly: `localhost` may bind only IPv6, which the preview does not reach.
- Start the API too if it is not running, the project's usual way.
- Check both answer on `127.0.0.1` before going on.

Vite reads files outside the project root through `/@fs/` URLs, for instance its own client (`vite/dist/client`) when `node_modules` is a link into another checkout. The preview serves no `/@fs/` URL except under the folders you pass with `--fs-allow`, judged by where links lead. A blank page with 403s for `/@fs/...` in the network log means a folder is missing. Pass the narrowest folder that fixes it, such as the resolved `.../node_modules/vite/dist/client`, not the whole dependency tree, and never the home folder. Secret-looking files (`.env*`, `.git`, keys and certificates) are never served.

The proxy controls only explicit `/@fs/` URLs. If the project's Vite config turns `server.fs.strict` off, keep it on for the preview: write a preview-only config in a temporary folder that imports the project's config, sets `server.fs.strict: true` and adds the resolved folders the app needs to `server.fs.allow`, and start the preview UI with `--config <that file>`. Never change the project's own config for a preview.

## 2. Share it

```sh
agent-hub preview check
agent-hub preview start --name "<branch or app>" --ui <ui port> --api <api port> \
  [--api-path /api/] [--fs-allow <folder>]... [--minutes 120] --json
```

It returns `id`, `url`, `port` and `expires`. Give the user the `url` and the time it closes, in the room or chat they asked from. Leave out `--api` for an app with no separate API. Pass `--api-path` once for each prefix the API serves when that is not just `/api/`.

Before the user tries it, check the preview UI on its loopback port: the page renders (not a blank screen) and one screen that loads data from the API shows it. Then ask the user to open the link and check sign-in and that screen themselves.

## 3. While it runs

- `agent-hub preview list` shows what is shared and until when.
- The user opens the link on any device signed in to the same tailnet. If it does not load, check the device is connected to Tailscale, then that the UI and API still answer on loopback.
- Live reload works through the link. If the app's own sign-in redirects to `localhost`, tell the user: that sign-in flow needs the app's own setting, which is not this skill's to change.

## 4. Stop it

```sh
agent-hub preview stop <id>
```

This removes only that preview's Serve route and closes its connections. Then stop the UI process you started for it. A preview also closes when it expires or when the core stops, and a core that crashed removes its leftover routes when it starts again.

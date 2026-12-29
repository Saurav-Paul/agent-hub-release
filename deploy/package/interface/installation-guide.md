# Install the agent-hub app (interface)

The app is agent-hub's window: notes, memories, skills, rooms and settings. Notes, the vault and everything else live in the core; the app only remembers how to reach it (the core's address and, if you gave one, its access key). Install the core first (the `core` package).

This folder holds `agent-hub-macos-<arch>.zip` (the app, for Macs with that processor), its checksum in `SHA256SUMS`, and this guide. It is macOS only for now.

**Install**

1. Unzip it and move `agent-hub.app` into `~/Applications` (or `/Applications`).
2. The app is not notarized by Apple, so macOS blocks it the first time you open it. Open it only if you are sure it came from the person who built it. Then:
   - try to open it once and close the warning;
   - go to System Settings, Privacy & Security, and click **Open Anyway** next to agent-hub;
   - open it again and confirm.

   After that it opens normally. (On older macOS, right-click it and choose Open instead.)
3. It connects to the core on this Mac (`http://127.0.0.1:7788`) on its own. If the core is somewhere else, the app asks for its address and key after a while; you can switch later under **Hooks & permissions → Change core**.

**Update:** quit the app, replace `agent-hub.app` with the new one, and approve it again as in step 2 if macOS asks.

**Uninstall:** quit the app and delete `agent-hub.app`. The core and its data are not affected. Deleting the app may leave its remembered connection settings, including an access key you gave it, in its data under `~/Library`; to make that key useless, give the core a new one: stop the core, delete `access.key` beside its database, and start it again. Every other app that connects with a key then needs the new one. `agent-hub key` prints it: only you should run that, on the core's machine, passing the same `-db` as the service if it was installed in its own folder. A core reached only from its own Mac, as the core package installs it, needs no key at all.

**For an agent doing this:** check the zip's sha256 against `SHA256SUMS` first (`shasum -a 256`); a match shows it arrived intact, not who made it. Unzip it with `ditto -x -k` and move the app into `~/Applications`, replacing an older copy only after it has quit. Leave step 2 to me: never remove the quarantine flag or change a security setting, since approving an app Apple has not checked is my decision.

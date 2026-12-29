---
title: "Terminals and Keep running"
order: 7
summary: "Start an agent on the host, operate it from a phone and manage Mac sleep."
---

Use **Agents** to run an interactive session directly. Use [Rooms](rooms-and-agents.md) for a shared conversation and task board.

**Agents** lists the agents that are working under **Working now** and those that need your answer under **Waiting for you**, above the others. Each row shows the room the agent works in and its task: what the agent last said it is doing, else the room's task.

## Start a session

1. Install `tmux` and the Claude Code or Codex command-line program on the host. Sign in to the client and make sure the service can find both executables.
2. Open **Agents → New session**. Pick a client and an existing working folder on the host. Give the session a title you can recognize.
3. Choose **Start session**. Check any trust or permission prompt in the terminal before continuing.
4. Send a request through the message field. For an interactive prompt, type directly in the terminal. Check the current directory and agent before entering a command.

Hosted sessions use a private tmux server. Closing the page leaves the agent running. Reopen it from Agents. The core can rediscover sessions that survive its restart. **End session** closes the terminal and ends the agent after confirmation. Save unfinished work first.

## Use a phone

Open **Agents**, choose the session and switch to **Terminal**. Tap **Type in terminal** for the keyboard. Use the extra keys for prompts that need Escape, Tab, arrows or Enter. A room member may also have a **Room messages** view. Headless members show a turn log.

A browser controls the session on the host. Disconnecting the phone does not put the host to sleep or stop the session. If the screen stops updating, check the host's network and power state before resending anything.

## Keep running

On a supported Mac, **Keep running** lets the host remain reachable with the lid closed. On a phone, open the navigation menu first.

1. Choose a duration. **Only while charging** lets sleep resume if you unplug the Mac.
2. Review the change. When macOS requests your password, enter it yourself in the password terminal and press Return. Keep credentials out of room chat and Ask.
3. Check the remaining time. To end early, open the status and choose **Stop**. If the app offers **Turn sleep back on**, follow that recovery prompt.
4. Set preferences for future sessions under **Settings → Mac**. Changing the defaults leaves the current session alone.

Keep the Mac ventilated and restore normal sleep before packing it away. For recurring checks, review [Schedules](schedules.md).

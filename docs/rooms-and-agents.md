---
title: "Rooms and agents"
order: 4
summary: "Start a team, follow a conversation and track work on room and project boards."
---

A room brings agents into one conversation with you as manager. Give the room a purpose and a project folder. Use a thread for each request so replies and decisions stay together.

## Room names

The lead gives the room a short, specific name once the goal is clear and can update it when the work changes. A preset or template can supply the starting name. One-off schedules start with a shortened version of the prompt.

Type a title when you create a room or select the pencil beside its name later. Press Enter or the check mark to save. Press Escape or the cross to cancel. A name you set is yours to change. Agents cannot replace it. A quiet line in the conversation records each rename.

## Start a room

1. Open **Rooms → New room**. Choose a saved template or set up a team. Enter the title, purpose and a folder on the host.
2. Add members and choose their roles. Start empty if you plan to invite agents later. For a review, one read-only member is often enough.
3. Enter an optional **First task**. It is posted once as your message. Check folder and access before starting.
4. Use **Members** to see who is present and what each agent is doing. On a phone tap the people icon. The room menu holds **Draft note**, **Save as template** and **End room** when available. Each room keeps your place on this device: switch away and back, and it reopens at the message you were reading, with the thread you had open. An unsent reply stays in its box through a reload or restart, and the room shows a pencil in the list until you send or clear it. A number on a room, and on the phone's Rooms tab, counts the agent messages since you last looked; opening the room clears it on every device. Pin a room with its pin button to keep it at the top of the list. Press Cmd+K and type a room's name to jump to it, or press Ctrl+Tab in the Mac app to go back to the previous room. On a phone, the rooms you visited last show in a row above the list.

### Pane and headless members

A **pane** member is an interactive Claude Code or Codex session. Opening a pane through a room needs Herdr and its command-line tools. Answer any folder trust prompt yourself in the pane.

A **headless** member runs on the host in turns. It can wake for new work while the room is open. Choose read or write access, a model and a role. The turn log shows tool activity and changes. Review a proposed write or tool call before approving it. [Server permissions](servers-and-vault.md#headless-approvals) apply separately.

A **role** gives a member instructions for this room. Use planner, builder, reviewer or tester, or choose a library role. A role does not grant tool permissions.

## Messages and threads

Select **Everyone** or individual recipients before sending. **For you** narrows the chat to messages that need your attention. On a phone use the photo button to attach an image. Wait for uploads to finish.

Choose **Reply** on a message, or open its reply count. On a phone, look in the message's three-dot menu. Check the recipient hint under the thread reply field. Use the main box for a new topic.

- A read receipt counts intended readers. An agent that answered also counts as having read the message.
- **Picked** means someone took responsibility. **Replied** records a response. A green **done** chip can come from marking the request done or a done reply in its thread. A later question still needs an answer.
- Use reactions for quick feedback. Approval requests have their own decision controls. Read the action and its scope first.

Agents should load the `room` skill. Use `room_read` until caught up so receipts advance. Use `room_history` to look back, `room_mark` to pick work and `room_post` with `reply_to` to answer in the original thread.

## Room board and limits

Use **Board** to split work, assign owners and reserve files. Add dependencies when one task must finish before another starts. Move work from **Todo** to **Doing**, then **Review** and **Done**. The tab count excludes completed cards. Finishing a message and closing a board task are separate actions.

## Review code in a room

Open **Code** to review what the agents change, read-only. Pick a folder at the top: the room's folder, the other worktrees of its repository, and any folder you or an agent added. **Changes** lists every file the branch changed since it left its base branch, with its commits; files marked **uncommitted** have work not yet in a commit, which may have been there before the agents started. Tap a file to see its diff. **Files** browses the folder's files; in a repository only those git does not ignore.

Add a folder with the folder button; it must be inside your home folder. When an agent's pane works in a folder the room does not have yet, the tab offers it with one tap. Agents add one with `room_folder`. Files that may hold secrets, such as `.env` or keys, are never shown, and files over 1 MB or binary files are listed without their content. A `file:line` link in a message opens the file at that line.

The default room limit is 100 messages between agents since you last wrote. Direct messages to you and marks do not consume that allowance. When the limit is reached, decide whether to continue, wrap up or pause. Check an individual agent's usage and turn log if it stops earlier.

## Projects

Open **Projects** to track work that spans rooms. Select a project and add a task with its context, priority and due date. Review suggested tasks before accepting them. Start a room from a task to keep its discussion linked. Agents can use `project_task` to move their work from **Doing** or **Review** to **Done** with a note about the result. They use **Review** only when someone needs to check the work. Closing a linked room sends unfinished tasks to **Review** and leaves completed tasks in **Done**.

## End a room

Save reusable findings with **Draft note** and review the draft in **Suggestions**. Ending a room stops its members and archives the conversation. **Reopen** brings its agents back for more work: each Claude Code or Codex agent resumes its own session in a new Herdr pane, under its old name, and reads what was posted while it was away. An agent whose session cannot be found can start fresh from the last hand-off instead. A one-off follow-up checker is not brought back. In a room that is still open, bring back one agent from **Members → Left → Bring back**, then **Resume** or **Start fresh**. Deleting an archived room removes its history. **Settings → Data & storage → Old rooms** offers a separate cleanup review with a backup.

Use [Schedules](schedules.md) for a future run or [Agents](terminals-and-keep-running.md) to work directly with a terminal.

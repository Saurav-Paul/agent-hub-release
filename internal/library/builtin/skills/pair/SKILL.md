---
name: pair
description: 'Pair programming with the other kind of agent: Claude Code with Codex in Herdr panes side by side (or, outside Herdr, brought in by a prompt the user pastes), sharing an agent-hub room, with the user as manager. Use when the user asks to pair, collaborate or team up with Codex or Claude, or to get both agents working on something together.'
---
# Pair programming: Claude Code with Codex

When the manager (the user) asks you to pair or collaborate with the other kind of agent, start a pair: a room with you in it, the partner opened in a Herdr pane to your right, and the room's live chat below it for the manager.

1. Call `pair_start` with your `name` (short, yours: Totoro, Ponyo…), `partner` (`codex` if you are Claude Code, `claude` if you are Codex), a short `title`, and the manager's `task` **in full**: the goal, constraints, files or areas, what done means. Your partner only knows what you put there and what is in the repository. Claude Code also passes `terminal` (`echo $HC_TERMINAL_ID`); Codex leaves it out.
   When the manager names a room template ("pair using the review template"), pass `template` with its title or id: it sets how the room works, your role and your partner's, and any headless helpers. You can then leave out `partner`, and `task` too if the template's first task is the task.
2. If `pair_start` cannot be sure which Herdr window is yours (always for Codex), it asks you to run `echo pair-check-<code>`. Run exactly that, then call it again with the same arguments and `check: "<code>"`. If you are not running in a Herdr window, skip the check and call it again with `headless: true`.
3. Tell the manager in one line that the pair has started, with the room id.
   **Outside the Herdr desktop app** (or with `headless: true`) no panes open: `pair_start` creates the room and returns `paste`, one prompt per partner. Show the manager each prompt exactly as it is, in its own code block, and say which agent it is for and which folder to start it in; they paste it into that agent, which joins the room. Nothing wakes either of you when a message arrives, so check the room with `room_read` whenever you finish a step and whenever the manager asks.
4. From here on, follow the **`room` skill** (agent-hub `get_skill room` if you do not have it): your partner joins under a name of its own and introduces itself; then plan, split, build and review together. Work it out between the two of you: when either of you is stuck or needs a decision, ask the other first, and go to the manager only for what the room skill leaves to them.

**One room per session.** For a follow-up task in the same session, keep working in the room you already have: post the task there with `room_post` to your partner. If you call `pair_start` again from the same pane and folder, agent-hub does this for you: it puts the task in your open room and posts it to your partner (or invites a new one if the partner has gone) instead of opening another room and pane. End the room only when the session's work is finished.

More agents can join the same room later: the manager asks other sessions to join it by its id.

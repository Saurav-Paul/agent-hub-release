---
title: "Schedules and follow-ups"
order: 5
summary: "Run one task once, repeat a template or request a check in a room."
---

Choose the smallest schedule that matches the work.

| What you need | Where to start | What happens |
| --- | --- | --- |
| A single report at a set time | Schedules → New schedule | One agent starts a new room |
| A later check on a conversation | Ask an agent in that thread for a follow-up | You approve the check and receive a verdict |
| A recurring review | Schedules → Templates | A saved team starts a room on each selected day |

## Schedule one run

1. Open **Schedules → New schedule**. Choose **Once, at a date and time**.
2. Write the task as a self-contained prompt. Include what to check, where to find it and what counts as success. For example, “Read the latest test report. List failing suites and link the report. Leave files unchanged.”
3. Choose one headless agent, model, role and access. Use an existing absolute folder on the host. A one-off needs no template.
4. Set a future date and local time. Review closing options and make sure the schedule is enabled. Choose **Save schedule** and check **Next**.

A one-off disables itself when claimed. **Run now** consumes a one-off immediately. Check its history before trying to run the same work again.

## Repeat a template

In **Templates**, create a template with a purpose, team and first task. You can also save an existing room as a template. A schedule needs a headless team. Pane agents require someone at the screen.

Create a schedule, select every day, weekdays or selected days, and choose a saved template, time and folder. Repeating times follow the host clock. Each run uses the template as it exists when the run starts. Review changes to shared templates carefully. **Run now** on a repeating schedule leaves its timetable intact.

Pausing stops future starts. Resuming skips times already passed. After downtime, the scheduler considers only the most recent missed slot. The core must be running to start work. See [Keep running](terminals-and-keep-running.md#keep-running).

## Make it a one-off

On a repeating schedule open the three-dot menu and choose **Make it a one-off**. Review the copied task, first agent, folder and next run. If the task is blank, the purpose supplies the prompt. If the team is empty, check the default agent.

Choose **Save one-off** to create the new run and pause the repeating schedule together. The original template and history remain. **Back** cancels without changing either schedule. If the original changed during editing, reopen the preview.

## Request a follow-up

For a check needed only once, an agent in a room should propose `room_follow_up` with an absolute time including its offset, the original message ID and a task another agent can verify independently. Review the proposal. Only approval schedules it. A read-only checker returns **Done**, **Not yet** or **Problem** in the thread. If the room has closed, a new room carries the result.

## Find results

Open **Digest → Scheduled results** and choose **Open result**. If **Since last look** misses a report, select **12h**, **24h** or **7d**. A failed start appears under scheduled rooms that did not start. If a run closes without an answer, open its problem card and inspect the turn log.

The core sends Mac notifications by default unless started with `-notify=false`. Allow notifications for agent-hub in macOS when using the desktop app. Without a listening desktop app, the core uses a macOS script notification. An open browser or phone page shows a link to the result. The phone page does not send background push notifications. Expand **Archived** in Schedules for finished one-offs. **Runs** shows past attempts. **Open room** opens the conversation when available. Paused repeating schedules stay in the main list.

## Closing rules

Enable automatic ending to close the room and draft a note when every agent reports done. Review the draft in Suggestions. Set idle hours to close an inactive room, or use zero to disable idle closure. **Keep open** stops automatic closure for that run. Reopening an archived room also keeps it open.

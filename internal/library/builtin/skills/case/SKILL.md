---
name: case
description: 'Case studies: problems solved before, kept in agent-hub so the next time starts from the answer. Use when starting to investigate a bug, error, failed job, odd data or anything "it happened again": look for a past case first. Use again once a problem is resolved after real investigation: save it as a case, or add to the case it repeats.'
---
# Case studies

A case is a problem the user and an agent worked through: what it looked like, what was really wrong, how it was found and what fixed it. It is a note in agent-hub tagged `case`, so it is searched, linked and edited like any note. Its point is the next time: an agent that finds the case starts from the answer instead of repeating the investigation.

## Before investigating: look for a past case

When the user brings a problem, search first, before reading code or logs:
- `search_knowledge` with the words the user used and the exact error text, and again with the system or feature involved. Cases are the hits tagged `case`.
- If one matches, open it with `get_note`, tell the user in one line ("This looks like the case <title> from <date>: it was <cause>"), and check that cause first. Follow its **How it was found** steps; skip the dead ends it lists.
- If the cause turns out different, say so and carry on as a new problem. Do not force a match.

## After resolving: save or update the case

Save a case when the problem took real investigation: several checks, a wrong first guess, or a cause someone could not have guessed. Not for a typo or a one-step fix.

- **It repeats an existing case:** update that note: `get_note`, then `save_note` with its version and the complete body. Pass its title, its tags (keep `case`) and its area unchanged, and keep its `[[links]]`: a save without the `case` tag drops it from the cases. Add one line to **Seen**; correct the cause or fix if this time taught more. If the save reports a conflict, read the note again, merge your line into the new version and retry.
- **It is new:** draft it and show the user before saving (they may want to correct the cause or remove details). Then `save_note` with tag `case` plus tags for the system involved, in the area it belongs to, linking related notes with `[[slug]]`.

Under **Seen**, write one line per occurrence, `- YYYY-MM-DD: <what was different this time>`, even for two on the same day: the app counts these lines.

Write **Symptoms** in the words someone will search with next time: the error message as printed, what the user saw, the names of the screens, jobs or records involved. Never write secrets, passwords or personal data into a case; refer to records by id.

```markdown
## Symptoms
What it looked like, in searchable words. The exact error text.

## Cause
What was actually wrong, and why it produced those symptoms.

## How it was found
The checks that narrowed it down, with the commands or queries. The dead ends, briefly, so nobody repeats them.

## Fix
What resolved it: commands, the change, PR or commit links. Anything still to do.

## Prevent or spot it sooner
A guard, test, alert or habit that would stop it or catch it earlier, if there is one.

## Seen
- 2026-12-17: first case. <one line>
```

Title it by the symptom, not the fix: "Paid tenant still gets payment reminders", not "Fix reminder hold query".

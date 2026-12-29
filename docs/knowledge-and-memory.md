---
title: "Knowledge and memory"
order: 3
summary: "Write linked notes, store a preference and review suggestions from agents."
---

Use **Knowledge** for reference material you want to open again. Use **Memory** for a short fact that should inform a future session. A troubleshooting procedure belongs in a note. A preference for which test suite to run first belongs in memory.

## Write a note

1. Open **Knowledge** and choose **New**. Give the note a descriptive title and a stable slug. A slug such as `release-checklist` identifies the note even when the title changes.
2. Choose an area for the broad subject. Add a few tags for topics that cross areas. Reuse an existing area when it fits.
3. Write in Markdown. Use **Write** to edit and **Read** to check the result. A wider screen also offers **Split**. Check the save indicator before leaving.
4. Type `[[release-checklist]]` to link another note by slug. Follow links and backlinks to see related material. Open **Graph** to explore the connections.

Use the sidebar to filter by area or tag. Search by an unusual word from the note. For a solved problem, include the symptom, cause, fix and a way to verify it. Tag it `case` so it appears with past fixes.

## Add images

Paste or drop an image into the editor. On a phone, use the photo button in Write mode. The core stores the image and inserts a Markdown reference. Wait for the upload to finish. Use PNG, JPEG, GIF or WebP up to 10 MiB per file. HEIC conversion depends on the browser. If it fails, choose a JPEG or PNG.

Removing an image reference edits the note. Other notes may still use the same image. Never paste passwords or access codes into a screenshot.

## Share context with agents

Agents can call `search_knowledge` with keywords, then `get_note` with a returned slug. When editing with `save_note`, pass the current version. If another editor saved first, read the new version and merge the changes. Keep related links in the updated text.

Use `remember` for a preference, correction or short project fact. Choose a folder for project-specific information or make it available everywhere. Use `get_memory` to inspect it and `forget` when it stops applying. Review old or conflicting entries on **Memory**. [Session hooks](connecting-agents.md#session-hooks) bring relevant memories to new sessions.

## Review suggestions

Open **Suggestions** to review proposed changes and drafts from sessions or rooms. Read the source and compare existing content before accepting. Dismiss anything that duplicates a note or is too specific to one session. An agent can set `unsure` when a proposed note or memory needs review.

## Skills and subagents

Open **Skills** for reusable instructions and **Subagents** for specialist roles. Import existing items or edit the library. Use folder scope to limit where an item is offered. Agents use `list_skills` and `get_skill` to find and read instructions. A proposed improvement is available for review in Suggestions.

The [manual](getting-started.md) is shipped with the core. Changing a personal note never edits these pages. Put credentials in the [Vault](servers-and-vault.md#vault-references).

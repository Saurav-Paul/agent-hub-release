import type { AgentKind, Room } from "../lib/api";

export const kindInfo: Record<AgentKind, { label: string; color: string }> = {
  claude: { label: "Claude Code", color: "var(--claude)" },
  codex: { label: "Codex", color: "var(--codex)" },
};

/** A member's colour by its kind of agent; you and agent-hub have their own. */
export function colorOf(r: Room, name: string) {
  if (name === "manager") return "var(--accent)";
  const m = r.members.find((x) => x.name.toLowerCase() === name.toLowerCase());
  return m ? kindInfo[m.kind].color : "var(--ink-3)";
}

/** How the room shows a name: You for the manager, Lark (planner) for a member with a role. */
export function labelOf(r: Room, name: string) {
  if (name === "manager") return "You";
  const m = r.members.find((x) => x.name.toLowerCase() === name.toLowerCase());
  return m?.role ? `${m.name} (${m.role})` : name;
}

/** The first line of a room's purpose as plain text: block marks, emphasis,
 * code ticks and link targets removed. Enough to recognise the room. */
export const gist = (task: string) =>
  task
    .split("\n")
    .map((l) =>
      l
        .replace(/^\s*(?:#+|>|[-*+]|\d+\.)\s+/, "")
        .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
        .replace(/(\*\*|~~|`)(.+?)\1/g, "$2")
        // Single * and _ (and __) only at word edges, so snake_case_names survive.
        .replace(/(?<!\w)(__|\*|_)(?!\s)(.+?)(?<!\s)\1(?!\w)/g, "$2")
        .trim(),
    )
    .find(Boolean)
    ?.slice(0, 200) ?? "";

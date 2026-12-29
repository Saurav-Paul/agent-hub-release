import type {
  AgentKind,
  DefaultsView,
  Room,
  RoomDefaults,
  RoomSchedule,
  RoomTemplate,
  TeamPreset,
  TemplateAgent,
} from "./api";

export function draftFolder(view: DefaultsView, rooms: Room[]) {
  const last = rooms.filter((r) => r.folder?.trim()).sort((a, b) => b.created_at.localeCompare(a.created_at))[0];
  return view.defaults.folder || last?.folder || view.developments;
}

// Former members still own their names. Keep suggesting a free one even in a long-lived room.
export function freeName(members: Room["members"]) {
  const taken = new Set(members.map((m) => m.name.toLowerCase()));
  // The same list as teamNames in internal/rooms/presets.go; past its end, names repeat with a number (Totoro2).
  const names = [
    "Totoro",
    "Ponyo",
    "Kiki",
    "Chopper",
    "Luffy",
    "Goku",
    "Naruto",
    "Hinata",
    "Sakura",
    "Zoro",
    "Deku",
    "Mikasa",
    "Asuka",
    "Rei",
    "Yuki",
    "Bulma",
    "Eren",
    "Frieren",
    "Ichigo",
    "Jiji",
    "Vegeta",
  ];
  for (let n = 0; ; n++) {
    const name = names[n % names.length] + (n < names.length ? "" : Math.floor(n / names.length) + 1);
    if (!taken.has(name.toLowerCase())) return name;
  }
}

export function limits(d: RoomDefaults, kind: AgentKind) {
  return kind === "claude"
    ? { model: d.claude_model, cost_cap: d.cost_cap || undefined, token_cap: undefined }
    : { model: d.codex_model, token_cap: d.token_cap || undefined, cost_cap: undefined };
}

export function draftAgent(d: RoomDefaults, roles: string[]): TemplateAgent {
  return { kind: d.kind, access: d.access, role: roles.includes(d.role) ? d.role : "", ...limits(d, d.kind) };
}

// Apply per-operator models and limits to built-in teams only. Saved templates
// are complete records and may intentionally have no model, role or caps.
export function draftTeam(d: RoomDefaults, p?: TeamPreset): RoomTemplate {
  return {
    title: p?.title ?? "New room",
    purpose: d.purpose,
    agents: p?.agents.map((a) => ({ ...a, ...limits(d, a.kind) })) ?? [],
  };
}

export function agentSummary(a: TemplateAgent) {
  return [
    a.kind === "claude" ? "Claude" : "Codex",
    a.role,
    a.pane ? "Pane" : a.model || "Default model",
    !a.pane && (a.access === "write" ? "Write" : "Read only"),
    !!a.cost_cap && "$" + a.cost_cap + " cap",
    !!a.token_cap && a.token_cap.toLocaleString() + " tokens",
    !a.pane && !a.cost_cap && !a.token_cap && "No caps",
  ]
    .filter(Boolean)
    .join(" · ");
}

export function draftSchedule(view: DefaultsView, rooms: Room[], now = new Date()): RoomSchedule {
  const d = view.defaults;
  const next = new Date(now);
  next.setHours(7, 0, 0, 0);
  if (next <= now) next.setDate(next.getDate() + 1);
  return {
    template_id: d.recurring,
    folder: draftFolder(view, rooms),
    at: next.toISOString(),
    agent: { ...d.once },
    task: d.once_task,
    days: [1, 2, 3, 4, 5],
    enabled: true,
    auto_end: true,
    idle_hours: 0,
  };
}

type FolderSource = { name: string; folders: string[] };

/**
 * The folder a one-line brief is about: a project or folder it names, by
 * whole word, else the usual default. Longer names win, so "web shop" picks
 * a project named web shop over one named shop.
 */
export function briefFolder(brief: string, fallback: string, projects: FolderSource[], rooms: Pick<Room, "folder">[]) {
  const words = ` ${brief.toLowerCase().replace(/[^\p{L}\p{N}-]+/gu, " ")} `;
  const known = new Map<string, string>();
  for (const p of projects)
    if (p.folders[0]) {
      known.set(p.name.toLowerCase(), p.folders[0]);
      for (const f of p.folders) known.set(base(f), f);
    }
  for (const r of rooms) if (r.folder?.trim() && !known.has(base(r.folder))) known.set(base(r.folder), r.folder);
  const hit = [...known.keys()]
    .filter((k) => k.length > 2 && words.includes(` ${k} `))
    .sort((a, b) => b.length - a.length)[0];
  return hit ? known.get(hit)! : fallback;
}

const base = (path: string) => path.replace(/\/+$/, "").split("/").pop()!.toLowerCase();

/** A room name from a brief: its first line, cut at a word near 60 characters. */
export function briefTitle(brief: string) {
  const line = brief
    .trim()
    .split("\n")[0]
    .replace(/^[#>*\-\s]+/, "")
    .replace(/\s+/g, " ")
    .trim();
  if (line.length <= 60) return line.replace(/[.:;,]$/, "");
  const cut = line.slice(0, 60);
  return cut.slice(0, cut.lastIndexOf(" ") > 30 ? cut.lastIndexOf(" ") : 60).replace(/[.:;,]$/, "") + "…";
}

// Types and calls for the agent-hub REST API. They mirror internal/api and
// internal/kb in the Go backend.

import { coreFetch, type CoreAccess } from "./core";

export type Note = {
  slug: string;
  title: string;
  body: string;
  tags: string[];
  area: string;
  version: number;
  updated_by: string;
  created_at: string;
  updated_at: string;
};

export type NoteSummary = {
  slug: string;
  title: string;
  tags: string[];
  area: string;
  excerpt: string;
  updated_by: string;
  updated_at: string;
};

export type Hit = { slug: string; title: string; tags: string[]; area: string; snippet: string };
export type TagCount = { tag: string; count: number };
export type AreaCount = { area: string; count: number };
/** The area filter value for notes in no area. */
export const NO_AREA = "-";

export type Server = {
  name: string;
  description: string;
  transport: "http" | "stdio";
  command: string;
  args: string[];
  url: string;
  env_keys: string[];
  header_keys: string[];
  enabled: boolean;
  connected: boolean;
  /** What headless room agents may do: nothing, call it once you approve each call, or call it freely. */
  headless: Headless;
};

export type Headless = "off" | "ask" | "allow";

/** A null secret value keeps what the server already stores. */
export type ServerInput = {
  description: string;
  transport: "http" | "stdio";
  command: string;
  args: string[];
  url: string;
  env: Record<string, string | null>;
  headers: Record<string, string | null>;
  enabled: boolean;
};

export type TestResult =
  { ok: true; tools: { name: string; description: string }[]; ms: number } | { ok: false; error: string };

export type Kind = "skill" | "agent";
export type Target = "claude" | "codex";

/** How an item stands in one agent; see internal/library.Status. */
export type TargetStatus = {
  target: Target;
  path: string;
  enabled: boolean;
  state: "synced" | "behind" | "modified" | "missing" | "off" | "present" | "error";
  error?: string;
  /** One per copy, for an item limited to folders. */
  places?: { folder: string; path: string; state: TargetStatus["state"]; error?: string }[];
};

export type LibFileInfo = { path: string; size: number; text: boolean; exec: boolean };
export type LibFile = LibFileInfo & { content: string };

export type Item = {
  builtin?: boolean;
  kind: Kind;
  name: string;
  description: string;
  extra: string;
  body: string;
  files: LibFileInfo[];
  version: number;
  updated_by: string;
  created_at: string;
  updated_at: string;
  targets: TargetStatus[];
  /** Listed to agents over MCP instead of installed as files (skills only). */
  served: boolean;
  /** Where agents may use it; empty means everywhere. */
  folders: string[];
};

export type ItemSummary = Omit<Item, "extra" | "body" | "files" | "created_at"> & {
  files: number;
  suggestions: number;
};

export type NoteRef = { slug: string; title?: string; missing?: boolean };
export type Backlink = { slug: string; title: string; context: string };
export type NoteLinks = { outgoing: NoteRef[]; backlinks: Backlink[]; related: Hit[] };

export type GraphNode = {
  slug: string;
  title: string;
  tags: string[];
  excerpt: string;
  updated_by: string;
  updated_at: string;
};
export type GraphEdge = { source: string; target: string };
/** Missing edges point at a link key no note has yet. */
export type GraphData = { nodes: GraphNode[]; edges: GraphEdge[]; missing: GraphEdge[] };

export type VaultEntry = {
  name: string;
  description: string;
  set: boolean;
  viewable: boolean;
  created_by: string;
  updated_by: string;
  updated_at: string;
  used_by: string[];
};
/** missing: references in server settings to entries that don't exist. */
export type VaultView = { entries: VaultEntry[]; missing: Record<string, string[]> };

export type ActivityKind = "call" | "session" | "change";
export type ActivityEntry = {
  id: number;
  at: string;
  kind: ActivityKind;
  actor: string;
  session?: string;
  folder?: string;
  tool: string;
  server?: string;
  target?: string;
  input?: string;
  output?: string;
  error?: string;
  duration_ms: number;
  summary?: string;
  output_size: number;
};
export type ActivityFilter = {
  kind?: string;
  actor?: string;
  tool?: string;
  server?: string;
  session?: string;
  q?: string;
  errors?: boolean;
};
export type Facet = { value: string; count: number };
export type ActivityFacets = {
  kinds: Facet[];
  actors: Facet[];
  tools: Facet[];
  servers: Facet[];
  errors: number;
  total: number;
};

export type ScopeKind = "skill" | "agent" | "server" | "memory";

export const MEMORY_TYPES = ["user", "feedback", "project", "reference"] as const;
export type MemoryType = (typeof MEMORY_TYPES)[number];
export type Memory = {
  name: string;
  description: string;
  type: MemoryType;
  body: string;
  folders: string[];
  source?: string;
  updated_by: string;
  created_at: string;
  updated_at: string;
  reviewed_at?: string;
};

/** A memory that needs a look; see internal/memory.ReviewItem. */
export type ReviewItem = Memory & {
  reason: "conflict" | "outdated" | "stale";
  detail: string;
  other?: string;
  conflict_id?: number;
  last_touched: string;
};
export type MemoryReview = { items: ReviewItem[]; conflicts_checked_at: string };

/** Something a finished session proposes keeping; see internal/sessions.Capture. */
export type Capture = {
  id: number;
  kind: "memory" | "note";
  agent: "claude" | "codex";
  session: string;
  folder: string;
  type?: MemoryType;
  title: string;
  area?: string;
  tags: string[];
  body: string;
  scope?: "project" | "everywhere";
  update_of?: string;
  why: string;
  status: "open" | "accepted" | "dismissed";
  result?: string;
  created_at: string;
};
export type CaptureEdit = Partial<Pick<Capture, "title" | "body" | "type" | "scope" | "area" | "tags">>;

export type UsageKind = "note" | "skill" | "agent" | "server" | "memory";
export type UsageItem = { name: string; title: string; uses: number; last_used?: string; updated_at?: string };
export type Usage = { since: string; days: number; kinds: { kind: UsageKind; items: UsageItem[] }[] };

export type ScopesView = {
  /** "kind/name" → folders, for items limited to some. */
  scopes: Record<string, string[]>;
  /** Folders agents worked in lately, most recent first. */
  seen: string[];
  suggest: string[];
};

export type LibHit = { kind: Kind; name: string; description: string; snippet: string };

export type Edit = { file?: string; old_text: string; new_text: string };
export type Change = { description: string; body: string; files?: Record<string, string> };

/** A change an agent suggested to a skill or agent; see internal/library.Proposal. */
export type Proposal = {
  id: number;
  kind: Kind;
  name: string;
  reason: string;
  edits: Edit[];
  description?: string;
  new: boolean;
  base_version: number;
  source: string;
  status: "open" | "accepted" | "dismissed";
  created_at: string;
  decided_at?: string;
  before?: Change;
  after?: Change;
  error?: string;
};

export type VersionRef = { version: number; source: string; note?: string; at: string };
export type Snapshot = VersionRef & {
  description: string;
  extra: string;
  body: string;
  files?: { path: string; content: string; exec: boolean }[];
};

export type Hook = {
  id: number;
  event: string;
  matcher: string;
  command: string;
  timeout: number;
  description: string;
  claude: boolean;
  codex: boolean;
};

export type Rule = { id: number; pattern: string; decision: "allow" | "ask" | "deny"; claude: boolean; codex: boolean };

export type SettingsView = {
  hooks: Hook[];
  rules: Rule[];
  events: string[];
  status: { target: Target; files: string[]; error?: string }[];
  /** Command prefixes Codex saved as you approved them, not shared yet. */
  approvals: string[];
};
export type ItemFields = { description: string; extra: string; body: string };
export type ImportResult = { imported: string[]; skipped: string[]; failed: string[] };
/** A save the server refused because the item changed since it was read. */
export type ItemConflict = { error: string; current: Item | null };

export type PushDevice = { id: number; label: string; created_at: string; last_ok?: string };

export type HubNotification = {
  id: number;
  message?: number;
  title: string;
  subtitle?: string;
  body: string;
  room: string;
  author: string;
  /** urgent needs the manager now; info is a result. */
  level?: "urgent" | "info";
  created_at: string;
  read_at?: string;
};

/** A message in an open room that waits for the manager: a question, or something to approve. */
export type InboxItem = {
  room: string;
  room_title: string;
  message: number;
  author: string;
  kind: "question" | "approval";
  asks?: "plan" | "tool" | "follow-up";
  body: string;
  thread?: number;
  created_at: string;
};

/** Where each level of alert goes: the lock screen, and quiet hours that hold info in the bell. */
export type AlertDelivery = {
  lock_screen: "all" | "urgent";
  quiet: { on: boolean; from: string; to: string };
};

export type HubEvent = {
  type:
    | "note.saved"
    | "note.deleted"
    | "server.saved"
    | "server.removed"
    | "server.status"
    | "library.saved"
    | "library.removed"
    | "proposal.created"
    | "proposal.accepted"
    | "proposal.dismissed"
    | "settings.saved"
    | "vault.saved"
    | "vault.removed"
    | "scope.saved"
    | "memory.saved"
    | "memory.removed"
    | "capture.created"
    | "capture.decided"
    | "usage.updated"
    | "assistant.updated"
    | "activity.added"
    | "activity.cleared"
    | "room.result"
    | "notifications.read"
    | "notify";
  notification_id?: number;
  message?: number;
  key: string;
  title?: string;
  source?: string;
  /** A notify event's id, to claim it, its second line and text; its key is the room, if any. */
  id?: string;
  subtitle?: string;
  body?: string;
  /** A notify event's level; quiet when it is held in the bell during quiet hours. */
  level?: "urgent" | "info";
  quiet?: boolean;
  at: string;
};

export class ApiError extends Error {
  status: number;
  data: unknown;
  constructor(status: number, message: string, data: unknown) {
    super(message);
    this.status = status;
    this.data = data;
  }
}

/** The server rejected a save because the note changed since it was read. */
export type Conflict = { error: string; current: Note | null };

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  // The server takes writes only as JSON, so a write with nothing to say sends {}.
  if (body === undefined && method !== "GET" && method !== "DELETE") body = {};
  const res = await coreFetch(path, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    const message = (data as { error?: string } | null)?.error ?? res.statusText;
    throw new ApiError(res.status, message, data);
  }
  return data as T;
}

const enc = encodeURIComponent;

export type AgentKind = "claude" | "codex";
type AgentRoom = { id: string; title: string; member: string };
export type LiveAgent = {
  agent: AgentKind;
  cwd: string;
  where: string;
} & (
  | { headless?: false; terminal: string; status: "working" | "done" | "idle" | "blocked" | ""; room?: AgentRoom }
  | { headless: true; status: "working" | "idle"; room: AgentRoom }
);
export type PaneKey = "1" | "2" | "3" | "enter" | "tab" | "esc" | "up" | "down";

export type NewTerminal = { kind: AgentKind; cwd: string; title?: string };
type Reading = { error?: string };
type Connection = Reading & { name?: string; up: boolean; state?: string; ip?: string; https?: string };
/** A read-only sample from the core's host. Durations are seconds and sizes are bytes. */
export type AlertKind = "disk" | "lid" | "battery" | "vpn" | "thermal" | "approval" | "question";
/** vpn_name is the macOS VPN connection to watch; empty watches none. */
export type AlertSettings = { disk_percent: number; enabled: Record<AlertKind, boolean>; vpn_name?: string };
export type Alerts = { settings: AlertSettings; active: { kind: AlertKind; room?: string; text: string }[] };
export type CleanupRoom = RoomBrief & { messages: number; cost: number };
export type SystemInfo = {
  at: string;
  vpn: Connection;
  tailscale: Connection;
  memory: Reading & { used: number; total: number; swap_used?: number; pressure?: "normal" | "warning" | "critical" };
  storage: Reading & { free: number; total: number };
  battery: Reading & { percent: number; charging: boolean; plugged_in: boolean; minutes?: number; cycles?: number };
  cpu: Reading & { usage?: number; cores: number; load?: number[]; thermal?: "normal" | "warning" | "throttled" };
  idle: Reading & { seconds: number };
  mac: Reading & { host?: string; model?: string; version?: string; uptime?: number; lid_closed?: boolean };
  hub: Reading & {
    version: string;
    uptime: number;
    database?: number;
    rooms?: number;
    terminals?: number;
    awake?: Pick<AwakeState, "sleep_disabled" | "charging_only" | "stranded" | "until"> & { pending: boolean };
  };
};

/** Keep awake: whether the Mac stays awake with the lid closed (pmset's own state). */
export type AwakeState = {
  sleep_disabled: boolean;
  /** The session asking for the password, or holding sleep off. */
  terminal?: { id: string; state: string; created_at: string };
  /** The session only turns sleep back on. */
  off?: boolean;
  minutes: number;
  charging_only: boolean;
  until?: string;
  /** Sleep is off with nothing of agent-hub holding it, as after a crash. */
  stranded: boolean;
  supported: boolean;
};
export type HostedTerminal = NewTerminal & {
  id: string;
  room?: { id: string; member?: string };
  state: "live" | "ended";
  status: "working" | "idle" | "blocked" | "";
  created_at: string;
};

export type RoomMember = {
  /** One-off follow-up checks must never be rejoined as regular agents. */
  checker?: boolean;
  name: string;
  /** What it says it is doing, in its own words. */
  status?: string;
  kind: AgentKind;
  terminal?: string;
  last_read: number;
  joined_at: string;
  left_at?: string;
  /** The library agent it works as; role_by "manager" means it sticks. */
  role?: string;
  role_by?: "self" | "manager";
  /** What its pane is doing now; empty or absent when unknown or it has left.
   * For a headless member: working while a turn runs, else idle. */
  state?: "working" | "idle" | "blocked" | "queued" | "stopping" | "";
  /** Set only for headless members, run by agent-hub without a pane. */
  headless?: boolean;
  access?: HeadlessAccess;
  /** A headless member's Claude Code or Codex session, to open in a terminal; set after its first turn. */
  session?: string;
  model?: string;
  /** A turn is in progress now. */
  running?: boolean;
  turns?: number;
  /** US dollars, as Claude reports it; Codex reports no cost. */
  cost?: number;
  tokens?: number;
  last_error?: string;
  /** Headless members with write access: what their last turn changed. */
  last_changes?: { files: number; add: number; del: number };
  /** A write agent that pauses after each turn until the manager approves it. */
  review_turns?: boolean;
  /** Set while its last turn waits for review; send it back with the decision. */
  pending_review?: string;
  /** Its caps, when it has any, and whether it has reached one. */
  cost_cap?: number;
  token_cap?: number;
  capped?: boolean;
};
export type HeadlessAccess = "read" | "write";
export type NewHeadlessAgent = {
  name: string;
  kind: AgentKind;
  role?: string;
  access?: HeadlessAccess;
  model?: string;
  /** Posted from the manager to the agent before its first turn. */
  task?: string;
  /** No turn once its cost (US dollars) or tokens reach these; absent for none. */
  cost_cap?: number;
  token_cap?: number;
  /** Write agents only: pause after each turn until approved. */
  review_turns?: boolean;
};
/** Getting a stuck headless member going again. Caps, when given, are set before a retry. */
export type Recovery = {
  action: "retry" | "model" | "handoff";
  model?: string;
  to?: string;
  cost_cap?: number;
  token_cap?: number;
};
/** A saved room template run on a timetable. Days are 0 (Sunday) to 6; empty for every day. */
/** A room in the morning digest; see internal/rooms.DigestRoom. */
export type DigestRoom = {
  id: string;
  title: string;
  status: "open" | "archived";
  folder: string;
  created_at: string;
  updated_at: string;
  new: boolean;
  scheduled: boolean;
  ended?: "itself" | "by hand";
  messages: number;
  tasks_done: string[];
  tasks_open: number;
  changes: { files: number; add: number; del: number };
  tokens: number;
  cost: number;
  errors: string[];
  waiting: number;
  /** Write agents whose last turn waits for approval. */
  reviews: string[];
};

/** What happened since a time: rooms, failed schedules, drafts and memories to look at. */
type WeekTask = { id: number; title: string; due?: string };
export type ProjectWeek = {
  project: string;
  start: string;
  as_of: string;
  review: WeekTask[];
  done: WeekTask[];
  due: WeekTask[];
  stale: WeekTask[];
};
export type Digest = {
  follow_ups?: {
    room: string;
    message: number;
    task: string;
    verdict: "done" | "not yet" | "problem";
    body: string;
    at: string;
  }[];
  focus?: ProjectTask[];
  weeks?: ProjectWeek[];
  tasks_due?: ProjectTask[];
  suggested_tasks?: ProjectTask[];
  stale_tasks?: ProjectTask[];
  stale_suggestions?: ProjectTask[];
  since: string;
  rooms: DigestRoom[];
  failed: { schedule: string; template: string; at: string; result: string }[];
  waiting: number;
  reviews: number;
  totals: {
    rooms: number;
    messages: number;
    tasks_done: number;
    files: number;
    add: number;
    del: number;
    tokens: number;
    cost: number;
  };
  drafts: Capture[];
  drafts_open: number;
  memory_check: number;
};

/** A room in the cleanup list. */
export type RoomBrief = { id: string; title: string; status: "open" | "archived"; folder: string; updated_at: string };

/** What could be tidied: idle and old rooms, old drafts, memories to check. Nothing is removed without a click. */
export type Cleanup = {
  notes?: { slug: string; title: string; missing: string[] }[];
  idle_rooms: RoomBrief[];
  old_rooms: RoomBrief[];
  old_drafts: Capture[];
  memories: ReviewItem[];
  idle_days: number;
  closed_days: number;
  draft_days: number;
};

/** One run of a schedule, newest first. */
export type ScheduleRun = {
  at: string;
  room?: string;
  title?: string;
  result: string;
  state: "failed" | "open" | "done" | "idle" | "by hand" | "deleted";
  ended_at?: string;
  why?: string;
  tokens: number;
  cost: number;
};

export type ScheduleConversion = { source: RoomSchedule; once: RoomSchedule };
export type RoomSchedule = {
  task?: string;
  agent?: TemplateAgent;
  target_room?: string;
  id?: string;
  template_id: string;
  template_title?: string;
  folder: string;
  at: string;
  days: number[];
  enabled: boolean;
  auto_end: boolean;
  idle_hours: number;
  last_run?: string;
  last_result?: string;
  last_room?: string;
  next_run?: string;
};
/** One agent of a room template: a preset's agent, with optional caps. */
/** A template's agent: headless, or with pane a live session in a Herdr pane (only kind and role apply). */
export type TemplateAgent = Omit<TeamPreset["agents"][number], "access"> & {
  access?: HeadlessAccess;
  cost_cap?: number;
  token_cap?: number;
  pane?: boolean;
};
export type RoomDefaults = {
  team: string;
  folder: string;
  purpose: string;
  kind: AgentKind;
  access: HeadlessAccess;
  role: string;
  task: string;
  claude_model: string;
  codex_model: string;
  cost_cap: number;
  token_cap: number;
  once: TemplateAgent;
  once_task: string;
  recurring: string;
};
export type DefaultsView = { defaults: RoomDefaults; developments: string };

/** A room to start from: purpose, team and first task. Built-ins have no id. */
export type RoomTemplate = { id?: string; title: string; purpose: string; agents: TemplateAgent[]; task?: string };
/** A room message matching a search. */
export type RoomHit = { id: number; room: string; title: string; author: string; snippet: string; created_at: string };
/** A team of headless agents added to a room in one go. */
export type TeamPreset = {
  id: string;
  title: string;
  description: string;
  agents: { kind: AgentKind; role: string; access: HeadlessAccess; model?: string }[];
};
export type AgentLogEntry = {
  n: number;
  at: string;
  type: "turn" | "text" | "tool" | "result" | "error" | "changes" | "undone";
  text: string; // for changes, a TurnChanges as JSON; for undone, an Undone
};
/** One file a writing member's turn changed. */
export type FileChange = {
  path: string;
  status: "added" | "modified" | "deleted";
  add: number;
  del: number;
  binary?: boolean;
  large?: boolean;
  before_unknown?: boolean;
};
/** What a writing member's turn changed in the room's folder. */
export type TurnChanges = {
  files: FileChange[];
  more?: number;
  patch: string;
  clipped?: boolean;
  others?: string[];
  /** The patch restores the files byte for byte; needed to undo the turn. */
  exact?: boolean;
};
export type AgentLog = { running: boolean; next: number; entries: AgentLogEntry[] };
/** A changes entry the manager undid: entry is its log number. */
export type Undone = { entry: number; files: string[] };
export type MessageWork = { name: string; state: "working" | "replied" | "done" | "stopped" };
export type ReopenMember = {
  name: string;
  kind?: AgentKind;
  how: "resume" | "fresh" | "skip" | "rejoin";
  reason?: string;
  started?: boolean;
  error?: string;
};
export type ReopenPlan = {
  status: Room["status"];
  members: ReopenMember[] | null;
  handoff?: number;
};

export type Room = {
  work?: Record<number, MessageWork[]>;
  project_task?: Pick<ProjectTask, "id" | "project" | "title" | "status">;
  id: string;
  /** The core keeps message states and statuses; missing from older cores. */
  states?: boolean;
  /** Room detail only: the schedule that started it, and whether it will still end the room itself. */
  schedule?: { id: string; template: string; auto_end: boolean; idle_hours: number; ending: boolean };
  /** Room detail only: the pinned running summary. */
  summary?: { body: string; through: number; at: string; busy: boolean; failed: boolean };
  title: string;
  title_by?: string;
  task: string;
  folder: string;
  status: "open" | "archived";
  budget: number;
  used: number;
  created_by: string;
  created_at: string;
  updated_at: string;
  members: RoomMember[];
  /** Answers the manager's messages to everyone first; the others wait for it. */
  lead?: string;
  /** The member the manager made lead, if it chose one. */
  lead_choice?: string;
  waiting: number;
  /** The questions still waiting for the manager, oldest first. */
  waiting_ids: number[];
  /** The last message the manager has seen, on any device; missing from older cores. */
  manager_read?: number;
  /** Agent messages after manager_read, joins and leaves aside. */
  unread?: number;
  /** Text to paste into any agent so it joins; sent with GET /api/rooms/{id}. */
  join_prompt?: string;
};
/** to is "all", "manager", or member names joined by commas. */
export type RoomMessage = {
  id: number;
  room: string;
  author: string;
  to: string;
  kind: "limit" | "message" | "plan" | "question" | "answer" | "review" | "done" | "joined" | "left" | "role";
  body: string;
  created_at: string;
  /** Reactions and picks on it, oldest first. */
  marks?: { by: string; mark: RoomMark }[];
  /** The thread it replies in: the thread's first message. */
  reply_to?: number;
  /** On a thread's first message: how many replies it has. */
  replies?: number;
  /** Where it stands (needs approval, in progress, ready… or the author's words), and who set it. */
  state?: string;
  state_by?: string;
};
export type RoomReaction = "approve" | "agree" | "looking" | "disagree" | "unclear";
export type RoomMark = RoomReaction | "pick" | "done";
export type RoomFolder = {
  path: string;
  kind: "room" | "worktree" | "added";
  branch?: string;
  added_by?: string;
  missing?: boolean;
};
export type RoomFolders = { folders: RoomFolder[]; suggested: { path: string; member: string }[] };
export type CodeChange = { path: string; status: "added" | "modified" | "deleted"; uncommitted?: boolean };
export type CodeChanges = {
  folder: string;
  git: boolean;
  branch?: string;
  base?: string;
  merge_base?: string;
  commits: { hash: string; subject: string; author: string; at: string }[];
  files: CodeChange[];
  more?: number;
};
export type CodeDiff = { path: string; before: string; after: string; large?: boolean; binary?: boolean };
export type CodeTree = { folder: string; files: string[]; truncated?: boolean; git: boolean };
export type CodeFile = { path: string; size: number; content?: string; large?: boolean; binary?: boolean };

export type RoomTask = {
  id: number;
  title: string;
  owner: string;
  status: "todo" | "doing" | "review" | "done";
  files: string[];
  note: string;
  updated_at: string;
  /** Tasks it waits on; missing on boards from older servers. */
  after?: number[];
  /** One of them is not done yet. */
  blocked?: boolean;
};

export type ProjectStatus = "suggested" | "todo" | "doing" | "review" | "done" | "dismissed";
type TicketFeed = { assignee: string; project?: string; labels?: string[]; repo?: string };
type Workspace = { dir: string; command: string };
type WorkspacePlan = { updated_at?: string; dir: string; args: string[] | null; branch?: string; problem?: string };
export type Project = {
  workspace?: Workspace;
  tickets?: TicketFeed;
  slug: string;
  name: string;
  folders: string[];
  summary: string;
  created_at: string;
  updated_at: string;
  counts: Partial<Record<ProjectStatus, number>>;
  overdue: number;
};
export type ProjectTask = {
  waits_on?: number[];
  blocked?: boolean;
  id: number;
  project: string;
  title: string;
  details: string;
  status: ProjectStatus;
  due?: string;
  priority?: "low" | "high" | "";
  ticket?: string;
  source?: string;
  source_ref?: string;
  room?: string;
  note?: string;
  created_at: string;
  updated_at: string;
  done_at?: string;
};
type ProjectInput = Pick<Project, "name" | "folders" | "summary">;
type TaskInput = Pick<ProjectTask, "title" | "details" | "due" | "priority" | "status" | "ticket" | "waits_on">;
export type AskMessage = Omit<RoomMessage, "kind"> & {
  kind: RoomMessage["kind"] | "proposal" | "navigate" | "summary" | "action_result";
};
export type AskPreferences = { kind: AgentKind; model: string };
export type AskOptions = {
  kind: AgentKind | "";
  model: string;
  models: Partial<Record<AgentKind, string[]>>;
  notice?: string;
};
export type AskView = AskOptions & {
  compacting: boolean;
  messages: AskMessage[];
  room?: Room;
};
export type AskDecision = "confirm" | "cancel" | "approve" | "decline";

export type AppPreferences = { keep: number; awake: { minutes: number; charging: boolean } };
export type BackupFile = { name: string; size: number; modified: string; identity: string };
export type Backup = BackupFile & { sidecars: BackupFile[] };
export type RecentDevice = { id: number; label: string; ip: string; last_seen: number };

export type DocSummary = {
  slug: string;
  title: string;
  order: number;
  summary: string;
  heading?: string;
  excerpt?: string;
};
export type DocPage = DocSummary & { body: string };

export const api = {
  docs: (query = "") => call<DocSummary[]>("GET", "/api/docs" + (query ? "?q=" + enc(query) : "")),
  doc: (slug: string) => call<DocPage>("GET", `/api/docs/${enc(slug)}`),
  askOptions: () => call<AskOptions>("GET", "/api/assistant/defaults"),
  connectClient: (target: "claude" | "codex" | "claude-desktop") =>
    call<{ agent: string; result: "added" | "present"; detail?: string }>("POST", "/api/settings/connect/" + target, {
      confirm: true,
    }),
  preferences: () => call<AppPreferences>("GET", "/api/settings/preferences"),
  savePreferences: (patch: Partial<AppPreferences>) => call<AppPreferences>("PUT", "/api/settings/preferences", patch),
  settingsPaths: () => call<{ database: string; backups: string; log: string }>("GET", "/api/settings/paths"),
  notifications: (limit: number) =>
    call<{ notifications: HubNotification[]; unread: number }>("GET", `/api/notifications?limit=${limit}`),
  readNotifications: (ids: number[] | "all") =>
    call<void>("POST", "/api/notifications/read", ids === "all" ? { all: true } : { ids }),
  pushKey: () => call<{ public_key: string }>("GET", "/api/push/key"),
  pushDevices: () => call<PushDevice[]>("GET", "/api/push/subscriptions"),
  pushSubscribe: (subscription: PushSubscriptionJSON, label: string) =>
    call<PushDevice>("POST", "/api/push/subscriptions", { ...subscription, label }),
  pushRemove: (id: number) => call<void>("DELETE", `/api/push/subscriptions/${id}`),
  pushBanner: (device: number, notification_id: number) =>
    call<void>("POST", "/api/push/banner", { device, notification_id }),
  testNotification: () => call<void>("POST", "/api/settings/test-notification", {}),
  alertDelivery: () => call<AlertDelivery>("GET", "/api/settings/alert-delivery"),
  saveAlertDelivery: (d: AlertDelivery) => call<AlertDelivery>("PUT", "/api/settings/alert-delivery", d),
  backups: () => call<{ backups: Backup[] }>("GET", "/api/settings/backups"),
  pruneBackups: (keep: number, files: Backup[]) =>
    call<void>("POST", "/api/settings/backups/prune", { keep, files, confirm: true }),
  devices: () => call<{ devices: RecentDevice[] }>("GET", "/api/access/devices"),
  forgetDevice: (id: number) => call<void>("DELETE", "/api/access/devices/" + id),
  revealKey: () => call<{ key: string }>("POST", "/api/access/reveal", {}),
  assistant: () => call<AskView>("GET", "/api/assistant"),
  ask: (body: string) => call<AskMessage>("POST", "/api/assistant/messages", { body }),
  askDefaults: (prefs: AskPreferences) => call<void>("PUT", "/api/assistant/defaults", prefs),
  askDecide: (id: number, decision: AskDecision) => call<void>("POST", `/api/assistant/decisions/${id}`, { decision }),
  projects: () => call<Project[]>("GET", "/api/projects"),
  project: (slug: string) => call<Project>("GET", "/api/projects/" + enc(slug)),
  createProject: (body: ProjectInput) => call<Project>("POST", "/api/projects", body),
  updateProject: (slug: string, body: ProjectInput & { updated_at: string }) =>
    call<Project>("PUT", "/api/projects/" + enc(slug), body),
  projectWeek: (slug: string) => call<ProjectWeek | null>("GET", "/api/projects/" + enc(slug) + "/week"),
  setTicketFeed: (slug: string, feed: TicketFeed | null) =>
    call<Project>("PUT", "/api/projects/" + enc(slug) + "/tickets", feed),
  importTickets: () => call<{ added: number }>("POST", "/api/projects/tickets/import", {}),
  setWorkspace: (slug: string, workspace: Workspace | null) =>
    call<Project>("PUT", "/api/projects/" + enc(slug) + "/workspace", workspace),
  previewWork: (id: number) =>
    call<{ folders: string[] | null; prompt: string; updated_at: string }>(
      "GET",
      "/api/project-tasks/" + id + "/start",
    ),
  startWork: (id: number, folder: string, updated_at: string) =>
    call<{ folder: string; terminal: string }>("POST", "/api/project-tasks/" + id + "/start", { folder, updated_at }),
  previewWorkspace: (id: number) => call<WorkspacePlan>("GET", "/api/project-tasks/" + id + "/workspace"),
  runWorkspace: (id: number, plan: WorkspacePlan) =>
    call<WorkspacePlan & { exit: number; output: string; folder?: string; verified?: boolean }>(
      "POST",
      "/api/project-tasks/" + id + "/workspace",
      { dir: plan.dir, args: plan.args, updated_at: plan.updated_at },
    ),
  projectTasks: (slug: string) => call<ProjectTask[]>("GET", "/api/projects/" + enc(slug) + "/tasks"),
  projectTicket: (id: number) =>
    call<{ key: string; title: string; status: string; priority?: string; assignee?: string; branch?: string }>(
      "GET",
      "/api/project-tasks/" + id + "/ticket",
    ),
  addProjectTask: (slug: string, body: TaskInput) =>
    call<ProjectTask>("POST", "/api/projects/" + enc(slug) + "/tasks", body),
  moveProjectTask: (id: number, project: string, updated_at: string) =>
    call<ProjectTask>("PUT", "/api/project-tasks/" + id + "/project", { project, updated_at }),
  updateProjectTask: (id: number, body: Partial<TaskInput> & { note?: string; updated_at: string }) =>
    call<ProjectTask>("PATCH", "/api/project-tasks/" + id, body),
  /** Keeps a pasted image (base64) and returns the link to put in the Markdown. */
  uploadImage: (data: string) => call<{ id: string; url: string }>("POST", "/api/images", { data }),
  /** Whether any note or room still links the image. */
  imageUsage: (id: string) => call<{ used: boolean }>("GET", `/api/images/${enc(id)}/usage`),
  /** Deletes an image nothing links; 409 when something still does. */
  deleteImage: (id: string) => call<void>("DELETE", `/api/images/${enc(id)}`),
  noteLinks: (slug: string) => call<NoteLinks>("GET", `/api/notes/${enc(slug)}/links`),
  vault: () => call<VaultView>("GET", "/api/vault"),
  revealVault: (name: string) => call<{ value: string }>("POST", `/api/vault/${enc(name)}/reveal`, {}),
  putVault: (name: string, body: { description?: string; value?: string; viewable?: boolean }) =>
    call<VaultEntry>("PUT", `/api/vault/${enc(name)}`, body),
  deleteVault: (name: string) => call<void>("DELETE", `/api/vault/${enc(name)}`),
  activity: (f: ActivityFilter, before?: number) => {
    const p = new URLSearchParams();
    for (const [k, v] of Object.entries(f)) if (v) p.set(k, v === true ? "1" : String(v));
    if (before) p.set("before", String(before));
    p.set("limit", "100");
    return call<ActivityEntry[]>("GET", `/api/activity?${p}`);
  },
  activityEntry: (id: number) => call<ActivityEntry>("GET", `/api/activity/${id}`),
  activityFacets: () => call<ActivityFacets>("GET", "/api/activity/facets"),
  clearActivity: () => call<void>("DELETE", "/api/activity"),
  scopes: () => call<ScopesView>("GET", "/api/scopes"),
  memories: () => call<Memory[]>("GET", "/api/memories"),
  saveMemory: (name: string, m: { description: string; type: MemoryType; body: string; folders?: string[] }) =>
    call<Memory>("PUT", `/api/memories/${enc(name)}`, m),
  deleteMemory: (name: string) => call<void>("DELETE", `/api/memories/${enc(name)}`),
  memoryReview: () => call<MemoryReview>("GET", "/api/memories/review"),
  confirmMemory: (name: string) => call<void>("POST", `/api/memories/${enc(name)}/confirm`, {}),
  resolveConflict: (id: number) => call<void>("POST", `/api/memories/conflicts/${id}/resolve`, {}),
  checkConflicts: () => call<{ found: number }>("POST", "/api/memories/conflicts/check", {}),
  captures: () => call<Capture[]>("GET", "/api/captures"),
  acceptCapture: (id: number, edit: CaptureEdit = {}) => call<Capture>("POST", `/api/captures/${id}/accept`, edit),
  dismissCapture: (id: number) => call<void>("POST", `/api/captures/${id}/dismiss`, {}),
  usage: () => call<Usage>("GET", "/api/usage"),
  liveAgents: () => call<LiveAgent[]>("GET", "/api/agents"),
  terminals: () => call<HostedTerminal[]>("GET", "/api/terminals"),
  alerts: () => call<Alerts>("GET", "/api/alerts"),
  saveAlerts: (settings: AlertSettings) => call<AlertSettings>("PUT", "/api/settings/alerts", settings),
  database: () =>
    call<{ total: number; activity: number; rooms: number; notes: number; other: number; estimated: boolean }>(
      "GET",
      "/api/database",
    ),
  compact: () => call<{ backup: string }>("POST", "/api/database/compact", { confirm: true }),
  cleanupRooms: () => call<CleanupRoom[]>("GET", "/api/room-cleanup"),
  cleanRooms: (rooms: CleanupRoom[]) =>
    call<{ backup: string }>("POST", "/api/room-cleanup", {
      confirm: true,
      rooms: rooms.map(({ id, status, updated_at }) => ({ id, status, updated_at })),
    }),
  rotateKey: () => call<{ key: string }>("POST", "/api/access/rotate", { confirm: true }),
  system: () => call<SystemInfo>("GET", "/api/system"),
  awake: () => call<AwakeState>("GET", "/api/awake"),
  startAwake: (minutes: number, charging_only: boolean) =>
    call<{ id: string }>("POST", "/api/awake", { minutes, charging_only }),
  /** Turns sleep back on; returns a terminal for the password only when nothing held it. */
  stopAwake: () => call<{ id: string } | undefined>("POST", "/api/awake/stop"),
  openTerminal: (input: NewTerminal) => call<HostedTerminal>("POST", "/api/terminals", input),
  sendToTerminal: (id: string, text: string) => call<void>("POST", `/api/terminals/${enc(id)}/send`, { text }),
  terminalKey: (id: string, key: PaneKey) => call<void>("POST", `/api/terminals/${enc(id)}/input`, { key }),
  interruptTerminal: (id: string) => call<void>("POST", `/api/terminals/${enc(id)}/interrupt`),
  endTerminal: (id: string) => call<void>("DELETE", `/api/terminals/${enc(id)}`),
  agentScreen: (terminal: string) => call<{ text: string }>("GET", `/api/agents/${enc(terminal)}/screen`),
  sendToAgent: (terminal: string, text: string) =>
    call<{ ok: boolean }>("POST", `/api/agents/${enc(terminal)}/send`, { text }),
  pressAgentKey: (terminal: string, key: PaneKey) =>
    call<{ ok: boolean }>("POST", `/api/agents/${enc(terminal)}/keys`, { keys: [key] }),
  interruptAgent: (terminal: string) => call<{ ok: boolean }>("POST", `/api/agents/${enc(terminal)}/interrupt`),
  rooms: () => call<Room[]>("GET", "/api/rooms"),
  inbox: () => call<InboxItem[]>("GET", "/api/inbox"),
  reopenPlan: (id: string) => call<ReopenPlan>("GET", `/api/rooms/${enc(id)}/reopen`),
  reopenRoom: (id: string, members: string[], fresh: boolean) =>
    call<ReopenPlan>("POST", `/api/rooms/${enc(id)}/reopen`, { members, fresh }),
  room: (id: string) => call<{ room: Room; tasks: RoomTask[] }>("GET", `/api/rooms/${id}`),
  roomFolders: (id: string) => call<RoomFolders>("GET", `/api/rooms/${enc(id)}/folders`),
  addRoomFolder: (id: string, path: string) => call<RoomFolder>("POST", `/api/rooms/${enc(id)}/folders`, { path }),
  removeRoomFolder: (id: string, path: string) =>
    call<void>("DELETE", `/api/rooms/${enc(id)}/folders?path=${enc(path)}`),
  codeChanges: (id: string, folder: string) =>
    call<CodeChanges>("GET", `/api/rooms/${enc(id)}/code/changes?folder=${enc(folder)}`),
  codeDiff: (id: string, folder: string, path: string) =>
    call<CodeDiff>("GET", `/api/rooms/${enc(id)}/code/diff?folder=${enc(folder)}&path=${enc(path)}`),
  codeTree: (id: string, folder: string) =>
    call<CodeTree>("GET", `/api/rooms/${enc(id)}/code/tree?folder=${enc(folder)}`),
  codeFile: (id: string, folder: string, path: string) =>
    call<CodeFile>("GET", `/api/rooms/${enc(id)}/code/file?folder=${enc(folder)}&path=${enc(path)}`),
  /** Every message of a room. The server sends at most 1000 a call, so page on with after. */
  roomMessages: async (id: string) => {
    const out: RoomMessage[] = [];
    for (;;) {
      const after = out.length ? out[out.length - 1].id : 0;
      const page = await call<RoomMessage[]>("GET", `/api/rooms/${id}/messages?after=${after}&limit=1000`);
      out.push(...page);
      if (page.length < 1000) return out;
    }
  },
  /** With replyTo, in that message's thread; to empty there means the people in it. */
  postToRoom: (id: string, body: string, to: string[], kind?: "message" | "answer", replyTo?: number) =>
    call<RoomMessage>("POST", `/api/rooms/${id}/messages`, {
      body,
      to,
      ...(kind ? { kind } : {}),
      ...(replyTo ? { reply_to: replyTo } : {}),
    }),
  /** The manager reacts to a message, or picks it for a member (for), or takes either back (remove). */
  markMessage: (id: string, message: number, mark: RoomMark | "pause", opts: { remove?: boolean; for?: string } = {}) =>
    call<RoomMessage>("POST", `/api/rooms/${id}/messages/${message}/marks`, { mark, ...opts }),
  setMessageState: (id: string, message: number, state: string) =>
    call<RoomMessage>("POST", `/api/rooms/${id}/messages/${message}/state`, { state }),
  /** Makes a member the lead; "" restores the planner or longest-standing member. */
  setRoomTitle: (id: string, title: string) => call<void>("PUT", `/api/rooms/${id}/title`, { title }),
  setLead: (id: string, name: string) => call<void>("PUT", `/api/rooms/${id}/lead`, { name }),
  setRole: (id: string, name: string, role: string) =>
    call<{ member: string; role: string }>("POST", `/api/rooms/${id}/role`, { name, role }),
  closeRoom: (id: string, draft = false) => call<void>("POST", `/api/rooms/${id}/close`, { draft }),
  createRoom: (r: RoomTemplate & { folder: string; project_task?: number; manual_title?: boolean }) =>
    call<Room>("POST", "/api/rooms", r),
  roomTemplates: () => call<RoomTemplate[]>("GET", "/api/room-templates"),
  saveRoomTemplate: (t: RoomTemplate) => call<RoomTemplate>("POST", "/api/room-templates", t),
  deleteRoomTemplate: (id: string) => call<void>("DELETE", `/api/room-templates/${enc(id)}`),
  roomSchedules: () => call<RoomSchedule[]>("GET", "/api/room-schedules"),
  saveRoomSchedule: (c: RoomSchedule) => call<RoomSchedule>("POST", "/api/room-schedules", c),
  oneOffDraft: (id: string) => call<ScheduleConversion>("GET", `/api/room-schedules/${enc(id)}/one-off`),
  convertRoomSchedule: (source: RoomSchedule, once: RoomSchedule) =>
    call<RoomSchedule>("POST", `/api/room-schedules/${enc(source.id!)}/one-off`, { source, once }),
  deleteRoomSchedule: (id: string) => call<void>("DELETE", `/api/room-schedules/${enc(id)}`),
  reviewTurn: (
    id: string,
    name: string,
    review: { action: "enable" | "disable" | "approve" | "reject"; pending?: string; note?: string },
  ) => call<void>("POST", `/api/rooms/${id}/agents/${enc(name)}/review`, review),
  summarizeRoom: (id: string) => call<void>("POST", `/api/rooms/${id}/summary`, {}),
  digest: (since?: string) => call<Digest>("GET", `/api/digest${since ? `?since=${enc(since)}` : ""}`),
  cleanup: () => call<Cleanup>("GET", "/api/cleanup"),
  roomScheduleRuns: (id: string) => call<ScheduleRun[]>("GET", `/api/room-schedules/${enc(id)}/runs`),
  runRoomSchedule: (id: string) => call<Room>("POST", `/api/room-schedules/${enc(id)}/run`, {}),
  keepRoomOpen: (id: string) => call<void>("POST", `/api/rooms/${enc(id)}/keep-open`, {}),
  roomSeen: (id: string, through: number) => call<void>("POST", `/api/rooms/${enc(id)}/seen`, { through }),
  addAgent: (id: string, a: NewHeadlessAgent) => call<Room>("POST", `/api/rooms/${id}/agents`, a),
  setAgentCap: (id: string, name: string, cost_cap: number, token_cap: number) =>
    call<void>("POST", `/api/rooms/${id}/agents/${enc(name)}/cap`, { cost_cap, token_cap }),
  teamPresets: () => call<TeamPreset[]>("GET", "/api/rooms/presets"),
  roomSearch: (q: string) => call<RoomHit[]>("GET", `/api/rooms/search?q=${enc(q)}`),
  draftRoomNote: (id: string) => call<void>("POST", `/api/rooms/${id}/note`, {}),
  addTeam: (id: string, t: { preset: string; task?: string; cost_cap?: number; token_cap?: number }) =>
    call<Room>("POST", `/api/rooms/${id}/team`, t),
  stopAgent: (id: string, name: string) => call<void>("POST", `/api/rooms/${id}/agents/${enc(name)}/stop`, {}),
  recoverAgent: (id: string, name: string, r: Recovery) =>
    call<void>("POST", `/api/rooms/${id}/agents/${enc(name)}/recover`, r),
  exitAgent: (id: string, name: string, note?: string) =>
    call<void>("POST", `/api/rooms/${id}/agents/${enc(name)}/exit`, note ? { note } : {}),
  rejoinAgent: (id: string, name: string) => call<void>("POST", `/api/rooms/${id}/agents/${enc(name)}/rejoin`, {}),
  /** The desktop app takes a notification to show; refused when another took it or it was shown already. */
  claimNotice: (id: string) => call<void>("POST", `/api/notify/${enc(id)}/claim`, {}),
  /** Hands a claimed notification back, for the core to show its own way. */
  releaseNotice: (id: string) => call<void>("POST", `/api/notify/${enc(id)}/release`, {}),
  agentModels: () => call<Record<AgentKind, string[]>>("GET", "/api/rooms/models"),
  agentLog: (id: string, name: string, after = 0) =>
    call<AgentLog>("GET", `/api/rooms/${id}/agents/${enc(name)}/log?after=${after}`),
  /** Puts the files one turn changed back the way it found them (working tree only). */
  undoTurn: (id: string, name: string, n: number) =>
    call<Undone>("POST", `/api/rooms/${id}/agents/${enc(name)}/log/${n}/undo`, {}),
  memoryContext: (cwd: string, agent: string) =>
    call<{ context: string }>("GET", `/api/memories/context?cwd=${enc(cwd)}&agent=${enc(agent)}`),
  setScope: (kind: ScopeKind, name: string, folders: string[]) =>
    call<{ folders: string[] }>("PUT", `/api/scopes/${kind}/${enc(name)}`, { folders }),
  graph: () => call<GraphData>("GET", "/api/graph"),
  notes: (tag?: string, area?: string) => {
    const q = new URLSearchParams();
    if (tag) q.set("tag", tag);
    if (area) q.set("area", area);
    return call<NoteSummary[]>("GET", `/api/notes${q.size ? `?${q}` : ""}`);
  },
  areas: () => call<AreaCount[]>("GET", "/api/areas"),
  renameArea: (from: string, to: string) => call<{ moved: number }>("PUT", `/api/areas/${enc(from)}`, { name: to }),
  search: (q: string) => call<Hit[]>("GET", `/api/search?q=${enc(q)}&limit=12`),
  tags: () => call<TagCount[]>("GET", "/api/tags"),
  note: (slug: string) => call<Note>("GET", `/api/notes/${enc(slug)}`),
  createNote: (n: { slug: string; title: string; body: string; tags: string[]; area: string }) =>
    call<Note>("POST", "/api/notes", n),
  updateNote: (slug: string, n: { title: string; body: string; tags: string[]; area: string; version: number }) =>
    call<Note>("PUT", `/api/notes/${enc(slug)}`, n),
  deleteNote: (slug: string, version: number) => call<void>("DELETE", `/api/notes/${enc(slug)}?version=${version}`),

  servers: () => call<Server[]>("GET", "/api/servers"),
  putServer: (name: string, s: ServerInput) => call<{ name: string }>("PUT", `/api/servers/${enc(name)}`, s),
  removeServer: (name: string) => call<void>("DELETE", `/api/servers/${enc(name)}`),
  testServer: (name: string) => call<TestResult>("POST", `/api/servers/${enc(name)}/test`, {}),
  serverDefaults: () => call<{ headless: Headless }>("GET", "/api/server-defaults"),
  setServerDefaults: (headless: Headless) => call<{ headless: Headless }>("PUT", "/api/server-defaults", { headless }),
  setServerHeadless: (name: string, headless: Headless) =>
    call<{ name: string; headless: Headless }>("PUT", `/api/servers/${enc(name)}/headless`, { headless }),

  library: (kind: Kind) => call<ItemSummary[]>("GET", `/api/library/${kind}s`),
  item: (kind: Kind, name: string) => call<Item>("GET", lib(kind, name)),
  createItem: (kind: Kind, name: string, f: ItemFields) => call<Item>("POST", `/api/library/${kind}s`, { name, ...f }),
  updateItem: (kind: Kind, name: string, f: ItemFields & { version: number }) => call<Item>("PUT", lib(kind, name), f),
  deleteItem: (kind: Kind, name: string, force = false) =>
    call<void>("DELETE", `${lib(kind, name)}${force ? "?force=1" : ""}`),
  file: (kind: Kind, name: string, path: string) => call<LibFile>("GET", `${lib(kind, name)}/files/${encPath(path)}`),
  putFile: (kind: Kind, name: string, path: string, f: { content: string; exec: boolean; version: number }) =>
    call<Item>("PUT", `${lib(kind, name)}/files/${encPath(path)}`, f),
  deleteFile: (kind: Kind, name: string, path: string, version: number) =>
    call<Item>("DELETE", `${lib(kind, name)}/files/${encPath(path)}?version=${version}`),
  setServed: (kind: Kind, name: string, served: boolean) => call<Item>("PUT", `${lib(kind, name)}/served`, { served }),
  setTarget: (kind: Kind, name: string, target: Target, enabled: boolean, force = false) =>
    call<Item>("PUT", `${lib(kind, name)}/targets/${target}`, { enabled, force }),
  adopt: (kind: Kind, name: string, target: Target) =>
    call<Item>("POST", `${lib(kind, name)}/targets/${target}/adopt`, {}),
  importLibrary: () => call<ImportResult>("POST", "/api/library/import", {}),
  searchLibrary: (q: string) => call<LibHit[]>("GET", `/api/library/search?q=${enc(q)}&limit=8`),

  proposals: () => call<Proposal[]>("GET", "/api/proposals"),
  accept: (id: number, targets: Target[] = []) => call<Item>("POST", `/api/proposals/${id}/accept`, { targets }),
  dismiss: (id: number) => call<void>("POST", `/api/proposals/${id}/dismiss`, {}),
  history: (kind: Kind, name: string) => call<VersionRef[]>("GET", `${lib(kind, name)}/history`),
  snapshot: (kind: Kind, name: string, v: number) => call<Snapshot>("GET", `${lib(kind, name)}/history/${v}`),
  restore: (kind: Kind, name: string, v: number, current: number) =>
    call<Item>("POST", `${lib(kind, name)}/history/${v}/restore`, { version: current }),
  rendered: async (kind: Kind, name: string, target: Target) => {
    const res = await coreFetch(`${lib(kind, name)}/rendered/${target}`);
    if (!res.ok) throw new ApiError(res.status, (await res.json().catch(() => null))?.error ?? res.statusText, null);
    return res.text();
  },

  access: () => call<CoreAccess>("GET", "/api/access"),
  roomDefaults: () => call<DefaultsView>("GET", "/api/settings/defaults"),
  saveRoomDefaults: (d: RoomDefaults) => call<DefaultsView>("PUT", "/api/settings/defaults", d),
  settings: () => call<SettingsView>("GET", "/api/settings"),
  importSettings: () => call<{ hooks: number }>("POST", "/api/settings/import", {}),
  putHook: (h: Omit<Hook, "id"> & { id?: number }) =>
    h.id ? call<Hook>("PUT", `/api/settings/hooks/${h.id}`, h) : call<Hook>("POST", "/api/settings/hooks", h),
  deleteHook: (id: number) => call<void>("DELETE", `/api/settings/hooks/${id}`),
  putRule: (r: Omit<Rule, "id"> & { id?: number }) =>
    r.id ? call<Rule>("PUT", `/api/settings/rules/${r.id}`, r) : call<Rule>("POST", "/api/settings/rules", r),
  deleteRule: (id: number) => call<void>("DELETE", `/api/settings/rules/${id}`),
};

function lib(kind: Kind, name: string) {
  return `/api/library/${kind}s/${enc(name)}`;
}

function encPath(p: string) {
  return p.split("/").map(enc).join("/");
}

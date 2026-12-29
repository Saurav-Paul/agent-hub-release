import { copyText } from "../lib/clipboard";
// Making rooms and running headless agents in them from the Rooms page.
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  Bot,
  ChevronRight,
  ClipboardCopy,
  ClipboardCheck,
  FileDiff,
  Gauge,
  LogIn,
  LogOut,
  RotateCcw,
  ScrollText,
  Square,
  Undo2,
  SquareTerminal,
  Users,
} from "lucide-react";
import {
  api,
  type AgentKind,
  type AgentLogEntry,
  type HeadlessAccess,
  type Room,
  type RoomMember,
  type TeamPreset,
  type TurnChanges,
  type Undone,
} from "../lib/api";
import { keys, useRoomDefaults } from "../lib/queries";
import { draftAgent, freeName, limits } from "../lib/roomDefaults";
import { useAgentLog } from "../lib/useAgentLog";
import { cn, relTime } from "../lib/util";
import { Loading } from "../components/states";
import { Button, Segmented } from "../components/ui";
import { LoadError } from "../components/ListPane";
import { Sheet } from "../components/Sheet";

export const field =
  "w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-body outline-none focus:border-accent disabled:opacity-60";

export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <label className="flex min-w-0 flex-col gap-1.5">
      <span className="text-meta font-medium text-ink-2">{label}</span>
      {children}
      {hint && <span className="text-meta leading-relaxed text-ink-3">{hint}</span>}
    </label>
  );
}

/** 1234567 → 1.2M, for counts in tight spaces. */
function shortCount(n: number) {
  return new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 }).format(n);
}

/** A cost on the card: cents, and below a cent as such. */
function dollars(n: number) {
  return n < 0.01 ? "<$0.01" : `$${n.toFixed(2)}`;
}

/** What a headless member's turns used, in full, with its caps. */
function usage(m: RoomMember) {
  const turns = `${m.turns ?? 0} ${m.turns === 1 ? "turn" : "turns"}`;
  const cost = m.cost ? `, $${m.cost.toFixed(4)}` : "";
  const caps = [
    m.cost_cap ? `$${m.cost_cap.toFixed(2)}` : "",
    m.token_cap ? `${m.token_cap.toLocaleString()} tokens` : "",
  ].filter(Boolean);
  const capped = m.capped ? ". It has reached its cap and takes no turns until you raise it" : "";
  return `${(m.tokens ?? 0).toLocaleString()} tokens${cost} over ${turns}${
    caps.length ? `. Cap: ${caps.join(", ")}` : ""
  }${capped}`;
}

/** The card's short use line: cost (or tokens) against the cap, when there is one. */
function spent(m: RoomMember) {
  // Show whichever cap is closest to binding. Codex reports no cost, so a
  // dollar cap never binds it.
  const byCost = m.kind !== "codex" && m.cost_cap ? (m.cost ?? 0) / m.cost_cap : -1;
  const byTokens = m.token_cap ? (m.tokens ?? 0) / m.token_cap : -1;
  if (byTokens >= 0 && byTokens >= byCost) return `${shortCount(m.tokens ?? 0)} / ${shortCount(m.token_cap!)} tok`;
  if (byCost >= 0) return `${dollars(m.cost ?? 0)} / ${dollars(m.cost_cap!)}`;
  return m.cost ? dollars(m.cost) : m.tokens ? `${shortCount(m.tokens)} tok` : "";
}

/** A cap typed in a field: empty or not above zero is none. */
const capValue = (s: string) => {
  const n = Number(s);
  return Number.isFinite(n) && n > 0 ? n : 0;
};
const capValid = (s: string) => s.trim() === "" || (Number.isFinite(Number(s)) && Number(s) >= 0);
/** Tokens are whole numbers. */
const tokenValid = (s: string) => s.trim() === "" || /^\d+$/.test(s.trim());

/** Settings most adds leave alone, folded away until asked for. */
function Advanced({
  open,
  onToggle,
  summary,
  children,
}: {
  open: boolean;
  onToggle: () => void;
  summary?: string;
  children: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-3">
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={open}
        className="flex items-center gap-1 self-start text-meta font-medium text-ink-3 hover:text-ink-2"
      >
        <ChevronRight size={13} className={cn("transition-transform", open && "rotate-90")} /> Advanced
        {!open && summary && <span className="font-normal text-warn">· {summary}</span>}
      </button>
      {open && children}
    </div>
  );
}

/** The two optional caps, side by side. */
function CapFields({
  cost,
  tokens,
  setCost,
  setTokens,
}: {
  cost: string;
  tokens: string;
  setCost: (v: string) => void;
  setTokens: (v: string) => void;
}) {
  return (
    <Field
      label="Spending caps"
      hint="Optional; empty means no limit. It takes no new turn once its cost or tokens reach a cap, until you raise it. Codex reports tokens only, so give Codex a token cap."
    >
      <div className="grid grid-cols-2 gap-2">
        <div className="relative">
          <span className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-meta text-ink-3">$</span>
          <input
            value={cost}
            onChange={(e) => setCost(e.target.value)}
            inputMode="decimal"
            placeholder="No cost cap"
            aria-label="Cost cap in US dollars"
            className={cn(field, "pl-6", !capValid(cost) && "border-danger")}
          />
        </div>
        <input
          value={tokens}
          onChange={(e) => setTokens(e.target.value)}
          inputMode="numeric"
          placeholder="No token cap"
          aria-label="Token cap"
          className={cn(field, !tokenValid(tokens) && "border-danger")}
        />
      </div>
    </Field>
  );
}

/** Copies the room's join prompt, ready to paste into any agent. */
export function JoinPromptButton({ room, className }: { room: Room; className?: string }) {
  // Also in archived rooms: joining one reopens it.
  if (!room.join_prompt) return null;
  const copy = () => copyText(room.join_prompt!, "Join prompt copied. Paste it into an agent.");
  return (
    <Button size="sm" variant="ghost" className={className} onClick={copy} title={room.join_prompt}>
      <ClipboardCopy size={14} /> Join prompt
    </Button>
  );
}

const shellQuote = (s: string) => `'${s.replace(/'/g, `'\\''`)}'`;

/** The command that opens a headless member's session in a terminal, in the
 * room's folder. Codex gets its sandbox again, as a turn would; Claude Code
 * opens with your own settings. */
const sessionCommand = (room: Room, m: RoomMember) => {
  if (!m.session) return "";
  const open =
    m.kind === "claude"
      ? "claude --resume"
      : `codex resume --sandbox ${m.access === "write" ? "workspace-write" : "read-only"}`;
  return `cd ${shellQuote(room.folder)} && ${open} ${shellQuote(m.session)}`;
};

/** Copies the command that opens a headless member's session in a terminal.
 * Copying changes nothing: while the member is in the room agent-hub still
 * runs its turns, so the safe way is Exit, wait until it has stopped, open
 * it, close the terminal, then Rejoin. What you do there is part of the
 * session its next turn resumes. */
export function OpenInTerminalButton({ room, m, className }: { room: Room; m: RoomMember; className?: string }) {
  const command = sessionCommand(room, m);
  if (!m.headless || m.checker) return null;
  const copy = () =>
    copyText(command, `Command copied: paste it into a terminal to open ${m.name}'s session`, {
      description:
        room.id === "assistant"
          ? "Close the terminal before sending another message in Ask. The next turn can resume this session."
          : m.left_at
            ? `Close the terminal before you Rejoin ${m.name}: its next turn resumes this session, with everything you did in it.`
            : `${m.name} is still in the room, so agent-hub runs its turns when a message reaches it. To work alone: Exit it, wait until it has stopped, open the session, close the terminal, then Rejoin. What you do there is part of its next turn.`,
      duration: 12000,
    });
  return (
    <button
      onClick={copy}
      disabled={!command || (!!m.left_at && m.running)}
      title={
        !command
          ? `${m.name} has no session yet: it gets one with its first turn`
          : m.left_at && m.running
            ? `${m.name} is still stopping its last turn`
            : `Copy: ${command}`
      }
      aria-label={`Copy the command that opens ${m.name}'s session in a terminal`}
      className={cn("rounded p-1 text-ink-3 hover:bg-hover hover:text-accent disabled:opacity-40", className)}
    >
      <SquareTerminal size={13} />
    </button>
  );
}

const kindOptions: { value: AgentKind; label: string }[] = [
  { value: "claude", label: "Claude Code" },
  { value: "codex", label: "Codex" },
];
const accessOptions: { value: HeadlessAccess; label: string; title: string }[] = [
  { value: "read", label: "Read", title: "Room tools, read files, git status/diff/log" },
  { value: "write", label: "Write", title: "Also edit files and run commands, without approval" },
];

/** Adds an agent that agent-hub runs without a pane (claude -p or codex exec). */
export function AddAgentButton({ room, roles, className }: { room: Room; roles: string[]; className?: string }) {
  const [open, setOpen] = useState(false);
  const defaults = useRoomDefaults();
  const [kind, setKind] = useState<AgentKind>("claude");
  const [name, setName] = useState("");
  const [role, setRole] = useState("");
  const [review, setReview] = useState(false);
  const [access, setAccess] = useState<HeadlessAccess>("read");
  const [model, setModel] = useState("");
  const [task, setTask] = useState("");
  const [costCap, setCostCap] = useState("");
  const [tokenCap, setTokenCap] = useState("");
  const [mode, setMode] = useState<"one" | "team">("one");
  const [advanced, setAdvanced] = useState(false);
  const [preset, setPreset] = useState("");
  const [busy, setBusy] = useState(false);
  const qc = useQueryClient();
  const presets = useQuery({
    queryKey: ["team-presets"],
    queryFn: api.teamPresets,
    enabled: open,
    staleTime: Infinity,
  });
  const models = useQuery({
    queryKey: ["agent-models"],
    queryFn: api.agentModels,
    enabled: open,
    staleTime: 60 * 60 * 1000,
  });
  // Also in archived rooms: adding an agent opens the room again.
  // Every opening is a fresh form, so one agent's access or role never carries to the next.
  const start = () => {
    const d = defaults.data?.defaults;
    if (!d) {
      void defaults.refetch();
      toast.error("Room defaults couldn’t load. Try again.");
      return;
    }
    const a = draftAgent(d, roles);
    setKind(a.kind);
    setName(freeName(room.members));
    setRole(a.role);
    setAccess(d.access);
    setReview(false);
    setModel(a.model ?? "");
    setTask(d.task);
    setCostCap(a.cost_cap ? String(a.cost_cap) : "");
    setTokenCap(a.token_cap ? String(a.token_cap) : "");
    setMode("one");
    setPreset(d.team);
    setAdvanced(false);
    setOpen(true);
  };
  // A name stays with its member after it leaves: one that left comes back with Rejoin, not as a new agent.
  const same = room.members.find((m) => m.name.toLowerCase() === name.trim().toLowerCase());
  const taken = !!same;
  // As the server takes names: 1–20 letters or digits, with _ and - after the first.
  const valid = /^[\p{L}\p{N}][\p{L}\p{N}_-]{0,19}$/u.test(name.trim());
  const capsOk = capValid(costCap) && tokenValid(tokenCap);
  const team = (presets.data ?? []).find((p) => p.id === preset);
  const ready = capsOk && (mode === "one" ? valid && !taken : !!team);
  const caps = {
    ...(capValue(costCap) ? { cost_cap: capValue(costCap) } : {}),
    ...(capValue(tokenCap) ? { token_cap: capValue(tokenCap) } : {}),
  };
  const add = async () => {
    if (!ready || busy) return;
    setBusy(true);
    try {
      const r =
        mode === "team"
          ? await api.addTeam(room.id, { preset, ...(task.trim() ? { task: task.trim() } : {}), ...caps })
          : await api.addAgent(room.id, {
              name: name.trim(),
              kind,
              access,
              ...(access === "write" && review ? { review_turns: true } : {}),
              ...(role ? { role } : {}),
              ...(model.trim() ? { model: model.trim() } : {}),
              ...(task.trim() ? { task: task.trim() } : {}),
              ...caps,
            });
      qc.setQueryData(keys.room(room.id), (old: { room: Room } | undefined) => (old ? { ...old, room: r } : old));
      await qc.invalidateQueries({ queryKey: keys.rooms });
      toast.success(
        mode === "team"
          ? `${team!.title}: ${team!.agents.length} agents joined and are starting`
          : `${name.trim()} joined and is starting its first turn`,
      );
      setOpen(false);
      setName("");
      setModel("");
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        className={className}
        onClick={start}
        disabled={defaults.isPending}
        title="Add an agent that runs without a pane"
      >
        <Bot size={14} /> Add agent
      </Button>
      <Sheet
        open={open}
        onClose={() => setOpen(false)}
        title="Add a headless agent"
        subtitle={
          mode === "team"
            ? "Each agent starts a turn when added. Caps apply to each agent."
            : "Runs without a pane. " +
              (access === "write" ? "Can change files. " : "Read only. ") +
              ([
                kind === "claude" && capValue(costCap) ? "$" + costCap + " cap" : "",
                capValue(tokenCap) ? Number(tokenCap).toLocaleString() + " tokens" : "",
              ]
                .filter(Boolean)
                .join(" · ") || "No caps")
        }
        footer={
          <>
            <Button variant="ghost" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button variant="primary" onClick={add} disabled={!ready || busy}>
              {mode === "team" ? "Add team" : "Add to room"}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-4 px-4 py-5 sm:px-6">
          <Segmented
            value={mode}
            onChange={(next) => {
              if (next === mode || !defaults.data) return;
              setMode(next);
              const d = defaults.data.defaults;
              setCostCap((next === "team" || kind === "claude") && d.cost_cap ? String(d.cost_cap) : "");
              setTokenCap((next === "team" || kind === "codex") && d.token_cap ? String(d.token_cap) : "");
            }}
            options={[
              { value: "one", label: "One agent" },
              { value: "team", label: "A team" },
            ]}
          />
          {mode === "team" ? (
            presets.isLoading ? (
              <Loading what="teams" />
            ) : presets.isError ? (
              <LoadError what="teams" retry={() => presets.refetch()} />
            ) : !presets.data?.length ? (
              <p className="text-body text-ink-2">No teams available. Add one agent at a time.</p>
            ) : (
              <TeamPicker presets={presets.data} value={preset} onChange={setPreset} roles={roles} />
            )
          ) : (
            <>
              <Field label="Operator">
                <Segmented
                  value={kind}
                  onChange={(next) => {
                    if (next === kind || !defaults.data) return;
                    const nextAgent = limits(defaults.data.defaults, next);
                    setKind(next);
                    setModel(nextAgent.model);
                    setCostCap(nextAgent.cost_cap ? String(nextAgent.cost_cap) : "");
                    setTokenCap(nextAgent.token_cap ? String(nextAgent.token_cap) : "");
                  }}
                  options={kindOptions}
                />
              </Field>
              <Field
                label="Name"
                hint={
                  same ? (
                    <span className="text-danger">
                      {same.left_at
                        ? `${same.name} left this room${
                            same.headless && !same.checker ? ": bring it back with Rejoin" : ""
                          }. Pick another name.`
                        : "Someone in the room has this name."}
                    </span>
                  ) : (
                    "Use up to 20 letters or digits. Hyphens and underscores are allowed after the first character."
                  )
                }
              >
                <input
                  autoFocus
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  onKeyDown={(e) => e.key === "Enter" && add()}
                  placeholder="Pip"
                  className={field}
                />
              </Field>
              <Field label="Role" hint="Choose an agent from your library to set its role.">
                <select value={role} onChange={(e) => setRole(e.target.value)} className={field}>
                  <option value="">No role</option>
                  {roles.map((r) => (
                    <option key={r} value={r}>
                      {r}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Access" hint={accessOptions.find((a) => a.value === access)!.title}>
                <Segmented value={access} onChange={setAccess} options={accessOptions} />
              </Field>
              {access === "write" && (
                <label className="flex items-center gap-2 text-body">
                  <input type="checkbox" checked={review} onChange={(e) => setReview(e.target.checked)} />
                  Pause for my review after each turn
                </label>
              )}
              <Field
                label="Model"
                hint={models.isError ? "Model list unavailable. You can still use the default." : undefined}
              >
                <select value={model} onChange={(e) => setModel(e.target.value)} className={field}>
                  <option value="">Default model</option>
                  {model && !models.data?.[kind]?.includes(model) && (
                    <option value={model}>
                      {model}
                      {models.isSuccess ? " (unavailable)" : ""}
                    </option>
                  )}
                  {(models.data?.[kind] ?? []).map((m) => (
                    <option key={m} value={m}>
                      {m}
                    </option>
                  ))}
                </select>
              </Field>
            </>
          )}
          <Field
            label="First task"
            hint={
              mode === "team"
                ? "Optional. The team receives this message before its first turn."
                : "Optional. The agent receives this message before its first turn."
            }
          >
            <textarea
              value={task}
              onChange={(e) => setTask(e.target.value)}
              rows={4}
              placeholder="Review the changes in internal/rooms and report what is wrong."
              className={cn(field, "resize-y leading-relaxed")}
            />
          </Field>
          <Advanced
            open={advanced}
            onToggle={() => setAdvanced((a) => !a)}
            summary={
              [costCap.trim() ? "$" + costCap : "", tokenCap.trim() ? tokenCap + " tokens" : ""]
                .filter(Boolean)
                .join(" · ") || "No caps"
            }
          >
            <CapFields cost={costCap} tokens={tokenCap} setCost={setCostCap} setTokens={setTokenCap} />
          </Advanced>
        </div>
      </Sheet>
    </>
  );
}

/** The preset teams, as cards: who is in each, by operator, role and access. */
function TeamPicker({
  presets,
  value,
  onChange,
  roles,
}: {
  presets: TeamPreset[];
  value: string;
  onChange: (id: string) => void;
  roles: string[];
}) {
  return (
    <Field label="Team" hint="Each agent gets an available name. You can change its role later.">
      <div className="flex flex-col gap-2" role="radiogroup">
        {presets.map((p) => {
          // A role missing from the library would be refused when adding.
          const missing = p.agents.map((a) => a.role).filter((r) => !roles.some((x) => x.toLowerCase() === r));
          return (
            <button
              key={p.id}
              type="button"
              role="radio"
              aria-checked={value === p.id}
              disabled={missing.length > 0}
              onClick={() => onChange(p.id)}
              className={cn(
                "flex flex-col gap-1.5 rounded-lg border px-3 py-2.5 text-left disabled:opacity-50",
                value === p.id ? "border-accent bg-accent-soft" : "border-line hover:bg-raised",
              )}
            >
              <span className="flex items-center gap-1.5 text-body font-semibold">
                <Users size={13} /> {p.title}
              </span>
              <span className="text-meta leading-relaxed text-ink-2">{p.description}</span>
              <span className="flex flex-wrap gap-1.5 text-micro text-ink-3">
                {p.agents.map((a, i) => (
                  <span key={i} className="rounded bg-raised px-1.5 py-px">
                    {a.kind === "claude" ? "Claude" : "Codex"} · {a.role} · {a.access}
                  </span>
                ))}
              </span>
              {missing.length > 0 && (
                <span className="text-micro text-danger">Needs {missing.join(", ")} in the library</span>
              )}
            </button>
          );
        })}
      </div>
    </Field>
  );
}

/** Sets, raises or clears a headless member's caps. */
/** Getting a stuck headless member going: run it again, on another model, or hand its task on. */
function RecoverSheet({
  room,
  m,
  onClose,
  onChange,
}: {
  room: Room;
  m: RoomMember;
  onClose: () => void;
  onChange: () => void;
}) {
  // Mounted only while open, so it starts from the member as it is now.
  const [how, setHow] = useState<"retry" | "model" | "handoff">("retry");
  const [model, setModel] = useState("");
  const others = room.members.filter((x) => !x.left_at && x.name.toLowerCase() !== m.name.toLowerCase());
  const [to, setTo] = useState(others[0]?.name ?? "");
  const [cost, setCost] = useState(m.cost_cap ? String(m.cost_cap) : "");
  const [tokens, setTokens] = useState(m.token_cap ? String(m.token_cap) : "");
  const [busy, setBusy] = useState(false);
  const models = useQuery({ queryKey: ["agent-models"], queryFn: api.agentModels, staleTime: 60 * 60 * 1000 });
  const suggestions = (models.data?.[m.kind] ?? []).filter((x) => x !== m.model);
  const capsChanged =
    cost !== (m.cost_cap ? String(m.cost_cap) : "") || tokens !== (m.token_cap ? String(m.token_cap) : "");
  const ok =
    how === "handoff"
      ? !!to
      : capValid(cost) && tokenValid(tokens) && (how === "retry" || (!!model.trim() && model.trim() !== m.model));
  const go = async () => {
    setBusy(true);
    try {
      await api.recoverAgent(room.id, m.name, {
        action: how,
        ...(how === "model" ? { model: model.trim() } : {}),
        ...(how === "handoff" ? { to } : {}),
        ...(how !== "handoff" && capsChanged ? { cost_cap: capValue(cost), token_cap: capValue(tokens) } : {}),
      });
      onChange();
      onClose();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet
      open
      onClose={onClose}
      title={`Recover ${m.name}`}
      subtitle={
        m.capped ? `It reached its cap: ${usage(m)}.` : m.last_error ? `Its last turn failed: ${m.last_error}` : ""
      }
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" onClick={go} disabled={busy || !ok}>
            {how === "handoff" ? `Hand to ${to || "…"}` : how === "model" ? "Retry on this model" : "Retry"}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4 px-4 py-5 sm:px-6">
        <Segmented
          value={how}
          onChange={setHow}
          options={[
            { value: "retry", label: "Retry", title: "Run it again with the same task" },
            { value: "model", label: "Another model", title: "Change its model, then run it again" },
            { value: "handoff", label: "Hand to…", title: "Give its unfinished task to another member" },
          ]}
        />
        {how === "model" && (
          <Field label="Model" hint={m.model ? `It has ${m.model} now.` : "It uses the operator's default now."}>
            <select autoFocus value={model} onChange={(e) => setModel(e.target.value)} className={field}>
              <option value="" disabled>
                {models.isLoading
                  ? "Loading models…"
                  : suggestions.length
                    ? "Choose a model"
                    : "No other models available"}
              </option>
              {suggestions.map((x) => (
                <option key={x} value={x}>
                  {x}
                </option>
              ))}
            </select>
          </Field>
        )}
        {how !== "handoff" && m.capped && (
          <CapFields cost={cost} tokens={tokens} setCost={setCost} setTokens={setTokens} />
        )}
        {how === "handoff" &&
          (others.length ? (
            <Field
              label="Hand to"
              hint={`Posts the latest message to ${m.name} that it has not marked done, to this member, from you.`}
            >
              <select value={to} onChange={(e) => setTo(e.target.value)} className={field}>
                {others.map((x) => (
                  <option key={x.name} value={x.name}>
                    {x.name}
                    {x.headless ? " (headless)" : ""}
                  </option>
                ))}
              </select>
            </Field>
          ) : (
            <p className="text-meta text-ink-3">There is nobody else in the room to hand it to.</p>
          ))}
      </div>
    </Sheet>
  );
}

function CapSheet({
  room,
  m,
  open,
  onClose,
  onChange,
}: {
  room: Room;
  m: RoomMember;
  open: boolean;
  onClose: () => void;
  onChange: () => void;
}) {
  // Mounted only while open, so the fields start from the caps it has now.
  const [cost, setCost] = useState(m.cost_cap ? String(m.cost_cap) : "");
  const [tokens, setTokens] = useState(m.token_cap ? String(m.token_cap) : "");
  const [busy, setBusy] = useState(false);
  const save = async (c: number, t: number) => {
    setBusy(true);
    try {
      await api.setAgentCap(room.id, m.name, c, t);
      onChange();
      onClose();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const ok = capValid(cost) && tokenValid(tokens);
  return (
    <Sheet
      open={open}
      onClose={onClose}
      title={`${m.name}'s caps`}
      subtitle={`So far: ${usage(m)}.`}
      footer={
        <>
          <Button variant="ghost" onClick={() => save(0, 0)} disabled={busy || (!m.cost_cap && !m.token_cap)}>
            Remove caps
          </Button>
          <Button variant="primary" onClick={() => save(capValue(cost), capValue(tokens))} disabled={busy || !ok}>
            Save
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4 px-4 py-5 sm:px-6">
        <CapFields cost={cost} tokens={tokens} setCost={setCost} setTokens={setTokens} />
      </div>
    </Sheet>
  );
}

function ReviewSheet({
  room,
  m,
  onClose,
  onChange,
}: {
  room: Room;
  m: RoomMember;
  onClose: () => void;
  onChange: () => void;
}) {
  // A refresh while reading the log must never retarget an approval.
  const [pending] = useState(m.pending_review);
  const [enabled] = useState(m.review_turns);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const stale = pending !== m.pending_review || enabled !== m.review_turns;
  const disabled = busy || stale || m.running || room.status !== "open";
  const decide = async (action: "enable" | "disable" | "approve" | "reject") => {
    if (disabled) return;
    setBusy(true);
    try {
      await api.reviewTurn(room.id, m.name, { action, pending, note: action === "reject" ? note.trim() : undefined });
      onClose();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
      onChange();
    }
  };
  return (
    <Sheet
      open
      onClose={onClose}
      width={pending ? 720 : 460}
      title={m.name + " · Turn review"}
      subtitle={
        pending
          ? "Approval allows the next wake. Requesting changes sends a message to the agent. Both leave files as they are."
          : "Pause after each turn so you can review changes before the agent continues."
      }
      footer={
        pending ? (
          <>
            <Button disabled={disabled} onClick={() => decide("reject")}>
              Request changes
            </Button>
            <Button variant="primary" disabled={disabled} onClick={() => decide("approve")}>
              Approve
            </Button>
          </>
        ) : (
          <Button variant="primary" disabled={disabled} onClick={() => decide(enabled ? "disable" : "enable")}>
            {enabled ? "Disable review" : "Enable review"}
          </Button>
        )
      }
    >
      <div className="flex h-full flex-col">
        {(stale || m.running) && (
          <p className="px-6 py-4 text-body text-warn">
            {stale
              ? "This turn has changed. Reopen review to see the latest turn."
              : "Wait for this turn to finish before changing review settings."}
          </p>
        )}
        {pending ? (
          <>
            <div className="min-h-36 flex-1">
              <AgentLog roomId={room.id} name={m.name} />
            </div>
            <div className="border-t border-line px-6 py-4">
              <Field label="Feedback for requested changes (optional)">
                <textarea className={field} rows={2} value={note} onChange={(e) => setNote(e.target.value)} />
              </Field>
            </div>
          </>
        ) : (
          <p className="px-6 py-4 text-body">
            {enabled
              ? "Review is on. New messages wait until you approve the turn or request changes."
              : "Review is off. This agent can respond to new messages automatically."}
          </p>
        )}
      </div>
    </Sheet>
  );
}

/** Stop, exit and log controls on a headless member in the room. */
export function HeadlessControls({ room, m, onChange }: { room: Room; m: RoomMember; onChange: () => void }) {
  const [log, setLog] = useState(false);
  const [reviewOpen, setReviewOpen] = useState(false);
  const [capOpen, setCapOpen] = useState(false);
  const [recover, setRecover] = useState(false);
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const t = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(t);
  }, [armed]);
  const open = room.status === "open";
  const act = (p: Promise<unknown>) => p.then(onChange, (e: Error) => toast.error(e.message));
  const buttons = (
    <>
      <IconButton onClick={() => setLog(true)} title="What it did: its turn log">
        <ScrollText size={12} /> Log
      </IconButton>
      {open && (
        <IconButton
          onClick={() => setCapOpen(true)}
          title={m.capped ? "It has reached its cap: raise or remove it" : "Set a cost or token cap"}
        >
          <Gauge size={12} className={cn(m.capped && "text-warn")} /> {m.capped ? "Raise cap" : "Cap"}
        </IconButton>
      )}
      {open && m.access === "write" && (
        <IconButton
          onClick={() => setReviewOpen(true)}
          title={
            m.pending_review
              ? "Review this turn to let the agent continue"
              : m.review_turns
                ? "Turn review is on"
                : "Set up turn review"
          }
        >
          <ClipboardCheck size={12} className={cn(m.pending_review ? "text-warn" : m.review_turns && "text-accent")} />
          {m.pending_review ? <span className="font-medium text-warn">Review</span> : "Review"}
        </IconButton>
      )}
      {reviewOpen && <ReviewSheet room={room} m={m} onClose={() => setReviewOpen(false)} onChange={onChange} />}
      {open && !m.running && (m.last_error || m.capped) && (
        <IconButton onClick={() => setRecover(true)} title="Retry it, retry on another model, or hand its task on">
          <RotateCcw size={12} className="text-warn" /> Recover
        </IconButton>
      )}
      {open && m.running && (
        <IconButton onClick={() => act(api.stopAgent(room.id, m.name))} title="End the turn in progress">
          <Square size={11} /> Stop
        </IconButton>
      )}
      {open && (
        <IconButton
          danger={armed}
          onClick={() => (armed ? act(api.exitAgent(room.id, m.name)) : setArmed(true))}
          title={armed ? "Click again to take it out of the room" : "End any turn and take it out of the room"}
        >
          <LogOut size={12} /> {armed ? "Confirm" : "Exit"}
        </IconButton>
      )}
      <AgentLogSheet room={room} name={m.name} open={log} onClose={() => setLog(false)} />
      {recover && <RecoverSheet room={room} m={m} onClose={() => setRecover(false)} onChange={onChange} />}
      {capOpen && <CapSheet room={room} m={m} open onClose={() => setCapOpen(false)} onChange={onChange} />}
    </>
  );
  const changes = m.last_changes;
  const summary = changes && (
    <button
      type="button"
      onClick={() => setLog(true)}
      title="Open the turn log to see what changed in the shared folder"
      className="flex items-center gap-1 text-micro whitespace-nowrap text-ink-2 hover:underline"
    >
      <FileDiff size={12} />
      {changes.files} {changes.files === 1 ? "file" : "files"}
      <span className="font-mono text-ok">+{changes.add}</span>
      <span className="font-mono text-danger">-{changes.del}</span>
    </button>
  );
  return (
    <>
      <div className="mt-1 flex items-center gap-1 text-micro text-ink-3">
        <span
          className="shrink-0 rounded bg-raised px-1 py-px font-medium whitespace-nowrap"
          title={accessOptions.find((a) => a.value === (m.access ?? "read"))!.title}
        >
          headless · {m.access ?? "read"}
        </span>
        {m.model && (
          <span className="ml-auto min-w-0 truncate font-mono" title={m.model}>
            {m.model}
          </span>
        )}
      </div>
      {summary && <div className="mt-1">{summary}</div>}
      {m.last_error && (
        <p className="mt-1 line-clamp-3 text-micro break-words text-danger" title={m.last_error}>
          {m.last_error}
        </p>
      )}
      {m.pending_review && <p className="mt-1 text-micro text-warn">Paused for your review</p>}
      <div className="mt-1.5 flex flex-wrap items-center gap-1">
        {buttons}
        <span
          className={cn(
            "ml-auto shrink-0 text-micro whitespace-nowrap",
            m.capped ? "font-medium text-warn" : "text-ink-3",
          )}
          title={usage(m)}
        >
          {m.capped ? "At cap" : `${m.turns ?? 0} ${m.turns === 1 ? "turn" : "turns"}`}
          {spent(m) && ` · ${spent(m)}`}
        </span>
      </div>
    </>
  );
}

/** Bringing back a headless member that left: same session, and it starts a turn. */
export function RejoinButton({ room, m, onChange }: { room: Room; m: RoomMember; onChange: () => void }) {
  const [log, setLog] = useState(false);
  // Only the latest entry for a name is the one that left; a name back in the room cannot rejoin.
  const back = room.members.some((x) => !x.left_at && x.name.toLowerCase() === m.name.toLowerCase());
  if (!m.headless) return null;
  return (
    <span className="flex items-center gap-0.5">
      <IconButton onClick={() => setLog(true)} title="What it did: its turn log">
        <ScrollText size={11} />
      </IconButton>
      <OpenInTerminalButton room={room} m={m} />
      {m.running ? (
        <span className="text-ink-3" title="It left; its last turn is still ending">
          stopping…
        </span>
      ) : (
        // Archived rooms too: rejoining reopens the room.
        !back &&
        !m.checker && (
          <IconButton
            onClick={() => api.rejoinAgent(room.id, m.name).then(onChange, (e: Error) => toast.error(e.message))}
            title="Back into the room, same session; it starts a turn"
          >
            <LogIn size={11} /> Rejoin
          </IconButton>
        )
      )}
      <AgentLogSheet room={room} name={m.name} open={log} onClose={() => setLog(false)} />
    </span>
  );
}

function IconButton({
  onClick,
  title,
  danger,
  disabled,
  children,
}: {
  onClick: () => void;
  title: string;
  danger?: boolean;
  disabled?: boolean;
  children: ReactNode;
}) {
  return (
    <button
      onClick={onClick}
      title={title}
      disabled={disabled}
      className={cn(
        "flex items-center gap-1 rounded px-1.5 py-0.5 text-micro disabled:opacity-50",
        danger ? "bg-danger/10 font-medium text-danger" : "text-ink-3 hover:bg-raised hover:text-ink-2",
      )}
    >
      {children}
    </button>
  );
}

const entryStyle: Record<AgentLogEntry["type"], string> = {
  turn: "mt-3 border-t border-line pt-2 text-meta font-medium text-ink-3",
  text: "text-ink",
  tool: "font-mono text-meta text-codex",
  result: "text-ok",
  error: "text-danger",
  changes: "",
  undone: "text-meta text-warn",
};

/** Why a turn's record cannot restore its files exactly, as the server decides. */
function notUndoable(c: TurnChanges): string {
  if (!c.files.length) return "nothing recorded";
  if (c.clipped || c.more) return "the turn changed more than its log keeps";
  if (!c.exact) return "this record cannot restore the files byte for byte";
  if (c.others?.length) return `${c.others.join(", ")} also worked in the folder during the turn`;
  const f = c.files.find((f) => f.binary || f.large || f.before_unknown);
  if (f)
    return `${f.path} ${
      f.binary ? "is binary" : f.large ? "was not compared" : "had uncommitted changes that were not kept"
    }`;
  return "";
}

function parseUndone(text: string): Undone | null {
  try {
    return JSON.parse(text) as Undone;
  } catch {
    return null;
  }
}

/** Two clicks put back the files a turn changed. */
function UndoTurn({ c, undo }: { c: TurnChanges; undo: UndoTarget }) {
  const [armed, setArmed] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const t = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(t);
  }, [armed]);
  if (undo.done) {
    return <p className="border-t border-line px-3 py-1.5 text-meta text-ink-3">Undone: these files were put back.</p>;
  }
  const why = notUndoable(c) || (undo.running ? "wait for the turn to finish" : "");
  const run = () => {
    setBusy(true);
    api
      .undoTurn(undo.roomId, undo.name, undo.n)
      .then(
        (u) => toast.success(`Put back ${u.files.length} ${u.files.length === 1 ? "file" : "files"}`),
        (e: Error) => toast.error(e.message),
      )
      .finally(() => {
        setBusy(false);
        setArmed(false);
      });
  };
  return (
    <div className="flex flex-wrap items-center gap-2 border-t border-line px-3 py-1.5 text-meta text-ink-3">
      <span className="min-w-0 flex-1">
        {why
          ? `Can't undo: ${why}.`
          : "Undo puts these files back the way the turn found them. Commits, staged changes and other files stay as they are."}
      </span>
      {!why && (
        <IconButton
          danger={armed}
          disabled={busy}
          onClick={() => (armed ? run() : setArmed(true))}
          title={armed ? "Click again to put the files back" : "Put these files back the way the turn found them"}
        >
          <Undo2 size={12} /> {armed ? "Confirm" : "Undo"}
        </IconButton>
      )}
    </div>
  );
}

type UndoTarget = { roomId: string; name: string; n: number; done: boolean; running: boolean };

/** The patch of one file: the part of a turn's patch about it. */
function filePatch(patch: string, path: string) {
  const parts = patch.split(/^(?=diff --git )/m);
  return parts.find((p) => p.startsWith(`diff --git a/${path} `) || p.startsWith(`diff --git b/${path} `)) ?? "";
}

const lineStyle = (l: string) =>
  l.startsWith("+") && !l.startsWith("+++")
    ? "bg-ok/10 text-ok"
    : l.startsWith("-") && !l.startsWith("---")
      ? "bg-danger/10 text-danger"
      : l.startsWith("@@")
        ? "text-codex"
        : "text-ink-3";

/** What a writing member's turn changed: files with counts, each opening its diff. */
function ChangesView({ text, undo }: { text: string; undo?: UndoTarget }) {
  const [open, setOpen] = useState<string | null>(null);
  let c: TurnChanges;
  try {
    c = JSON.parse(text) as TurnChanges;
  } catch {
    return null;
  }
  c.files ??= [];
  const total = c.files.length + (c.more ?? 0);
  const add = c.files.reduce((n, f) => n + f.add, 0);
  const del = c.files.reduce((n, f) => n + f.del, 0);
  return (
    <div className="my-1.5 rounded-lg border border-line bg-bg whitespace-normal">
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-1.5 text-meta font-medium text-ink-2">
        <FileDiff size={13} />
        Changed {total} {total === 1 ? "file" : "files"}
        <span className="font-mono text-ok">+{add}</span>
        <span className="font-mono text-danger">-{del}</span>
      </div>
      {!!c.others?.length && (
        <p className="border-b border-line px-3 py-1.5 text-meta text-warn">
          {c.others.join(", ")} {c.others.length === 1 ? "was" : "were"} also active in this folder during the turn, so
          some of these changes may be theirs.
        </p>
      )}
      <ul className="py-1">
        {c.files.map((f) => {
          const diff = f.large || f.binary ? "" : filePatch(c.patch, f.path);
          return (
            <li key={f.path}>
              <button
                type="button"
                disabled={!diff}
                onClick={() => setOpen(open === f.path ? null : f.path)}
                className="flex w-full items-center gap-2 px-3 py-0.5 text-left font-mono text-meta hover:bg-panel disabled:hover:bg-transparent"
              >
                <ChevronRight
                  size={12}
                  className={cn("shrink-0 transition-transform", open === f.path && "rotate-90", !diff && "invisible")}
                />
                <span className="min-w-0 flex-1 truncate" title={f.path}>
                  {f.path}
                </span>
                <span className="shrink-0 text-ink-3">{f.status}</span>
                {f.binary ? (
                  <span className="shrink-0 text-ink-3">binary</span>
                ) : f.large ? (
                  <span className="shrink-0 text-ink-3">not compared</span>
                ) : (
                  <span className="shrink-0">
                    <span className="text-ok">+{f.add}</span> <span className="text-danger">-{f.del}</span>
                  </span>
                )}
              </button>
              {f.before_unknown && (
                <p className="px-8 text-micro text-ink-3">
                  It already had large uncommitted changes, so this is compared with its last staged version.
                </p>
              )}
              {open === f.path && diff && (
                <pre className="mx-3 my-1 max-h-96 overflow-auto rounded border border-line bg-panel py-1 font-mono text-micro leading-snug">
                  {diff
                    .split("\n")
                    .slice(1)
                    .map((l, i) => (
                      <div key={i} className={cn("px-2 whitespace-pre", lineStyle(l))}>
                        {l || " "}
                      </div>
                    ))}
                </pre>
              )}
            </li>
          );
        })}
      </ul>
      {(!!c.more || c.clipped) && (
        <p className="border-t border-line px-3 py-1.5 text-meta text-ink-3">
          {c.more ? `${c.more} more ${c.more === 1 ? "file" : "files"} not listed. ` : ""}
          {c.clipped ? "The diff was cut short, so later files may show no lines." : ""}
        </p>
      )}
      {undo && <UndoTurn c={c} undo={undo} />}
    </div>
  );
}

/** A headless member's turn log, in a sheet. */
function AgentLogSheet({
  room,
  name,
  open,
  onClose,
}: {
  room: Room;
  name: string;
  open: boolean;
  onClose: () => void;
}) {
  return (
    <Sheet open={open} onClose={onClose} width={720} title={`${name} · Turn log`}>
      {/* Mounted only while open, so each opening starts from the first entry. */}
      <AgentLog roomId={room.id} name={name} />
    </Sheet>
  );
}

function AgentLog({ roomId, name }: { roomId: string; name: string }) {
  const log = useAgentLog(roomId, name);
  return <AgentLogView log={log} member={{ roomId, name }} />;
}

// Only the room sheet offers Undo. Session pages show a read-only log.
export function AgentLogView({
  log,
  member,
}: {
  log: ReturnType<typeof useAgentLog>;
  member?: { roomId: string; name: string };
}) {
  const { entries, running, error } = log;
  const box = useRef<HTMLDivElement>(null);
  const atBottom = useRef(true);
  useEffect(() => {
    const el = box.current;
    if (el && atBottom.current) el.scrollTop = el.scrollHeight;
  }, [entries]);

  if (running === undefined && !error && !entries.length) return <Loading what="turn log" className="px-3" />;
  const undone = new Set(entries.flatMap((e) => (e.type === "undone" ? [parseUndone(e.text)?.entry ?? 0] : [])));

  return (
    <div className="flex h-full flex-col">
      <p className="flex items-center gap-1.5 border-b border-line px-3 py-2 text-meta text-ink-2 sm:px-6">
        <span
          className={cn(
            "size-1.5 rounded-full",
            running === undefined || error ? "bg-ink-3" : running ? "animate-pulse bg-accent" : "bg-ok",
          )}
        />
        {error
          ? "Status unavailable"
          : running === undefined
            ? "Checking status…"
            : running
              ? "A turn is running"
              : "Idle"}{" "}
        · {entries.length} {entries.length === 1 ? "entry" : "entries"}
      </p>
      {error && (
        <p role="alert" className="max-h-20 overflow-y-auto px-3 py-1 text-xs wrap-anywhere text-danger sm:px-6">
          {error}
        </p>
      )}
      <div
        ref={box}
        onScroll={(e) => {
          const el = e.currentTarget;
          atBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
        }}
        className="min-h-0 flex-1 overflow-y-auto px-3 py-4 sm:px-6"
      >
        {running !== undefined && entries.length === 0 && !error && (
          <p className="text-meta text-ink-3">Nothing logged yet.</p>
        )}
        {entries.map((e) => (
          <div
            key={e.n}
            className={cn("py-0.5 text-meta leading-relaxed wrap-anywhere whitespace-pre-wrap", entryStyle[e.type])}
          >
            {e.type === "turn" ? (
              <span className="flex items-start gap-2">
                <span className="min-w-0 flex-1 break-words">{e.text || "Turn"}</span>
                <span className="shrink-0 font-normal" title={new Date(e.at).toLocaleString()}>
                  {relTime(e.at)}
                </span>
              </span>
            ) : e.type === "changes" ? (
              <ChangesView
                text={e.text}
                undo={member && { ...member, n: e.n, done: undone.has(e.n), running: !!running }}
              />
            ) : e.type === "undone" ? (
              `The manager undid ${parseUndone(e.text)?.files.length ?? "the"} changed files from an earlier turn.`
            ) : (
              e.text
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

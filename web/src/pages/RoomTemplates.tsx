import { useId, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { BookmarkPlus, Columns2, Plus, SlidersHorizontal, Trash2, UserPlus, X } from "lucide-react";
import { api, ApiError, type Room, type RoomDefaults, type RoomTemplate, type TemplateAgent } from "../lib/api";
import { agentSummary, briefFolder, briefTitle, draftAgent, draftFolder, draftTeam, limits } from "../lib/roomDefaults";
import { keys, useLibrary, useProjects, useRoomDefaults, useTeamPresets } from "../lib/queries";
import { cn } from "../lib/util";
import { ConfirmButton, StateGate } from "../components/states";
import { Button } from "../components/ui";
import { Sheet } from "../components/Sheet";
import { Field, field } from "./RoomAgents";

const blank: RoomTemplate = { title: "", purpose: "", agents: [] };
const templateKey = ["room-templates"];

function isPairTemplate(template: RoomTemplate) {
  return template.agents.some((a) => a.pane);
}

// A pane uses the interactive session's own permissions and model.
function paneAgent({ kind, role }: Pick<TemplateAgent, "kind" | "role">): TemplateAgent {
  return { kind, role, pane: true };
}

export function NewRoomButton({ rooms }: { rooms?: Room[] }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" variant="primary" onClick={() => setOpen(true)} disabled={!rooms} title="Create a room">
        <UserPlus size={14} /> New room
      </Button>
      {open && rooms && <TemplateSheet rooms={rooms} close={() => setOpen(false)} />}
    </>
  );
}

// An archive marks everyone as having left. Seed it with the
// members present at close, excluding those who left before that.
function fromRoom(r: Room): RoomTemplate {
  const lastExit =
    r.status === "archived"
      ? r.members
          .map((m) => m.left_at ?? "")
          .sort()
          .at(-1)
      : undefined;
  return {
    title: r.title,
    purpose: r.task,
    agents: r.members
      .filter((m) => !m.left_at || m.left_at === lastExit)
      .map((m) =>
        m.headless
          ? {
              kind: m.kind,
              role: m.role ?? "",
              access: m.access ?? "read",
              model: m.model,
              cost_cap: m.cost_cap,
              token_cap: m.token_cap,
            }
          : paneAgent({ kind: m.kind, role: m.role ?? "" }),
      ),
  };
}

export function SaveTemplateButton({ room }: { room: Room }) {
  const [initial, setInitial] = useState<RoomTemplate>();
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        title="Save as template"
        aria-label="Save as template"
        onClick={() => setInitial(fromRoom(room))}
      >
        <BookmarkPlus size={14} />
        <span className="hidden max-sm:inline @[830px]:inline">Save as template</span>
      </Button>
      {initial && <TemplateSheet initial={initial} close={() => setInitial(undefined)} />}
    </>
  );
}

type SheetProps = {
  initial?: RoomTemplate;
  rooms?: Room[];
  initialFolder?: string;
  projectTask?: { id: number; folders: string[]; stale: boolean };
  close: () => void;
};

export function TemplateSheet(props: SheetProps) {
  const view = useRoomDefaults();
  const presets = useTeamPresets();
  const { initial, projectTask, rooms, close } = props;
  // Never apply defaults to an existing template or a copy of a room.
  if (initial && !projectTask) return <TemplateEditor {...props} initial={initial} defaults={view.data?.defaults} />;
  if (!view.data || !presets.data)
    return (
      <Sheet open onClose={close} title={rooms || projectTask ? "New room" : "New template"}>
        <div className="p-5">
          <StateGate query={[view, presets]} what="room defaults">
            {null}
          </StateGate>
        </div>
      </Sheet>
    );
  const d = view.data.defaults;
  const preset = presets.data.find((p) => p.id === d.team);
  const draft = draftTeam(d, preset);
  return (
    <TemplateEditor
      {...props}
      defaults={d}
      initial={initial ? { ...initial, agents: draft.agents } : draft}
      initialFolder={rooms ? draftFolder(view.data, rooms) : props.initialFolder}
      presetId={preset?.id ?? ""}
    />
  );
}

function TemplateEditor({
  initial,
  initialFolder,
  projectTask,
  rooms,
  close,
  defaults,
  presetId,
}: SheetProps & { initial: RoomTemplate; defaults?: RoomDefaults; presetId?: string }) {
  const folderList = useId();
  const creating = initialFolder !== undefined;
  const [value, setValue] = useState(initial);
  // A new room starts from one line: what should be done. agent-hub picks
  // the folder, name and team from it; More options shows the full form.
  const [quick, setQuick] = useState(creating && !projectTask && !!rooms);
  const [brief, setBrief] = useState("");
  const [folderTouched, setFolderTouched] = useState(false);
  const projects = useProjects();
  const knownFolders = useMemo(() => {
    const all = [...(projects.data ?? []).flatMap((p) => p.folders), ...(rooms ?? []).map((r) => r.folder)];
    return [...new Set(all.filter((f) => f?.trim()))].slice(0, 30);
  }, [projects.data, rooms]);
  // A preset, template or project supplies a starting name. Only a name
  // typed into this form belongs to the manager, even before agents start.
  const [manualTitle, setManualTitle] = useState(false);
  const [selected, setSelected] = useState(presetId ?? "");
  const [folder, setFolder] = useState(initialFolder ?? "");
  const [busy, setBusy] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const qc = useQueryClient();
  const nav = useNavigate();
  const templates = useQuery({ queryKey: templateKey, queryFn: api.roomTemplates, enabled: creating });
  const presets = useTeamPresets();
  const roles = (useLibrary("agent").data ?? []).map((r) => r.name);
  const models = useQuery({
    queryKey: ["agent-models"],
    queryFn: api.agentModels,
    enabled: value.agents.some((a) => !a.pane),
    staleTime: 3600000,
  });
  const select = (id: string) => {
    const p = presets.data?.find((p) => p.id === id);
    const chosen = p && defaults ? draftTeam(defaults, p) : (templates.data?.find((t) => t.id === id) ?? blank);
    // A board task supplies the brief. Reuse just the team, never a saved first assignment.
    setValue(projectTask ? { ...value, agents: chosen.agents } : chosen);
    if (!projectTask) setManualTitle(false);
    setSelected(id);
  };
  const quickFolder = folderTouched ? folder : briefFolder(brief, folder, projects.data ?? [], rooms ?? []);
  // The brief becomes the room's purpose and the manager's first message,
  // unless a template brought a purpose of its own.
  const fromBrief = (): RoomTemplate => {
    const text = brief.trim();
    const ownPurpose = value.purpose.trim() && value.purpose !== defaults?.purpose;
    return {
      ...value,
      title: manualTitle ? value.title : briefTitle(text) || value.title,
      purpose: ownPurpose ? value.purpose : text,
      task: value.task?.trim() ? value.task.trim() + "\n\n" + text : text,
    };
  };
  const ready = quick
    ? !!brief.trim() && !!quickFolder.trim() && !busy
    : !!(value.title.trim() && value.purpose.trim()) && !busy && !projectTask?.stale;
  const moreOptions = () => {
    if (brief.trim()) setValue(fromBrief());
    setFolder(quickFolder);
    setQuick(false);
  };
  const apply = async (action: "create" | "save" | "delete") => {
    if (busy) return;
    if (action === "delete") {
      if (!value.id) return;
    } else if (!ready || !form.current?.reportValidity()) return;
    setBusy(true);
    try {
      const base = quick ? fromBrief() : value;
      const template = { ...base, agents: base.agents.map((a) => (a.pane ? paneAgent(a) : a)) };
      if (action === "create") {
        const r = await api
          .createRoom({
            ...template,
            manual_title: manualTitle,
            folder: (quick ? quickFolder : folder).trim(),
            project_task: projectTask?.id,
          })
          .catch((error: unknown) => {
            // A team may already be running even if the core could not link the board task.
            const started = error instanceof ApiError && (error.data as { room?: Room } | null)?.room;
            if (!projectTask || !started || !started.id) throw error;
            toast.warning("Room started without a task link", { description: error.message });
            return started;
          });
        if (projectTask) {
          qc.invalidateQueries({ queryKey: keys.projects });
          qc.invalidateQueries({ queryKey: ["digest"] });
        }
        await qc.invalidateQueries({ queryKey: keys.rooms });
        close();
        nav("/rooms/" + r.id);
      } else {
        if (action === "delete" && value.id) {
          await api.deleteRoomTemplate(value.id);
          select("");
          toast.success("Template deleted");
        } else {
          const t = await api.saveRoomTemplate(template);
          setValue(t);
          setSelected(t.id ?? "");
          toast.success("Template saved");
          if (!creating) close();
        }
        await qc.invalidateQueries({ queryKey: templateKey });
        await qc.invalidateQueries({ queryKey: ["room-schedules"] });
      }
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const agents = value.agents;
  const pair = isPairTemplate(value);
  const headless = agents.filter((a) => !a.pane);
  const writers = headless.filter((a) => a.access === "write").length;
  return (
    <Sheet
      open
      onClose={() => {
        if (!busy) close();
      }}
      title={
        projectTask
          ? "Start room for task #" + projectTask.id
          : creating
            ? "New room"
            : value.id
              ? "Edit template"
              : presetId !== undefined
                ? "New template"
                : "Save as template"
      }
      subtitle={
        projectTask
          ? "Choose a team or start with an empty room. Creating the room moves this task to In progress."
          : quick
            ? "Say what should be done. agent-hub picks the folder, team and name; change any before starting."
            : creating
              ? "Choose a template or build a team. Changes apply only to this room unless you save the template."
              : "Keep the purpose and team. Names, sessions, conversation and folder stay with the room."
      }
      footer={
        <div className="flex w-full flex-wrap justify-end gap-2 max-sm:[&>button]:px-2 max-sm:[&>button]:text-meta">
          {projectTask?.stale && !busy && (
            <p role="alert" className="basis-full text-xs text-danger">
              This task changed. Cancel and check the latest version before starting a room.
            </p>
          )}
          <Button variant="ghost" onClick={close} disabled={busy}>
            Cancel
          </Button>
          {quick && (
            <Button variant="subtle" onClick={moreOptions} disabled={busy}>
              <SlidersHorizontal size={14} /> More options
            </Button>
          )}
          {!projectTask && !quick && (
            <Button variant={creating ? "subtle" : "primary"} onClick={() => apply("save")} disabled={!ready}>
              {value.id ? "Update template" : "Save as template"}
            </Button>
          )}
          {creating && (
            <Button
              variant="primary"
              onClick={() => apply("create")}
              disabled={!ready || !(quick ? quickFolder : folder).trim()}
            >
              {quick ? "Start room" : "Create room"}
            </Button>
          )}
        </div>
      }
    >
      <form ref={form} onSubmit={(e) => e.preventDefault()}>
        {quick ? (
          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4 px-4 py-5 sm:px-6">
            <Field label="What should be done?">
              <textarea
                autoFocus
                className={cn(field, "resize-y leading-relaxed")}
                rows={4}
                value={brief}
                onChange={(e) => setBrief(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                    e.preventDefault();
                    void apply("create");
                  }
                }}
                placeholder="Fix the back button in agent-hub rooms, then run the browser tests"
              />
            </Field>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label="Folder" hint={folderTouched ? undefined : "Picked from the projects you name."}>
                <input
                  className={cn(field, "font-mono")}
                  value={quickFolder}
                  onChange={(e) => {
                    setFolderTouched(true);
                    setFolder(e.target.value);
                  }}
                  list={folderList}
                />
                <datalist id={folderList}>
                  {knownFolders.map((path) => (
                    <option key={path} value={path} />
                  ))}
                </datalist>
              </Field>
              <Field label="Team">
                <select className={field} value={selected} onChange={(e) => select(e.target.value)}>
                  <option value="">No agents yet</option>
                  {!!templates.data?.length && (
                    <optgroup label="Saved templates">
                      {templates.data.map((t) => (
                        <option key={t.id} value={t.id}>
                          {t.title}
                          {isPairTemplate(t) && " · Pair"}
                        </option>
                      ))}
                    </optgroup>
                  )}
                  <optgroup label="Built-in teams">
                    {presets.data?.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.title}
                      </option>
                    ))}
                  </optgroup>
                </select>
              </Field>
            </div>
            <Field label="Name" hint={manualTitle ? undefined : "The lead can rename it once work starts."}>
              <input
                className={field}
                value={manualTitle ? value.title : briefTitle(brief)}
                placeholder="From what you wrote"
                onChange={(e) => {
                  setManualTitle(true);
                  setValue({ ...value, title: e.target.value });
                }}
              />
            </Field>
            {agents.length > 0 && (
              <ul className="space-y-1 text-meta text-ink-2" aria-label="Team and limits">
                {agents.map((a, i) => (
                  <li key={i} className={cn("wrap-anywhere", !a.pane && a.access === "write" && "text-warn")}>
                    {agentSummary(a)}
                  </li>
                ))}
              </ul>
            )}
          </fieldset>
        ) : (
          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4 px-4 py-5 sm:px-6">
            {(creating || presetId !== undefined) && (
              <div>
                {(templates.isError || presets.isError) && (
                  <p role="alert" className="mb-2 text-meta text-danger">
                    Some templates couldn’t load. You can still build a team manually.
                  </p>
                )}
                <div className="flex flex-wrap items-end gap-1">
                  <div className="min-w-0 flex-1">
                    <Field label={projectTask ? "Team from template" : creating ? "Template" : "Team"}>
                      <select className={field} value={selected} onChange={(e) => select(e.target.value)}>
                        <option value="">{creating ? "Blank room" : "Blank template"}</option>
                        {creating && !!templates.data?.length && (
                          <optgroup label="Saved templates">
                            {templates.data.map((t) => (
                              <option key={t.id} value={t.id}>
                                {t.title}
                                {isPairTemplate(t) && " · Pair"}
                              </option>
                            ))}
                          </optgroup>
                        )}
                        <optgroup label="Built-in teams">
                          {presets.data?.map((p) => (
                            <option key={p.id} value={p.id}>
                              {p.title}
                            </option>
                          ))}
                        </optgroup>
                      </select>
                    </Field>
                  </div>
                  {value.id && (
                    <ConfirmButton
                      key={value.id}
                      icon={<Trash2 size={14} />}
                      onConfirm={() => apply("delete")}
                      disabled={busy}
                      label=""
                      aria-label="Delete template"
                      confirmLabel="Delete?"
                    />
                  )}
                </div>
                {agents.length > 0 && (
                  <ul className="mt-2 space-y-1 text-meta text-ink-2" aria-label="Team and limits">
                    {agents.map((a, i) => (
                      <li key={i} className={cn("wrap-anywhere", !a.pane && a.access === "write" && "text-warn")}>
                        {agentSummary(a)}
                      </li>
                    ))}
                  </ul>
                )}
                {(templates.error || presets.error) && (
                  <p className="mt-1 text-meta text-danger">{(templates.error ?? presets.error)?.message}</p>
                )}
              </div>
            )}
            <Field
              label="Title"
              hint={creating ? "Type a name to keep it. Otherwise the lead can rename this room." : undefined}
            >
              <input
                className={field}
                value={value.title}
                onChange={(e) => {
                  setManualTitle(true);
                  setValue({ ...value, title: e.target.value });
                }}
              />
            </Field>
            <Field label="Purpose" hint="Everyone joining reads this first. Markdown is supported.">
              <textarea
                className={cn(field, "resize-y font-mono leading-relaxed")}
                rows={5}
                placeholder="What this room should get done, and what done means"
                value={value.purpose}
                onChange={(e) => setValue({ ...value, purpose: e.target.value })}
              />
            </Field>
            {creating && (
              <Field label="Folder" hint="Absolute project path. Templates never store the folder.">
                <input
                  className={cn(field, "font-mono")}
                  value={folder}
                  onChange={(e) => setFolder(e.target.value)}
                  placeholder="/path/to/project"
                  list={projectTask ? folderList : undefined}
                />
                {projectTask && (
                  <datalist id={folderList}>
                    {projectTask.folders.map((path) => (
                      <option key={path} value={path} />
                    ))}
                  </datalist>
                )}
              </Field>
            )}
            <section className="border-y border-line py-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="flex items-center gap-2 text-body font-semibold">
                  Team {agents.length > 0 && "(" + agents.length + ")"}
                  {pair && (
                    <span className="inline-flex items-center gap-1 rounded bg-accent-soft px-1.5 py-0.5 text-micro font-medium text-accent-ink">
                      <Columns2 size={12} /> Pair
                    </span>
                  )}
                </h3>
                <Button
                  type="button"
                  size="sm"
                  onClick={() =>
                    setValue({
                      ...value,
                      agents: [
                        ...agents,
                        defaults ? draftAgent(defaults, roles) : { kind: "claude", access: "read", role: "" },
                      ],
                    })
                  }
                >
                  <Plus size={14} /> Add agent
                </Button>
              </div>
              {pair && (
                <p className="my-2 text-meta text-ink-2">
                  {creating
                    ? "Creating this room opens the pane agents and chat in a new Herdr tab."
                    : "Pane agents open in a new Herdr tab when you start this template from Rooms."}{" "}
                  Each pane uses its own session permissions.
                </p>
              )}
              {!agents.length && <p className="my-2 text-meta text-ink-2">Start empty and invite members later.</p>}
              {headless.length > 0 && (
                <p className={cn("my-2 text-meta", writers ? "text-warn" : "text-ink-2")}>
                  {writers
                    ? (writers === 1 ? "One headless agent can" : writers + " headless agents can") +
                      " change files as soon as the room opens."
                    : "Headless agents start with read-only access."}
                </p>
              )}
              {agents.map((a, i) => (
                <AgentFields
                  key={i}
                  agent={a}
                  defaults={defaults}
                  roles={roles}
                  models={models.data?.[a.kind] ?? []}
                  change={(agent) => setValue({ ...value, agents: agents.map((old, j) => (j === i ? agent : old)) })}
                  remove={() => setValue({ ...value, agents: agents.filter((_, j) => j !== i) })}
                />
              ))}
            </section>
            <Field label="First task (optional)" hint="Posted once as your message when the room opens.">
              <textarea
                className={field}
                rows={3}
                value={value.task ?? ""}
                onChange={(e) => setValue({ ...value, task: e.target.value })}
              />
            </Field>
          </fieldset>
        )}
      </form>
    </Sheet>
  );
}

export function AgentFields({
  agent: a,
  defaults,
  roles,
  models,
  change: replace,
  remove,
}: {
  agent: TemplateAgent;
  defaults?: RoomDefaults;
  roles: string[];
  models: string[];
  change: (agent: TemplateAgent) => void;
  remove?: () => void;
}) {
  const list = useId();
  const change = (patch: Partial<TemplateAgent>) => replace({ ...a, ...patch });
  return (
    <div className="border-t border-line py-3">
      {remove && (
        <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
          <div
            role="radiogroup"
            aria-label="Run agent as"
            className="flex rounded-lg border border-line bg-raised p-0.5"
          >
            {["Headless", "Pane"].map((mode) => (
              <label key={mode} className="cursor-pointer">
                <input
                  type="radio"
                  name={list}
                  checked={mode === "Pane" ? !!a.pane : !a.pane}
                  onChange={() =>
                    replace(
                      mode === "Pane"
                        ? paneAgent(a)
                        : { kind: a.kind, role: a.role, access: "read", ...(defaults && limits(defaults, a.kind)) },
                    )
                  }
                  className="peer sr-only"
                />
                <span className="flex h-7 items-center rounded-md px-2.5 text-meta font-medium text-ink-3 peer-checked:bg-panel peer-checked:text-ink peer-checked:shadow-sm peer-focus-visible:ring-2 peer-focus-visible:ring-accent">
                  {mode}
                </span>
              </label>
            ))}
          </div>
          <Button type="button" variant="ghost" aria-label="Remove agent" onClick={remove}>
            <X size={14} />
          </Button>
        </div>
      )}
      <div
        className={cn("grid grid-cols-1 items-end gap-2", a.pane ? "sm:grid-cols-2" : "sm:grid-cols-[1fr_1.3fr_1fr]")}
      >
        <Field label="Agent">
          <select
            value={a.kind}
            className={field}
            onChange={(e) => {
              const kind = e.target.value as TemplateAgent["kind"];
              change({ kind, ...(defaults && !a.pane ? limits(defaults, kind) : { model: "", cost_cap: undefined }) });
            }}
          >
            <option value="claude">Claude</option>
            <option value="codex">Codex</option>
          </select>
        </Field>
        <Field label="Role">
          <select className={field} value={a.role} onChange={(e) => change({ role: e.target.value })}>
            <option value="">No role</option>
            {a.role && !roles.includes(a.role) && <option value={a.role}>{a.role}</option>}
            {roles.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        </Field>
        {!a.pane && (
          <Field label="Access">
            <select
              className={field}
              value={a.access ?? "read"}
              onChange={(e) => change({ access: e.target.value as TemplateAgent["access"] })}
            >
              <option value="read">Read only</option>
              <option value="write">Write</option>
            </select>
          </Field>
        )}
      </div>
      {!a.pane && (
        <details open={!remove || undefined} className="mt-2 text-meta text-ink-2">
          <summary className="cursor-pointer break-words hover:text-ink">
            {[
              a.model || "Default model",
              a.cost_cap ? "$" + a.cost_cap : "",
              a.token_cap ? a.token_cap.toLocaleString() + " tokens" : "",
              !a.cost_cap && !a.token_cap ? "No caps" : "",
            ]
              .filter(Boolean)
              .join(" · ")}
          </summary>
          <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-3">
            <Field label="Model">
              <select className={field} value={a.model ?? ""} onChange={(e) => change({ model: e.target.value })}>
                <option value="">Default model</option>
                {a.model && !models.includes(a.model) && (
                  <option value={a.model} disabled>
                    {a.model} (unavailable)
                  </option>
                )}
                {models.map((m) => (
                  <option value={m} key={m}>
                    {m}
                  </option>
                ))}
              </select>
            </Field>
            {(a.kind === "claude" || !!a.cost_cap) && (
              <Field label="Cost cap ($)">
                <input
                  className={field}
                  type="number"
                  min={0}
                  step="any"
                  placeholder="Unlimited"
                  value={a.cost_cap ?? ""}
                  onChange={(e) => change({ cost_cap: e.target.value === "" ? undefined : e.target.valueAsNumber })}
                />
              </Field>
            )}
            <Field label="Token cap">
              <input
                className={field}
                type="number"
                min={0}
                max={Number.MAX_SAFE_INTEGER}
                placeholder="Unlimited"
                value={a.token_cap ?? ""}
                onChange={(e) => change({ token_cap: e.target.value === "" ? undefined : e.target.valueAsNumber })}
              />
            </Field>
          </div>
        </details>
      )}
    </div>
  );
}

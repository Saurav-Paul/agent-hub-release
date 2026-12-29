// The schedules page and the upcoming runs shown on Rooms.
import { useState, useEffect } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { CalendarClock, Ellipsis, History, Pencil, Play, Plus, Trash2 } from "lucide-react";
import {
  api,
  type RoomTemplate,
  type TemplateAgent,
  type RoomSchedule,
  type ScheduleRun,
  type ScheduleConversion,
} from "../lib/api";
import { useVisible } from "../lib/visibility";
import { agentSummary, draftSchedule } from "../lib/roomDefaults";
import { keys, scheduleQuery, useRooms, useLibrary, useRoomDefaults } from "../lib/queries";
import { cn, relTime } from "../lib/util";
import { ConfirmButton, EmptyState, Loading, StateGate } from "../components/states";
import { Button, Segmented, Switch, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { LoadError } from "../components/ListPane";
import { Sheet } from "../components/Sheet";
import { AgentFields, TemplateSheet } from "./RoomTemplates";
import { Field, field } from "./RoomAgents";

const scheduleKey = scheduleQuery.queryKey;
const dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const weekdays = [1, 2, 3, 4, 5];

/** When a schedule runs, in words. */
function when(c: RoomSchedule) {
  if (c.at.includes("T")) return "Once · " + new Date(c.at).toLocaleString();
  const days =
    c.days.length === 0
      ? "Every day"
      : c.days.join() === weekdays.join()
        ? "Weekdays"
        : c.days.map((d) => dayNames[d]).join(", ");
  return `${days} at ${c.at}`;
}

/** One cached schedule list for the home page and the sheet. Refresh
 * relative times while home is visible, even if the list hasn't changed. */
export function UpcomingSchedules({ onOpen }: { onOpen: () => void }) {
  const { data, dataUpdatedAt } = useQuery({ ...scheduleQuery, refetchInterval: useVisible() ? 60_000 : false });
  const upcoming = (data ?? [])
    .flatMap(({ enabled, next_run, id, template_title }) =>
      enabled && next_run ? [{ id, title: template_title, iso: next_run, at: Date.parse(next_run) }] : [],
    )
    .filter((run) => run.at > dataUpdatedAt)
    .sort((a, b) => a.at - b.at)
    .slice(0, 3);
  if (!upcoming.length) return null;
  return (
    <button
      type="button"
      onClick={onOpen}
      title="Open schedules"
      className="mt-3 inline-flex max-w-full flex-wrap items-center gap-x-3 gap-y-1 text-meta text-ink-3 hover:text-ink"
    >
      <span className="flex items-center gap-1.5 font-medium text-accent">
        <CalendarClock size={13} /> Upcoming
      </span>
      {upcoming.map(({ id, title, iso, at }) => (
        <span key={id} className="inline-flex max-w-full items-baseline gap-1" title={new Date(at).toLocaleString()}>
          <span className="max-w-40 truncate text-ink-2">{title}</span>
          <time className="shrink-0" dateTime={iso}>
            {at - dataUpdatedAt < 45_000 ? "in under a minute" : relTime(iso, dataUpdatedAt)}
          </time>
        </span>
      ))}
    </button>
  );
}

/** Schedules and the saved teams they run share the same query cache. */
export function SchedulesPage() {
  const [params, setParams] = useSearchParams();
  const tab = params.get("view") === "templates" ? "templates" : "schedules";
  const [editing, setEditing] = useState<{ initial: RoomSchedule; source?: RoomSchedule } | null>(null);
  const [template, setTemplate] = useState<RoomTemplate | "new" | null>(null);
  const defaults = useRoomDefaults();
  const rooms = useRooms();
  const schedules = useQuery({ ...scheduleQuery, refetchInterval: useVisible() ? 30000 : false });
  const templates = useQuery({
    queryKey: ["room-templates"],
    queryFn: api.roomTemplates,
    enabled: tab === "templates",
  });
  const { hash } = useLocation();
  useEffect(() => {
    if (tab !== "schedules" || !hash || !schedules.data) return;
    const row = document.getElementById(hash.slice(1));
    const archive = row?.closest("details");
    if (archive) archive.open = true;
    row?.scrollIntoView({ block: "center" });
  }, [hash, tab, schedules.data]);
  const list = [...(schedules.data ?? [])].sort((a, b) => (a.next_run ?? "~").localeCompare(b.next_run ?? "~"));
  const finished = (c: RoomSchedule) => !c.enabled && !!c.last_run && c.at.includes("T");
  const active = list.filter((c) => !finished(c));
  const archived = list.filter(finished).sort((a, b) => Date.parse(b.last_run!) - Date.parse(a.last_run!));
  const row = (c: RoomSchedule) => (
    <ScheduleRow
      key={c.id}
      c={c}
      onEdit={() => setEditing({ initial: c })}
      onConvert={({ source, once }) => setEditing({ initial: once, source })}
    />
  );
  const create = () => {
    if (tab === "templates") {
      setTemplate("new");
      return;
    }
    if (!defaults.data || !rooms.data) {
      void defaults.refetch();
      void rooms.refetch();
      toast.error("Couldn’t load schedule defaults. Try again.");
      return;
    }
    setEditing({ initial: draftSchedule(defaults.data, rooms.data) });
  };
  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-hidden bg-panel">
      <div className={pageSpacing.toolbar}>
        <div className={cn("mx-auto", pageWidth.narrow)}>
          <PageHeader
            title="Schedules"
            description="Run a task once, repeat a saved template or review past runs."
            actions={
              <Button
                variant="primary"
                onClick={create}
                disabled={tab === "schedules" && (defaults.isPending || rooms.isPending)}
              >
                <Plus size={15} />
                {tab === "templates" ? "New template" : "New schedule"}
              </Button>
            }
          />
          <div className="mt-3 flex sm:mt-4">
            <Segmented
              value={tab}
              onChange={(v) => setParams(v === "templates" ? { view: v } : {}, { replace: true })}
              options={[
                { value: "schedules", label: "Schedules" },
                { value: "templates", label: "Templates" },
              ]}
            />
          </div>
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-8">
        <div className={cn("mx-auto flex flex-col gap-3", pageWidth.narrow)}>
          {tab === "schedules" ? (
            <StateGate query={schedules} what="schedules">
              {!list.length && schedules.isSuccess && (
                <EmptyState title="No schedules yet" hint="Create a one-off check or repeat a template." />
              )}
              {active.map(row)}
              {!!archived.length && (
                <details className="mt-2 border-t border-line">
                  <summary className="cursor-pointer py-4 text-body font-semibold text-ink-2 hover:text-ink">
                    Archived · {archived.length}
                  </summary>
                  <div className="flex flex-col gap-3">{archived.map(row)}</div>
                </details>
              )}
            </StateGate>
          ) : (
            <StateGate query={templates} what="templates">
              {!templates.data?.length && templates.isSuccess && (
                <EmptyState title="No saved templates yet" hint="Create one to reuse a team and its first task." />
              )}
              {schedules.isError && <LoadError what="schedule usage" retry={() => schedules.refetch()} />}
              {templates.data?.map((t) => (
                <TemplateCard
                  key={t.id}
                  template={t}
                  schedules={schedules.isSuccess ? list.filter((c) => c.template_id === t.id) : undefined}
                  onEdit={() => setTemplate(t)}
                />
              ))}
            </StateGate>
          )}
        </div>
      </div>
      {editing && (
        <Sheet
          open
          onClose={() => setEditing(null)}
          width={620}
          title={editing.source ? "Make it a one-off" : editing.initial.id ? "Edit schedule" : "New schedule"}
          subtitle={
            editing.source
              ? "Saving creates a one-off and pauses the repeating schedule. The template stays in Templates."
              : "Choose when to run and what the agent should do."
          }
        >
          <ScheduleForm {...editing} onDone={() => setEditing(null)} />
        </Sheet>
      )}
      {template && (
        <TemplateSheet initial={template === "new" ? undefined : template} close={() => setTemplate(null)} />
      )}
    </main>
  );
}

function TemplateCard({
  template: t,
  schedules,
  onEdit,
}: {
  template: RoomTemplate;
  schedules?: RoomSchedule[];
  onEdit: () => void;
}) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const remove = async () => {
    setBusy(true);
    try {
      await api.deleteRoomTemplate(t.id!);
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["room-templates"] }),
        qc.invalidateQueries({ queryKey: scheduleKey }),
      ]);
      toast.success("Template deleted");
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <article className="rounded-xl border border-line bg-bg p-4 text-body wrap-anywhere sm:p-5">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold">{t.title}</h2>
        <div className="flex items-center gap-1">
          <Button variant="ghost" size="sm" onClick={onEdit}>
            <Pencil size={14} />
            Edit
          </Button>
          <ConfirmButton
            icon={<Trash2 size={14} />}
            label="Delete"
            confirmLabel={schedules?.length ? "Delete anyway?" : "Delete?"}
            disabled={!schedules || busy}
            onConfirm={remove}
          />
        </div>
      </header>
      <dl className="mt-3 space-y-3">
        <div>
          <dt className="mb-1 text-meta font-medium text-ink-3">Purpose</dt>
          <dd className="whitespace-pre-wrap">{t.purpose}</dd>
        </div>
        <div>
          <dt className="mb-1 text-meta font-medium text-ink-3">Agents and limits</dt>
          <dd>
            {t.agents.length ? (
              <ul>
                {t.agents.map((a, i) => (
                  <li className="py-0.5" key={i}>
                    {agentSummary(a)}
                  </li>
                ))}
              </ul>
            ) : (
              "No agents"
            )}
          </dd>
        </div>
        <div>
          <dt className="mb-1 text-meta font-medium text-ink-3">First task</dt>
          <dd className="whitespace-pre-wrap">{t.task || "No first task"}</dd>
        </div>
        <div className="border-t border-line pt-3">
          <dt className="mb-1 text-meta font-medium text-ink-3">Used by</dt>
          <dd className="text-meta">
            {!schedules ? (
              "Checking schedules…"
            ) : !schedules.length ? (
              "No schedules"
            ) : (
              <>
                <ul>
                  {schedules.map((c) => (
                    <li key={c.id}>
                      <Link to={"/schedules#" + c.id} className="text-accent-ink hover:underline">
                        {when(c)} · {c.folder}
                        {!c.enabled ? " · Paused" : ""}
                      </Link>
                    </li>
                  ))}
                </ul>
                <p className="mt-1 text-warn">Deleting this template will prevent these schedules from running.</p>
              </>
            )}
          </dd>
        </div>
      </dl>
    </article>
  );
}

function ScheduleRow({
  c,
  onEdit,
  onConvert,
}: {
  c: RoomSchedule;
  onEdit: () => void;
  onConvert: (draft: ScheduleConversion) => void;
}) {
  const [actions, setActions] = useState(false);
  const canConvert = !!c.template_id && !!c.template_title && !c.target_room && !c.at.includes("T");
  const qc = useQueryClient();
  const nav = useNavigate();
  const [busy, setBusy] = useState(false);
  const [history, setHistory] = useState(false);
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    try {
      await f();
      await qc.invalidateQueries({ queryKey: scheduleKey });
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const missing = !c.template_title;
  return (
    <article id={c.id} className="rounded-xl border border-line bg-bg p-4 target:border-accent sm:p-5">
      <div className="flex items-center gap-2">
        <div className="min-w-0 flex-1">
          <div className="text-body font-semibold wrap-anywhere">
            {c.template_title || <span className="text-danger">Its template was deleted</span>}
          </div>
          <div className="mt-1 text-meta text-ink-3 wrap-anywhere" title={c.folder}>
            {when(c)} · {c.folder}
          </div>
        </div>
        {!c.target_room && !(c.agent && c.last_run && !c.enabled) && (
          <Switch
            checked={c.enabled}
            disabled={busy || (missing && !c.enabled)}
            title={c.enabled ? "Pause it" : "Turn it on; only future times run"}
            onChange={(enabled) => act(() => api.saveRoomSchedule({ ...c, enabled }))}
          />
        )}
      </div>
      {c.agent && <div className="mt-2 text-meta text-ink-2">{agentSummary(c.agent)}</div>}
      {c.target_room && <div className="mt-2 text-meta text-ink-2">Approved follow-up · Claude Sonnet · Read only</div>}
      {c.task && (
        <details className="mt-2 text-meta">
          <summary className="cursor-pointer text-ink-2">Task</summary>
          <p className="mt-1 whitespace-pre-wrap wrap-anywhere">{c.task}</p>
        </details>
      )}
      {c.last_result && (
        <p
          className={cn(
            "mt-2 text-meta wrap-anywhere",
            c.last_result.startsWith("failed") || c.last_result === "problem" ? "text-danger" : "text-ink-2",
          )}
        >
          Last result · {c.last_result}
        </p>
      )}
      <div className="mt-3 flex flex-wrap items-center gap-1 border-t border-line pt-2 text-meta text-ink-3">
        <span className="min-w-0 basis-full wrap-anywhere sm:flex-1">
          {!c.enabled
            ? c.at.includes("T") && c.last_run
              ? "Finished"
              : "Paused"
            : missing
              ? "On, but it cannot run without a template"
              : c.next_run
                ? `Next ${new Date(c.next_run).toLocaleString()}`
                : "On"}
          {c.last_run && (
            <>
              {" · last "}
              <span title={new Date(c.last_run).toLocaleString()}>{relTime(c.last_run)}</span>
              {!c.last_result?.startsWith("failed") && c.last_room && (
                <button
                  type="button"
                  className="ml-1 text-accent-ink hover:underline"
                  onClick={() => nav(`/rooms/${c.last_room}`)}
                >
                  Open room
                </button>
              )}
            </>
          )}
        </span>
        {!c.target_room && (
          <Button
            size="sm"
            variant="ghost"
            disabled={busy || missing || (!!c.agent && !c.enabled)}
            title={c.agent ? "Run this once now and disable it" : "Start a room now and keep the timetable"}
            onClick={() =>
              act(async () => {
                try {
                  const r = await api.runRoomSchedule(c.id!);
                  await qc.invalidateQueries({ queryKey: keys.rooms });
                  toast.success("Room started", { description: r.title });
                } finally {
                  await qc.invalidateQueries({ queryKey: scheduleKey });
                }
              })
            }
          >
            <Play size={14} /> Run now
          </Button>
        )}
        <Button
          size="sm"
          variant="ghost"
          className={cn(history && "text-accent")}
          onClick={() => setHistory((h) => !h)}
          title={history ? "Hide its past runs" : "Show its past runs"}
          aria-expanded={history}
        >
          <History size={14} /> Runs
        </Button>
        {canConvert ? (
          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            aria-label="Schedule actions"
            title="Schedule actions"
            aria-expanded={actions}
            onClick={() => setActions(!actions)}
          >
            <Ellipsis size={16} />
          </Button>
        ) : (
          !c.target_room && (
            <Button size="sm" variant="ghost" disabled={busy} onClick={onEdit} title="Edit">
              <Pencil size={14} />
            </Button>
          )
        )}
        <ConfirmButton
          icon={<Trash2 size={14} />}
          onConfirm={() => act(() => api.deleteRoomSchedule(c.id!))}
          disabled={busy}
          label=""
          aria-label="Delete this schedule"
          confirmLabel="Delete?"
        />
      </div>
      {canConvert && actions && (
        <div className="flex flex-wrap justify-end gap-1 border-t border-line pt-2">
          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            onClick={() => {
              setActions(false);
              onEdit();
            }}
          >
            <Pencil size={14} /> Edit schedule
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              try {
                const draft = await api.oneOffDraft(c.id!);
                setActions(false);
                onConvert(draft);
              } catch (e) {
                toast.error((e as Error).message);
              } finally {
                setBusy(false);
              }
            }}
          >
            <CalendarClock size={14} /> Make it a one-off
          </Button>
        </div>
      )}
      {history && <ScheduleHistory id={c.id!} />}
    </article>
  );
}

const runState: Record<ScheduleRun["state"], { label: string; className: string }> = {
  failed: { label: "Failed", className: "text-danger" },
  open: { label: "Open", className: "text-accent-ink" },
  done: { label: "Ended itself", className: "text-ok" },
  idle: { label: "Ended when idle", className: "text-ok" },
  "by hand": { label: "Closed by hand", className: "text-ink-2" },
  deleted: { label: "Room deleted", className: "text-ink-3" },
};

const fmtTokens = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(n >= 10000 ? 0 : 1)}k` : `${n}`);

/** A schedule's past runs: the room each started, how it ended and what its agents used. */
function ScheduleHistory({ id }: { id: string }) {
  const nav = useNavigate();
  const q = useQuery({ queryKey: [...scheduleKey, id, "runs"], queryFn: () => api.roomScheduleRuns(id) });
  if (q.isPending) return <Loading what="runs" rows={1} />;
  if (q.isError && !q.data) return <LoadError what="runs" retry={q.refetch} />;
  if (!q.data.length) return <p className="mt-2 text-meta text-ink-3">It has not run yet.</p>;
  return (
    <ul className="mt-2 flex flex-col divide-y divide-line border-t border-line text-meta">
      {q.data.map((r, i) => {
        const st = runState[r.state];
        const ran = r.ended_at ? new Date(r.ended_at).getTime() - new Date(r.at).getTime() : 0;
        return (
          <li key={i} className="flex flex-wrap items-center gap-2 py-1.5">
            <span className="w-24 shrink-0 text-ink-3" title={new Date(r.at).toLocaleString()}>
              {new Date(r.at).toLocaleDateString(undefined, { month: "short", day: "numeric" })}{" "}
              {new Date(r.at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}
            </span>
            <span className={cn("w-28 shrink-0", st.className)} title={r.why || r.result}>
              {st.label}
            </span>
            <span
              className="min-w-0 basis-full wrap-anywhere text-ink-2 sm:flex-1"
              title={r.state === "failed" ? r.result : r.title}
            >
              {r.state === "failed" ? r.result.replace(/^failed: /, "") : r.title}
            </span>
            {ran > 0 && (
              <span className="shrink-0 text-ink-3" title="How long the room ran">
                {ran < 3_600_000 ? `${Math.max(1, Math.round(ran / 60_000))} min` : `${(ran / 3_600_000).toFixed(1)} h`}
              </span>
            )}
            {r.tokens > 0 && (
              <span className="shrink-0 text-ink-3 tabular-nums" title={`$${r.cost.toFixed(2)}`}>
                {fmtTokens(r.tokens)} tokens
              </span>
            )}
            {r.room && r.state !== "deleted" && (
              <button
                type="button"
                className="shrink-0 text-accent-ink hover:underline"
                onClick={() => nav(`/rooms/${r.room}`)}
              >
                open
              </button>
            )}
          </li>
        );
      })}
    </ul>
  );
}

type DaysMode = "once" | "every" | "weekdays" | "pick";

function ScheduleForm({
  initial,
  source,
  onDone,
}: {
  initial: RoomSchedule;
  source?: RoomSchedule;
  onDone: () => void;
}) {
  const qc = useQueryClient();
  const templates = useQuery({ queryKey: ["room-templates"], queryFn: api.roomTemplates, enabled: !source });
  const saved = (templates.data ?? [])
    .filter((t) => t.id)
    .map((t) => ({
      id: t.id,
      title: t.title,
      pair: t.agents.some((a) => a.pane),
    }));
  const once = initial.at.includes("T") ? new Date(initial.at) : null;
  const local = once ? new Date(once.getTime() - once.getTimezoneOffset() * 60000).toISOString() : "";
  const [date, setDate] = useState(local.slice(0, 10));
  const [c, setC] = useState<RoomSchedule>({ ...initial, at: once ? local.slice(11, 16) : initial.at });
  const [mode, setMode] = useState<DaysMode>(
    once || !initial.id
      ? "once"
      : initial.days.length === 0
        ? "every"
        : initial.days.join() === weekdays.join()
          ? "weekdays"
          : "pick",
  );
  const [busy, setBusy] = useState(false);
  const edit = (p: Partial<RoomSchedule>) => setC((x) => ({ ...x, ...p }));
  // An existing schedule must never switch teams without an explicit choice.
  const first = saved.find((t) => !t.pair);
  const selected = c.template_id || c.id ? saved.find((t) => t.id === c.template_id) : first;
  const templateId = selected?.pair ? "" : (selected?.id ?? "");
  const hasPairs = saved.some((t) => t.pair);
  const roles = (useLibrary("agent").data ?? []).map((r) => r.name);
  const models = useQuery({
    queryKey: ["agent-models"],
    queryFn: api.agentModels,
    enabled: mode === "once",
    staleTime: 3600000,
  });
  const defaults = useRoomDefaults();
  const agent: TemplateAgent = c.agent ?? defaults.data?.defaults.once ?? { kind: "claude", access: "read", role: "" };
  // Preserve the exact scheduler instant through an ambiguous local hour at DST fall-back.
  const instant =
    once && date === local.slice(0, 10) && c.at === local.slice(11, 16) ? once : new Date(date + "T" + c.at);
  const ready =
    (mode !== "once" ||
      (!!date && Number.isFinite(instant.getTime()) && instant.getHours() === Number(c.at.slice(0, 2)))) &&
    (mode === "once"
      ? !!c.task?.trim() &&
        (!agent.cost_cap || agent.cost_cap >= 0) &&
        (!agent.token_cap || (agent.token_cap >= 0 && Number.isSafeInteger(agent.token_cap)))
      : !!templateId) &&
    !!c.folder.trim() &&
    /^\d\d:\d\d$/.test(c.at) &&
    (mode !== "pick" || c.days.length > 0);
  const save = async () => {
    if (!ready || busy) return;
    setBusy(true);
    try {
      const days = mode === "once" || mode === "every" ? [] : mode === "weekdays" ? weekdays : c.days;
      const schedule = {
        ...c,
        at: mode === "once" ? instant.toISOString() : c.at,
        template_id: mode === "once" ? "" : templateId,
        agent: mode === "once" ? agent : undefined,
        task: mode === "once" ? c.task?.trim() : undefined,
        days,
        folder: c.folder.trim(),
      };
      if (source) await api.convertRoomSchedule(source, schedule);
      else await api.saveRoomSchedule(schedule);
      await qc.invalidateQueries({ queryKey: scheduleKey });
      toast.success(source ? "One-off saved. Repeating schedule paused." : "Schedule saved");
      onDone();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="flex flex-col gap-4 px-4 py-5 sm:px-6">
      {!source && (
        <Field label="Run">
          <select value={mode} onChange={(e) => setMode(e.target.value as DaysMode)} className={field}>
            <option value="once">Once, at a date and time</option>
            <option value="every">Every day</option>
            <option value="weekdays">Weekdays</option>
            <option value="pick">Weekly, on selected days</option>
          </select>
        </Field>
      )}
      {mode === "once" ? (
        <>
          <Field label="Task" hint="A new room opens with this task and one headless agent.">
            <textarea
              className={cn(field, "min-h-24 resize-y")}
              value={c.task ?? ""}
              onChange={(e) => edit({ task: e.target.value })}
              placeholder="What should the agent check?"
            />
          </Field>
          <AgentFields
            agent={agent}
            roles={roles}
            models={models.data?.[agent.kind] ?? []}
            change={(next) => edit({ agent: next })}
          />
        </>
      ) : templates.isLoading ? (
        <Loading what="templates" />
      ) : templates.isError ? (
        <LoadError what="templates" retry={() => templates.refetch()} />
      ) : templates.isSuccess && saved.length === 0 ? (
        <p className="text-meta leading-relaxed text-warn">
          Create a template in the Templates tab, or choose a one-off run.
        </p>
      ) : (
        <Field
          label="Template"
          hint={
            hasPairs
              ? "Pair templates need a live Herdr tab. Schedules can only start rooms without pane agents."
              : "Each run uses the latest purpose, team, limits and first task from this template."
          }
        >
          <select value={templateId} onChange={(e) => edit({ template_id: e.target.value })} className={field}>
            {!templateId && (
              <option value="" disabled>
                {selected
                  ? selected.title + " · Pair (choose another template)"
                  : !first
                    ? "No templates available to schedule"
                    : "Choose an available template"}
              </option>
            )}
            {saved.map((t) => (
              <option key={t.id} value={t.id} disabled={t.pair}>
                {t.title}
                {t.pair && " · Pair"}
              </option>
            ))}
          </select>
        </Field>
      )}
      <Field label="Folder" hint="The absolute path of the project the room works in.">
        <input
          value={c.folder}
          onChange={(e) => edit({ folder: e.target.value })}
          placeholder="/path/to/project"
          className={cn(field, "font-mono text-meta")}
        />
      </Field>
      <div className="flex flex-wrap items-end gap-3">
        {mode === "once" && (
          <Field label="Date">
            <input type="date" value={date} onChange={(e) => setDate(e.target.value)} className={field} />
          </Field>
        )}
        <Field label={mode === "once" ? "Local time" : "Time"}>
          <input
            type="time"
            value={c.at}
            onChange={(e) => edit({ at: e.target.value })}
            className={cn(field, "w-32")}
          />
        </Field>
      </div>
      {mode === "pick" && (
        <div className="flex flex-wrap gap-1">
          {dayNames.map((d, i) => {
            const on = c.days.includes(i);
            return (
              <button
                key={d}
                type="button"
                aria-pressed={on}
                onClick={() => edit({ days: on ? c.days.filter((x) => x !== i) : [...c.days, i].sort() })}
                className={cn(
                  "rounded-md border px-2.5 py-1 text-meta",
                  on ? "border-accent bg-accent/10 text-accent-ink" : "border-line text-ink-3",
                )}
              >
                {d}
              </button>
            );
          })}
        </div>
      )}
      <label className="flex items-start gap-2.5 text-meta">
        <input
          type="checkbox"
          checked={c.auto_end}
          onChange={(e) => edit({ auto_end: e.target.checked })}
          className="mt-0.5"
        />
        <span>
          End the room and draft a note when every agent reports done
          <span className="block text-meta text-ink-3">Review the draft in Suggestions. Reopened rooms stay open.</span>
        </span>
      </label>
      <Field
        label="Idle hours before closing"
        hint="Use 0 to disable. A room is idle when there are no new messages or active turns."
      >
        <input
          type="number"
          min={0}
          max={168}
          value={c.idle_hours}
          onChange={(e) => edit({ idle_hours: Math.max(0, Math.min(168, Math.floor(Number(e.target.value) || 0))) })}
          className={cn(field, "w-24")}
        />
      </Field>
      <label className="flex items-center gap-2.5 text-meta">
        <Switch checked={c.enabled} onChange={(enabled) => edit({ enabled })} />
        {c.enabled ? "Runs at the next scheduled time" : "Paused"}
      </label>
      <div className="flex justify-end gap-2 border-t border-line pt-4">
        <Button variant="ghost" onClick={onDone}>
          Back
        </Button>
        <Button variant="primary" onClick={save} disabled={busy || !ready}>
          {source ? "Save one-off" : "Save schedule"}
        </Button>
      </div>
    </div>
  );
}

// The morning digest: what the rooms did while you were away, and a weekly list of things to tidy.
import { useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  AlertTriangle,
  Archive,
  CalendarClock,
  Check,
  CheckCircle2,
  Clock3,
  FileDiff,
  NotebookText,
  Target,
  Lightbulb,
  Brain,
  MessageCircleQuestion,
  Users,
  X,
} from "lucide-react";
import { AlertsCard } from "./Maintenance";
import { NeedsYou } from "../components/Inbox";
import { useWorkFocus } from "../lib/flags";
import { core } from "../lib/core";
import { taskPath, dueLabel, statuses } from "../lib/projects";
import { api, type DigestRoom, type ProjectTask } from "../lib/api";
import { useVisible } from "../lib/visibility";
import { digestQuery, digestSeenKey, keys, lastDigestLook } from "../lib/queries";
import { cn, relTime } from "../lib/util";
import { LoadError } from "../components/ListPane";
import { EmptyState, Loading, StateGate } from "../components/states";
import { Button, Segmented, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";

const DAY = 24 * 3_600_000;

type Range = "last" | "12h" | "24h" | "7d";
const ranges: { value: Range; label: string; ms?: number }[] = [
  { value: "last", label: "Since last look" },
  { value: "12h", label: "12 hours", ms: 12 * 3_600_000 },
  { value: "24h", label: "24 hours", ms: DAY },
  { value: "7d", label: "7 days", ms: 7 * DAY },
];

/** When "since last look" starts: the previous visit, if within a week, else 12 hours ago. */
function lastLook(): string {
  return lastDigestLook() ?? new Date(Date.now() - 12 * 3_600_000).toISOString();
}

const fmtTokens = (n: number) =>
  n >= 1e6 ? `${(n / 1e6).toFixed(1)}M` : n >= 1000 ? `${(n / 1000).toFixed(n >= 10000 ? 0 : 1)}k` : `${n}`;

export function DigestPage() {
  const [focus] = useWorkFocus();
  const [params, setParams] = useSearchParams();
  const view = params.get("view") === "tidy" ? "tidy" : "digest";
  // Fixed for this visit, across both tabs, so the page does not move while it is read.
  const [last] = useState(lastLook);
  const [now] = useState(() => Date.now());
  const [range, setRange] = useState<Range>("last");
  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-hidden bg-panel">
      <div className={pageSpacing.toolbar}>
        <PageHeader
          className={cn("mx-auto", pageWidth.narrow)}
          title={view === "digest" ? "Digest" : "Tidy up"}
          description={
            view === "digest"
              ? !focus &&
                "What your rooms did while you were away, and what waits on you. It also comes as a notification at 08:00."
              : "Rooms, drafts, notes and memories that may be done with. You choose what to keep. A reminder comes on Mondays at 09:00."
          }
          actions={
            <Segmented
              value={view}
              onChange={(v) => setParams(v === "tidy" ? { view: "tidy" } : {}, { replace: true })}
              options={[
                { value: "digest", label: "Digest" },
                { value: "tidy", label: "Tidy up" },
              ]}
            />
          }
        />
      </div>
      <div className="flex-1 overflow-y-auto px-4 py-4 sm:px-8 sm:py-6">
        <div className={cn("mx-auto", pageWidth.narrow)}>
          {view === "digest" ? (
            <DigestView key={String(focus)} focus={focus} last={last} now={now} range={range} setRange={setRange} />
          ) : (
            <TidyView />
          )}
        </div>
      </div>
    </main>
  );
}

type Visit = { focus: boolean; last: string; now: number; range: Range; setRange: (r: Range) => void };

function DigestView({ last, now, range, setRange, focus }: Visit) {
  const [peek, setPeek] = useState(false);
  const simplified = focus && !peek;
  const ms = ranges.find((r) => r.value === range)?.ms;
  const since = ms ? new Date(now - ms).toISOString() : last;
  const q = useQuery({
    ...digestQuery(since),
    refetchInterval: useVisible() ? 60_000 : false,
  });
  // The visit counts as a look once the digest has been shown.
  const shown = q.isSuccess;
  useEffect(() => {
    if (shown) localStorage.setItem(digestSeenKey, String(now));
  }, [shown, now]);
  const d = q.data;
  // The seven-day view can overlap the oldest suggestions.
  const pending = new Set(d?.stale_suggestions?.map((t) => t.id));
  const fresh = d?.suggested_tasks?.filter((t) => !pending.has(t.id)) ?? [];
  const weeks = d?.weeks?.filter((w) => w.review.length + w.done.length + w.stale.length + w.due.length > 0) ?? [];
  return (
    <>
      {focus && (
        <div className="mb-3 flex items-center gap-2 text-meta text-ink-2">
          {peek ? "Showing all activity" : "Showing what needs you"}
          <span aria-hidden="true">·</span>
          <button
            type="button"
            className="font-medium text-accent-ink hover:underline touch:min-h-10"
            onClick={() => setPeek(!peek)}
          >
            {peek ? "Show less" : "Show all"}
          </button>
        </div>
      )}
      <AlertsCard />
      <NeedsYou rooms={d?.rooms ?? []} />
      <div className="mb-5 flex flex-wrap items-center gap-3">
        <Segmented
          value={range}
          onChange={setRange}
          options={ranges.map(({ value, label }) => ({
            value,
            title: label,
            label:
              value === "last" ? (
                label
              ) : (
                <>
                  <span className="sm:hidden">{value}</span>
                  <span className="hidden sm:inline">{label}</span>
                </>
              ),
          }))}
        />
        <span className="text-meta text-ink-3" title={new Date(since).toLocaleString()}>
          Since {sinceLabel(since)}
        </span>
      </div>
      <StateGate query={q} what="the digest">
        {d && (
          <>
            {!simplified && (
              <div className="mb-6 grid grid-cols-2 gap-2 sm:grid-cols-4">
                <Stat
                  label="Questions for you"
                  value={d.waiting + d.reviews}
                  tone={d.waiting + d.reviews ? "warn" : undefined}
                  hint={
                    d.reviews
                      ? plural(d.reviews, "turn") + " to approve"
                      : d.waiting
                        ? "Answer them in the room"
                        : undefined
                  }
                />
                <Stat
                  label="Rooms active"
                  value={d.totals.rooms}
                  hint={d.totals.messages ? plural(d.totals.messages, "message") : undefined}
                />
                <Stat label="Tasks done" value={d.totals.tasks_done} />
                <Stat
                  label="Code changed"
                  value={d.totals.files ? `+${d.totals.add} −${d.totals.del}` : "None"}
                  hint={d.totals.files ? plural(d.totals.files, "file") : undefined}
                />
              </div>
            )}
            {simplified && !d.failed.length && !d.follow_ups?.length && (
              <EmptyState inline title="No run updates" hint="Choose Show all to see the rest of the digest." />
            )}
            {!!d.follow_ups?.length && (
              <Section icon={<CalendarClock size={14} />} title="Scheduled results">
                {d.follow_ups.map((c) => (
                  <Link
                    className="block rounded-lg border border-line bg-panel p-3 hover:border-accent"
                    key={`${c.room}:${c.message}`}
                    to={`/rooms/${c.room}${c.message ? `#m-${c.message}` : ""}`}
                  >
                    <div className="flex items-center justify-between gap-2 text-meta">
                      <strong
                        className={
                          c.verdict === "problem"
                            ? "text-danger"
                            : c.verdict === "not yet"
                              ? "text-warn"
                              : "text-accent-ink"
                        }
                      >
                        {c.verdict === "done" ? "Done" : c.verdict === "not yet" ? "Not yet" : "Problem"}
                      </strong>
                      <span className="text-ink-3">{new Date(c.at).toLocaleString()}</span>
                    </div>
                    <div className="mt-1 line-clamp-2 text-body font-medium wrap-anywhere">{c.task}</div>
                    <p className="mt-1 line-clamp-3 text-meta text-ink-2 wrap-anywhere">{c.body}</p>
                    <span className="text-meta text-accent-ink">{c.message ? "Open result" : "Open room"} →</span>
                  </Link>
                ))}
              </Section>
            )}
            {d.failed.length > 0 && (
              <Section icon={<AlertTriangle size={14} />} title="Scheduled rooms that did not start" tone="danger">
                {d.failed.map((f, i) => (
                  <Row key={i}>
                    <span className="font-medium">{f.template || "A deleted template"}</span>
                    <span className="min-w-0 flex-1 truncate text-ink-3" title={f.result}>
                      {f.result.replace(/^failed: /, "")}
                    </span>
                    <span className="shrink-0 text-ink-3">{relTime(f.at)}</span>
                  </Row>
                ))}
              </Section>
            )}

            {!simplified && (
              <>
                {!!d.focus?.length && (
                  <Section icon={<Target size={14} />} title="Today’s focus">
                    {d.focus.map((task) => (
                      <TaskRow key={task.id} task={task} stale />
                    ))}
                  </Section>
                )}
                {!!d.tasks_due?.length && (
                  <Section icon={<CalendarClock size={14} />} title="Overdue or due within two days">
                    {d.tasks_due.map((task) => (
                      <TaskRow key={task.id} task={task} />
                    ))}
                  </Section>
                )}

                <Section icon={<Users size={14} />} title="What the rooms did">
                  {d.rooms.length === 0 ? (
                    <p className="px-3 py-4 text-body text-ink-3">Nothing happened in any room in this time.</p>
                  ) : (
                    d.rooms.map((r) => <DigestRoomCard key={r.id} r={r} />)
                  )}
                </Section>

                {fresh.length > 0 && (
                  <Section
                    icon={<Lightbulb size={14} />}
                    title="New task suggestions"
                    note="Accept or dismiss them on each project’s board."
                  >
                    {byProject(fresh).map(([project, tasks]) => (
                      <ProjectGroup key={project} project={project} tasks={tasks} />
                    ))}
                  </Section>
                )}
                {!!d.stale_tasks?.length && (
                  <Section icon={<Clock3 size={14} />} title="No update in 3 days or more">
                    {d.stale_tasks.map((task) => (
                      <TaskRow key={task.id} task={task} stale />
                    ))}
                  </Section>
                )}
                {!!d.stale_suggestions?.length && (
                  <Section icon={<Lightbulb size={14} />} title="Suggestions waiting 7 days or more">
                    {byProject(d.stale_suggestions).map(([project, tasks]) => (
                      <ProjectGroup key={project} project={project} tasks={tasks} />
                    ))}
                  </Section>
                )}

                {(d.drafts.length > 0 || d.memory_check > 0) && (
                  <Section icon={<Lightbulb size={14} />} title="Drafts and memories to review">
                    {d.drafts.map((c) => (
                      <Row key={c.id}>
                        <span className="w-14 shrink-0 text-ink-3">{c.kind === "note" ? "Note" : "Memory"}</span>
                        <Link
                          to={`/suggestions?capture=${c.id}`}
                          className="min-w-0 flex-1 truncate font-medium hover:underline"
                        >
                          {c.title}
                        </Link>
                        <span className="shrink-0 text-ink-3">{relTime(c.created_at)}</span>
                      </Row>
                    ))}
                    {d.drafts_open > d.drafts.length && (
                      <Row>
                        <Link to="/suggestions" className="text-accent-ink hover:underline">
                          {plural(d.drafts_open - d.drafts.length, "older draft")} waiting too
                        </Link>
                      </Row>
                    )}
                    {d.memory_check > 0 && (
                      <Row>
                        <Brain size={13} className="text-ink-3" />
                        <Link to="/memory" className="text-accent-ink hover:underline">
                          {d.memory_check} {d.memory_check === 1 ? "memory needs" : "memories need"} a look
                        </Link>
                      </Row>
                    )}
                  </Section>
                )}

                {weeks.length > 0 && (
                  <Section icon={<NotebookText size={14} />} title={`This week · from ${shortDate(weeks[0].start)}`}>
                    {weeks.map((w) => (
                      <Row key={w.project}>
                        <Link
                          to={"/projects/" + encodeURIComponent(w.project) + "?week=open"}
                          className="w-28 shrink-0 truncate font-medium hover:underline"
                        >
                          {w.project}
                        </Link>
                        <span className="min-w-0 flex-1 truncate text-ink-2">
                          {[
                            w.review.length && `${w.review.length} to review`,
                            w.done.length && `${w.done.length} done`,
                            w.due.length && `${w.due.length} due`,
                            w.stale.length && `${w.stale.length} stale`,
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </span>
                      </Row>
                    ))}
                  </Section>
                )}
              </>
            )}
          </>
        )}
      </StateGate>
    </>
  );
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

/** "today 12:37", "yesterday 08:00" or "Mon 14 Dec 09:00". */
function sinceLabel(iso: string) {
  const at = new Date(iso);
  const time = at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  const days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(at).setHours(0, 0, 0, 0)) / DAY);
  if (days === 0) return "today " + time;
  if (days === 1) return "yesterday " + time;
  return at.toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "short" }) + " " + time;
}

const shortDate = (day: string) =>
  new Date(day + "T12:00:00").toLocaleDateString(undefined, { day: "numeric", month: "short" });

function byProject(tasks: ProjectTask[]): [string, ProjectTask[]][] {
  const m = new Map<string, ProjectTask[]>();
  for (const t of tasks) m.set(t.project, [...(m.get(t.project) ?? []), t]);
  return [...m.entries()];
}

/** One project's suggestions: the first few, the rest behind a toggle. */
function ProjectGroup({ project, tasks }: { project: string; tasks: ProjectTask[] }) {
  const [open, setOpen] = useState(false);
  const shown = open ? tasks : tasks.slice(0, 3);
  return (
    <div className="border-b border-line last:border-b-0">
      <div className="flex items-center gap-2 px-3 pt-2.5 pb-1 text-meta">
        <Link to={"/projects/" + encodeURIComponent(project)} className="font-semibold hover:underline">
          {project}
        </Link>
        <span className="text-ink-3">{tasks.length}</span>
      </div>
      {shown.map((task) => (
        <TaskRow key={task.id} task={task} bare />
      ))}
      {tasks.length > 3 && (
        <button
          type="button"
          onClick={() => setOpen(!open)}
          className="px-3 pt-0.5 pb-2.5 text-meta text-accent-ink hover:underline"
        >
          {open ? "Show fewer" : `Show ${tasks.length - 3} more`}
        </button>
      )}
    </div>
  );
}

function DigestRoomCard({ r }: { r: DigestRoom }) {
  return (
    <div className="border-b border-line px-3 py-3 last:border-b-0">
      <div className="flex items-center gap-2">
        <span className={cn("size-1.5 shrink-0 rounded-full", r.status === "open" ? "bg-ok" : "bg-ink-3")} />
        <Link to={`/rooms/${r.id}`} className="min-w-0 truncate text-body font-semibold hover:underline">
          {r.title}
        </Link>
        {r.scheduled && (
          <span title="A schedule started it" className="text-ink-3">
            <CalendarClock size={12} />
          </span>
        )}
        <span className="ml-auto shrink-0 text-meta text-ink-3">
          {r.new ? "opened " + relTime(r.created_at) : "active " + relTime(r.updated_at)}
          {r.ended && ` · ${r.ended === "itself" ? "ended itself" : "closed"}`}
        </span>
      </div>
      <div className="mt-1.5 flex flex-wrap gap-x-4 gap-y-1 pl-3.5 text-meta text-ink-2">
        {r.waiting > 0 && (
          <Link to={`/rooms/${r.id}`} className="flex items-center gap-1 font-medium text-warn hover:underline">
            <MessageCircleQuestion size={12} /> {r.waiting} {r.waiting === 1 ? "question" : "questions"} for you
          </Link>
        )}
        {r.reviews.length > 0 && (
          <Link
            to={`/rooms/${r.id}`}
            className="flex items-center gap-1 font-medium text-warn hover:underline"
            title={`Waiting for your approval: ${r.reviews.join(", ")}`}
          >
            <FileDiff size={12} /> {r.reviews.length === 1 ? `${r.reviews[0]}'s turn` : `${r.reviews.length} turns`} to
            approve
          </Link>
        )}
        {r.messages > 0 && <span>{r.messages} messages</span>}
        {(r.tasks_done.length > 0 || r.tasks_open > 0) && (
          <span>
            {r.tasks_done.length} done, {r.tasks_open} open
          </span>
        )}
        {r.changes.files > 0 && (
          <span className="flex items-center gap-1">
            <FileDiff size={12} className="text-ink-3" />
            {r.changes.files} files <span className="text-ok">+{r.changes.add}</span>
            <span className="text-danger">−{r.changes.del}</span>
          </span>
        )}
        {r.tokens > 0 && (
          <span className="text-ink-3" title={`$${r.cost.toFixed(2)} so far`}>
            {fmtTokens(r.tokens)} tokens
          </span>
        )}
      </div>
      {r.tasks_done.length > 0 && (
        <ul className="mt-1.5 flex flex-col gap-0.5 pl-3.5 text-meta text-ink-2">
          {r.tasks_done.slice(0, 5).map((t, i) => (
            <li key={i} className="flex items-center gap-1.5">
              <CheckCircle2 size={12} className="shrink-0 text-ok" />
              <span className="truncate">{t}</span>
            </li>
          ))}
          {r.tasks_done.length > 5 && <li className="pl-[18px] text-ink-3">and {r.tasks_done.length - 5} more</li>}
        </ul>
      )}
      {r.errors.map((e, i) => (
        <p key={i} className="mt-1.5 flex items-start gap-1.5 pl-3.5 text-meta text-danger">
          <AlertTriangle size={12} className="mt-0.5 shrink-0" />
          <span className="break-words">{e}</span>
        </p>
      ))}
    </div>
  );
}

const KEPT = "agent-hub.tidy.kept" + core.address;

/** Closed rooms the manager chose to keep: no longer suggested for deleting. */
function keptRooms(): string[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(KEPT) ?? "[]");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
}

function TidyView() {
  const qc = useQueryClient();
  const [kept, setKept] = useState(keptRooms);
  const keep = (id: string) => {
    const next = [...kept, id].slice(-500);
    localStorage.setItem(KEPT, JSON.stringify(next));
    setKept(next);
  };
  const q = useQuery({ queryKey: ["cleanup"], queryFn: api.cleanup });
  const [busy, setBusy] = useState<string | null>(null);
  const act = async (key: string, f: () => Promise<unknown>, done: string) => {
    setBusy(key);
    try {
      await f();
      toast.success(done);
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["cleanup"] }),
        qc.invalidateQueries({ queryKey: keys.rooms }),
        qc.invalidateQueries({ queryKey: keys.captures }),
        qc.invalidateQueries({ queryKey: keys.memoryReview }),
      ]);
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(null);
    }
  };
  if (q.isPending) return <Loading what="tidy-up suggestions" />;
  if (q.isError && !q.data) return <LoadError what="tidy-up suggestions" retry={q.refetch} />;
  const c = q.data;
  const oldRooms = c.old_rooms.filter((r) => !kept.includes(r.id));
  const empty =
    !c.notes?.length && !c.idle_rooms.length && !oldRooms.length && !c.old_drafts.length && !c.memories.length;
  if (empty) return <EmptyState title="Nothing to tidy" hint="Everything is in use or recent." />;
  return (
    <>
      {c.idle_rooms.length > 0 && (
        <Section icon={<Users size={14} />} title={`Open rooms with nothing for ${c.idle_days} days`}>
          {c.idle_rooms.map((r) => (
            <Row key={r.id}>
              <Link to={`/rooms/${r.id}`} className="min-w-0 flex-1 truncate font-medium hover:underline">
                {r.title}
              </Link>
              <span className="shrink-0 text-ink-3">{relTime(r.updated_at)}</span>
              <Button
                size="sm"
                variant="ghost"
                disabled={busy !== null}
                title="Close it; it stays in the archive and can be opened again"
                onClick={() => act(r.id, () => api.closeRoom(r.id), "Room closed")}
              >
                <Archive size={14} /> Close
              </Button>
            </Row>
          ))}
        </Section>
      )}
      {oldRooms.length > 0 && (
        <Section icon={<Archive size={14} />} title={`Rooms closed over ${c.closed_days} days ago`}>
          {oldRooms.map((r) => (
            <Row key={r.id}>
              <Link to={`/rooms/${r.id}`} className="min-w-0 flex-1 truncate font-medium hover:underline">
                {r.title}
              </Link>
              <span className="shrink-0 text-ink-3">{relTime(r.updated_at)}</span>
              <Button
                size="sm"
                variant="ghost"
                title="Keep it; it stays closed and is no longer suggested here"
                onClick={() => keep(r.id)}
              >
                <Check size={14} /> Keep
              </Button>
              <Link to="/rooms?cleanup=1" className="text-meta text-accent-ink hover:underline">
                Clean up
              </Link>
            </Row>
          ))}
        </Section>
      )}
      {!!c.notes?.length && (
        <Section
          icon={<NotebookText size={14} />}
          title="Monthly note check · possibly missing files, commands or flags"
        >
          {c.notes.map((note) => (
            <Row key={note.slug}>
              <Link className="min-w-0 flex-1 hover:underline" to={"/notes/" + encodeURIComponent(note.slug)}>
                <span className="font-medium">{note.title}</span>
                <span className="mt-1 flex flex-wrap gap-1">
                  {note.missing.map((ref) => (
                    <code className="rounded bg-raised px-1.5 py-0.5 text-xs wrap-anywhere text-ink-2" key={ref}>
                      {ref}
                    </code>
                  ))}
                </span>
              </Link>
            </Row>
          ))}
        </Section>
      )}
      {c.old_drafts.length > 0 && (
        <Section icon={<Lightbulb size={14} />} title={`Drafts waiting over ${c.draft_days} days`}>
          {c.old_drafts.map((d) => (
            <Row key={d.id}>
              <span className="w-14 shrink-0 text-ink-3">{d.kind === "note" ? "Note" : "Memory"}</span>
              <Link to={`/suggestions?capture=${d.id}`} className="min-w-0 flex-1 truncate font-medium hover:underline">
                {d.title}
              </Link>
              <span className="shrink-0 text-ink-3">{relTime(d.created_at)}</span>
              <Button
                size="sm"
                variant="ghost"
                disabled={busy !== null}
                title="Dismiss the draft; nothing is saved"
                onClick={() => act(`c${d.id}`, () => api.dismissCapture(d.id), "Draft dismissed")}
              >
                <X size={14} /> Dismiss
              </Button>
            </Row>
          ))}
        </Section>
      )}
      {c.memories.length > 0 && (
        <Section icon={<Brain size={14} />} title="Memories to check">
          {c.memories.slice(0, 15).map((m) => (
            <Row key={m.name}>
              <span className={cn("w-16 shrink-0", m.reason === "stale" ? "text-ink-3" : "text-warn")} title={m.detail}>
                {m.reason === "conflict" ? "Conflict" : m.reason === "outdated" ? "Outdated" : "Unused"}
              </span>
              <Link to="/memory" className="min-w-0 flex-1 truncate font-medium hover:underline" title={m.detail}>
                {m.description || m.name}
              </Link>
              {m.reason === "stale" && (
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy !== null}
                  title="It still holds: keep it, and stop flagging it for another 90 days"
                  onClick={() => act(m.name, () => api.confirmMemory(m.name), "Memory kept")}
                >
                  <Check size={14} /> Still true
                </Button>
              )}
            </Row>
          ))}
          {c.memories.length > 15 && (
            <Row>
              <Link to="/memory" className="text-accent-ink hover:underline">
                {c.memories.length - 15} more on the Memory page
              </Link>
            </Row>
          )}
        </Section>
      )}
    </>
  );
}

function Stat({ label, value, hint, tone }: { label: string; value: ReactNode; hint?: string; tone?: "warn" }) {
  return (
    <div className="rounded-xl border border-line bg-bg px-4 py-3">
      <div className="text-meta font-medium tracking-wide text-ink-3 uppercase">{label}</div>
      <div className={cn("mt-1 text-[20px] font-semibold tabular-nums", tone === "warn" && "text-warn")}>{value}</div>
      {hint && <div className="mt-0.5 truncate text-meta text-ink-3">{hint}</div>}
    </div>
  );
}

function Section({
  icon,
  title,
  tone,
  note,
  children,
}: {
  icon: ReactNode;
  title: string;
  tone?: "danger" | "warn";
  note?: string;
  children: ReactNode;
}) {
  return (
    <section className="mb-6">
      <h2
        className={cn(
          "mb-2 flex items-center gap-1.5 text-meta font-medium tracking-wide text-ink-3 uppercase",
          tone === "danger" && "text-danger",
          tone === "warn" && "text-warn",
        )}
      >
        {icon}
        {title}
        {note && <span className="ml-auto font-normal tracking-normal normal-case">{note}</span>}
      </h2>
      <div className="rounded-xl border border-line bg-bg">{children}</div>
    </section>
  );
}

function Row({ children, wrap }: { children: ReactNode; wrap?: boolean }) {
  return (
    <div
      className={cn(
        "flex items-center gap-x-2 gap-y-0.5 border-b border-line px-3 py-2 text-meta last:border-b-0",
        wrap && "flex-wrap",
      )}
    >
      {children}
    </div>
  );
}

function TaskRow({ task, stale, bare }: { task: ProjectTask; stale?: boolean; bare?: boolean }) {
  const due = task.due && dueLabel(task.due);
  const last = task.status === "suggested" ? task.created_at : task.updated_at;
  return (
    <Row wrap>
      <span
        className={cn("shrink-0 truncate text-ink-3 tabular-nums", bare ? "w-10" : "w-24")}
        title={`${task.project} #${task.id}`}
      >
        {bare ? `#${task.id}` : `${task.project} #${task.id}`}
      </span>
      <Link className="min-w-0 flex-1 basis-[180px] max-md:order-first max-md:basis-full" to={taskPath(task)}>
        <span className="block font-medium wrap-anywhere hover:underline md:truncate">{task.title}</span>
        {stale && (
          <span className="block text-xs text-ink-3">
            {task.status === "suggested" ? "Suggested" : statuses[task.status] + " · Updated"}{" "}
            <time dateTime={last}>{relTime(last)}</time>
          </span>
        )}
      </Link>
      {task.blocked && <span className="text-xs text-warn">Blocked</span>}
      {task.priority === "high" && <span className="text-xs text-warn">High</span>}
      {due && (
        <time dateTime={task.due} className={due.overdue ? "text-danger" : "text-ink-2"}>
          {due.label}
        </time>
      )}
    </Row>
  );
}

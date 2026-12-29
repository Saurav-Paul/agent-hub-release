import { useMemo, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Check,
  FileText,
  Folder,
  GitCompareArrows,
  Globe,
  History,
  Loader2,
  Plus,
  ScanSearch,
  Search,
  Trash2,
} from "lucide-react";
import { api, MEMORY_TYPES, type Memory, type MemoryType, type ReviewItem } from "../lib/api";
import { keys, useMemories, useMemoryReview } from "../lib/queries";
import { cn, relTime, slugify, sourceInfo, tilde } from "../lib/util";
import { LoadError } from "../components/ListPane";
import { EmptyState, StateGate } from "../components/states";
import { Button, Segmented, SourceAvatar, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { Sheet } from "../components/Sheet";
import { WherePanel } from "../components/WherePanel";

const field =
  "w-full rounded-lg border border-line bg-bg px-3 text-body outline-none transition-colors placeholder:text-ink-3/70 focus:border-accent/60";

export const typeInfo: Record<MemoryType, { label: string; hint: string; cls: string }> = {
  user: { label: "About you", hint: "Who you are, your role and preferences", cls: "bg-accent-soft text-accent-ink" },
  feedback: {
    label: "How to work",
    hint: "A correction or a confirmed way of working, with why",
    cls: "bg-warn-soft text-warn",
  },
  project: { label: "Project", hint: "Ongoing work, decisions and dates", cls: "bg-raised text-ink-2" },
  reference: {
    label: "Reference",
    hint: "Where something lives: a URL, a dashboard, a file",
    cls: "bg-raised text-ink-3",
  },
};

type Editing = Memory | { fresh: true };

export function MemoryPage() {
  const memories = useMemories();
  const [filter, setFilter] = useState("");
  const [type, setType] = useState<"all" | MemoryType>("all");
  const [editing, setEditing] = useState<Editing | null>(null);

  // Everywhere first, then each folder, largest first.
  const groups = useMemo(() => {
    const f = filter.trim().toLowerCase();
    const list = (memories.data ?? []).filter(
      (m) =>
        (type === "all" || m.type === type) &&
        (!f || [m.name, m.description, m.body].some((x) => x.toLowerCase().includes(f))),
    );
    const by = new Map<string, Memory[]>();
    for (const m of list) {
      const key = m.folders.length ? m.folders.map(tilde).join(", ") : "";
      by.set(key, [...(by.get(key) ?? []), m]);
    }
    return [...by].sort(([a, x], [b, y]) => (a === "" ? -1 : b === "" ? 1 : y.length - x.length));
  }, [memories.data, filter, type]);
  const total = memories.data?.length ?? 0;

  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-y-auto bg-panel">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="Memory"
          description={
            <>
              Short facts every Claude Code and Codex session starts with: your preferences, corrections and decisions.
              Say &ldquo;remember this&rdquo; to either agent to add one.
            </>
          }
          actions={
            <Button variant="primary" onClick={() => setEditing({ fresh: true })}>
              <Plus size={14} /> New memory
            </Button>
          }
        />

        {total > 0 && <ReviewPanel onOpen={(m) => setEditing(m)} />}

        {total > 0 && (
          <div className="mt-7 flex flex-wrap items-center gap-3">
            <label className="relative min-w-[200px] flex-1">
              <Search size={14} className="absolute top-1/2 left-3 -translate-y-1/2 text-ink-3" />
              <input
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
                placeholder="Filter memories"
                className={cn(field, "h-9 pl-8 touch:min-h-10")}
              />
            </label>
            <Segmented
              wrap
              value={type}
              onChange={setType}
              options={[
                { value: "all", label: "All" },
                ...MEMORY_TYPES.map((t) => ({ value: t, label: typeInfo[t].label })),
              ]}
            />
          </div>
        )}

        <div className="mt-6 flex flex-col gap-8">
          <StateGate query={memories} what="memories">
            {total === 0 ? (
              <EmptyState
                title="Nothing remembered yet"
                hint="Tell Claude or Codex “remember that…” or add a memory here."
              />
            ) : (
              groups.length === 0 && <EmptyState title="No memory matches" hint="Try another search or filter." />
            )}
            {groups.map(([where, list]) => (
              <section key={where}>
                <h2 className="mb-2 flex items-center gap-2 px-1 text-meta font-medium text-ink-3">
                  {where ? <Folder size={13} /> : <Globe size={13} />}
                  <span className="truncate">{where || "Everywhere"}</span>
                  <span className="tabular-nums">· {list.length}</span>
                </h2>
                <div className="overflow-hidden rounded-xl border border-line bg-bg">
                  <AnimatePresence initial={false}>
                    {list.map((m) => (
                      <Row key={m.name} m={m} onEdit={() => setEditing(m)} />
                    ))}
                  </AnimatePresence>
                </div>
              </section>
            ))}
          </StateGate>
        </div>
      </div>
      <MemorySheet editing={editing} onClose={() => setEditing(null)} />
    </main>
  );
}

export function TypeChip({ type }: { type: MemoryType }) {
  const t = typeInfo[type];
  return (
    <span className={cn("shrink-0 rounded-md px-1.5 py-0.5 text-micro font-medium", t.cls)} title={t.hint}>
      {t.label}
    </span>
  );
}

function Row({ m, onEdit }: { m: Memory; onEdit: () => void }) {
  return (
    <motion.button
      layout
      initial={{ opacity: 0, y: -4 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0 }}
      onClick={onEdit}
      className="flex w-full items-center gap-3 border-b border-line px-4 py-2.5 text-left transition-colors last:border-b-0 hover:bg-hover/40"
    >
      <span className="w-[88px] shrink-0 whitespace-nowrap max-sm:hidden">
        <TypeChip type={m.type} />
      </span>
      <div className="min-w-0 flex-1">
        <span className="mb-1 block sm:hidden">
          <TypeChip type={m.type} />
        </span>
        <div className="truncate text-body text-ink">{m.description}</div>
        <div className="truncate font-mono text-meta text-ink-3">{m.name}</div>
      </div>
      {m.source && (
        <span
          className="hidden shrink-0 items-center gap-1 text-micro text-ink-3 sm:flex"
          title={`Synced with Claude Code's memory file ${tilde(m.source)}`}
        >
          <FileText size={11} /> Claude file
        </span>
      )}
      <span
        className="flex shrink-0 items-center gap-1.5 text-meta text-ink-3"
        title={`Last changed by ${sourceInfo(m.updated_by).label}`}
      >
        <SourceAvatar source={m.updated_by} size={16} />
        {relTime(m.updated_at)}
      </span>
    </motion.button>
  );
}

function MemorySheet({ editing, onClose }: { editing: Editing | null; onClose: () => void }) {
  const qc = useQueryClient();
  const memory = editing && !("fresh" in editing) ? editing : null;
  // Follow live changes to the memory being edited (an agent may change it).
  const live = useMemories().data?.find((m) => m.name === memory?.name) ?? memory;
  const [draft, setDraft] = useState({ description: "", type: "project" as MemoryType, body: "" });
  const [key, setKey] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const openKey = editing ? (memory?.name ?? "+new") : null;
  if (openKey !== key) {
    setKey(openKey);
    setConfirm(false);
    setDraft(
      memory
        ? { description: memory.description, type: memory.type, body: memory.body }
        : { description: "", type: "project", body: "" },
    );
  }

  const save = async () => {
    const description = draft.description.trim();
    if (!description) return;
    setBusy(true);
    try {
      const name = memory?.name ?? slugify(description).slice(0, 60);
      // A new memory starts everywhere; set its folders below once it exists.
      await api.saveMemory(name, { ...draft, description, ...(memory ? {} : { folders: [] }) });
      await qc.invalidateQueries({ queryKey: ["memories"] });
      toast.success(memory ? "Memory updated" : "Remembered");
      onClose();
    } catch (e) {
      toast.error("Couldn’t save the memory", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!memory) return;
    setBusy(true);
    try {
      await api.deleteMemory(memory.name);
      await qc.invalidateQueries({ queryKey: ["memories"] });
      toast.success("Forgotten");
      onClose();
    } catch (e) {
      toast.error("Couldn’t forget it", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet
      open={!!editing}
      onClose={onClose}
      title={memory ? "Memory" : "New memory"}
      subtitle={memory ? <span className="font-mono">{memory.name}</span> : "One fact your agents should always know"}
      width={620}
      footer={
        <>
          {memory &&
            (confirm ? (
              <Button variant="danger" onClick={remove} disabled={busy}>
                <Trash2 size={14} /> Forget it{memory.source ? " and its Claude file" : ""}
              </Button>
            ) : (
              <Button variant="ghost" onClick={() => setConfirm(true)} className="mr-auto">
                <Trash2 size={14} /> Forget
              </Button>
            ))}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={save} disabled={busy || !draft.description.trim()}>
            {busy && <Loader2 size={14} className="animate-spin" />} {memory ? "Save" : "Remember"}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-5 px-6 py-5">
        <label className="flex flex-col gap-1.5">
          <span className="text-meta font-medium text-ink-2">What it says, in one line</span>
          <input
            autoFocus={!memory}
            value={draft.description}
            onChange={(e) => setDraft({ ...draft, description: e.target.value })}
            placeholder="Never merge pull requests; hand over the link"
            className={cn(field, "h-9")}
          />
          <span className="text-meta text-ink-3">
            Agents see this line at the start of every session it applies to.
          </span>
        </label>
        <div className="flex flex-col gap-1.5">
          <span className="text-meta font-medium text-ink-2">Kind</span>
          <Segmented
            value={draft.type}
            onChange={(type) => setDraft({ ...draft, type })}
            options={MEMORY_TYPES.map((t) => ({ value: t, label: typeInfo[t].label }))}
          />
          <span className="text-meta text-ink-3">{typeInfo[draft.type].hint}</span>
        </div>
        <label className="flex flex-col gap-1.5">
          <span className="text-meta font-medium text-ink-2">Details</span>
          <textarea
            value={draft.body}
            onChange={(e) => setDraft({ ...draft, body: e.target.value })}
            rows={9}
            placeholder={"The fact itself, in Markdown.\n\n**Why:** …\n**How to apply:** …"}
            className={cn(field, "resize-y py-2.5 font-mono text-meta leading-relaxed")}
          />
          <span className="text-meta text-ink-3">
            Agents read this with get_memory when the line above is relevant.
          </span>
        </label>
        {live && (
          <div className="border-t border-line pt-5">
            <div className="mb-2 text-meta font-medium text-ink-2">Where it applies</div>
            <WherePanel kind="memory" name={live.name} folders={live.folders} />
          </div>
        )}
        {memory?.source && (
          <p className="flex items-start gap-2 text-meta leading-relaxed text-ink-3">
            <FileText size={13} className="mt-0.5 shrink-0" />
            Synced with Claude Code&rsquo;s memory file {tilde(memory.source)}. Changes here are written back to it, and
            Claude&rsquo;s changes come back here within half a minute.
          </p>
        )}
      </div>
    </Sheet>
  );
}

/** How many memories the review asks about at a time. */
const REVIEW_BATCH = 5;

const reasonInfo: Record<ReviewItem["reason"], { label: string; icon: React.ReactNode; cls: string }> = {
  conflict: { label: "Disagrees", icon: <GitCompareArrows size={12} />, cls: "bg-danger/10 text-danger" },
  outdated: { label: "Marked outdated", icon: <AlertTriangle size={12} />, cls: "bg-warn-soft text-warn" },
  stale: { label: "Untouched", icon: <History size={12} />, cls: "bg-raised text-ink-2" },
};

/**
 * The few memories that most need a look: pairs that disagree, ones marked
 * outdated, ones nobody used or confirmed for 90 days. Each answer takes one click.
 */
function ReviewPanel({ onOpen }: { onOpen: (m: Memory) => void }) {
  const qc = useQueryClient();
  const review = useMemoryReview();
  const all = useMemories().data ?? [];
  const [checking, setChecking] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const items = review.data?.items ?? [];
  const batch = items.slice(0, REVIEW_BATCH);
  const checked = review.data?.conflicts_checked_at;

  const act = async (key: string, f: () => Promise<unknown>) => {
    setBusy(key);
    try {
      await f();
      qc.invalidateQueries({ queryKey: keys.memoryReview });
    } catch (e) {
      toast.error("Couldn’t do that", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(null);
    }
  };
  const check = async () => {
    setChecking(true);
    try {
      const { found } = await api.checkConflicts();
      toast.success(found ? `Found ${found} pair${found > 1 ? "s" : ""} that disagree` : "No memories disagree");
      qc.invalidateQueries({ queryKey: keys.memoryReview });
    } catch (e) {
      toast.error("Couldn’t check", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setChecking(false);
    }
  };

  if (review.isError && !review.data) return <LoadError what="memory checks" retry={review.refetch} />;
  if (review.isLoading) return null;
  const checkButton = (
    <button
      onClick={check}
      disabled={checking}
      className="flex touch:min-h-10 items-center gap-1 text-meta text-ink-3 transition-colors hover:text-ink disabled:opacity-60"
      title="Ask Claude which memories contradict each other or are outdated by a newer one. Runs by itself monthly."
    >
      {checking ? <Loader2 size={12} className="animate-spin" /> : <ScanSearch size={12} />}
      {checking ? "Checking…" : `Check for conflicts${checked ? ` · last ${relTime(checked)}` : ""}`}
    </button>
  );
  if (items.length === 0) {
    return (
      <div className="mt-6 flex flex-wrap items-center gap-x-2 px-1 text-meta text-ink-3">
        <span className="flex items-center gap-2">
          <Check size={13} className="text-ok" /> Every memory is current.
        </span>
        <span className="flex-1" />
        {checkButton}
      </div>
    );
  }
  return (
    <section className="mt-7 rounded-2xl border border-line bg-bg/40 p-4">
      <div className="mb-3 flex flex-wrap items-baseline gap-x-2 gap-y-1 px-1">
        <h2 className="text-body font-semibold">Needs a look</h2>
        <span className="text-meta text-ink-3">
          {items.length > batch.length ? `${batch.length} of ${items.length}` : items.length} · each loads into sessions
          until you answer
        </span>
        <span className="flex-1" />
        {checkButton}
      </div>
      <div className="flex flex-col gap-1.5">
        <AnimatePresence initial={false}>
          {batch.map((it) => {
            const r = reasonInfo[it.reason];
            const other = it.other ? all.find((m) => m.name === it.other) : undefined;
            const key = `${it.reason}:${it.name}:${it.conflict_id ?? ""}`;
            return (
              <motion.div
                key={key}
                layout
                initial={{ opacity: 0, y: -4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, height: 0 }}
                className="rounded-xl border border-line bg-panel px-4 py-3"
              >
                <span
                  className={cn(
                    "inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-micro font-medium",
                    r.cls,
                  )}
                >
                  {r.icon}
                  {it.reason === "stale" ? `Untouched ${relTime(it.last_touched).replace(" ago", "")}` : r.label}
                </span>
                <button onClick={() => onOpen(it)} className="mt-1.5 block text-left text-body hover:underline">
                  {it.description}
                </button>
                {other && (
                  <button
                    onClick={() => onOpen(other)}
                    className="mt-1 block text-left text-body text-ink-2 hover:underline"
                  >
                    <span className="text-ink-3">vs </span>
                    {other.description}
                  </button>
                )}
                <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1">
                  <p className="min-w-[180px] flex-1 text-meta leading-relaxed text-ink-3">{it.detail}</p>
                  <div className="flex items-center gap-1">
                    {it.reason === "conflict" ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={!!busy}
                        title="Keep both as they are"
                        onClick={() => act(key, () => api.resolveConflict(it.conflict_id!))}
                      >
                        {busy === key ? <Loader2 size={14} className="animate-spin" /> : <Check size={14} />} Both hold
                      </Button>
                    ) : (
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={!!busy}
                        title="It is still right; ask again in 90 days"
                        onClick={() => act(key, () => api.confirmMemory(it.name))}
                      >
                        {busy === key ? <Loader2 size={14} className="animate-spin" /> : <Check size={14} />} Still true
                      </Button>
                    )}
                    <Button size="sm" variant="ghost" onClick={() => onOpen(it)}>
                      Edit
                    </Button>
                  </div>
                </div>
              </motion.div>
            );
          })}
        </AnimatePresence>
      </div>
    </section>
  );
}

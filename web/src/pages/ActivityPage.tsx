import { copyText } from "../lib/clipboard";
import { useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertCircle,
  ArrowRight,
  Check,
  ChevronDown,
  Copy,
  History,
  Loader2,
  PlugZap,
  Search,
  Server,
  Trash2,
  Wrench,
  X,
} from "lucide-react";
import { api, type ActivityEntry, type ActivityFilter, type Facet } from "../lib/api";
import { useActivity, useActivityEntry, useActivityFacets } from "../lib/queries";
import { cn, sourceInfo, tilde } from "../lib/util";
import { LoadError } from "../components/ListPane";
import { ConfirmButton, EmptyState, StateGate } from "../components/states";
import { Button, Segmented, SourceAvatar, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { Sheet } from "../components/Sheet";
import { UsageView, ViewSwitch } from "./UsageView";

const KINDS = [
  { value: "", label: "All" },
  { value: "call", label: "Tool calls" },
  { value: "change", label: "Changes" },
  { value: "session", label: "Sessions" },
] as const;

/** What an entry did, in a few words: "oy-prod › query", "note.saved"... */
function toolLabel(e: Pick<ActivityEntry, "tool" | "server" | "target" | "kind">) {
  if (e.tool === "call_tool" && e.server) return { main: `${e.server} › ${e.target || "?"}`, via: true };
  if (e.tool === "describe_server" && e.server) return { main: `${e.server} › describe`, via: true };
  return { main: e.tool, via: false };
}

const actorName = (a: string) => (a === "agent-hub" ? "agent-hub" : sourceInfo(a).label);

function dayLabel(d: Date) {
  const today = new Date();
  const y = new Date(today);
  y.setDate(today.getDate() - 1);
  if (d.toDateString() === today.toDateString()) return "Today";
  if (d.toDateString() === y.toDateString()) return "Yesterday";
  return d.toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long" });
}

const clock = (iso: string) =>
  new Date(iso).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });

const fmtMs = (ms: number) => (ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(ms < 10000 ? 1 : 0)} s`);
const fmtBytes = (n: number) =>
  n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KB` : `${(n / (1 << 20)).toFixed(1)} MB`;

export function ActivityPage() {
  const [params] = useSearchParams();
  return params.get("view") === "usage" ? <UsageView /> : <ActivityLog />;
}

function ActivityLog() {
  const [params, setParams] = useSearchParams();
  const filter: ActivityFilter = {
    kind: params.get("kind") ?? "",
    actor: params.get("actor") ?? "",
    tool: params.get("tool") ?? "",
    server: params.get("server") ?? "",
    session: params.get("session") ?? "",
    q: params.get("q") ?? "",
    errors: params.get("errors") === "1",
  };
  const setFilter = (patch: Partial<ActivityFilter>) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v === true ? "1" : String(v));
      else next.delete(k);
    }
    setParams(next, { replace: true });
  };
  const [query, setQuery] = useState(filter.q ?? "");
  useEffect(() => {
    const t = setTimeout(() => query !== filter.q && setFilter({ q: query }), 250);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query]);

  const list = useActivity(filter);
  const facets = useActivityFacets();
  const entries = useMemo(() => list.data?.pages.flat() ?? [], [list.data]);
  const [open, setOpen] = useState<number | null>(null);
  const filtered = !!(
    filter.kind ||
    filter.actor ||
    filter.tool ||
    filter.server ||
    filter.session ||
    filter.q ||
    filter.errors
  );

  // Group by day, keeping order.
  const days = useMemo(() => {
    const out: { label: string; items: ActivityEntry[] }[] = [];
    for (const e of entries) {
      const label = dayLabel(new Date(e.at));
      if (out.at(-1)?.label !== label) out.push({ label, items: [] });
      out.at(-1)!.items.push(e);
    }
    return out;
  }, [entries]);

  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-hidden bg-panel">
      <div className={pageSpacing.toolbar}>
        <PageHeader
          className={cn("mx-auto", pageWidth.wide)}
          title="Activity"
          description="Tool calls, results and changes in agent-hub. Secrets are redacted."
          actions={
            <>
              <div className="flex flex-wrap items-center gap-2">
                <ClearButton total={facets.data?.total ?? 0} />
                <ViewSwitch />
              </div>
            </>
          }
        />

        <div className="mx-auto mt-5 flex max-w-[1080px] flex-wrap items-center gap-2">
          <div className="relative w-full sm:w-64">
            <Search size={14} className="absolute top-1/2 left-2.5 -translate-y-1/2 text-ink-3" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search inputs and outputs"
              className="h-8 touch:min-h-10 w-full rounded-lg border border-line bg-bg pr-7 pl-8 text-meta outline-none placeholder:text-ink-3/70 focus:border-accent/60"
            />
            {query && (
              <button
                aria-label="Clear search"
                onClick={() => setQuery("")}
                className="absolute top-1/2 right-2 touch:right-0 grid place-items-center touch:size-10 -translate-y-1/2 text-ink-3 hover:text-ink"
              >
                <X size={13} />
              </button>
            )}
          </div>
          <Segmented
            wrap
            value={filter.kind ?? ""}
            onChange={(v) => setFilter({ kind: v })}
            options={KINDS.map((k) => ({
              value: k.value,
              label: (
                <>
                  {k.label}
                  {k.value && (
                    <span className="text-micro text-ink-3 tabular-nums">
                      {facets.data?.kinds.find((f) => f.value === k.value)?.count ?? 0}
                    </span>
                  )}
                </>
              ),
            }))}
          />
          <FacetMenu
            label="Who"
            value={filter.actor}
            facets={facets.data?.actors}
            onChange={(actor) => setFilter({ actor })}
            render={(v) => (
              <span className="flex items-center gap-1.5">
                <SourceAvatar source={v === "agent-hub" ? "" : v} size={15} />
                {actorName(v)}
                {sourceInfo(v).label !== v && v !== "agent-hub" && (
                  <span className="font-mono text-micro text-ink-3">{v}</span>
                )}
              </span>
            )}
          />
          <FacetMenu
            label="Tool"
            value={filter.tool}
            facets={facets.data?.tools}
            onChange={(tool) => setFilter({ tool })}
            render={(v) => <span className="font-mono text-meta">{v}</span>}
          />
          <FacetMenu
            label="Server"
            value={filter.server}
            facets={facets.data?.servers}
            onChange={(server) => setFilter({ server })}
            render={(v) => (
              <span className="flex items-center gap-1.5">
                <Server size={12} className="text-ink-3" />
                {v}
              </span>
            )}
          />
          <button
            onClick={() => setFilter({ errors: !filter.errors })}
            className={cn(
              "flex h-8 touch:min-h-10 items-center gap-1.5 rounded-lg border px-2.5 text-meta font-medium transition-colors",
              filter.errors
                ? "border-danger/40 bg-danger/10 text-danger"
                : "border-line text-ink-2 hover:bg-hover hover:text-ink",
            )}
          >
            <AlertCircle size={13} /> Errors
            <span className="text-micro tabular-nums opacity-70">{facets.data?.errors ?? 0}</span>
          </button>
          {filter.session && (
            <button
              onClick={() => setFilter({ session: "" })}
              className="flex h-8 touch:min-h-10 items-center gap-1.5 rounded-lg border border-accent/40 bg-accent-soft px-2.5 text-meta font-medium"
            >
              <span className="text-ink-3">Session</span>
              <span className="font-mono">{filter.session.slice(0, 8)}</span>
              <X size={13} className="text-ink-3" />
            </button>
          )}
          {filtered && (
            <button
              onClick={() => {
                setQuery("");
                setParams(new URLSearchParams(), { replace: true });
              }}
              className="h-8 touch:min-h-10 rounded-lg px-2 text-meta text-ink-3 hover:text-ink"
            >
              Clear filters
            </button>
          )}
        </div>
      </div>

      <div className="flex-1 overflow-y-auto px-4 pb-24 sm:px-8">
        <div className="mx-auto max-w-[1080px]">
          {facets.isError && !facets.data && list.data && <LoadError what="activity filters" retry={facets.refetch} />}
          <StateGate query={list} what="activity" rows={4}>
            {entries.length === 0 && (
              <EmptyState
                title={filtered ? "Nothing matches" : "Nothing logged yet"}
                hint={filtered ? "Try fewer filters." : "Tool calls from Claude and Codex will appear here."}
              />
            )}
            {days.map((d) => (
              <section key={d.label}>
                <h2 className="sticky top-0 z-10 -mx-2 bg-panel/90 px-2 pt-5 pb-2 text-meta font-semibold tracking-wide text-ink-3 uppercase backdrop-blur">
                  {d.label}
                </h2>
                <div className="flex flex-col">
                  <AnimatePresence initial={false}>
                    {d.items.map((e) => (
                      <Row key={e.id} e={e} onOpen={() => setOpen(e.id)} onFilter={setFilter} />
                    ))}
                  </AnimatePresence>
                </div>
              </section>
            ))}
            {list.hasNextPage && (
              <div className="mt-6 flex justify-center">
                <Button onClick={() => list.fetchNextPage()} disabled={list.isFetchingNextPage}>
                  {list.isFetchingNextPage && <Loader2 size={14} className="animate-spin" />}
                  Load older
                </Button>
              </div>
            )}
          </StateGate>
        </div>
      </div>
      <EntrySheet id={open} onClose={() => setOpen(null)} onFilter={(f) => (setOpen(null), setFilter(f))} />
    </main>
  );
}

function KindIcon({ e }: { e: ActivityEntry }) {
  if (e.kind === "session") return <PlugZap size={13} />;
  if (e.kind === "change") return <History size={13} />;
  return <Wrench size={13} />;
}

function Row({
  e,
  onOpen,
  onFilter,
}: {
  e: ActivityEntry;
  onOpen: () => void;
  onFilter: (f: Partial<ActivityFilter>) => void;
}) {
  const label = toolLabel(e);
  const failed = !!e.error;
  return (
    <motion.button
      layout="position"
      initial={{ opacity: 0, backgroundColor: "var(--accent-soft)" }}
      animate={{ opacity: 1, backgroundColor: "rgba(0,0,0,0)" }}
      transition={{ duration: 0.8 }}
      onClick={onOpen}
      className="group grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 lg:grid-cols-[64px_128px_minmax(0,240px)_minmax(0,1fr)_auto] rounded-lg px-2 py-2 text-left hover:!bg-hover/60"
    >
      <span className="font-mono text-meta text-ink-3 tabular-nums">{clock(e.at)}</span>
      <span
        role="link"
        onClick={(ev) => {
          ev.stopPropagation();
          onFilter({ actor: e.actor });
        }}
        className="flex min-w-0 items-center gap-1.5 text-meta text-ink-2 hover:text-ink"
        title={`Only ${e.actor}`}
      >
        <SourceAvatar source={e.actor === "agent-hub" ? "" : e.actor} size={16} />
        <span className="truncate">{actorName(e.actor)}</span>
      </span>
      <span className="flex min-w-0 items-center gap-1.5 max-lg:col-span-full max-lg:row-start-1">
        <span className={cn("shrink-0", failed ? "text-danger" : label.via ? "text-accent" : "text-ink-3")}>
          {failed ? <AlertCircle size={13} /> : <KindIcon e={e} />}
        </span>
        <span className={cn("truncate font-mono text-meta font-medium", failed && "text-danger")}>{label.main}</span>
      </span>
      <span className="min-w-0 truncate text-meta text-ink-3 max-lg:col-span-full max-lg:row-start-2 max-lg:empty:hidden">
        {failed ? <span className="text-danger/80">{e.error}</span> : e.summary || e.target}
      </span>
      <span className="flex items-center gap-3 text-meta text-ink-3 tabular-nums">
        {e.kind === "call" && e.output_size > 0 && <span className="hidden md:inline">{fmtBytes(e.output_size)}</span>}
        {e.kind === "call" && (
          <span className={cn("w-14 text-right", e.duration_ms > 5000 && "text-warn")}>{fmtMs(e.duration_ms)}</span>
        )}
      </span>
    </motion.button>
  );
}

function FacetMenu({
  label,
  value,
  facets,
  onChange,
  render,
}: {
  label: string;
  value?: string;
  facets?: Facet[];
  onChange: (v: string) => void;
  render: (v: string) => React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);
  if (!facets?.length && !value) return null;
  return (
    <div ref={ref} className="relative">
      <button
        onClick={() => setOpen((o) => !o)}
        className={cn(
          "flex h-8 touch:min-h-10 items-center gap-1.5 rounded-lg border px-2.5 text-meta font-medium transition-colors",
          value ? "border-accent/40 bg-accent-soft text-ink" : "border-line text-ink-2 hover:bg-hover hover:text-ink",
        )}
      >
        <span className={cn(value && "text-ink-3")}>{label}</span>
        {value && render(value)}
        {value ? (
          <X
            size={13}
            className="text-ink-3 hover:text-ink"
            onClick={(e) => {
              e.stopPropagation();
              onChange("");
            }}
          />
        ) : (
          <ChevronDown size={13} className="text-ink-3" />
        )}
      </button>
      <AnimatePresence>
        {open && (
          <motion.div
            initial={{ opacity: 0, y: -4, scale: 0.98 }}
            animate={{ opacity: 1, y: 0, scale: 1 }}
            exit={{ opacity: 0, y: -4, scale: 0.98 }}
            transition={{ duration: 0.12 }}
            className="absolute top-full mt-1.5 left-0 z-30 max-h-80 min-w-56 overflow-y-auto rounded-xl border border-line bg-panel p-1 shadow-float"
          >
            {facets?.map((f) => (
              <button
                key={f.value}
                onClick={() => {
                  onChange(f.value === value ? "" : f.value);
                  setOpen(false);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-meta hover:bg-hover"
              >
                <span className="min-w-0 flex-1 truncate">{render(f.value)}</span>
                <span className="text-micro text-ink-3 tabular-nums">{f.count}</span>
                <Check size={13} className={cn("text-accent", f.value !== value && "invisible")} />
              </button>
            ))}
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

function ClearButton({ total }: { total: number }) {
  const qc = useQueryClient();
  if (!total) return null;
  return (
    <ConfirmButton
      label="Clear log"
      size="md"
      icon={<Trash2 size={14} />}
      confirmLabel={`Delete all ${total} entries?`}
      onConfirm={async () => {
        await api.clearActivity();
        qc.invalidateQueries({ queryKey: ["activity"] });
        toast("Activity log cleared");
      }}
    />
  );
}

/** Pretty-prints JSON; leaves anything else as it is. */
function pretty(text: string) {
  const t = text.trim();
  if (!t || !"[{".includes(t[0])) return text;
  try {
    return JSON.stringify(JSON.parse(t), null, 2);
  } catch {
    return text;
  }
}

function Block({ title, text, tone }: { title: string; text: string; tone?: "danger" }) {
  const [copied, setCopied] = useState(false);
  const [all, setAll] = useState(false);
  const shown = pretty(text);
  const long = shown.length > 6000;
  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between">
        <span className="text-meta font-semibold tracking-wide text-ink-3 uppercase">{title}</span>
        <button
          onClick={async () => {
            if (!(await copyText(shown))) return;
            setCopied(true);
            setTimeout(() => setCopied(false), 1200);
          }}
          className="flex touch:min-h-10 items-center gap-1 rounded px-1.5 py-0.5 text-meta text-ink-3 hover:bg-hover hover:text-ink"
        >
          {copied ? <Check size={12} className="text-ok" /> : <Copy size={12} />} {copied ? "Copied" : "Copy"}
        </button>
      </div>
      <pre
        className={cn(
          "max-h-[52vh] overflow-auto rounded-lg border px-3 py-2.5 font-mono text-meta leading-relaxed break-words whitespace-pre-wrap",
          tone === "danger" ? "border-danger/30 bg-danger/5 text-danger" : "border-line bg-bg",
        )}
      >
        {long && !all ? shown.slice(0, 6000) : shown}
      </pre>
      {long && !all && (
        <button onClick={() => setAll(true)} className="mt-1 text-meta text-accent hover:underline">
          Show all {fmtBytes(shown.length)}
        </button>
      )}
    </div>
  );
}

function EntrySheet({
  id,
  onClose,
  onFilter,
}: {
  id: number | null;
  onClose: () => void;
  onFilter: (f: Partial<ActivityFilter>) => void;
}) {
  const { data: e } = useActivityEntry(id);
  const [last, setLast] = useState(e);
  if (e && e !== last) setLast(e);
  const x = e ?? last;
  const label = x ? toolLabel(x) : null;
  return (
    <Sheet
      open={id !== null}
      onClose={onClose}
      width={640}
      title={<span className="font-mono">{label?.main ?? "…"}</span>}
      subtitle={
        x && (
          <span className="flex items-center gap-1.5">
            <SourceAvatar source={x.actor === "agent-hub" ? "" : x.actor} size={14} />
            {actorName(x.actor)} · {new Date(x.at).toLocaleString()}
            {x.kind === "call" && ` · ${fmtMs(x.duration_ms)}`}
          </span>
        )
      }
    >
      {x && (
        <div className="flex flex-col gap-5 px-6 py-5">
          <div className="flex flex-wrap gap-1.5">
            <Chip onClick={() => onFilter({ actor: x.actor })}>All by {actorName(x.actor)}</Chip>
            <Chip onClick={() => onFilter({ tool: x.tool })}>
              All <span className="font-mono">{x.tool}</span>
            </Chip>
            {x.server && <Chip onClick={() => onFilter({ server: x.server })}>All on {x.server}</Chip>}
            {x.folder && (
              <span
                className="flex h-7 items-center gap-1 rounded-md px-2 font-mono text-meta text-ink-3"
                title={x.folder}
              >
                in {tilde(x.folder)}
              </span>
            )}
            {x.session && (
              <Chip onClick={() => onFilter({ session: x.session })} title={`Session ${x.session}`}>
                This session <span className="font-mono text-ink-3">{x.session.slice(0, 8)}</span>
              </Chip>
            )}
          </div>
          {x.error && <Block title="Error" text={x.error} tone="danger" />}
          {x.input && <Block title={x.kind === "change" ? "Details" : "Input"} text={x.input} />}
          {x.kind === "call" &&
            (x.output && x.output.trim() !== x.error?.trim() ? (
              <Block title="Output" text={x.output} />
            ) : (
              !x.error && <p className="text-meta text-ink-3">No output.</p>
            ))}
          {x.kind === "change" && x.target && (
            <p className="flex items-center gap-1.5 text-meta text-ink-2">
              <ArrowRight size={13} className="text-ink-3" /> <span className="font-mono">{x.target}</span>
            </p>
          )}
        </div>
      )}
    </Sheet>
  );
}

function Chip({ children, onClick, title }: { children: React.ReactNode; onClick: () => void; title?: string }) {
  return (
    <button
      onClick={onClick}
      title={title}
      className="flex h-7 items-center gap-1 rounded-md bg-raised px-2 text-meta text-ink-2 transition-colors hover:bg-hover hover:text-ink"
    >
      {children}
    </button>
  );
}

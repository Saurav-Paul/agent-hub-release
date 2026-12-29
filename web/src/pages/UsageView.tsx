import { useMemo } from "react";
import { Link, useSearchParams } from "react-router";
import { Info } from "lucide-react";
import type { UsageItem, UsageKind } from "../lib/api";
import { useUsage } from "../lib/queries";
import { cn, relTime } from "../lib/util";
import { EmptyState, StateGate } from "../components/states";
import { PageHeader, Segmented } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";

const kindInfo: Record<UsageKind, { label: string; path: (name: string) => string; how: string }> = {
  note: { label: "Notes", path: (n) => `/notes/${n}`, how: "counted when an agent opens a note" },
  skill: { label: "Skills", path: (n) => `/skills/${n}`, how: "counted from Claude Code and Codex sessions" },
  agent: { label: "Subagents", path: (n) => `/subagents/${n}`, how: "counted when Claude Code runs a subagent" },
  server: { label: "MCP servers", path: () => "/servers", how: "counted from calls through agent-hub and in sessions" },
  memory: { label: "Memories", path: () => "/memory", how: "counted when an agent reads a memory in full" },
};
const ORDER: UsageKind[] = ["skill", "agent", "server", "note", "memory"];

/** The toggle between the activity log and usage, shared by both views. */
export function ViewSwitch() {
  const [params, setParams] = useSearchParams();
  return (
    <Segmented
      value={params.get("view") === "usage" ? "usage" : "log"}
      onChange={(v) => setParams(v === "usage" ? { view: "usage" } : {}, { replace: true })}
      options={[
        { value: "log", label: "Log" },
        { value: "usage", label: "Usage" },
      ]}
    />
  );
}

/**
 * What agents actually used in the last 90 days, the unused first: fewer,
 * sharper skills, notes and servers help agents more than many.
 */
export function UsageView() {
  const usage = useUsage();
  const [params, setParams] = useSearchParams();
  const kind = (ORDER.includes(params.get("kind") as UsageKind) ? params.get("kind") : "skill") as UsageKind;
  const kinds = useMemo(() => new Map(usage.data?.kinds.map((k) => [k.kind, k.items])), [usage.data]);
  const items = kinds.get(kind) ?? [];
  const unused = items.filter((i) => i.uses === 0);
  const used = items.filter((i) => i.uses > 0).sort((a, b) => b.uses - a.uses);
  const max = used[0]?.uses ?? 1;
  const since = usage.data?.since;
  const young = since && Date.now() - new Date(since).getTime() < 80 * 864e5;

  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-y-auto bg-panel">
      <div className={pageSpacing.toolbar}>
        <PageHeader
          className={cn("mx-auto", pageWidth.wide)}
          title="Activity"
          description="See what your agents used in the last 90 days. Unused items appear first."
          actions={<ViewSwitch />}
        />
        <div className="mx-auto mt-5 flex max-w-[1080px] flex-wrap items-center gap-3">
          <Segmented
            wrap
            value={kind}
            onChange={(k) => setParams({ view: "usage", kind: k }, { replace: true })}
            options={ORDER.map((k) => {
              const n = kinds.get(k)?.filter((i) => i.uses === 0).length ?? 0;
              return {
                value: k,
                label: (
                  <>
                    {kindInfo[k].label}
                    {n > 0 && <span className="text-micro text-ink-3 tabular-nums">{n} unused</span>}
                  </>
                ),
              };
            })}
          />
        </div>
      </div>

      <div className="mx-auto w-full max-w-[1080px] px-4 pt-6 pb-24 sm:px-8">
        {since && (
          <p className="mb-6 flex items-start gap-2 text-meta leading-relaxed text-ink-3">
            <Info size={13} className="mt-0.5 shrink-0" />
            <span>
              {kindInfo[kind].label} are {kindInfo[kind].how}.{" "}
              {young
                ? `History goes back to ${new Date(since).toLocaleDateString()}, so “unused” means since then.`
                : "Counted over the last 90 days."}
            </span>
          </p>
        )}
        <StateGate query={usage} what="usage">
          {items.length === 0 && <EmptyState title={`No ${kindInfo[kind].label.toLowerCase()} yet`} />}
          {unused.length > 0 && (
            <Section title={`Not used · ${unused.length}`}>
              {unused.map((i) => (
                <Row key={i.name} kind={kind} i={i} max={max} />
              ))}
            </Section>
          )}
          {used.length > 0 && (
            <Section title={`Used · ${used.length}`}>
              {used.map((i) => (
                <Row key={i.name} kind={kind} i={i} max={max} />
              ))}
            </Section>
          )}
        </StateGate>
      </div>
    </main>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="mb-8">
      <h2 className="mb-2 px-1 text-meta font-medium tracking-wide text-ink-3 uppercase">{title}</h2>
      <div className="flex flex-col divide-y divide-line overflow-hidden rounded-xl border border-line">{children}</div>
    </section>
  );
}

function Row({ kind, i, max }: { kind: UsageKind; i: UsageItem; max: number }) {
  const fresh = !i.uses && i.updated_at && Date.now() - new Date(i.updated_at).getTime() < 14 * 864e5;
  return (
    <Link
      to={kindInfo[kind].path(i.name)}
      className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5 lg:flex-nowrap transition-colors hover:bg-hover/40"
    >
      <div className="min-w-0 flex-1 max-lg:basis-full">
        <div className={cn("truncate text-body", kind === "note" || kind === "memory" ? "" : "font-mono")}>
          {kind === "note" || kind === "memory" ? i.title : i.name}
        </div>
        {kind !== "note" && kind !== "memory" && i.title && i.title !== i.name && (
          <div className="truncate text-meta text-ink-3">{i.title}</div>
        )}
      </div>
      {i.uses > 0 ? (
        <>
          <div className="hidden w-32 lg:block">
            <div className="h-1.5 rounded-full bg-raised">
              <div
                className="h-1.5 rounded-full bg-accent"
                style={{ width: `${Math.max(4, (i.uses / max) * 100)}%` }}
              />
            </div>
          </div>
          <span className="lg:w-16 lg:text-right text-meta tabular-nums">{i.uses}×</span>
          <span className="lg:w-24 lg:text-right text-meta text-ink-3">{i.last_used ? relTime(i.last_used) : ""}</span>
        </>
      ) : (
        <span className="text-meta text-ink-3">
          {fresh ? "added recently" : i.updated_at ? `changed ${relTime(i.updated_at)}` : ""}
        </span>
      )}
    </Link>
  );
}

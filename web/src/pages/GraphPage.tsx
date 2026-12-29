import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { ArrowUpRight, CircleDashed, Maximize2, Search, Unlink, X } from "lucide-react";
import { useGraph } from "../lib/queries";
import { linkKey } from "../lib/links";
import { cn, relTime, sourceInfo } from "../lib/util";
import { EmptyState, StateGate } from "../components/states";
import { GraphCanvas, colourTags, tagColor, type GraphHandle } from "../components/GraphCanvas";
import { Button, Kbd, PageHeader, SourceAvatar } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";

export function GraphPage() {
  const graph = useGraph();
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const handle = useRef<GraphHandle>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [showMissing, setShowMissing] = useState(false);
  const [lens, setLens] = useState<null | "unlinked" | { tag: string }>(null);
  const selected = params.get("note");
  const setSelected = useCallback(
    (id: string | null) => {
      if (id?.startsWith("missing:")) return;
      setParams(id ? { note: id } : {}, { replace: true });
    },
    [setParams],
  );
  const open = useCallback(
    (id: string) =>
      navigate(id.startsWith("missing:") ? `/notes/new?title=${encodeURIComponent(id.slice(8))}` : `/notes/${id}`),
    [navigate],
  );

  const data = graph.data;
  const degree = useMemo(() => {
    const d = new Map<string, number>();
    for (const e of data?.edges ?? []) {
      d.set(e.source, (d.get(e.source) ?? 0) + 1);
      d.set(e.target, (d.get(e.target) ?? 0) + 1);
    }
    return d;
  }, [data]);
  const unlinked = useMemo(() => (data?.nodes ?? []).filter((n) => !degree.get(n.slug)), [data, degree]);
  const groups = useMemo(() => colourTags(data?.nodes ?? []), [data]);
  const tags = useMemo(() => {
    const c = new Map<string, number>();
    for (const g of groups.values()) if (g) c.set(g, (c.get(g) ?? 0) + 1);
    return [...c.entries()].sort((a, b) => b[1] - a[1]).slice(0, 8);
  }, [groups]);
  const dot = (slug: string) => tagColor(groups.get(slug));

  // Search matches title, tags and the start of the text.
  const matches = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q || !data) return null;
    return data.nodes.filter(
      (n) =>
        n.title.toLowerCase().includes(q) || n.tags.some((t) => t.includes(q)) || n.excerpt.toLowerCase().includes(q),
    );
  }, [query, data]);

  const highlight = useMemo(() => {
    if (matches) return new Set(matches.map((n) => n.slug));
    if (lens === "unlinked") return new Set(unlinked.map((n) => n.slug));
    if (lens) return new Set((data?.nodes ?? []).filter((n) => n.tags.includes(lens.tag)).map((n) => n.slug));
    return null;
  }, [matches, lens, unlinked, data]);

  const node = data?.nodes.find((n) => n.slug === selected);
  const neighbours = useMemo(() => {
    if (!data || !selected) return [];
    const ids = new Set<string>();
    for (const e of data.edges) {
      if (e.source === selected) ids.add(e.target);
      if (e.target === selected) ids.add(e.source);
    }
    return data.nodes.filter((n) => ids.has(n.slug));
  }, [data, selected]);
  const missingFrom = (data?.missing ?? []).filter((m) => m.source === selected);

  // "/" focuses search; Escape clears it, then the selection.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing = document.activeElement === searchRef.current;
      if (e.key === "/" && !typing) {
        e.preventDefault();
        searchRef.current?.focus();
      } else if (e.key === "Escape") {
        if (query) setQuery("");
        else if (lens) setLens(null);
        else setSelected(null);
        searchRef.current?.blur();
      } else if (e.key === "Enter" && selected && !typing && !(e.target instanceof HTMLButtonElement)) {
        open(selected);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [query, lens, selected, setSelected, open]);

  const pick = (slug: string) => {
    setSelected(slug);
    handle.current?.centerOn(slug);
  };

  if (!data || !data.nodes.length)
    return (
      <main className="min-w-0 flex-1 overflow-y-auto bg-panel">
        <div className={cn(pageSpacing.body, pageWidth.narrow)}>
          <PageHeader title="Graph" />
          <div className="mt-5">
            <StateGate query={graph} what="the graph">
              <EmptyState
                title="Your notes appear here"
                hint={
                  <>
                    Connect them with <code>[[links]]</code>.
                  </>
                }
                action={
                  <Button variant="primary" onClick={() => navigate("/notes/new")}>
                    Write a note
                  </Button>
                }
              />
            </StateGate>
          </div>
        </div>
      </main>
    );

  return (
    <main className="@container relative flex min-w-0 flex-1 overflow-hidden bg-panel">
      <div className="absolute inset-0 [background-image:radial-gradient(var(--line)_1px,transparent_1px)] [background-size:22px_22px] opacity-60" />
      <GraphCanvas
        data={data}
        showMissing={showMissing}
        highlight={highlight}
        selected={selected}
        onSelect={setSelected}
        onOpen={open}
        handle={handle}
      />

      {/* top left: what this is and how to narrow it */}
      <div className="pointer-events-none absolute inset-x-2 top-2 flex items-start gap-2 @lg:inset-x-4 @lg:top-4">
        <div className="pointer-events-auto max-h-[45dvh] w-[300px] min-w-0 overflow-y-auto rounded-2xl border border-line bg-panel/85 p-3 shadow-float backdrop-blur-md">
          <div className="flex items-baseline justify-between px-1">
            <PageHeader title="Graph" pane />
            <span className="text-meta text-ink-3 tabular-nums">
              {data.nodes.length} {data.nodes.length === 1 ? "note" : "notes"} · {data.edges.length}{" "}
              {data.edges.length === 1 ? "link" : "links"}
            </span>
          </div>
          <div className="relative mt-2.5">
            <Search size={14} className="absolute top-1/2 left-2.5 -translate-y-1/2 text-ink-3" />
            <input
              ref={searchRef}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && matches?.[0]) {
                  pick(matches[0].slug);
                  e.currentTarget.blur();
                }
              }}
              placeholder="Find a note"
              className="h-8.5 touch:h-10 w-full rounded-lg border border-line bg-bg/70 pr-8 pl-8 text-body outline-none placeholder:text-ink-3/80 focus:border-accent/60"
            />
            {query ? (
              <button
                aria-label="Clear search"
                onClick={() => setQuery("")}
                className="absolute top-1/2 right-2 -translate-y-1/2 text-ink-3 hover:text-ink"
              >
                <X size={13} />
              </button>
            ) : (
              <span className="absolute top-1/2 right-2 -translate-y-1/2">
                <Kbd>/</Kbd>
              </span>
            )}
          </div>
          <AnimatePresence initial={false}>
            {matches && (
              <motion.ul
                initial={{ height: 0, opacity: 0 }}
                animate={{ height: "auto", opacity: 1 }}
                exit={{ height: 0, opacity: 0 }}
                className="mt-1.5 max-h-56 overflow-y-auto"
              >
                {matches.length === 0 && <li className="px-2 py-1.5 text-meta text-ink-3">No note matches</li>}
                {matches.slice(0, 12).map((n) => (
                  <li key={n.slug}>
                    <button
                      onClick={() => pick(n.slug)}
                      className="flex w-full touch:min-h-10 items-center gap-2 rounded-md px-2 py-1.5 text-left text-meta hover:bg-hover"
                    >
                      <span className="size-2 shrink-0 rounded-full" style={{ background: dot(n.slug) }} />
                      <span className="truncate">{n.title}</span>
                    </button>
                  </li>
                ))}
              </motion.ul>
            )}
          </AnimatePresence>

          {tags.length > 0 && (
            <div className="mt-3 flex flex-wrap gap-1 px-0.5">
              {tags.map(([t, c]) => {
                const on = typeof lens === "object" && lens?.tag === t;
                return (
                  <button
                    key={t}
                    aria-pressed={on}
                    onClick={() => setLens(on ? null : { tag: t })}
                    className={cn(
                      "flex h-6 touch:min-h-10 max-w-full items-center gap-1.5 rounded-md border px-1.5 text-meta transition-all",
                      on ? "border-accent/50 bg-accent-soft text-ink" : "border-transparent text-ink-2 hover:bg-hover",
                    )}
                  >
                    <span className="size-2 rounded-full" style={{ background: tagColor(t) }} />
                    <span className="truncate">{t}</span>
                    <span className="text-ink-3 tabular-nums">{c}</span>
                  </button>
                );
              })}
            </div>
          )}

          <div className="mt-2.5 flex gap-1 border-t border-line pt-2.5">
            <button
              onClick={() => setLens(lens === "unlinked" ? null : "unlinked")}
              disabled={!unlinked.length}
              className={cn(
                "flex min-h-7 touch:min-h-10 flex-1 items-center justify-center gap-1.5 rounded-md text-meta transition-all disabled:opacity-40",
                lens === "unlinked" ? "bg-warn-soft text-ink" : "text-ink-2 hover:bg-hover",
              )}
              title="Show notes without links"
            >
              <Unlink size={12} /> {unlinked.length} unlinked
            </button>
            <button
              onClick={() => setShowMissing((v) => !v)}
              disabled={!data.missing.length}
              className={cn(
                "flex min-h-7 touch:min-h-10 flex-1 items-center justify-center gap-1.5 rounded-md text-meta transition-all disabled:opacity-40",
                showMissing ? "bg-accent-soft text-ink" : "text-ink-2 hover:bg-hover",
              )}
              title="Links to notes nobody has written yet"
            >
              <CircleDashed size={12} /> {new Set(data.missing.map((m) => m.target)).size} not written
            </button>
          </div>
        </div>
        <div className="flex-1" />
        <button
          onClick={() => handle.current?.fit()}
          className="pointer-events-auto flex size-9 touch:size-10 shrink-0 items-center justify-center rounded-xl border border-line bg-panel/85 text-ink-2 shadow-float backdrop-blur-md hover:text-ink"
          title="Fit everything"
        >
          <Maximize2 size={15} />
        </button>
      </div>

      {/* bottom left: an unlinked list when that lens is on */}
      <AnimatePresence>
        {lens === "unlinked" && !matches && (
          <motion.div
            initial={{ opacity: 0, y: 8 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: 8 }}
            className="absolute bottom-3 left-3 max-h-[40dvh] w-[min(300px,calc(100%-24px))] overflow-y-auto rounded-2xl border border-line bg-panel/90 p-3 shadow-float backdrop-blur-md"
          >
            <p className="px-1 text-meta leading-relaxed text-ink-3">
              Nothing links to these yet. Add a <code className="font-mono">[[link]]</code> from a related note so you
              and your agents can reach them.
            </p>
            <ul className="mt-2 max-h-48 overflow-y-auto">
              {unlinked.map((n) => (
                <li key={n.slug}>
                  <button
                    onClick={() => pick(n.slug)}
                    className="w-full truncate rounded-md px-2 py-1.5 text-left text-meta hover:bg-hover"
                  >
                    {n.title}
                  </button>
                </li>
              ))}
            </ul>
          </motion.div>
        )}
      </AnimatePresence>

      {/* right: the selected note */}
      <AnimatePresence>
        {node && (
          <motion.aside
            key="card"
            initial={{ opacity: 0, x: 16 }}
            animate={{ opacity: 1, x: 0 }}
            exit={{ opacity: 0, x: 16 }}
            transition={{ type: "spring", bounce: 0, duration: 0.35 }}
            className="absolute right-3 bottom-3 flex max-h-[48dvh] w-[min(340px,calc(100%-24px))] wrap-anywhere @[720px]:top-16 @[720px]:right-4 @[720px]:bottom-auto @[720px]:max-h-[calc(100%-5rem)] flex-col overflow-hidden rounded-2xl border border-line bg-panel/90 shadow-float backdrop-blur-md"
          >
            <div className="flex items-start gap-2 px-5 pt-4">
              <h2 className="flex-1 text-[16px] leading-snug font-semibold">{node.title}</h2>
              <button
                aria-label="Close note details"
                onClick={() => setSelected(null)}
                className="-mr-1 rounded-md p-1 text-ink-3 hover:bg-hover hover:text-ink"
              >
                <X size={14} />
              </button>
            </div>
            <div className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 px-5 text-meta text-ink-3">
              <SourceAvatar source={node.updated_by} size={16} />
              {sourceInfo(node.updated_by).label} · {relTime(node.updated_at)}
              {node.tags.map((t) => (
                <span key={t} className="flex items-center gap-1">
                  <span className="size-1.5 rounded-full" style={{ background: tagColor(t) }} />
                  {t}
                </span>
              ))}
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto px-5 pt-3 pb-4">
              {node.excerpt && <p className="text-body leading-relaxed text-ink-2">{node.excerpt}</p>}
              {neighbours.length > 0 && (
                <>
                  <div className="mt-4 mb-1.5 text-micro font-medium tracking-wide text-ink-3 uppercase">Connected</div>
                  {neighbours.map((n) => (
                    <button
                      key={n.slug}
                      onClick={() => pick(n.slug)}
                      className="flex w-full items-center gap-2 rounded-md px-1.5 py-1 text-left text-meta hover:bg-hover"
                    >
                      <span className="size-2 shrink-0 rounded-full" style={{ background: dot(n.slug) }} />
                      <span className="truncate">{n.title}</span>
                    </button>
                  ))}
                </>
              )}
              {missingFrom.length > 0 && (
                <>
                  <div className="mt-4 mb-1.5 text-micro font-medium tracking-wide text-ink-3 uppercase">
                    Not written yet
                  </div>
                  {missingFrom.map((m) => (
                    <button
                      key={m.target}
                      onClick={() => open(`missing:${m.target}`)}
                      className="flex w-full items-center gap-2 rounded-md px-1.5 py-1 text-left text-meta text-ink-3 hover:bg-hover hover:text-ink"
                    >
                      <CircleDashed size={11} /> {m.target}
                    </button>
                  ))}
                </>
              )}
              {!neighbours.length && !missingFrom.length && (
                <p className="mt-4 text-meta text-ink-3">
                  Not linked to anything yet. Mention <code className="font-mono">[[{linkKey(node.slug)}]]</code> in a
                  related note to connect it.
                </p>
              )}
            </div>
            <div className="border-t border-line px-5 py-3">
              <Button variant="primary" className="w-full" onClick={() => open(node.slug)}>
                Open note <ArrowUpRight size={14} />
                <span className="ml-auto opacity-70">
                  <Kbd>↵</Kbd>
                </span>
              </Button>
            </div>
          </motion.aside>
        )}
      </AnimatePresence>

      {data.nodes.length > 0 && data.edges.length === 0 && !node && lens !== "unlinked" && !matches && (
        <div className="pointer-events-none absolute inset-x-4 bottom-8 flex justify-center">
          <div className="rounded-xl border border-line bg-panel/90 px-4 py-2.5 text-body text-ink-2 shadow-float backdrop-blur-md">
            Use <code className="font-mono">[[note-name]]</code> in a note to connect it to another.
          </div>
        </div>
      )}
    </main>
  );
}

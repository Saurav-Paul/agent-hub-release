// Under a note: what links here, what it links to, notes that look related
// but are not linked, and a small graph of its neighbourhood.
import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { motion } from "motion/react";
import { ArrowDownLeft, ArrowUpRight, CircleDashed, Link2, Network, Plus } from "lucide-react";
import { useGraph, useNoteLinks } from "../lib/queries";
import { EmptyState } from "../components/states";
import { LoadError } from "../components/ListPane";
import { GraphCanvas } from "../components/GraphCanvas";
import { cn } from "../lib/util";
import { plainLinks, useLinkIndex } from "../lib/links";

/** Adds [[slug]] under a "Related" heading, creating it at the end if needed. */
export function addRelatedLink(body: string, slug: string) {
  const line = `- [[${slug}]]`;
  const m = /^## Related[ \t]*$/m.exec(body);
  if (!m) return `${body.trimEnd()}\n\n## Related\n\n${line}\n`;
  // Insert after the last list item that follows the heading.
  const after = body.slice(m.index + m[0].length);
  const list = /^(\s*\n)*((?:[-*] .*\n?)*)/.exec(after)!;
  const at = m.index + m[0].length + list[0].length;
  const head = body.slice(0, at).replace(/\n?$/, "\n");
  return `${head}${line}\n${body.slice(at)}`;
}

export function NoteLinksPanel({ slug, onLink }: { slug: string; onLink: (slug: string) => void }) {
  const links = useNoteLinks(slug);
  const graph = useGraph();
  const navigate = useNavigate();
  const [linking, setLinking] = useState<string | null>(null);
  const { resolve } = useLinkIndex();
  const l = links.data;
  if (!l) return links.isError ? <LoadError what="note links" retry={() => links.refetch()} /> : null;
  const outgoing = l.outgoing.filter((r) => !r.missing);
  const missing = l.outgoing.filter((r) => r.missing);
  const connected = outgoing.length + l.backlinks.length > 0;

  return (
    <motion.section
      initial={{ opacity: 0 }}
      animate={{ opacity: 1 }}
      className="mt-10 border-t border-line pt-6"
      onDoubleClick={(e) => e.stopPropagation()}
    >
      {connected && graph.data && (
        <div className="relative mb-6 h-[180px] @lg/document:h-[220px] overflow-hidden rounded-2xl border border-line bg-bg/40">
          <GraphCanvas
            data={graph.data}
            focus={slug}
            depth={2}
            compact
            onSelect={(id) => id && id !== slug && navigate(`/notes/${id}`)}
          />
          <Link
            to={`/graph?note=${slug}`}
            className="absolute top-2.5 right-2.5 flex touch:min-h-10 items-center gap-1.5 rounded-lg border border-line bg-panel/85 px-2 py-1 text-meta text-ink-2 backdrop-blur hover:text-ink"
          >
            <Network size={12} /> Open in graph
          </Link>
        </div>
      )}

      <div className="grid gap-5 @lg/document:grid-cols-2">
        <Group icon={<ArrowDownLeft size={13} />} title="Linked from" count={l.backlinks.length}>
          {l.backlinks.length === 0 && <EmptyState inline title="No note links here yet." />}
          {l.backlinks.map((b) => (
            <Row key={b.slug} to={`/notes/${b.slug}`} title={b.title} sub={plainLinks(b.context, resolve)} />
          ))}
        </Group>
        <Group icon={<ArrowUpRight size={13} />} title="Links to" count={outgoing.length + missing.length}>
          {outgoing.length + missing.length === 0 && (
            <EmptyState
              inline
              title={
                <>
                  Write <code className="font-mono">[[</code> in the editor to link a note.
                </>
              }
            />
          )}
          {outgoing.map((r) => (
            <Row key={r.slug} to={`/notes/${r.slug}`} title={r.title ?? r.slug} />
          ))}
          {missing.map((r) => (
            <Row
              key={r.slug}
              to={`/notes/new?title=${encodeURIComponent(r.slug)}`}
              title={r.slug}
              sub="Open to write this note"
              missing
            />
          ))}
        </Group>
      </div>

      {l.related.length > 0 && (
        <div className="mt-6">
          <Group icon={<Link2 size={13} />} title="Related notes" hint="Similar topics without a link">
            {l.related.map((r) => (
              <div key={r.slug} className="group flex items-center gap-2">
                <Row to={`/notes/${r.slug}`} title={r.title} sub={r.snippet} />
                <button
                  onClick={() => {
                    setLinking(r.slug);
                    onLink(r.slug);
                  }}
                  disabled={linking === r.slug}
                  className="flex h-7 touch:min-h-10 shrink-0 items-center gap-1 rounded-md border border-line px-2 text-meta text-ink-2 transition-opacity pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 hover:border-accent/50 hover:bg-accent-soft hover:text-ink focus:opacity-100 disabled:opacity-50"
                  title={`Add [[${r.slug}]] under Related`}
                >
                  <Plus size={12} /> Link
                </button>
              </div>
            ))}
          </Group>
        </div>
      )}
    </motion.section>
  );
}

function Group({
  icon,
  title,
  count,
  hint,
  children,
}: {
  icon: React.ReactNode;
  title: string;
  count?: number;
  hint?: string;
  children: React.ReactNode;
}) {
  return (
    <div>
      <div className="mb-2 flex flex-wrap items-center gap-1.5 text-meta font-medium tracking-wide text-ink-3 uppercase">
        {icon}
        {title}
        {!!count && <span className="tabular-nums">{count}</span>}
        {hint && <span className="ml-1 font-normal tracking-normal normal-case">· {hint}</span>}
      </div>
      <div className="flex flex-col gap-0.5">{children}</div>
    </div>
  );
}

function Row({ to, title, sub, missing }: { to: string; title: string; sub?: string; missing?: boolean }) {
  return (
    <Link to={to} className="-mx-2 block min-w-0 flex-1 rounded-lg px-2 py-1.5 transition-colors hover:bg-hover">
      <span className={cn("flex items-center gap-1.5 text-body font-medium", missing ? "text-ink-3" : "text-ink")}>
        {missing && <CircleDashed size={12} />}
        <span className="truncate">{title}</span>
      </span>
      {sub && <span className="line-clamp-1 text-meta text-ink-3">{sub}</span>}
    </Link>
  );
}

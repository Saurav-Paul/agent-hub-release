// A line diff that reads like a review: unchanged runs fold away, additions
// and removals keep their exact text.
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { diffLines } from "diff";
import { ChevronsUpDown } from "lucide-react";
import { cn } from "../lib/util";

type Line = { kind: "same" | "add" | "del"; text: string; old?: number; new?: number };
type Block = { kind: "lines"; lines: Line[] } | { kind: "fold"; lines: Line[] };

const CONTEXT = 3;

export function Diff({
  before,
  after,
  label,
  sideBySide,
}: {
  before: string;
  after: string;
  label?: string;
  sideBySide?: boolean;
}) {
  // A thread or sidebar can leave very little room even on a laptop.
  const panel = useRef<HTMLDivElement>(null);
  const [split, setSplit] = useState(false);
  useLayoutEffect(() => {
    const el = panel.current;
    if (!el || !sideBySide) return;
    const measure = () => setSplit(el.clientWidth >= 640);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [sideBySide]);
  const blocks = useMemo(() => toBlocks(before, after), [before, after]);
  const added = blocks.flatMap((b) => b.lines).filter((l) => l.kind === "add").length;
  const removed = blocks.flatMap((b) => b.lines).filter((l) => l.kind === "del").length;
  return (
    <div ref={panel} className="overflow-hidden rounded-xl border border-line">
      {label && (
        <div className="flex items-center gap-2 border-b border-line bg-raised/60 px-3 py-1.5 font-mono text-meta text-ink-2">
          <span className="flex-1 truncate">{label}</span>
          {added > 0 && <span className="text-ok">+{added}</span>}
          {removed > 0 && <span className="text-danger">−{removed}</span>}
        </div>
      )}
      <div className="overflow-x-auto font-mono text-meta leading-[1.6]">
        {split && (
          <div className="grid grid-cols-2 border-b border-line bg-raised/60 font-sans font-medium text-ink-2">
            <span className="px-3 py-1">Base</span>
            <span className="border-l border-line px-3 py-1">Working tree</span>
          </div>
        )}
        {blocks.map((b, i) =>
          b.kind === "fold" ? (
            <Fold key={i} lines={b.lines} split={split} />
          ) : (
            <Lines key={i} lines={b.lines} split={split} />
          ),
        )}
        {added === 0 && removed === 0 && <div className="px-3 py-2 text-ink-3">No changes</div>}
      </div>
    </div>
  );
}

type LineProps = { lines: Line[]; split: boolean };

function Lines({ lines, split }: LineProps) {
  if (!split) return lines.map((line, i) => <LineCell key={i} line={line} />);
  // Each block is either context or a run of changes. Pair replacements
  // within the run and pad the shorter side until context resumes.
  const left = lines.filter((l) => l.old !== undefined);
  const right = lines.filter((l) => l.new !== undefined);
  return Array.from({ length: Math.max(left.length, right.length) }, (_, i) => (
    <div key={i} className="grid grid-cols-2 divide-x divide-line">
      <LineCell line={left[i]} side="old" />
      <LineCell line={right[i]} side="new" />
    </div>
  ));
}

function LineCell({ line: l, side }: { line?: Line; side?: "old" | "new" }) {
  if (!l) return <div className="bg-raised/50" />;
  return (
    <div
      className={cn(
        "flex",
        side ? "min-w-0" : "min-w-fit",
        l.kind === "add" && "bg-[color-mix(in_oklab,var(--ok)_12%,transparent)]",
        l.kind === "del" && "bg-[color-mix(in_oklab,var(--danger)_11%,transparent)]",
      )}
    >
      {side !== "new" && <span className="w-9 shrink-0 pr-2 text-right text-ink-3/70 select-none">{l.old ?? ""}</span>}
      {side !== "old" && <span className="w-9 shrink-0 pr-2 text-right text-ink-3/70 select-none">{l.new ?? ""}</span>}
      <span
        className={cn(
          "w-4 shrink-0 select-none",
          l.kind === "add" ? "text-ok" : l.kind === "del" ? "text-danger" : "text-transparent",
        )}
      >
        {l.kind === "add" ? "+" : l.kind === "del" ? "−" : " "}
      </span>
      <span className={cn("pr-4", side ? "min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]" : "whitespace-pre")}>
        {l.text || " "}
      </span>
    </div>
  );
}

function Fold({ lines, split }: LineProps) {
  const [open, setOpen] = useState(false);
  if (open) return <Lines lines={lines} split={split} />;
  return (
    <button
      onClick={() => setOpen(true)}
      className="flex w-full items-center gap-2 bg-raised/50 px-3 py-1 text-left text-meta text-ink-3 transition-colors hover:text-ink-2"
    >
      <ChevronsUpDown size={12} /> {lines.length} unchanged lines
    </button>
  );
}

function toBlocks(before: string, after: string): Block[] {
  const lines: Line[] = [];
  let o = 1;
  let n = 1;
  for (const part of diffLines(before, after)) {
    const texts = part.value.replace(/\n$/, "").split("\n");
    for (const text of texts) {
      if (part.added) lines.push({ kind: "add", text, new: n++ });
      else if (part.removed) lines.push({ kind: "del", text, old: o++ });
      else lines.push({ kind: "same", text, old: o++, new: n++ });
    }
  }
  // Fold unchanged runs longer than the context around changes.
  const blocks: Block[] = [];
  let i = 0;
  while (i < lines.length) {
    if (lines[i].kind !== "same") {
      const start = i;
      while (i < lines.length && lines[i].kind !== "same") i++;
      blocks.push({ kind: "lines", lines: lines.slice(start, i) });
      continue;
    }
    const start = i;
    while (i < lines.length && lines[i].kind === "same") i++;
    const run = lines.slice(start, i);
    const head = start === 0 ? 0 : CONTEXT;
    const tail = i === lines.length ? 0 : CONTEXT;
    if (run.length > head + tail + 2) {
      if (head) blocks.push({ kind: "lines", lines: run.slice(0, head) });
      blocks.push({ kind: "fold", lines: run.slice(head, run.length - tail) });
      if (tail) blocks.push({ kind: "lines", lines: run.slice(run.length - tail) });
    } else {
      blocks.push({ kind: "lines", lines: run });
    }
  }
  return blocks;
}

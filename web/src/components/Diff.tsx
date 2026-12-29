// A line diff that reads like a review: unchanged runs fold away, additions
// and removals keep their exact text.
import { useMemo, useState } from "react";
import { diffLines } from "diff";
import { ChevronsUpDown } from "lucide-react";
import { cn } from "../lib/util";

type Line = { kind: "same" | "add" | "del"; text: string; old?: number; new?: number };
type Block = { kind: "lines"; lines: Line[] } | { kind: "fold"; lines: Line[] };

const CONTEXT = 3;

export function Diff({ before, after, label }: { before: string; after: string; label?: string }) {
  const blocks = useMemo(() => toBlocks(before, after), [before, after]);
  const added = blocks.flatMap((b) => b.lines).filter((l) => l.kind === "add").length;
  const removed = blocks.flatMap((b) => b.lines).filter((l) => l.kind === "del").length;
  return (
    <div className="overflow-hidden rounded-xl border border-line">
      {label && (
        <div className="flex items-center gap-2 border-b border-line bg-raised/60 px-3 py-1.5 font-mono text-meta text-ink-2">
          <span className="flex-1 truncate">{label}</span>
          {added > 0 && <span className="text-ok">+{added}</span>}
          {removed > 0 && <span className="text-danger">−{removed}</span>}
        </div>
      )}
      <div className="overflow-x-auto font-mono text-meta leading-[1.6]">
        {blocks.map((b, i) =>
          b.kind === "fold" ? <Fold key={i} lines={b.lines} /> : <Lines key={i} lines={b.lines} />,
        )}
        {added === 0 && removed === 0 && <div className="px-3 py-2 text-ink-3">No changes</div>}
      </div>
    </div>
  );
}

function Lines({ lines }: { lines: Line[] }) {
  return (
    <>
      {lines.map((l, i) => (
        <div
          key={i}
          className={cn(
            "flex min-w-fit",
            l.kind === "add" && "bg-[color-mix(in_oklab,var(--ok)_12%,transparent)]",
            l.kind === "del" && "bg-[color-mix(in_oklab,var(--danger)_11%,transparent)]",
          )}
        >
          <span className="w-9 shrink-0 pr-2 text-right text-ink-3/70 select-none">{l.old ?? ""}</span>
          <span className="w-9 shrink-0 pr-2 text-right text-ink-3/70 select-none">{l.new ?? ""}</span>
          <span
            className={cn(
              "w-4 shrink-0 select-none",
              l.kind === "add" ? "text-ok" : l.kind === "del" ? "text-danger" : "text-transparent",
            )}
          >
            {l.kind === "add" ? "+" : l.kind === "del" ? "−" : " "}
          </span>
          <span className="pr-4 whitespace-pre">{l.text || " "}</span>
        </div>
      ))}
    </>
  );
}

function Fold({ lines }: { lines: Line[] }) {
  const [open, setOpen] = useState(false);
  if (open) return <Lines lines={lines} />;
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

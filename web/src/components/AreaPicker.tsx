import { useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { Check, FolderClosed, Plus } from "lucide-react";
import { useAreas } from "../lib/queries";
import { cn } from "../lib/util";

/** The note's area as a chip; click to pick another, start a new one or take it out. */
export function AreaPicker({ area, onChange }: { area: string; onChange: (area: string) => void }) {
  const areas = useAreas();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    document.addEventListener("mousedown", close);
    return () => document.removeEventListener("mousedown", close);
  }, [open]);

  const names = useMemo(() => (areas.data ?? []).map((a) => a.area), [areas.data]);
  const typed = text.trim().replace(/\s+/g, " ");
  const shown = names.filter((n) => n.toLowerCase().includes(typed.toLowerCase()));
  const isNew = typed && !names.some((n) => n.toLowerCase() === typed.toLowerCase());
  const pick = (a: string) => {
    if (a !== area) onChange(a);
    setOpen(false);
    setText("");
  };

  return (
    <div ref={box} className="relative inline-flex">
      <button
        onClick={() => setOpen((o) => !o)}
        title="The area this note belongs to"
        className={cn(
          "inline-flex h-5.5 touch:min-h-10 items-center gap-1 rounded-md px-1.5 text-meta font-medium transition-colors",
          area
            ? "bg-accent-soft text-accent-ink hover:brightness-110"
            : "border border-dashed border-line text-ink-3 hover:text-ink-2",
        )}
      >
        <FolderClosed size={11} />
        {area || "No area"}
      </button>
      <AnimatePresence>
        {open && (
          <motion.div
            initial={{ opacity: 0, y: -4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -4 }}
            transition={{ duration: 0.12 }}
            className="absolute top-full mt-1.5 left-0 z-40 w-56 rounded-xl border border-line bg-panel p-1 shadow-float"
          >
            <input
              autoFocus
              value={text}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") setOpen(false);
                if (e.key === "Enter" && typed) pick(isNew ? typed : (shown[0] ?? typed));
              }}
              maxLength={40}
              placeholder="Find or create an area"
              className="mb-1 h-8 touch:h-10 w-full rounded-lg bg-raised px-2.5 text-meta text-ink outline-none placeholder:text-ink-3 focus-visible:ring-2 focus-visible:ring-accent"
            />
            <div className="max-h-60 overflow-y-auto">
              {shown.map((n) => (
                <button
                  key={n}
                  onClick={() => pick(n)}
                  className="flex h-8 touch:h-10 w-full items-center gap-2 rounded-lg px-2.5 text-left text-body text-ink-2 hover:bg-hover hover:text-ink"
                >
                  <span className="flex-1 truncate">{n}</span>
                  {n === area && <Check size={13} className="text-accent" />}
                </button>
              ))}
              {isNew && (
                <button
                  onClick={() => pick(typed)}
                  className="flex h-8 touch:h-10 w-full items-center gap-2 rounded-lg px-2.5 text-left text-body text-ink-2 hover:bg-hover hover:text-ink"
                >
                  <Plus size={13} className="text-accent" />
                  <span className="truncate">
                    New area <span className="font-medium text-ink">{typed}</span>
                  </span>
                </button>
              )}
              {area && !typed && (
                <button
                  onClick={() => pick("")}
                  className="mt-1 flex h-8 touch:h-10 w-full items-center rounded-lg border-t border-line px-2.5 text-left text-meta text-ink-3 hover:bg-hover hover:text-ink-2"
                >
                  Take it out of {area}
                </button>
              )}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

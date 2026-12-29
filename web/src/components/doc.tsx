// Pieces shared by every editable document: notes, skills and agents.
import { Link } from "react-router";
import { lazy, useCallback, useState, type ReactNode } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertTriangle,
  ArrowLeft,
  BookOpen,
  Check,
  Columns2,
  Loader2,
  PanelLeftClose,
  PanelLeftOpen,
  PenLine,
} from "lucide-react";
import type { SaveState } from "../lib/useDraft";
import { usePref } from "../lib/theme";
import { cn, modKey } from "../lib/util";
import { useFocusMode } from "../pages/focus";
import { Button, Kbd, Segmented } from "./ui";

export type Mode = "read" | "split" | "edit";

// Keep CodeMirror out of read-only sessions, even when the window is idle.
export const Editor = lazy(() => import("./Editor").then((m) => ({ default: m.Editor })));

/** The read/split/write mode, remembering the last writing mode across documents. */
export function useEditMode(initial: "read" | "last") {
  const [lastMode, setLastMode] = useState<Mode>(() => (localStorage.getItem("editMode") as Mode) || "split");
  const [mode, setModeRaw] = useState<Mode>(initial === "read" ? "read" : lastMode);
  const setMode = useCallback((m: Mode) => {
    setModeRaw(m);
    if (m !== "read") {
      setLastMode(m);
      localStorage.setItem("editMode", m);
    }
  }, []);
  const reset = useCallback((m: "read" | "last") => {
    setModeRaw(m === "read" ? "read" : (localStorage.getItem("editMode") as Mode) || "split");
  }, []);
  return { mode, setMode, lastMode, reset };
}

export function useVim() {
  return usePref("vim", false);
}

export function ModeSwitch({ mode, onChange }: { mode: Mode; onChange: (m: Mode) => void }) {
  return (
    <Segmented<Mode>
      value={mode}
      onChange={onChange}
      options={[
        {
          value: "read",
          label: (
            <>
              <BookOpen size={13} /> <span className="hidden @lg:inline">Read</span>
            </>
          ),
          title: "Read",
        },
        {
          value: "split",
          label: (
            <>
              <Columns2 size={13} /> <span className="hidden @lg:inline">Split</span>
            </>
          ),
          title: "Write with live preview",
        },
        {
          value: "edit",
          label: (
            <>
              <PenLine size={13} /> <span className="hidden @lg:inline">Write</span>
            </>
          ),
          title: "Write",
        },
      ]}
    />
  );
}

export function VimToggle({ on, onChange }: { on: boolean; onChange: (v: boolean) => void }) {
  return (
    <button
      onClick={() => onChange(!on)}
      title="Vim keybindings"
      className={cn(
        "h-7 touch:min-h-10 rounded-md px-2 font-mono text-meta font-semibold transition-colors",
        on ? "bg-accent-soft text-accent-ink" : "text-ink-3 hover:bg-hover hover:text-ink-2",
      )}
    >
      VIM
    </button>
  );
}

export function FocusToggle({ what, backTo }: { what: string; backTo: string }) {
  const [focus, setFocus] = useFocusMode();
  return (
    <>
      <Link
        to={backTo}
        aria-label={`Back to ${what}`}
        className="grid place-items-center touch:size-10 rounded-md p-1.5 text-ink-2 hover:bg-hover @[740px]/browser:hidden"
      >
        <ArrowLeft size={16} />
      </Link>
      <button
        onClick={() => setFocus(!focus)}
        title={`${focus ? "Show" : "Hide"} ${what} (${modKey}.)`}
        className="hidden touch:size-10 rounded-md p-1.5 text-ink-3 transition-colors @[740px]/browser:block hover:bg-hover hover:text-ink"
      >
        {focus ? <PanelLeftOpen size={16} /> : <PanelLeftClose size={16} />}
      </button>
    </>
  );
}

export function SaveStatus({ state, hint }: { state: SaveState; hint?: string }) {
  const content = hint
    ? { icon: <span className="size-1.5 rounded-full bg-warn" />, text: hint }
    : {
        saved: { icon: <Check size={13} className="text-ok" />, text: "Saved" },
        dirty: { icon: <span className="size-1.5 rounded-full bg-ink-3" />, text: "Editing" },
        saving: { icon: <Loader2 size={13} className="animate-spin" />, text: "Saving" },
        error: { icon: <AlertTriangle size={13} className="text-danger" />, text: "Not saved" },
        conflict: { icon: <AlertTriangle size={13} className="text-warn" />, text: "Changed elsewhere" },
      }[state];
  return (
    <AnimatePresence mode="wait" initial={false}>
      <motion.span
        key={content.text}
        initial={{ opacity: 0, y: 3 }}
        animate={{ opacity: 1, y: 0 }}
        exit={{ opacity: 0, y: -3 }}
        transition={{ duration: 0.12 }}
        className="flex items-center gap-1.5 text-meta text-ink-3"
      >
        {content.icon}
        <span className={state === "saved" && !hint ? "sr-only @sm/document:not-sr-only" : undefined}>
          {content.text}
        </span>
      </motion.span>
    </AnimatePresence>
  );
}

/** A warning strip under the toolbar, sliding in and out. */
export function Banner({ show, children }: { show: boolean; children: ReactNode }) {
  return (
    <AnimatePresence initial={false}>
      {show && (
        <motion.div
          initial={{ height: 0, opacity: 0 }}
          animate={{ height: "auto", opacity: 1 }}
          exit={{ height: 0, opacity: 0 }}
          className="shrink-0 overflow-hidden border-b border-line bg-warn-soft"
        >
          <div className="flex flex-wrap items-center gap-2 px-4 py-2.5 text-body">
            <AlertTriangle size={15} className="shrink-0 text-warn" />
            {children}
          </div>
        </motion.div>
      )}
    </AnimatePresence>
  );
}

export function ConflictBanner({
  show,
  who,
  what,
  onResolve,
}: {
  show: boolean;
  who: string;
  what: string;
  onResolve: (keep: "mine" | "theirs") => void;
}) {
  return (
    <Banner show={show}>
      <span className="flex-1">
        <b className="font-semibold">{who}</b> changed this {what} while you were writing. Which version should stay?
      </span>
      <Button size="sm" onClick={() => onResolve("theirs")}>
        Use theirs
      </Button>
      <Button size="sm" variant="primary" onClick={() => onResolve("mine")}>
        Keep mine
      </Button>
    </Banner>
  );
}

export function EditorFooter({ words, vim, children }: { words?: number; vim: boolean; children?: ReactNode }) {
  return (
    <div className="flex min-h-8 shrink-0 flex-wrap items-center gap-x-3 gap-y-1 py-1 border-t border-line px-4 text-meta text-ink-3">
      {words !== undefined && (
        <span className="tabular-nums">
          {words} {words === 1 ? "word" : "words"}
        </span>
      )}
      {children}
      <span className="flex-1" />
      <span className="flex items-center gap-1.5 touch:hidden max-sm:hidden">
        <Kbd>{modKey}S</Kbd> save
      </span>
      <span className="flex items-center gap-1.5 touch:hidden max-sm:hidden">
        <Kbd>{vim ? `${modKey}↵` : "esc"}</Kbd> done
      </span>
    </div>
  );
}

export function wordCount(s: string): number {
  return s.trim() ? s.trim().split(/\s+/).length : 0;
}

export function DocSkeleton() {
  return (
    <div className="mx-auto w-full max-w-[720px] animate-pulse px-8 pt-24">
      <div className="h-8 w-2/3 rounded-lg bg-raised" />
      <div className="mt-5 h-3.5 w-1/3 rounded bg-raised" />
      <div className="mt-12 flex flex-col gap-3">
        {[100, 95, 88, 97, 60].map((w, i) => (
          <div key={i} className="h-3.5 rounded bg-raised" style={{ width: `${w}%` }} />
        ))}
      </div>
    </div>
  );
}

export function ListSkeleton() {
  return (
    <div className="flex flex-col gap-1 px-1">
      {Array.from({ length: 6 }, (_, i) => (
        <div key={i} className="flex animate-pulse flex-col gap-2 rounded-xl px-3 py-3">
          <div className="h-3.5 w-2/3 rounded bg-raised" />
          <div className="h-3 w-full rounded bg-raised" />
          <div className="h-3 w-4/5 rounded bg-raised" />
        </div>
      ))}
    </div>
  );
}

/** Shared ⌘S / ⌘. / E handling for a document view. */
export function docKeys(
  e: KeyboardEvent,
  h: { save: () => void; toggleFocus: () => void; edit?: () => void },
  typing: boolean,
) {
  const mod = e.metaKey || e.ctrlKey;
  if (mod && e.key === "s") {
    e.preventDefault();
    h.save();
  } else if (mod && e.key === ".") {
    e.preventDefault();
    h.toggleFocus();
  } else if (!mod && !e.altKey && !typing && e.key === "e" && h.edit) {
    e.preventDefault();
    h.edit();
  }
}

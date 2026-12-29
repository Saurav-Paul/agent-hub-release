// The collapsible list column beside a document: title, actions, a filter,
// and rows that animate in and out. Shared by knowledge, skills and agents.
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { AnimatePresence, motion } from "motion/react";
import { Search, X } from "lucide-react";
import { useVisible } from "../lib/visibility";
import { useFocusMode } from "../pages/focus";
import { cn, isTyping } from "../lib/util";
import { Button, Kbd, PageHeader } from "./ui";
import { pageSpacing } from "../lib/pageLayout";

export function LoadError({ what, retry }: { what: string; retry: () => void }) {
  return (
    <div role="alert" className="flex flex-col items-center gap-3 px-4 py-8 text-center text-body text-ink-2">
      Couldn’t load {what}.
      <Button size="sm" onClick={retry}>
        Try again
      </Button>
    </div>
  );
}

export function ListPane({
  title,
  selected,
  actions,
  filter,
  setFilter,
  filterRef,
  placeholder,
  extra,
  children,
}: {
  title: ReactNode;
  selected: boolean;
  actions?: ReactNode;
  filter: string;
  setFilter: (v: string) => void;
  filterRef: RefObject<HTMLInputElement | null>;
  placeholder: string;
  extra?: ReactNode;
  children: ReactNode;
}) {
  const [focus] = useFocusMode();
  return (
    <AnimatePresence initial={false}>
      {(!focus || !selected) && (
        <motion.section
          key="list"
          initial={{ x: -8, opacity: 0 }}
          animate={{ x: 0, opacity: 1 }}
          exit={{ x: -8, opacity: 0 }}
          transition={{ type: "spring", bounce: 0, duration: 0.35 }}
          className={cn(
            "w-full shrink-0 flex-col overflow-hidden border-line bg-bg @[740px]/browser:w-[320px] @[740px]/browser:border-r",
            selected ? "hidden @[740px]/browser:flex" : "flex",
          )}
        >
          <div className={pageSpacing.pane}>
            <PageHeader pane title={title} actions={actions} />
            <div className="flex h-8.5 touch:h-10 items-center gap-2 rounded-lg border border-line bg-panel px-2.5 shadow-soft transition-colors focus-within:border-accent/60">
              <Search size={14} className="text-ink-3" />
              <input
                ref={filterRef}
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
                onKeyDown={(e) => e.key === "Escape" && (setFilter(""), e.currentTarget.blur())}
                placeholder={placeholder}
                aria-label={placeholder}
                className="min-w-0 flex-1 touch:h-10 bg-transparent text-body outline-none placeholder:text-ink-3"
              />
              {filter ? (
                <button
                  aria-label="Clear filter"
                  onClick={() => {
                    setFilter("");
                    filterRef.current?.focus();
                  }}
                  className="grid place-items-center touch:size-10 text-ink-3 hover:text-ink"
                >
                  <X size={13} />
                </button>
              ) : (
                <Kbd>/</Kbd>
              )}
            </div>
            {extra}
          </div>
          <div className="flex-1 overflow-y-auto p-2">{children}</div>
        </motion.section>
      )}
    </AnimatePresence>
  );
}

export function ListRow({
  id,
  active,
  group,
  onClick,
  children,
}: {
  id: string;
  active: boolean;
  /** Rows of one list share a highlight that glides between them. */
  group: string;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <motion.button
      layout="position"
      id={id}
      initial={{ opacity: 0, y: -6 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0, marginBottom: 0 }}
      transition={{ type: "spring", bounce: 0, duration: 0.35 }}
      onClick={onClick}
      aria-current={active ? "page" : undefined}
      className={cn(
        "relative mb-1 block w-full rounded-lg px-3 py-2.5 text-left wrap-anywhere",
        !active && "hover:bg-hover",
      )}
    >
      {active && (
        <motion.span
          layoutId={group}
          className="absolute inset-0 rounded-lg bg-accent-soft ring-1 ring-inset ring-accent/20"
          transition={{ type: "spring", bounce: 0.12, duration: 0.35 }}
        />
      )}
      <span className="relative flex flex-col gap-1">{children}</span>
    </motion.button>
  );
}

/** "/" focuses the filter; j and k walk the list. */
export function useListKeys(
  ids: string[],
  active: string | undefined,
  open: (id: string) => void,
  filterRef: RefObject<HTMLInputElement | null>,
  domId: (id: string) => string,
) {
  const state = useRef({ ids, active, open, domId });
  state.current = { ids, active, open, domId };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (isTyping(e) || e.metaKey || e.ctrlKey || e.altKey) return;
      const { ids, active, open, domId } = state.current;
      if (e.key === "/") {
        e.preventDefault();
        filterRef.current?.focus();
      } else if ((e.key === "j" || e.key === "k") && ids.length) {
        const i = ids.indexOf(active ?? "");
        const next = i < 0 ? 0 : e.key === "j" ? Math.min(i + 1, ids.length - 1) : Math.max(i - 1, 0);
        open(ids[next]);
        document.getElementById(domId(ids[next]))?.scrollIntoView({ block: "nearest" });
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [filterRef]);
}

/** Re-renders every minute so relative times stay fresh. */
export function useMinuteTick() {
  const visible = useVisible();
  const [, tick] = useState(0);
  useEffect(() => {
    if (!visible) return;
    const id = setInterval(() => tick((n) => n + 1), 60_000);
    return () => clearInterval(id);
  }, [visible]);
}

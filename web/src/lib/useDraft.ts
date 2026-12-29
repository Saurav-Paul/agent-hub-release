import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";

export type SaveState = "saved" | "dirty" | "saving" | "error" | "conflict";

type Versioned = { version: number };

type Options<S extends Versioned, D> = {
  /** The latest copy from the server; adopted whenever there is no unsaved work. */
  server: S | undefined;
  empty: D;
  toDraft: (s: S) => D;
  same: (a: D, b: D) => boolean;
  /** Saves the draft on top of base (null: not created yet) and returns the new copy. */
  persist: (d: D, base: S | null) => Promise<S>;
  /** The server's current copy when persist failed because base is stale, else null. */
  conflictOf: (e: unknown) => S | null | Promise<S | null>;
  canSave?: (d: D) => boolean;
  /** Changing it starts over with an empty draft (another document opened). */
  resetKey: string;
  delay?: number;
};

/**
 * Autosaving draft of a versioned document: saves shortly after typing stops,
 * refreshes in place when someone else changes a clean copy, and turns a
 * stale save into a conflict the user resolves.
 */
export function useDraft<S extends Versioned, D>(o: Options<S, D>) {
  const opts = useRef(o);
  opts.current = o;
  const [draft, setDraft] = useState<D>(o.empty);
  const [base, setBase] = useState<S | null>(null);
  const [state, setState] = useState<SaveState>("saved");
  const [conflict, setConflict] = useState<S | null>(null);
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const baseRef = useRef(base);
  baseRef.current = base;
  const saving = useRef(false);

  useEffect(() => {
    setDraft(opts.current.empty);
    setBase(null);
    setState("saved");
    setConflict(null);
  }, [o.resetKey]);

  useEffect(() => {
    const n = o.server;
    if (!n || saving.current || state !== "saved") return;
    if (!base || (n !== base && n.version >= base.version)) {
      setBase(n);
      setDraft(opts.current.toDraft(n));
    }
  }, [o.server, state, base]);

  const save = useCallback(async () => {
    if (saving.current) return;
    const { persist, canSave, same, conflictOf } = opts.current;
    const d = draftRef.current;
    const b = baseRef.current;
    if (canSave && !canSave(d)) return;
    if (b && same(d, opts.current.toDraft(b))) {
      setState((s) => (s === "dirty" ? "saved" : s));
      return;
    }
    saving.current = true;
    setState("saving");
    try {
      const saved = await persist(d, b);
      setBase(saved);
      setState(same(draftRef.current, d) ? "saved" : "dirty");
    } catch (e) {
      const current = b ? await conflictOf(e) : null;
      if (current) {
        setConflict(current);
        setState("conflict");
      } else {
        setState("error");
        toast.error("Couldn’t save", { description: e instanceof Error ? e.message : String(e) });
      }
    } finally {
      saving.current = false;
    }
  }, []);

  useEffect(() => {
    if (state !== "dirty") return;
    const id = setTimeout(save, o.delay ?? 900);
    return () => clearTimeout(id);
  }, [draft, state, save, o.delay]);

  // Never lose typing to a closed tab.
  useEffect(() => {
    const onUnload = (e: BeforeUnloadEvent) => {
      if (state === "dirty" || state === "saving") e.preventDefault();
    };
    window.addEventListener("beforeunload", onUnload);
    return () => window.removeEventListener("beforeunload", onUnload);
  }, [state]);

  const edit = useCallback((patch: Partial<D>) => {
    setDraft((d) => ({ ...d, ...patch }));
    setState((s) => (s === "conflict" ? s : "dirty"));
  }, []);

  /** Ends a conflict: take their copy, or save the draft again on top of it. */
  const resolve = useCallback(
    (keep: "mine" | "theirs") => {
      if (!conflict) return;
      setBase(conflict);
      if (keep === "theirs") {
        setDraft(opts.current.toDraft(conflict));
        setState("saved");
      } else {
        setState("dirty");
      }
      setConflict(null);
    },
    [conflict],
  );

  return { draft, edit, base, state, conflict, save, resolve, saving };
}

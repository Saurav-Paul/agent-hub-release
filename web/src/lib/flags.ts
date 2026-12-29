import { useCallback, useSyncExternalStore } from "react";

// On/off choices about the layout (focus mode, a folded sidebar, the room's
// member panel), shared by every component that reads them and remembered
// between visits.
const subs = new Map<string, Set<() => void>>();

// Separate from the note editor's "focus" flag (hide the document list).
export const useWorkFocus = () => useFlag("agent-hub.focus");

function read(key: string, initial: boolean): boolean {
  const v = localStorage.getItem(key);
  return v === null ? initial : v === "1";
}

export function setFlag(key: string, v: boolean) {
  localStorage.setItem(key, v ? "1" : "0");
  subs.get(key)?.forEach((fn) => fn());
}

export function useFlag(key: string, initial = false): [boolean, (v: boolean) => void] {
  const v = useSyncExternalStore(
    (fn) => {
      if (!subs.has(key)) subs.set(key, new Set());
      subs.get(key)!.add(fn);
      return () => subs.get(key)!.delete(fn);
    },
    () => read(key, initial),
  );
  const set = useCallback((next: boolean) => setFlag(key, next), [key]);
  return [v, set];
}

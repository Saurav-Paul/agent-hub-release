import { useLayoutEffect, useMemo, useReducer, useRef, useSyncExternalStore, type KeyboardEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { SetStateAction } from "react";
import { toast } from "sonner";
import { ApiError, type Room, type RoomMessage } from "../lib/api";
import { keys } from "../lib/queries";

// Another window can archive a room while a reply is being typed. Refresh
// the room and let the manager send the saved draft manually after reopening.
export function useRoomPostError(room: string) {
  const qc = useQueryClient();
  return (error: unknown) => {
    if (error instanceof ApiError && error.status === 409 && /\barchived\b/i.test(error.message)) {
      void qc.invalidateQueries({ queryKey: keys.room(room), exact: true });
      toast.error("Room archived. Your draft is still in this window. Reopen the room to send it.");
    } else toast.error((error as Error).message);
  };
}

// Unsent drafts are kept on this device, so a reload, a restart or a switch
// to another room keeps them. A late send can clear its own draft after
// navigation without overwriting a different room or thread.
const draftPrefix = "agent-hub.draft:";
const draftEvent = "agent-hub-drafts";
const draftKey = (room: string, field: string) => `${draftPrefix}${room}\n${field}`;

function readDraft<T>(room: string, field: string): T | undefined {
  try {
    const v = localStorage.getItem(draftKey(room, field));
    return v === null ? undefined : (JSON.parse(v) as T);
  } catch {
    return undefined;
  }
}

function writeDraft(room: string, field: string, value: string | string[]) {
  try {
    if (value.length === 0) localStorage.removeItem(draftKey(room, field));
    else localStorage.setItem(draftKey(room, field), JSON.stringify(value));
  } catch {
    // Storage full or blocked: the draft still lives in this window.
  }
  window.dispatchEvent(new Event(draftEvent));
}

/** The rooms with unsent text, as one string so it can be a stable snapshot.
 * Recipients alone ("to") are not a draft. */
function draftRooms(): string {
  const rooms = new Set<string>();
  try {
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (!k?.startsWith(draftPrefix)) continue;
      const [room, field] = k.slice(draftPrefix.length).split("\n");
      if (field === "to") continue;
      const v: unknown = JSON.parse(localStorage.getItem(k) ?? '""');
      if (typeof v === "string" && v.trim()) rooms.add(room);
    }
  } catch {
    // Unreadable storage: show no markers.
  }
  return [...rooms].sort().join("\n");
}

const subscribeDrafts = (on: () => void) => {
  window.addEventListener(draftEvent, on);
  window.addEventListener("storage", on);
  return () => {
    window.removeEventListener(draftEvent, on);
    window.removeEventListener("storage", on);
  };
};

/** The ids of the rooms with an unsent draft on this device. */
export function useDraftRooms(): Set<string> {
  const joined = useSyncExternalStore(subscribeDrafts, draftRooms);
  return useMemo(() => new Set(joined ? joined.split("\n") : []), [joined]);
}

export function useRoomDraft<T extends string | string[]>(room: string, field: string, initial: T) {
  const qc = useQueryClient();
  const queryKey = ["room-draft", room, field];
  const { data } = useQuery<T>({
    queryKey,
    enabled: false,
    gcTime: 60 * 60 * 1000,
    initialData: () => readDraft<T>(room, field),
  });
  // Cache notifications arrive on the next tick. A controlled textarea
  // needs the new value during this input event or React restores the
  // previous draft, which can swallow the next keystroke or Return.
  const [, render] = useReducer((n: number) => n + 1, 0);
  const update = (value: SetStateAction<T>) => {
    const next = typeof value === "function" ? value(qc.getQueryData<T>(queryKey) ?? initial) : value;
    qc.setQueryData<T>(queryKey, next);
    writeDraft(room, field, next);
    render();
  };
  return [data ?? initial, update] as const;
}

export const needsApproval = "needs approval";

/** Questions still waiting for the manager, oldest first, as the server counts them. */
function openQuestions(r: Room, list: RoomMessage[]): RoomMessage[] {
  const ids = new Set(r.waiting_ids ?? []);
  return list.filter((m) => ids.has(m.id));
}

export function useQuestions(r: Room | undefined, list: RoomMessage[]) {
  const pending = useMemo(() => (r ? openQuestions(r, list) : []), [r, list]);
  // One Answer box per asker and place (the main line, or a thread), on its
  // latest question there, since an answer clears all of theirs in that place.
  const answerAt = useMemo(() => {
    const out = new Map<number, number>();
    const where = (m: RoomMessage) => `${m.author}:${m.reply_to ?? 0}`;
    const count = new Map<string, number>();
    const asks = pending.filter((m) => m.state !== needsApproval);
    for (const m of asks) count.set(where(m), (count.get(where(m)) ?? 0) + 1);
    // pending is oldest first, so the last write per place is its latest question.
    const latest = new Map<string, number>();
    for (const m of asks) latest.set(where(m), m.id);
    for (const [k, id] of latest) out.set(id, count.get(k)!);
    return out;
  }, [pending]);
  const pendingIds = useMemo(() => new Set(pending.map((m) => m.id)), [pending]);
  return { pending, answerAt, pendingIds };
}

/** Auto-growing textarea: Enter or Cmd/Ctrl+Enter sends, Shift+Enter is a new line. */
export function useGrow(text: string) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 220)}px`;
  }, [text]);
  return ref;
}

/** A phone's keyboard has a return key and no Shift: there Enter is a new
 * line and Send is the button. A hardware keyboard still sends with
 * Cmd/Ctrl+Enter. */
const touchKeyboard = () =>
  typeof matchMedia === "function" && matchMedia("(hover: none) and (pointer: coarse)").matches;

export const sendKey = (e: KeyboardEvent, send: () => void) => {
  if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
  if (e.metaKey || e.ctrlKey || (!e.shiftKey && !touchKeyboard())) {
    e.preventDefault();
    send();
  }
};

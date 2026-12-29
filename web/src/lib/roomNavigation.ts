import { useEffect, useLayoutEffect, useSyncExternalStore } from "react";
import type { Room } from "./api";
import { usePageNavigate } from "./navigation";

// Keep ids only. A rename takes effect immediately, and deleted rooms
// disappear from both lists as soon as the room query updates.
function idList(key: string) {
  const change = key + ".change";
  let fallback: string | undefined;
  function read() {
    if (fallback !== undefined) return fallback;
    try {
      return localStorage.getItem(key) ?? "[]";
    } catch {
      return "[]";
    }
  }
  function ids(raw: string): string[] {
    try {
      const value: unknown = JSON.parse(raw);
      return Array.isArray(value) ? [...new Set(value.filter((id) => typeof id === "string"))] : [];
    } catch {
      return [];
    }
  }
  function subscribe(notify: () => void) {
    const sync = (e: StorageEvent) => {
      if (!e.key || e.key === key) {
        fallback = undefined;
        notify();
      }
    };
    window.addEventListener(change, notify);
    window.addEventListener("storage", sync);
    return () => {
      window.removeEventListener(change, notify);
      window.removeEventListener("storage", sync);
    };
  }
  function update(fn: (list: string[]) => string[]) {
    const before = read();
    const next = JSON.stringify(fn(ids(before)));
    if (next === before) return;
    try {
      localStorage.setItem(key, next);
      fallback = undefined;
    } catch {
      fallback = next;
    }
    window.dispatchEvent(new Event(change));
  }
  return { update, useIds: () => ids(useSyncExternalStore(subscribe, read)) };
}

const pins = idList("agent-hub.room-pins");
const visits = idList("agent-hub.room-recents");

export function toggleRoomPin(id: string) {
  pins.update((list) => (list.includes(id) ? list.filter((x) => x !== id) : [id, ...list]));
}

function resolve(ids: string[], rooms: Room[]) {
  const byId = new Map(rooms.map((r) => [r.id, r]));
  return ids.flatMap((id) => byId.get(id) ?? []);
}

export function usePinnedRooms(rooms: Room[]) {
  const pinned = resolve(pins.useIds(), rooms);
  return { pinned, rest: rooms.filter((r) => !pinned.includes(r)) };
}

export function useRecentRooms(rooms: Room[]) {
  return resolve(visits.useIds(), rooms);
}

// Track actual visits, never a hover, prefetch or palette search.
export function useRoomSwitch(current: string | undefined, rooms: Room[]) {
  const recent = useRecentRooms(rooms);
  const known = rooms.some((room) => room.id === current);
  const previous = recent.find((r) => r.id !== current)?.id;
  const navigate = usePageNavigate();
  useEffect(() => {
    if (current && known) visits.update((list) => [current, ...list.filter((id) => id !== current)].slice(0, 20));
  }, [current, known]);
  // Before paint: a key pressed as soon as the new room shows must not reach
  // the old room's listener, whose previous room is the one now open.
  useLayoutEffect(() => {
    if (!current || !previous) return;
    function switchRoom(e: KeyboardEvent) {
      if (
        e.key !== "Tab" ||
        !e.ctrlKey ||
        e.shiftKey ||
        e.metaKey ||
        e.altKey ||
        e.defaultPrevented ||
        e.isComposing ||
        document.querySelector('[role="dialog"], [role="alertdialog"]')
      )
        return;
      e.preventDefault();
      if (!e.repeat) navigate("/rooms/" + previous);
    }
    window.addEventListener("keydown", switchRoom);
    return () => window.removeEventListener("keydown", switchRoom);
  }, [current, previous, navigate]);
  return recent;
}

// Where the manager left each room on this device: the open thread and the
// message at the top of the conversation. Coming back opens the room there.
export type RoomPlace = { thread?: number; anchor?: number; offset?: number };

const placeKey = "agent-hub.room-place";

function places(): Record<string, RoomPlace> {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(placeKey) ?? "{}");
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, RoomPlace>) : {};
  } catch {
    return {};
  }
}

export function roomPlace(room: string): RoomPlace {
  return places()[room] ?? {};
}

/** Merge a change into the room's place; an undefined field is forgotten. */
export function saveRoomPlace(room: string, change: RoomPlace) {
  const all = places();
  const next: RoomPlace = { ...all[room], ...change };
  for (const k of Object.keys(next) as (keyof RoomPlace)[]) if (next[k] === undefined) delete next[k];
  if (Object.keys(next).length) all[room] = next;
  else delete all[room];
  try {
    localStorage.setItem(placeKey, JSON.stringify(all));
  } catch {
    // Storage full or blocked: the room just opens at the bottom next time.
  }
}

import { desktop } from "./core";
import { api, type HubEvent } from "./api";

type Invoke = (cmd: string, args?: Record<string, unknown>) => Promise<unknown>;

/** Tauri's bridge, present only inside the desktop app. */
const bridge = () => (window as unknown as { __TAURI_INTERNALS__?: { invoke: Invoke } }).__TAURI_INTERNALS__;

/** Whether this page shows the core's notifications: in the desktop app on
 * a Mac, the only place it can, which opens the room when one is clicked.
 * The core offers it each one; one it does not claim in time, the core
 * shows its own way. */
export const showsNotifications = desktop && !!bridge() && /Mac/.test(navigator.userAgent);

/** Rooms this page has shown notifications for. Switching cores reloads
 * the page, so a click on one shown for the previous core finds nothing here. */
const shownRooms = new Set<string>();

/** Whether a clicked notification's room is one this page showed. */
export const showedRoom = (id: string) => shownRooms.has(id);

/** Claims a notify event and shows it from the desktop app. When the app
 * cannot show it, it goes back to the core, which shows it instead. */
export async function showNotification(e: HubEvent) {
  const b = bridge();
  if (!showsNotifications || !b || !e.id) return false;
  try {
    await api.claimNotice(e.id);
  } catch {
    return false; // another window has it, or the core has shown it already
  }
  if (e.key) shownRooms.add(e.key);
  try {
    await b.invoke("notify", {
      title: e.title ?? "agent-hub",
      subtitle: e.subtitle ?? "",
      body: e.body ?? "",
      room: e.key ?? "",
      message: e.message,
    });
  } catch (err) {
    console.error("agent-hub: the app could not show a notification", err);
    await api.releaseNotice(e.id).catch(() => {});
  }
  return true;
}

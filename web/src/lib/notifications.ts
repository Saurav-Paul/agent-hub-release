import type { QueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "./api";

export function notificationTarget(room: string, message?: number) {
  if (room === "system") return "/system";
  const hash = message && Number.isSafeInteger(message) && message > 0 ? `#m-${message}` : "";
  return `/rooms/${encodeURIComponent(room)}${hash}`;
}

export async function markNotificationsRead(qc: QueryClient, ids: number[] | "all") {
  try {
    await api.readNotifications(ids);
    await qc.invalidateQueries({ queryKey: ["notifications"] });
  } catch (err) {
    toast.error((err as Error).message);
  }
}

let sound: HTMLAudioElement | undefined;

// Reuse a single element. Some mobile browsers require a user gesture to load media.
export function prepareSound() {
  if (!sound) {
    sound = new Audio("/notify.wav");
    sound.load();
  }
}

export function signalNotification() {
  prepareSound();
  if (sound) {
    sound.currentTime = 0;
    void sound.play().catch(() => {}); // Autoplay can be blocked even in an installed app.
  }
  navigator.vibrate?.(80);
}

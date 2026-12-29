import { useEffect } from "react";
import { useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { desktop, homeScreen } from "./core";
import { notificationTarget, markNotificationsRead } from "./notifications";

const deviceKey = "agent-hub.push-device";

export function localDevice() {
  try {
    return Number(localStorage.getItem(deviceKey)) || 0;
  } catch {
    return 0;
  }
}

export function acknowledgeBanner(id: number) {
  if (document.visibilityState !== "visible") return;
  const device = localDevice();
  if (device) void api.pushBanner(device, id).catch(() => {}); // Prefer a duplicate to a missed push.
}

// The authenticated page handles reads, including cold starts with no
// window to receive a postMessage. Never send the bearer key to the worker.
export function usePushClicks() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  useEffect(() => {
    if (desktop || !("serviceWorker" in navigator)) return;
    function read(id: number) {
      if (Number.isSafeInteger(id) && id > 0) void markNotificationsRead(qc, [id]);
    }
    const url = new URL(location.href);
    const token = url.searchParams.get("push-click");
    if (token && /^[a-f0-9-]{36}$/.test(token)) {
      const path = "/push-click/" + token;
      void caches
        .open("agent-hub-push-clicks")
        .then(async (cache) => {
          const pending = await cache.match(path);
          if (pending && (await cache.delete(path))) read(Number(await pending.text()));
        })
        .catch(() => {});
      url.searchParams.delete("push-click");
      history.replaceState(history.state, "", url);
    }
    const listener = (e: MessageEvent) => {
      if (e.data?.type !== "push.open") return;
      read(e.data.notification_id);
      navigate(e.data.room ? notificationTarget(e.data.room, e.data.message) : "/");
    };
    navigator.serviceWorker.addEventListener("message", listener);
    return () => navigator.serviceWorker.removeEventListener("message", listener);
  }, [qc, navigate]);
}

const appleMobile =
  /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Mac/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);

export function pushRequirement() {
  if (desktop)
    return "The Mac app already shows system notifications. Turn on Web Push from the phone or browser you want to notify.";
  if (location.protocol !== "https:" || !window.isSecureContext)
    return "Open agent-hub at its HTTPS address. On iPhone or iPad, add it to the Home Screen from Safari and open that icon.";
  if (appleMobile && !homeScreen)
    return "In Safari, tap Share, then Add to Home Screen. Open the new icon to turn on notifications.";
  if (!("Notification" in window && "PushManager" in window && "serviceWorker" in navigator))
    return "This browser doesn’t support Web Push.";
  return "";
}

export async function activeDevice() {
  const id = localDevice();
  if (!id || pushRequirement() || Notification.permission !== "granted") return 0;
  const registration = await navigator.serviceWorker.getRegistration();
  return (await registration?.pushManager.getSubscription()) ? id : 0;
}

export async function subscribe() {
  // Start the permission request in the click handler, before any network I/O.
  if ((await Notification.requestPermission()) !== "granted")
    throw new Error("Allow notifications in your device settings to turn them on.");
  const [{ public_key }, reg] = await Promise.all([api.pushKey(), navigator.serviceWorker.getRegistration()]);
  if (!reg?.active) throw new Error("The app is still installing. Reopen it and try again.");
  const bytes = Uint8Array.from(atob(public_key.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
  let sub = await reg.pushManager.getSubscription();
  const key = sub?.options?.applicationServerKey;
  if (sub && key && (key.byteLength !== bytes.length || !new Uint8Array(key).every((v, i) => bytes[i] === v))) {
    await sub.unsubscribe();
    sub = null;
  }
  sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes });
  const label = appleMobile
    ? /iPhone/.test(navigator.userAgent)
      ? "iPhone"
      : "iPad"
    : /Android/.test(navigator.userAgent)
      ? "Android"
      : /Mac/.test(navigator.userAgent)
        ? "Mac browser"
        : "Web browser";
  const device = await api.pushSubscribe(sub.toJSON(), label);
  localStorage.setItem(deviceKey, String(device.id));
  return device.id;
}

export async function removeDevice(id: number) {
  await api.pushRemove(id);
  if (id === localDevice()) {
    localStorage.removeItem(deviceKey);
    const reg = await navigator.serviceWorker?.getRegistration();
    const sub = await reg?.pushManager.getSubscription();
    await sub?.unsubscribe();
  }
}

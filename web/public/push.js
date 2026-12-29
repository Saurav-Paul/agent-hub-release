// Imported by the generated Workbox service worker. It never needs the API key.
// The core suppresses pushes acknowledged by an active window. Every push
// that does reach WebKit must produce a visible system notification.
self.addEventListener("push", (event) => {
  let msg;
  try {
    msg = event.data?.json();
  } catch {
    /* Show the generic fallback below. */
  }
  event.waitUntil(
    self.registration.showNotification(msg?.title || "agent-hub", {
      body: msg?.body || "",
      icon: "/icon-192.png",
      tag: msg?.notification_id ? "inbox-" + msg.notification_id : undefined,
      data: { room: msg?.room, message: msg?.message, notification_id: msg?.notification_id },
    }),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const { room, message, notification_id } = event.notification.data || {};
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: "window" });
      for (const client of windows) {
        if (client.frameType === "nested") continue;
        try {
          const focused = await client.focus();
          focused.postMessage({ type: "push.open", room, message, notification_id });
          return;
        } catch {
          /* A stale window may have disappeared. */
        }
      }
      const path = room === "system" ? "/system" : room ? "/rooms/" + encodeURIComponent(room) : "/";
      const url = new URL(path, self.location.origin);
      if (room && room !== "system" && Number.isSafeInteger(message) && message > 0) url.hash = "m-" + message;
      if (Number.isSafeInteger(notification_id)) {
        // Only a real notification click may cause a read. Never take
        // a notification ID from an arbitrary incoming link.
        try {
          const token = crypto.randomUUID();
          const cache = await caches.open("agent-hub-push-clicks");
          await cache.put("/push-click/" + token, new Response(String(notification_id)));
          url.searchParams.set("push-click", token);
        } catch {
          /* Navigation still works if storage is unavailable. */
        }
      }
      await self.clients.openWindow(url.href);
    })(),
  );
});

import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

// Run the actual Workbox import with no browser or network.
test("push shows a visible notification and opens the right inbox entry", async () => {
  const events = {},
    shown = [],
    opened = [],
    messages = [],
    windows = [],
    saved = new Map();
  const self = {
    location: { origin: "https://fixture.invalid" },
    addEventListener: (name, fn) => (events[name] = fn),
    registration: { showNotification: async (...args) => shown.push(args) },
    clients: { openWindow: async (url) => opened.push(url), matchAll: async () => windows },
  };
  runInNewContext(readFileSync(new URL("../public/push.js", import.meta.url), "utf8"), {
    self,
    URL,
    Response,
    crypto,
    caches: { open: async () => ({ put: (key, v) => saved.set(key, v) }) },
  });
  const emit = (type, event) => new Promise((resolve) => events[type]({ ...event, waitUntil: resolve }));
  const msg = { title: "Report ready", body: "All done", room: "room-sample", notification_id: 17, message: 71 };
  await emit("push", { data: { json: () => msg } });
  assert.equal(shown[0][0], msg.title);
  const note = shown[0][1];
  assert.equal(note.body, msg.body);
  assert.equal(note.tag, "inbox-17");
  const click = () => emit("notificationclick", { notification: { data: note.data, close() {} } });
  await click();
  const url = new URL(opened[0]);
  assert.equal(url.hash, "#m-71");
  assert.equal(url.pathname, "/rooms/room-sample");
  assert.equal(await saved.get("/push-click/" + url.searchParams.get("push-click")).text(), "17");
  windows.push({ focus: async () => ({ postMessage: (m) => messages.push(m) }) });
  await click();
  assert.equal(opened.length, 1);
  assert.equal(messages[0].message, 71);
  assert.equal(messages[0].notification_id, 17);
  assert.equal(messages[0].room, "room-sample");
  assert.equal(messages[0].type, "push.open");
});

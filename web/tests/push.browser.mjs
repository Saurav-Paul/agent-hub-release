// Run against ../dist. Browser APIs, push provider and the core are all simulated.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "https://fixture.invalid";
test("Installed phone can opt in, acknowledge a banner, open pushes and remove devices", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
    userAgent: "Mozilla/5.0 (iPhone) Safari",
    serviceWorkers: "block",
  });
  page.setDefaultTimeout(6000);
  const devices = [],
    acks = [],
    reads = [],
    errors = [];
  page.on("pageerror", (err) => errors.push(err.message));
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "standalone", { value: true });
    window.EventSource = class {
      constructor() {
        window.latestStream = this;
      }
      close() {}
    };
    HTMLMediaElement.prototype.play = async () => {};
    navigator.vibrate = () => true;
    window.Notification = {
      permission: localStorage.getItem("mock-permission") || "default",
      requestPermission: async () => {
        if (!navigator.userActivation.isActive) throw Error("needs gesture");
        localStorage.setItem("mock-permission", "granted");
        return (Notification.permission = "granted");
      },
    };
    const subscription = {
      toJSON: () => ({ endpoint: "https://web.push.apple.com/synthetic", keys: { auth: "test", p256dh: "test" } }),
      unsubscribe: async () => {
        localStorage.removeItem("mock-active");
        window.removed = true;
        return true;
      },
    };
    window.PushManager = class {};
    const manager = {
      getSubscription: async () => (localStorage.getItem("mock-active") ? subscription : null),
      subscribe: async (options) => {
        if (!options.userVisibleOnly || !options.applicationServerKey.length) throw Error("missing options");
        localStorage.setItem("mock-active", "1");
        return subscription;
      },
    };
    window.worker = new EventTarget();
    worker.getRegistration = async () => ({ active: true, pushManager: manager });
    worker.register = async () => ({ addEventListener() {}, update: async () => {} });
    Object.defineProperty(navigator, "serviceWorker", { value: worker });
  });
  await page.route("**/*", (route) => {
    const req = route.request(),
      url = new URL(req.url()),
      p = url.pathname;
    if (url.origin !== origin) return route.abort();
    if (p === "/api/push/subscriptions" && req.method() === "POST") {
      const input = req.postDataJSON();
      assert.equal(input.label, "iPhone");
      assert.equal(input.keys.auth, "test");
      const device = { id: 5, label: input.label, created_at: new Date().toISOString() };
      devices.push(device);
      return route.fulfill({ json: device });
    }
    if (p === "/api/push/subscriptions/5" && req.method() === "DELETE") {
      devices.pop();
      return route.fulfill({ status: 204 });
    }
    if (p === "/api/push/banner") {
      acks.push(req.postDataJSON());
      return route.fulfill({ status: 204 });
    }
    if (p === "/api/notifications/read") {
      reads.push(req.postDataJSON());
      return route.fulfill({ status: 204 });
    }
    if (p.startsWith("/api/"))
      return route.fulfill({
        json:
          {
            "/api/version": { api: 1, version: "test" },
            "/api/access": { remote: true },
            "/api/push/subscriptions": devices,
            "/api/push/key": { public_key: "BAAA" },
            "/api/settings/alert-delivery": { lock_screen: "all", quiet: { on: false, from: "22:00", to: "08:00" } },
            "/api/alerts": { settings: { disk_percent: 10, enabled: {} }, active: [] },
            "/api/notifications": { notifications: [], unread: 0 },
          }[p] ?? [],
      });
    const asset = p.startsWith("/assets/") || p === "/notify.wav" || p === "/icon.svg" ? p : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  await page.goto(origin + "/settings/alerts");
  const panel = page.getByRole("region", { name: "Notifications on this device" });
  await panel.getByText("Off", { exact: true }).waitFor();
  await panel.getByRole("button", { name: "Turn on" }).click();
  await panel.getByText("On", { exact: true }).waitFor();
  await panel.getByText(/This device/).waitFor();
  if (process.env.NOTIFY_SCREENSHOTS) await page.screenshot({ path: process.env.NOTIFY_SCREENSHOTS + "/push-390.png" });
  const ack = page.waitForResponse(origin + "/api/push/banner");
  await page.evaluate(() =>
    window.latestStream.onmessage({
      data: JSON.stringify({ type: "notify", notification_id: 15, title: "Live", key: "room-test" }),
    }),
  );
  await ack;
  assert.deepEqual(acks, [{ device: 5, notification_id: 15 }]);
  const read = page.waitForResponse(origin + "/api/notifications/read");
  await page.evaluate(() =>
    worker.dispatchEvent(
      new MessageEvent("message", { data: { type: "push.open", room: "room-test", message: 71, notification_id: 15 } }),
    ),
  );
  await read;
  await page.waitForURL(origin + "/rooms/room-test#m-71");
  assert.deepEqual(reads, [{ ids: [15] }]);
  const token = await page.evaluate(async () => {
    const token = crypto.randomUUID();
    await (await caches.open("agent-hub-push-clicks")).put("/push-click/" + token, new Response("16"));
    return token;
  });
  const cold = page.waitForResponse(origin + "/api/notifications/read");
  await page.goto(origin + "/settings/alerts?push-click=" + token);
  await cold;
  assert.deepEqual(reads.at(-1), { ids: [16] });
  await panel.getByText("On", { exact: true }).waitFor();
  await panel.getByRole("button", { name: "Remove" }).click();
  await panel.getByText("Off", { exact: true }).waitFor();
  assert.equal(await page.evaluate(() => window.removed), true);
  assert.equal(devices.length, 0);
  assert.deepEqual(errors, []);
});

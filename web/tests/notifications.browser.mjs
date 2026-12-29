// Run against ../dist. The inbox, SSE, audio and vibration are local fixtures.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const created = (mins) => new Date(Date.now() - mins * 60000).toISOString();
const shot = async (page, name) => {
  if (!process.env.NOTIFY_SCREENSHOTS) return;
  await page.waitForTimeout(500);
  await page.screenshot({
    path: process.env.NOTIFY_SCREENSHOTS + "/" + name + "-" + page.viewportSize().width + ".png",
    animations: "disabled",
  });
};
const send = (page, event) => page.evaluate((e) => window.latestStream.onmessage({ data: JSON.stringify(e) }), event);
const bell = (page) => page.getByRole("button", { name: /^Notifications/ });

test("Open windows share the inbox, read state and links", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const notifications = [
    {
      id: 2,
      title: "Weekly review",
      subtitle: "Scheduled result",
      body: "The summary is ready to read.",
      author: "agent-hub",
      room: "room-two",
      created_at: created(8),
    },
    {
      id: 1,
      title: "Backup complete",
      body: "Your local backup is ready.",
      author: "Codex",
      created_at: created(40),
      read_at: created(35),
      room: "",
    },
  ];
  const writes = [];
  async function setup(width, native = false) {
    const page = await browser.newPage({
      viewport: { width, height: 844 },
      hasTouch: width === 390,
      isMobile: width === 390,
      serviceWorkers: "block",
    });
    page.setDefaultTimeout(6000);
    await page.addInitScript((native) => {
      if (native) {
        localStorage.setItem("agent-hub.core", JSON.stringify({ address: location.origin, key: "" }));
        Object.defineProperty(navigator, "userAgent", { value: "Macintosh" });
        window.__TAURI_INTERNALS__ = {
          invoke: async (cmd, args) => window.signals.push([cmd, args.room, args.message]),
        };
      }
      window.EventSource = class {
        constructor() {
          window.latestStream = this;
        }
        close() {}
      };
      window.signals = [];
      HTMLMediaElement.prototype.play = async function () {
        window.signals.push(new URL(this.src).pathname);
      };
      Object.defineProperty(navigator, "vibrate", { value: (ms) => window.signals.push(ms) });
    }, native);
    await page.route("**/*", (route) => {
      const req = route.request(),
        url = new URL(req.url()),
        p = url.pathname;
      if (url.origin !== origin) return route.abort();
      if (native && req.isNavigationRequest()) {
        const html = readFileSync(new URL("../dist/index.html", import.meta.url), "utf8");
        return route.fulfill({ contentType: "text/html", body: html.replace("<html ", '<html data-desktop="1" ') });
      }
      if (p === "/api/notify/claim-token/claim") return route.fulfill({ json: { claimed: true } });
      if (p === "/api/notifications/read" && req.method() === "POST") {
        const input = req.postDataJSON();
        writes.push(input);
        for (const n of notifications) if (input.all || input.ids.includes(n.id)) n.read_at ??= created(0);
        return route.fulfill({ status: 204 });
      }
      if (p === "/api/notifications")
        return route.fulfill({ json: { notifications, unread: notifications.filter((n) => !n.read_at).length } });
      if (p.startsWith("/api/"))
        return route.fulfill({
          json:
            {
              "/api/access": { remote: false },
              "/api/version": { api: 1, version: "test" },
              "/api/settings/defaults": { defaults: { once: { kind: "codex", access: "read" } } },
            }[p] ?? [],
        });
      const asset = p.startsWith("/assets/") || p === "/notify.wav" || p === "/icon.svg" ? p : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });
    await page.goto(origin + "/schedules");
    await bell(page).getByText("1", { exact: true }).waitFor();
    await page.waitForFunction(() => window.latestStream?.onmessage != null);
    return page;
  }
  const phone = await setup(390),
    wide = await setup(1360),
    mac = await setup(1280, true);
  const newest = {
    id: 3,
    message: 71,
    title: "Report ready",
    body: "All checks passed. You can review the export now.",
    room: "room-one",
    author: "Ponyo",
    created_at: created(0),
  };
  notifications.unshift(newest);
  await send(mac, {
    type: "notify",
    id: "claim-token",
    message: newest.message,
    notification_id: 3,
    key: newest.room,
    title: newest.title,
    body: newest.body,
  });
  await mac.waitForFunction(() => window.signals.length > 0);
  assert.deepEqual(await mac.evaluate(() => window.signals), [["notify", newest.room, newest.message]]);
  await mac.evaluate(() => window.agentHubOpenRoom("room-one", 71));
  await mac.waitForURL(origin + "/rooms/room-one#m-71");
  await bell(mac).getByText("2").waitFor();
  assert.equal(await mac.locator("[data-sonner-toast]").count(), 0);
  for (const page of [phone, wide]) {
    await send(page, {
      type: "notify",
      notification_id: 3,
      message: newest.message,
      key: newest.room,
      title: newest.title,
      body: newest.body,
    });
    await bell(page).getByText("2").waitFor();
    const toast = page.locator("[data-sonner-toast]");
    await toast.getByText(newest.body).waitFor();
    assert.deepEqual(await page.evaluate(() => window.signals), ["/notify.wav", 80]);
    await shot(page, "toast");
    if (page === phone) await toast.getByRole("button", { name: "Close toast" }).click();
    else await toast.getByRole("button", { name: "View" }).waitFor();
  }
  await phone.locator("[data-sonner-toast]").waitFor({ state: "detached" });
  await shot(phone, "bell");
  await bell(phone).click();
  const panel = phone.getByRole("dialog", { name: "Notifications" });
  await panel.getByText("2 unread").waitFor();
  assert.equal(await panel.locator("li").count(), 3);
  await shot(phone, "inbox");
  await panel.getByRole("button", { name: /Report ready/ }).click();
  await phone.waitForURL(origin + "/rooms/room-one#m-71");
  await bell(phone).getByText("1", { exact: true }).waitFor();
  assert.deepEqual(writes, [{ ids: [3] }]);
  await send(wide, { type: "notifications.read" });
  await bell(wide).getByText("1", { exact: true }).waitFor();
  await bell(wide).click();
  await wide.getByRole("button", { name: "Mark all read" }).click();
  await wide.getByText("All caught up").waitFor();
  assert.deepEqual(writes, [{ ids: [3] }, { all: true }]);
  await send(phone, { type: "notifications.read" });
  await bell(phone).getByText("1", { exact: true }).waitFor({ state: "detached" });
  assert.equal(await bell(phone).getAttribute("title"), "Notifications");
  await wide.getByRole("dialog").getByRole("button", { name: "Close", exact: true }).click();
  await wide.getByRole("button", { name: "View", exact: true }).click();
  await wide.waitForURL(origin + "/rooms/room-one#m-71");
  await send(mac, { type: "notifications.read" });
  await bell(mac).getByText("2").waitFor({ state: "detached" });
  assert.equal(await bell(mac).getAttribute("title"), "Notifications");

  const scheduled = { key: "room-two", title: "Weekly review", subtitle: "Scheduled result" };
  await send(phone, { type: "room.result", ...scheduled, id: "34" });
  await send(phone, { type: "notify", ...scheduled, notification_id: 2, body: "The summary is ready to read." });
  await phone
    .locator("[data-sonner-toast]")
    .getByText(/summary is ready/)
    .waitFor();
  assert.equal(await phone.locator("[data-sonner-toast]").count(), 1);
  await phone.getByRole("button", { name: "Open result", exact: true }).click();
  await phone.waitForURL(origin + "/rooms/room-two#m-34");
});

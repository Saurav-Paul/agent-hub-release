// Hold code and data separately so this tests ordering, not machine speed.
// All requests are intercepted. No real rooms or schedules are used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";

for (const width of [390, 1360])
  test("Navigation at " + width + "px", async (t) => {
    const browser = await chromium.launch({ channel: "chrome" });
    t.after(() => browser.close());
    const phone = width === 390;
    const page = await browser.newPage({
      viewport: { width, height: 844 },
      hasTouch: phone,
      isMobile: phone,
      serviceWorkers: "block",
    });
    page.setDefaultTimeout(5000);
    let offline = true;
    const errors = [],
      reads = [];
    const code = Promise.withResolvers(),
      roomResponse = Promise.withResolvers();
    const now = new Date().toISOString();
    const room = {
      id: "room-test",
      title: "Navigation test",
      task: "Review changes",
      folder: "/tmp",
      status: "open",
      budget: 100,
      used: 0,
      waiting: 0,
      waiting_ids: [],
      members: [],
      created_at: now,
      updated_at: now,
    };
    const data = {
      "/api/version": { api: 1, version: "test" },
      "/api/access": { remote: false },
      "/api/awake": { supported: true },
      "/api/alerts": { active: [] },
      "/api/notifications": { notifications: [], unread: 0 },
      "/api/rooms": [room],
      "/api/rooms/room-test": { room, tasks: [] },
    };
    const schedules = "/api/room-schedules",
      detail = "/api/rooms/room-test";
    page.on("pageerror", (err) => errors.push(err.message));
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url()),
        path = url.pathname;
      if (url.origin !== origin) return route.abort();
      if (path.startsWith("/api/")) {
        reads.push(path);
        if (path === detail && offline) {
          await roomResponse.promise;
          return route.fulfill({ status: 503, json: { error: "unavailable" } });
        }
        return route.fulfill({ json: data[path] ?? [] });
      }
      if (path.includes("/assets/RoomSchedules-")) await code.promise;
      const asset = path.startsWith("/assets/") || path === "/icon.svg" ? path : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });
    const open = async () => {
      if (phone) await page.getByRole("button", { name: "Open navigation" }).click();
    };
    const link = (name) => page.getByRole("link", { name, exact: true });
    const go = async (name) => {
      await open();
      if (phone) await link(name).tap();
      else await link(name).click();
    };
    await page.goto(origin + "/projects");
    const projects = page.getByRole("heading", { name: "Projects", exact: true });
    await projects.waitFor();
    assert.ok(!reads.includes(schedules));
    // The request must complete before we allow the lazy module to load.
    const response = page.waitForResponse(origin + schedules);
    await go("Schedules");
    try {
      await (await response).finished();
      assert.ok(await projects.isVisible(), "keep the previous page until the new module is ready");
    } finally {
      code.resolve();
    }
    const empty = page.getByText(/No schedules yet/);
    await empty.waitFor();
    await go("Projects");
    await projects.waitFor();
    await go("Schedules");
    await empty.waitFor();
    assert.equal(reads.filter((p) => p === schedules).length, 1, "reuse fresh data");

    // Warming code on hover/focus must never fetch chat history.
    await open();
    const roomLink = link(room.title);
    const warm = page.waitForRequest(/\/assets\/RoomsPage-.*\.js$/);
    if (phone) await roomLink.focus();
    else await roomLink.hover();
    await warm;
    assert.ok(!reads.some((p) => p.startsWith(detail)));
    if (phone) await roomLink.tap();
    else await roomLink.press("Enter");
    try {
      const status = page.getByRole("status").filter({ hasText: "Loading room…" });
      await status.waitFor();
      await page.waitForFunction(
        () => getComputedStyle(document.querySelector("main .loading-placeholder")).opacity === "1",
      );
    } finally {
      roomResponse.resolve();
    }
    await page.getByText("Couldn’t load this room.").waitFor();
    offline = false;
    await page.getByRole("button", { name: "Try again", exact: true }).click();
    await page.getByRole("button", { name: "Rename room" }).waitFor();
    assert.equal(reads.filter((p) => p === detail + "/messages").length, 1);
    assert.deepEqual(errors, []);
  });

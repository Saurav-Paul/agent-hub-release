// Run after npm run build with Chrome and playwright-core on NODE_PATH.
// All APIs and live events are intercepted, including the room and settings.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const now = new Date().toISOString();
const room = {
  id: "room-test",
  title: "Release review",
  task: "Check the proposed changes",
  folder: "/tmp",
  status: "open",
  budget: 40,
  used: 3,
  waiting: 1,
  waiting_ids: [1],
  created_at: now,
  updated_at: now,
  members: [{ name: "Jay", kind: "codex", headless: true, pending_review: "turn", last_read: 1, joined_at: now }],
};
const data = {
  "/api/access": { remote: false },
  "/api/version": { api: 1, version: "test" },
  "/api/awake": { supported: true },
  "/api/assistant/defaults": { kind: "claude", model: "sonnet", models: { claude: ["sonnet"], codex: [] } },
  "/api/projects": [{ slug: "manual", counts: { suggested: 7 } }],
  "/api/proposals": [{ id: 12 }],
  "/api/tags": [{ tag: "notes", count: 5 }],
  "/api/rooms": [room],
  "/api/rooms/room-test": { room, tasks: [] },
  "/api/rooms/room-test/messages": [
    { id: 1, room: room.id, author: "Jay", to: "manager", kind: "question", body: "Is this ready?", created_at: now },
  ],
  "/api/inbox": [
    {
      room: "room-test",
      room_title: "Test room",
      message: 1,
      author: "Jay",
      kind: "question",
      body: "Is this ready?",
      created_at: now,
    },
  ],
  "/api/alerts": { active: [{ kind: "disk", text: "Low storage" }] },
  "/api/digest": {
    rooms: [{ ...room, errors: ["Jay could not start"], reviews: ["Jay"], tasks_done: [], changes: { files: 0 } }],
    waiting: 1,
    reviews: 1,
    totals: { rooms: 1, tasks_done: 0 },
    drafts: [],
    memory_check: 4,
    failed: [{ at: now, template: "Weekly review", result: "failed: unavailable" }],
    follow_ups: [{ room: room.id, message: 1, verdict: "done", at: now, task: "Follow up", body: "Ready" }],
    weeks: [{ project: "manual", start: "2026-03-16", review: [], done: [{ id: 1 }], stale: [], due: [] }],
  },
};

for (const width of [390, 1360])
  test("Focus mode at " + width, async (t) => {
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
    const errors = [];
    page.on("pageerror", (err) => errors.push(err.message));
    await page.route("**/*", (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
      const asset = url.pathname.startsWith("/assets/") || url.pathname === "/icon.svg" ? url.pathname : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });
    const button = (root, name) => root.getByRole("button", { name, exact: true });
    const open = async () => {
      if (phone) await button(page, "Open navigation").click();
    };
    const close = async () => {
      if (phone) await button(side, "Hide the sidebar").click();
    };
    const side = page.locator("aside").filter({ has: page.getByRole("switch", { name: "Focus mode" }) });
    const toggle = side.getByRole("switch", { name: "Focus mode" });
    const link = (name) => side.getByRole("link", { name, exact: true });
    const more = button(side, "More");
    const main = page.getByRole("main");
    await page.goto(origin + "/digest");
    await main.getByText("What the rooms did").waitFor();
    const tabs = page.getByRole("navigation", { name: "Work" });
    if (phone) {
      assert.deepEqual(await tabs.getByRole("link").allTextContents(), [
        "Digest",
        "Rooms",
        "Agents",
        "Schedules",
        "Projects",
      ]);
      await tabs.getByRole("link", { name: "Rooms" }).tap();
      await page.waitForURL("**/rooms");
      await page.getByRole("heading", { name: "Rooms", exact: true }).waitFor();
      await tabs.getByRole("link", { name: "Digest" }).tap();
      await page.waitForURL("**/digest");
    } else assert.equal(await tabs.count(), 0);
    await open();
    for (const name of ["Work", "Knowledge", "Setup"]) await side.getByRole("heading", { name, exact: true }).waitFor();
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    assert.match(await link("Projects").innerText(), /7/);
    const brand = side.getByText("agent-hub", { exact: true });
    assert.ok((await brand.boundingBox()).height < 31, "sidebar brand must fit on one line");
    await toggle.click();
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    for (const name of ["Digest", "Rooms", "Agents", "Schedules"]) await link(name).waitFor();
    await button(side, "Ask").waitFor();
    await button(side, "Keep running").waitFor();
    assert.match(await link("Rooms").innerText(), /2/);
    assert.equal(await more.getAttribute("aria-expanded"), "false");
    for (const name of ["Docs", "Projects", "System", "Suggestions", "Notes", "Settings"])
      assert.equal(await link(name).count(), 0);
    if (process.env.FOCUS_SCREENSHOTS)
      await page.screenshot({
        path: process.env.FOCUS_SCREENSHOTS + "/focus-" + width + ".png",
        animations: "disabled",
      });
    await more.click();
    await link("Docs").waitFor();
    for (const name of ["Projects", "Suggestions", "Notes"]) assert.equal((await link(name).innerText()).trim(), name);
    await close();
    const extra = ["Rooms active", "What the rooms did", "Drafts and memories to review", /This week/];
    for (const label of extra) assert.equal(await main.getByText(label).count(), 0);
    for (const label of [
      "Is this ready?",
      "Scheduled results",
      "Active alerts",
      "Jay could not start: last turn failed",
      "Scheduled rooms that did not start",
    ])
      await main.getByText(label).waitFor();
    await button(main, "Show all").click();
    for (const label of extra) await main.getByText(label).waitFor();
    await page.reload();
    await button(main, "Show all").waitFor();
    await open();
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    assert.equal(await more.getAttribute("aria-expanded"), "true");
    await more.click();
    if (!phone) {
      await button(side, "Hide the sidebar").click();
      await more.click();
      await link("Docs").waitFor();
      await more.click();
      await button(side, "Show the sidebar").click();
    }
    await close();
    await page.keyboard.press("Meta+k");
    await page.locator("[cmdk-input]").fill("docs");
    await page.getByText("Open Docs", { exact: true }).click();
    await page.waitForURL("**/docs");
    await page.goto(origin + "/settings/general");
    const settings = main.getByRole("switch", { name: "Focus mode" });
    assert.equal(await settings.getAttribute("aria-checked"), "true");
    await settings.click();
    await open();
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    await link("Notes").waitFor();
    await close();
    await page.evaluate(() => localStorage.setItem("rooms.brief", "1"));
    await page.goto(origin + "/rooms/room-test");
    const purpose = page.locator("button[title='Fold the purpose and summary']");
    await purpose.waitFor();
    const meta = page.locator("p[title*='messages since you wrote']");
    assert.equal(await meta.count(), 1);
    const composer = page.locator("textarea").last();
    await composer.fill("Draft in progress");
    await page.keyboard.press("Meta+Shift+f");
    await button(page, "Show in full").waitFor();
    assert.equal(await meta.count(), 0);
    assert.equal(await composer.inputValue(), "Draft in progress");
    await button(page, "Show in full").click();
    await purpose.waitFor();
    await page.reload();
    await button(page, "Show in full").waitFor();
    await page.keyboard.press("Control+Shift+f");
    await purpose.waitFor();
    assert.equal(await meta.count(), 1);
    assert.equal(await page.evaluate(() => localStorage.getItem("focus")), null);
    assert.deepEqual(errors, []);
  });

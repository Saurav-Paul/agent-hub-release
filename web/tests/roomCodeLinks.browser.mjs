// Run after npm run build with Chrome and playwright-core. No live core is used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const now = new Date().toISOString();
const room = {
  id: "room-test",
  title: "Code review",
  folder: "/tmp/example",
  task: "Test links",
  status: "open",
  budget: 50,
  used: 1,
  waiting: 0,
  waiting_ids: [],
  created_at: now,
  updated_at: now,
  members: [{ name: "Jay", kind: "codex", state: "idle", joined_at: now, last_read: 1 }],
};
const absolute = "/work/feature tree/a-long-branch-name/packages/application/src/handler.ts";
const message = {
  id: 1,
  room: room.id,
  author: "Jay",
  to: "manager",
  kind: "message",
  created_at: now,
  body: [
    "See api/foo.py:42 or `" + absolute + ":10-20`.",
    "[other.py:8](https://example.org/) and https://example.org/file.ts:1",
    "```ts\nconst example = 'x.ts:1';\n```",
  ].join("\n\n"),
};

test("a message opens Code at the right line by keyboard or tap", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    serviceWorkers: "block",
  });
  page.setDefaultTimeout(5000);
  const data = {
    "/api/access": { remote: false },
    "/api/version": { api: 1, version: "test" },
    "/api/rooms": [room],
    "/api/rooms/room-test": { room, tasks: [] },
    "/api/rooms/room-test/messages": [message],
  };
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
    const asset = url.pathname.startsWith("/assets/") ? url.pathname : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  await page.addInitScript(() => {
    window.opened = [];
    window.addEventListener("agent-hub:open-code", (event) => {
      event.stopImmediatePropagation();
      window.opened.push(event.detail);
    });
  });
  await page.goto(origin + "/rooms/room-test");
  const button = (name) => page.getByRole("button", { name, exact: true });
  const path = button(absolute + ":10-20");
  await path.tap();
  assert.ok(await path.evaluate((el) => el.getBoundingClientRect().right <= innerWidth));
  await page.setViewportSize({ width: 1280, height: 800 });
  await button("api/foo.py:42").press("Enter");
  assert.deepEqual(await page.evaluate(() => window.opened), [
    { path: absolute, line: 10 },
    { path: "api/foo.py", line: 42 },
  ]);
  assert.equal(await page.getByTitle("Open in Code").count(), 2);
  assert.equal(await page.getByRole("link", { name: "other.py:8" }).getAttribute("href"), "https://example.org/");
});

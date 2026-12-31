// Run after npm run build with Chrome and playwright-core. No live rooms.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");

test("Code aligns replacements in a wide panel and stacks them on a phone", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" });
  page.setDefaultTimeout(4500);
  const origin = "http://fixture.invalid";
  const now = new Date().toISOString();
  const room = {
    id: "room-code",
    title: "Review",
    task: "Compare",
    folder: "/project",
    status: "open",
    budget: 50,
    used: 1,
    waiting: 0,
    waiting_ids: [],
    created_at: now,
    updated_at: now,
    members: [],
  };
  const path = "src/review.ts";
  const prefix = "context\n".repeat(12);
  const api = "/api/rooms/" + room.id;
  const data = {
    "/api/access": { remote: false },
    "/api/version": { api: 1, version: "test" },
    "/api/rooms": [room],
    [api]: { room, tasks: [] },
    [api + "/folders"]: { folders: [{ path: room.folder, kind: "room" }], suggested: [] },
    [api + "/code/changes"]: {
      folder: room.folder,
      git: true,
      branch: "topic",
      base: "main",
      commits: [],
      files: [{ path, status: "modified" }],
    },
    [api + "/code/diff"]: { path, before: prefix + "before edit\n", after: prefix + "after edit\nextra line\n" },
  };
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
    const asset = url.pathname.startsWith("/assets/") ? url.pathname : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  await page.goto(origin + "/rooms/" + room.id);
  await page.getByRole("button", { name: "Code", exact: true }).click();
  await page.getByText(path, { exact: true }).click();
  const bounds = (label) => page.getByText(label, { exact: true }).boundingBox();
  const before = await bounds("before edit");
  const after = await bounds("after edit");
  assert.equal(after.y, before.y);
  assert.ok(after.x > before.x);
  assert.ok((await bounds("extra line")).y > after.y);
  await page.getByRole("button", { name: /unchanged lines/ }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(() => {
    const row = (text) =>
      Array.from(document.querySelectorAll("span"))
        .find((s) => s.textContent === text)
        ?.getBoundingClientRect();
    return row("before edit")?.y < row("after edit")?.y;
  });
  assert.equal((await bounds("before edit")).x, (await bounds("after edit")).x);
  assert.equal(await page.getByRole("button", { name: /unchanged lines/ }).count(), 0);
});

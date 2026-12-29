// After npm run build, run node --test tests/threadLayout.browser.mjs with Chrome
// and playwright-core available (locally or via NODE_PATH). No live core is used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const now = new Date().toISOString();
const room = {
  id: "room-test", title: "Test", folder: "/tmp", task: "Test threads", status: "open",
  lead: "Jay", budget: 50, used: 1, waiting: 0, waiting_ids: [], created_at: now, updated_at: now,
  members: [
    { name: "Jay", kind: "codex", state: "working", joined_at: now, last_read: 41 },
    { name: "Lark", kind: "claude", state: "idle", joined_at: now, last_read: 41 },
  ],
  work: {
    20: [{ name: "Jay", state: "replied" }, { name: "Lark", state: "done" }],
    41: [{ name: "Jay", state: "working" }, { name: "Lark", state: "stopped" }],
  },
};
const messages = Array.from({ length: 41 }, (_, i) => ({
  id: i + 1, room: room.id, author: i === 19 || i === 40 ? "manager" : "Jay", to: "all", kind: "message", created_at: now,
  body: "A longer message in the room. ".repeat(6), reply_to: i === 40 ? 20 : undefined,
}));
const data = {
  "/api/access": { remote: false },
  "/api/rooms": [room],
  "/api/rooms/room-test/messages": messages,
  "/api/version": { api: 1, version: "test" },
};

async function roomPage(t, tasks = []) {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1800, height: 900 }, serviceWorkers: "block" });
  page.setDefaultTimeout(5000);
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname === "/api/rooms/room-test") return route.fulfill({ json: { room, tasks } });
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
    const asset = url.pathname.startsWith("/assets/") ? url.pathname : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });

  return page;
}

test("Board counts unfinished work and keeps completed cards visible", async (t) => {
  const tasks = ["todo", "doing", "review", "done"].map((status, i) => ({
    id: i + 1, title: "Test card " + i, status, files: [], updated_at: now,
  }));
  const page = await roomPage(t, tasks);
  await page.goto(origin + "/rooms/room-test");
  const board = page.getByRole("button", { name: /^Board ·/ });
  assert.equal(await board.innerText(), "Board · 3");
  await board.click();
  await page.getByText("Test card 3", { exact: true }).waitFor();
  await page.getByRole("heading", { name: "Done · 1" }).waitFor();
  for (const task of tasks) task.status = "done";
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await page.getByRole("button", { name: "Board · 0", exact: true }).waitFor();
});

test("a thread remembers width and focus, and Back and Esc preserve the chat", async (t) => {
  const page = await roomPage(t);
  const panel = page.getByRole("complementary", { name: "Thread on #20" });
  const handle = page.getByRole("separator", { name: "Resize thread" });
  const width = async () => (await panel.boundingBox()).width;
  const click = (name) => panel.getByRole("button", { name, exact: true }).click();
  async function open() {
    await page.goto(origin + "/rooms/room-test");
    await page.locator('#m-20 [title="Open the thread"]').click();
    await panel.waitFor();
  }
  await open();
  const indicator = panel.getByText("Jay is working on this", { exact: true });
  await indicator.first().waitFor();
  assert.equal(await indicator.count(), 2);
  assert.match(await panel.locator("#t-20").innerText(), /replied/);
  assert.match(await panel.locator("#t-20").innerText(), /done/);
  assert.match(await panel.locator("#t-41").innerText(), /stopped/);
  assert.equal(await panel.locator("#t-41 .animate-spin").count(), 1);
  await handle.press("Home");
  assert.equal(await width(), 420);
  await handle.press("End");
  assert.equal(await width(), 760);
  const { x, y } = await handle.boundingBox();
  await page.mouse.move(x + 8, y + 100);
  await page.mouse.down();
  await page.mouse.move(x + 128, y + 100, { steps: 8 });
  await page.mouse.up();
  await open();
  assert.equal(await width(), 640);
  const chat = page.locator("#m-20").locator("../..");
  await chat.evaluate((el) => { el.scrollTop = 350; });
  const draft = panel.getByPlaceholder("Reply in the thread…");
  await draft.fill("Keep this draft");
  await click("Expand");
  assert.equal(await width(), (await panel.locator("..").boundingBox()).width);
  await click("Back");
  assert.equal(await chat.evaluate((el) => el.scrollTop), 350);
  assert.equal(await draft.inputValue(), "Keep this draft");
  await click("Expand");
  await click("Close the thread");
  await open();
  await panel.getByRole("button", { name: "Back", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  assert.equal(await width(), 640);
  await page.keyboard.press("Escape");
  await panel.waitFor({ state: "hidden" });
  await page.setViewportSize({ width: 390, height: 844 });
  await open();
  assert.equal(await width(), (await panel.locator("..").boundingBox()).width);
  assert.equal(await handle.count(), 0);
  assert.ok(await draft.isVisible());
  assert.equal(await indicator.count(), 2);
  assert.equal(await panel.evaluate((el) => el.scrollWidth - el.clientWidth), 0);
  assert.equal(await panel.locator("#t-41 ul[aria-label='Agent activity']").evaluate((el) => el.scrollWidth - el.clientWidth), 0);
  room.work[41][0].state = "replied";
  await indicator.first().waitFor({ state: "hidden", timeout: 8000 });
  assert.match(await panel.locator("#t-41").innerText(), /replied/);
  assert.equal(await panel.locator("#t-41 .animate-spin").count(), 0);
  await click("Close the thread");
  await page.getByText("is working…", {exact:false}).first().waitFor();
});

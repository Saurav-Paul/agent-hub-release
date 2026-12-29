// After npm run build, run node --test tests/roomPhone.browser.mjs with Chrome
// and playwright-core available (locally or via NODE_PATH). No live core is used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const now = new Date().toISOString();
const room = {
  id: "room-test",
  title: "Test",
  folder: "/tmp",
  task: "Test threads",
  status: "open",
  lead: "Jay",
  budget: 50,
  used: 1,
  waiting: 0,
  waiting_ids: [],
  created_at: now,
  updated_at: now,
  members: [
    { name: "Jay", kind: "codex", state: "working", joined_at: now, last_read: 41 },
    { name: "Lark", kind: "claude", state: "idle", joined_at: now, last_read: 41 },
  ],
  work: {
    20: [
      { name: "Jay", state: "replied" },
      { name: "Lark", state: "done" },
    ],
    41: [
      { name: "Jay", state: "working" },
      { name: "Lark", state: "stopped" },
    ],
  },
};
const messages = Array.from({ length: 41 }, (_, i) => ({
  id: i + 1,
  room: room.id,
  author: i === 19 || i === 40 ? "manager" : "Jay",
  to: "all",
  kind: "message",
  created_at: now,
  body: "A longer message in the room. ".repeat(6),
  reply_to: i === 40 ? 20 : undefined,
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
  const page = await browser.newPage({
    viewport: { width: 390, height: 844 },
    serviceWorkers: "block",
    isMobile: true,
    hasTouch: true,
  });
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

const url = origin + "/rooms/room-test";
Object.assign(messages[19], {
  kind: "plan",
  body: "**Release plan**\n\n" + "Verify release on both devices. ".repeat(20) + "Final step.",
});
for (let i = 42; i < 65; i++)
  messages.push({
    ...messages[40],
    id: i,
    author: "Jay",
    kind: i === 45 ? "review" : "message",
    body: "Review comment " + i + ". " + "Read this before shipping. ".repeat(12),
  });

test("phone history, separate drafts, explicit quick replies and folding", async (t) => {
  const page = await roomPage(t);
  const sent = [];
  await page.route("**/api/rooms/room-test/messages", (r) => {
    if (r.request().method() === "GET") return r.fallback();
    sent.push(r.request().postDataJSON());
    return r.fulfill({ json: messages[0] });
  });
  await page.goto(origin + "/rooms");
  await page.locator('a[href="/rooms/room-test"]').first().tap();
  const draft = page.getByPlaceholder("Write to the room…");
  await draft.pressSequentially("rm draft");
  await draft.evaluate((el) => el.setSelectionRange(1, 1));
  await draft.pressSequentially("oo");
  assert.equal(await draft.inputValue(), "room draft");
  const post = page.locator("#m-20");
  await post.getByRole("button", { name: "Show more" }).tap();
  await post.getByText(/Final step/).waitFor();
  await post.getByRole("button", { name: "Show less" }).tap();
  const open = post.getByTitle("Open the thread");
  await open.scrollIntoViewIfNeeded();
  const chat = post.locator("../..");
  const top = await chat.evaluate((el) => el.scrollTop);
  await open.tap();
  const reply = page.getByPlaceholder("Reply in the thread…");
  await reply.waitFor();
  await page.waitForURL(url + "#thread-20");
  await reply.tap();
  const chips = page.getByRole("group", { name: "Quick replies" });
  assert.deepEqual(await chips.getByRole("button").allTextContents(), ["Do it", "Go", "Not now"]);
  await chips.getByText("Not now").tap();
  await page.waitForFunction(() => document.querySelector("aside textarea")?.value === "Not now");
  assert.deepEqual(sent, []);
  await page.goBack();
  await reply.waitFor({ state: "hidden" });
  assert.equal(await draft.inputValue(), "room draft");
  assert.ok(Math.abs((await chat.evaluate((el) => el.scrollTop)) - top) < 3);
  await page.goForward();
  await reply.waitFor();
  assert.equal(await reply.inputValue(), "Not now");
  await page.getByRole("button", { name: "Reply", exact: true }).tap();
  await page.waitForFunction(() => document.querySelector("aside textarea")?.value === "");
  assert.equal(sent[0].reply_to, 20);
  assert.equal(sent[0].body, "Not now");
  await page.getByRole("button", { name: "Close the thread" }).tap();
  await page.waitForURL(url);
  await page.getByRole("link", { name: "Back", exact: true }).tap();
  await page.waitForURL(origin + "/rooms");
  await page.goForward();
  await draft.waitFor();
  assert.equal(await draft.inputValue(), "room draft");
});
test("a cold notification shows the exact reply and Back returns via its room", async (t) => {
  const page = await roomPage(t);
  await page.addInitScript(() => {
    window.EventSource = class {
      constructor() {
        window.stream = this;
      }
      close() {}
    };
  });
  await page.goto(url + "#m-45");
  const target = page.locator("#t-45");
  await target.getByRole("button", { name: "Show more" }).waitFor();
  await page.waitForFunction(() => history.state.usr?.roomThread === "room-test");
  const rect = await target.boundingBox();
  assert.ok(rect.y > 45 && rect.y + rect.height < 740, JSON.stringify(rect));
  // An incoming message must not force a reader to the newest reply.
  const newer = { ...messages[40], id: 65, body: "Just arrived" };
  await page.route("**/api/rooms/room-test/messages?*", (r) => r.fulfill({ json: [...messages, newer] }));
  await page.evaluate(() =>
    window.stream.onmessage({ data: JSON.stringify({ type: "room.message", key: "room-test" }) }),
  );
  await page.locator("#t-65").waitFor();
  assert.ok(Math.abs((await target.boundingBox()).y - rect.y) < 3);
  await page.goBack();
  await page.waitForURL(url);
  await target.waitFor({ state: "hidden" });
  await page.getByRole("link", { name: "Back to rooms" }).tap();
  await page.waitForURL(origin + "/rooms");
});

test("the keyboard leaves the composer above its edge while reading", async (t) => {
  const page = await roomPage(t);
  await page.goto(url);
  const draft = page.getByPlaceholder("Write to the room…");
  await draft.tap();
  await page.evaluate(() => {
    Object.defineProperty(visualViewport, "height", { value: 478 });
    visualViewport.dispatchEvent(new Event("resize"));
  });
  await page.getByRole("navigation", { name: "Work" }).waitFor({ state: "hidden" });
  await page.getByRole("group", { name: "Quick replies" }).waitFor();
  const rect = await draft.boundingBox();
  assert.ok(rect.y + rect.height <= 478 && rect.y > 350, JSON.stringify(rect));
  const chat = page.locator("#m-20").locator("../..");
  await chat.evaluate((el) => (el.scrollTop = 100));
  assert.equal((await draft.boundingBox()).y, rect.y);
  await page.getByRole("button", { name: "Go", exact: true }).tap();
  await page.waitForFunction(() => document.querySelector("main textarea")?.value === "Go");
});

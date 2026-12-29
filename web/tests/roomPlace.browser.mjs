// After npm run build, run node --test tests/roomPlace.browser.mjs with Chrome
// and playwright-core available (locally or via NODE_PATH). No live core is used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const now = new Date().toISOString();
const makeRoom = (id, title) => ({
  id,
  title,
  folder: "/tmp",
  task: "Test",
  status: "open",
  lead: "Jay",
  waiting: 0,
  waiting_ids: [],
  created_at: now,
  updated_at: now,
  members: [{ name: "Jay", kind: "codex", state: "idle", joined_at: now, last_read: 40 }],
});
const rooms = [makeRoom("room-a", "Alpha"), makeRoom("room-b", "Beta")];
const messagesOf = (room) => [
  ...Array.from({ length: 40 }, (_, i) => ({
    id: i + 1,
    room,
    author: i % 2 ? "manager" : "Jay",
    to: "all",
    kind: "message",
    created_at: now,
    body: `${room} message ${i + 1}. ` + "A longer message in the room. ".repeat(6),
  })),
  { id: 41, room, author: "Jay", to: "all", kind: "message", created_at: now, body: "A reply", reply_to: 30 },
];

async function hub(t, { phone = false, seen = [] } = {}) {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage(
    phone
      ? { viewport: { width: 390, height: 844 }, serviceWorkers: "block", isMobile: true, hasTouch: true }
      : { viewport: { width: 1280, height: 800 }, serviceWorkers: "block" },
  );
  page.setDefaultTimeout(5000);
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    const read = /^\/api\/rooms\/(room-[ab])\/seen$/.exec(url.pathname);
    if (read) {
      const { through } = route.request().postDataJSON();
      seen.push([read[1], through]);
      Object.assign(
        rooms.find((r) => r.id === read[1]),
        { manager_read: through, unread: 0 },
      );
      return route.fulfill({ status: 204 });
    }
    const room = /^\/api\/rooms\/(room-[ab])(\/messages)?$/.exec(url.pathname);
    if (room?.[2]) return route.fulfill({ json: messagesOf(room[1]) });
    if (room) return route.fulfill({ json: { room: rooms.find((r) => r.id === room[1]), tasks: [] } });
    const data = { "/api/access": { remote: false }, "/api/rooms": rooms, "/api/version": { api: 1, version: "test" } };
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
    const asset = url.pathname.startsWith("/assets/") ? url.pathname : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  return page;
}

const openRoom = (page, title) => page.getByRole("link", { name: new RegExp("^open " + title) }).click();

// The first message whose bottom is below the conversation's top edge.
const topMessage = (page) =>
  page.locator("#m-1").evaluate((first) => {
    const box = first.closest(".overflow-y-auto");
    const top = box.getBoundingClientRect().top;
    return [...box.querySelectorAll("[id^='m-']")].find((m) => m.getBoundingClientRect().bottom > top)?.id;
  });

test("a room reopens where it was read, and at the bottom when it was left there", async (t) => {
  const page = await hub(t);
  await page.goto(origin + "/rooms/room-a");
  await page.locator("#m-12").scrollIntoViewIfNeeded();
  await page.locator("#m-12").evaluate((m) => m.scrollIntoView({ block: "start" }));
  await page.waitForTimeout(400);
  const left = await topMessage(page);
  assert.ok(left && left !== "m-40", `expected a place in the middle, got ${left}`);

  await openRoom(page, "Beta");
  await page.waitForURL(/room-b/);
  await page.locator("#m-40").waitFor();
  await openRoom(page, "Alpha");
  await page.waitForURL(/room-a/);
  // Both rooms number their messages alike: wait for Alpha's own.
  await page.locator("#m-12", { hasText: "room-a message 12." }).waitFor();
  assert.equal(await topMessage(page), left);

  // Scrolled to the bottom, the place is forgotten.
  await page.locator("#m-40").evaluate((m) => m.scrollIntoView({ block: "end" }));
  await page.waitForTimeout(400);
  await page.reload();
  await page.locator("#m-40").waitFor();
  const atBottom = await page.locator("#m-1").evaluate((first) => {
    const box = first.closest(".overflow-y-auto");
    return box.scrollHeight - box.scrollTop - box.clientHeight;
  });
  assert.ok(atBottom < 80, `expected the bottom, ${atBottom}px above it`);
});

test("the open thread comes back with its room, and Back still closes it", async (t) => {
  const page = await hub(t);
  await page.goto(origin + "/rooms/room-a");
  await page.locator('#m-30 [title="Open the thread"]').click();
  await page.getByRole("complementary", { name: "Thread on #30" }).waitFor();

  await openRoom(page, "Beta");
  await page.waitForURL(/room-b$/);
  await openRoom(page, "Alpha");
  await page.waitForURL(/room-a#thread-30$/);
  await page.getByRole("complementary", { name: "Thread on #30" }).waitFor();

  // Back closes the restored thread first, not the room.
  await page.goBack();
  await page.waitForURL(/room-a$/);
  await page.getByRole("complementary", { name: "Thread on #30" }).waitFor({ state: "detached" });

  // A closed thread stays closed next time.
  await openRoom(page, "Beta");
  await page.waitForURL(/room-b$/);
  await openRoom(page, "Alpha");
  await page.waitForURL(/room-a$/);
  await page.locator("#m-40").waitFor();
  await page.waitForTimeout(300);
  assert.equal(new URL(page.url()).hash, "");
});

test("an unsent draft survives a reload and marks its room until it is cleared", async (t) => {
  const page = await hub(t);
  await page.goto(origin + "/rooms/room-a");
  const box = page.getByPlaceholder("Write to the room…");
  await box.fill("Half a thought");
  const alpha = page.getByRole("link", { name: /^open Alpha/ });
  await alpha.getByLabel("Unsent draft").waitFor();
  assert.equal(
    await page
      .getByRole("link", { name: /^open Beta/ })
      .getByLabel("Unsent draft")
      .count(),
    0,
  );

  await page.reload();
  await page.getByPlaceholder("Write to the room…").waitFor();
  assert.equal(await page.getByPlaceholder("Write to the room…").inputValue(), "Half a thought");

  await openRoom(page, "Beta");
  await page.waitForURL(/room-b/);
  await page.locator("#m-12", { hasText: "room-b message 12." }).waitFor();
  assert.equal(await page.getByPlaceholder("Write to the room…").inputValue(), "");
  await openRoom(page, "Alpha");
  await page.waitForURL(/room-a/);
  await page.waitForFunction(() => document.querySelector("textarea")?.value === "Half a thought");
  await page.getByPlaceholder("Write to the room…").fill("");
  await alpha.getByLabel("Unsent draft").waitFor({ state: "detached" });
});

test("the phone's Rooms tab counts new messages, and opening the room reads them", async (t) => {
  Object.assign(rooms[0], { manager_read: 38, unread: 3 });
  t.after(() => rooms.forEach((r) => (delete r.manager_read, delete r.unread)));
  const seen = [];
  const page = await hub(t, { phone: true, seen });
  await page.goto(origin + "/rooms");
  const work = page.getByRole("navigation", { name: "Work" });
  await work.getByLabel("3 new in rooms").waitFor();
  await page
    .getByRole("link", { name: /^open Alpha/ })
    .getByText("3", { exact: true })
    .waitFor();

  await page.getByRole("link", { name: /^open Alpha/ }).click();
  await page.locator("#m-40", { hasText: "room-a message 40." }).waitFor();
  await work.getByLabel("3 new in rooms").waitFor({ state: "detached" });
  assert.deepEqual(seen, [["room-a", 41]]);
});

test("the session's back arrow returns to the thread it was opened from", async (t) => {
  rooms[0].members[0].headless = true;
  t.after(() => delete rooms[0].members[0].headless);
  const page = await hub(t);
  await page.goto(origin + "/rooms/room-a");
  await page.locator('#m-30 [title="Open the thread"]').click();
  const thread = page.getByRole("complementary", { name: "Thread on #30" });
  await thread.getByRole("link", { name: "Jay", exact: true }).first().click();
  await page.waitForURL(/\/agents\/room\/room-a\/Jay$/);

  await page.getByRole("link", { name: "Back to Alpha" }).first().click();
  await page.waitForURL(/room-a#thread-30$/);
  await thread.waitFor();
  // The room's own Back still closes the thread, then leaves the room.
  await page.goBack();
  await page.waitForURL(/room-a$/);
});

test("the Mac sidebar counts new messages on Rooms and on the room", async (t) => {
  Object.assign(rooms[0], { manager_read: 38, unread: 3 });
  t.after(() => rooms.forEach((r) => (delete r.manager_read, delete r.unread)));
  const page = await hub(t);
  await page.goto(origin + "/rooms/room-b");
  await page.locator("#m-40", { hasText: "room-b message 40." }).waitFor();
  const nav = page.getByRole("link", { name: /^Rooms/ });
  await nav.getByText("3", { exact: true }).waitFor();
  await page.locator('a[title="Alpha"]').getByText("3", { exact: true }).waitFor();

  await page.locator('a[title="Alpha"]').click();
  await page.locator("#m-40", { hasText: "room-a message 40." }).waitFor();
  await nav.getByText("3", { exact: true }).waitFor({ state: "detached" });
});

// Build web first. Every request is intercepted and no real rooms are used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const makeRoom = (id, title, waiting = 0, status = "open") => ({
  id: "room-" + id,
  title,
  status,
  task: "Check the latest changes",
  folder: "/tmp",
  waiting,
  waiting_ids: [],
  budget: 40,
  used: 1,
  created_at: new Date().toISOString(),
  updated_at: new Date().toISOString(),
  members: [{ name: "Jay", kind: "codex", state: "idle", joined_at: new Date().toISOString(), last_read: 1 }],
});
const button = (el, name) => el.getByRole("button", { name, exact: true });
const shot = (page, name) =>
  process.env.ROOM_SHOTS &&
  page.screenshot({ path: process.env.ROOM_SHOTS + "/" + name + ".png", animations: "disabled" });
async function fixture(t, width) {
  const rooms = [
    makeRoom("alpha", "Report review", 2),
    makeRoom("beta", "Billing cleanup"),
    makeRoom("gamma", "Weekly planning"),
    makeRoom("delta", "A very long room name that needs to wrap on narrow screens"),
    makeRoom("epsilon", "Invoice check"),
    makeRoom("zeta", "December close"),
    makeRoom("past", "Past delivery", 0, "archived"),
  ];
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const phone = width < 640;
  const page = await browser.newPage({
    viewport: { width, height: 844 },
    hasTouch: phone,
    isMobile: phone,
    serviceWorkers: "block",
  });
  page.setDefaultTimeout(5000);
  const errors = [],
    writes = [];
  page.on("pageerror", (err) => errors.push(err.message));
  t.after(() => {
    assert.deepEqual(errors, []);
    assert.deepEqual(writes, []);
  });
  await page.route("**/*", (route) => {
    const req = route.request(),
      url = new URL(req.url()),
      p = url.pathname;
    if (url.origin !== origin) return route.abort();
    if (req.method() !== "GET") writes.push(p);
    const room = rooms.find((r) => p === "/api/rooms/" + r.id);
    if (room) return route.fulfill({ json: { room, tasks: [] } });
    const data = {
      "/api/access": { remote: false },
      "/api/version": { api: 1, version: "test" },
      "/api/rooms": rooms,
      "/api/awake": { supported: true },
    };
    if (p.startsWith("/api/")) return route.fulfill({ json: data[p] ?? [] });
    const asset = p.startsWith("/assets/") || p === "/icon.svg" ? p : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  return { page, rooms, list: page.locator("aside").filter({ has: page.getByLabel("Search all room messages") }) };
}

test("Cmd+K finds rooms, Ctrl+Tab toggles the last two and preserves drafts", async (t) => {
  const { page } = await fixture(t, 1360);
  await page.goto(origin + "/rooms/room-alpha");
  const box = page.getByPlaceholder("Write to the room…");
  await box.fill("A draft");
  await page.keyboard.press("Meta+k");
  const search = page.getByPlaceholder("Search or run a command…");
  await search.fill("BILLING");
  await page.getByRole("option", { name: /Billing cleanup/, selected: true }).waitFor();
  await search.press("Enter");
  await page.waitForURL("**/rooms/room-beta");
  await page.getByRole("heading", { name: "Billing cleanup", exact: true }).waitFor();
  await search.waitFor({ state: "detached" });
  await box.fill("Another draft");
  await page.keyboard.press("Control+Tab");
  await page.waitForURL("**/rooms/room-alpha");
  await page.getByRole("heading", { name: "Report review", exact: true }).waitFor();
  assert.equal(await box.inputValue(), "A draft");
  await page.keyboard.press("Control+Tab");
  await page.waitForURL("**/rooms/room-beta");
  await page.getByRole("heading", { name: "Billing cleanup", exact: true }).waitFor();
  assert.equal(await box.inputValue(), "Another draft");
  await page.keyboard.press("Control+k");
  const first = page.getByRole("option").first();
  await first.getByText("Report review").waitFor();
  assert.match(await first.innerText(), /2 waiting/);
  await shot(page, "palette");
  await page.keyboard.press("Control+Tab");
  assert.equal(new URL(page.url()).pathname, "/rooms/room-beta", "the dialog owns its keyboard");
  await search.fill("rooms");
  await page.getByRole("option", { name: "Go to rooms", exact: true }).waitFor();
  assert.equal(await page.getByRole("option", { name: /Weekly planning/ }).count(), 0);
  await search.fill("Past delivery");
  await page.getByRole("option", { name: /Past delivery.*Archived/ }).waitFor();
  await search.fill("previous room");
  // Enter acts on the selected option, which can lag behind the new search text.
  await page.getByRole("option", { name: /Report review.*Previous room/, selected: true }).waitFor();
  await search.press("Enter");
  await page.waitForURL("**/rooms/room-alpha");
  await page.getByRole("heading", { name: "Report review", exact: true }).waitFor();
});

for (const width of [390, 1360])
  test("Pin, reload and unpin a room at " + width, async (t) => {
    const { page, list } = await fixture(t, width);
    await page.goto(origin + "/rooms");
    const first = list.locator("section").getByRole("link").first();
    await button(list, "Pin December close").click();
    assert.equal(new URL(page.url()).pathname, "/rooms");
    await button(list, "Unpin December close").waitFor();
    assert.match(await first.innerText(), /December close/);
    await page.reload();
    await button(list, "Unpin December close").waitFor();
    if (width > 640) await page.locator('a[title="December close"]').first().waitFor();
    assert.match(await first.innerText(), /December close/);
    await button(list, "Unpin December close").click();
    await button(list, "Pin December close").waitFor();
    assert.match(await first.innerText(), /Report review/);
  });

test("Recent rooms on the phone follow visits, survive reload and ignore missing rooms", async (t) => {
  const { page, rooms, list } = await fixture(t, 390);
  await page.goto(origin + "/rooms");
  await button(list, "Pin December close").click();
  for (const name of ["Report review", "Weekly planning", "Billing cleanup"]) {
    await list
      .locator("section")
      .getByRole("link", { name: new RegExp(name) })
      .click();
    await page.getByPlaceholder("Write to the room…").waitFor();
    await page.getByRole("navigation", { name: "Work" }).getByRole("link", { name: "Rooms", exact: true }).click();
  }
  await page.reload();
  const recent = page.getByRole("navigation", { name: "Recent rooms" });
  const links = recent.getByRole("link");
  await links.first().waitFor();
  assert.deepEqual((await links.allTextContents()).slice(0, 3), [
    "Billing cleanup",
    "Weekly planning",
    "Report review",
  ]);
  await shot(page, "recents");
  assert.ok(await list.evaluate((el) => el.scrollWidth <= el.clientWidth));
  rooms.splice(1, 1);
  await page.reload();
  await links.first().waitFor();
  assert.equal(await links.first().innerText(), "Weekly planning");
  await links.first().tap();
  await page.waitForURL("**/rooms/room-gamma");
});

// Run after npm run build with Chrome and playwright-core on NODE_PATH.
// Every request is intercepted. No real room is reopened and no agent runs.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const id = "room-test";
const detail = "/api/rooms/" + id;
const now = new Date().toISOString();
const returning = { name: "Jay", kind: "claude", how: "resume", session_found: true };
const other = { name: "Bee", kind: "codex", how: "resume", session_found: true };
const fresh = { ...other, how: "fresh", session_found: false };
const checker = { name: "Check-1", kind: "claude", how: "skip", reason: "read-only checker" };
const button = (root, name) => root.getByRole("button", { name, exact: true });

async function fixture(t, width, members, { open = false, hash = "", failed = false, partial = false } = {}) {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width, height: 844 },
    hasTouch: width < 640,
    isMobile: width < 640,
    serviceWorkers: "block",
  });
  page.setDefaultTimeout(5000);
  const errors = [],
    writes = [];
  page.on("pageerror", (err) => errors.push(err.message));
  t.after(() => assert.deepEqual(errors, []));
  const room = {
    id,
    title: "Release review",
    task: "Review the changes",
    folder: "/tmp",
    status: open ? "open" : "archived",
    lead: "Jay",
    used: 1,
    budget: 40,
    waiting: 0,
    waiting_ids: [],
    created_at: now,
    updated_at: now,
    members: members.map((m) => ({
      ...m,
      headless: m === checker || m.how === "rejoin",
      checker: m === checker,
      joined_at: now,
      left_at: open ? undefined : now,
      last_read: 3,
    })),
    work: { 2: [{ name: "Jay", state: "stopped" }] },
  };
  const messages = [
    { id: 1, author: "manager", to: "all", body: "Did the build pass?" },
    { id: 2, author: "manager", to: "Jay", body: "Review the latest changes." },
    { id: 3, author: "Jay", to: "manager", body: "All checks passed.", reply_to: 1 },
  ].map((m) => ({ ...m, room: id, kind: "message", created_at: now }));
  const plan = () => ({ status: room.status, members, handoff: 1 });
  let fail = failed;
  await page.route("**/*", (route) => {
    const req = route.request(),
      url = new URL(req.url()),
      p = url.pathname;
    if (url.origin !== origin) return route.abort();
    if (req.method() === "POST") {
      writes.push([p, req.postDataJSON()]);
      if (p === detail + "/messages") {
        room.status = "archived";
        return route.fulfill({
          status: 409,
          json: { error: "invalid: archived: the room is archived; reopen it to bring its agents back" },
        });
      }
      if (p === detail + "/reopen") {
        if (fail) {
          fail = false;
          return route.fulfill({ status: 400, json: { error: "Session unavailable" } });
        }
        room.status = "open";
        const result = structuredClone(plan());
        for (const m of result.members) {
          if (!req.postDataJSON().members.includes(m.name)) continue;
          if (partial && m.name === "Bee") {
            partial = false;
            m.error = "Missing folder";
            continue;
          }
          m.started = true;
          delete room.members.find((r) => r.name === m.name).left_at;
        }
        return route.fulfill({ json: result });
      }
      return route.fulfill({ status: 400, json: { error: "Unexpected action" } });
    }
    if (p.startsWith("/api/"))
      return route.fulfill({
        json:
          {
            "/api/access": { remote: false },
            "/api/version": { api: 1, version: "test" },
            "/api/rooms": [room],
            [detail]: { room, tasks: [] },
            [detail + "/messages"]: messages,
            [detail + "/reopen"]: plan(),
          }[p] ?? [],
      });
    const file = p.startsWith("/assets/") || p === "/icon.svg" ? p : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + file, import.meta.url)) });
  });
  await page.goto(origin + "/rooms/" + id + hash);
  return { page, writes, bar: page.getByRole("region", { name: "Archived room" }) };
}

for (const width of [390, 1360])
  test("Reopen restores saved team without checker at " + width, async (t) => {
    const { page, writes, bar } = await fixture(t, width, [returning, other, checker]);
    const launch = button(bar, "Reopen");
    await launch.waitFor();
    assert.match(await bar.innerText(), /Jay \(Claude Code\) and Bee \(Codex\)/);
    assert.doesNotMatch(await bar.innerText(), /Check-1/);
    assert.equal(await bar.evaluate((el) => el.scrollWidth - el.clientWidth), 0);
    assert.equal(await page.getByPlaceholder("Write to the room…").count(), 0);
    assert.deepEqual(writes, []);
    if (process.env.REOPEN_SCREENSHOTS)
      await page.screenshot({
        path: process.env.REOPEN_SCREENSHOTS + "/reopen-" + width + ".png",
        animations: "disabled",
      });
    await launch.click();
    await page.getByPlaceholder("Write to the room…").waitFor();
    assert.deepEqual(writes, [[detail + "/reopen", { members: ["Jay", "Bee"], fresh: false }]]);
    assert.equal(await bar.count(), 0);
    await page
      .locator("#m-1")
      .getByTitle("Open the thread")
      .getByText(/All checks passed/)
      .waitFor();
    await page.locator("#m-2").getByRole("link", { name: "Jay replied in thread #1" }).click();
    await page.locator("#t-3").waitFor();
    assert.equal(new URL(page.url()).hash, "#m-3");
  });

test("Fresh sessions require explicit action, with an error and retry from a thread", async (t) => {
  const { page, bar, writes } = await fixture(t, 320, [fresh, checker], { hash: "#m-3", failed: true });
  const launch = button(bar, "Start fresh agents");
  await launch.waitFor();
  assert.match(await bar.innerText(), /handoff #1/);
  assert.deepEqual(writes, []);
  await launch.click();
  await bar.getByRole("alert").getByText("Session unavailable").waitFor();
  assert.equal(writes.length, 1);
  await launch.click();
  await page.getByPlaceholder("Reply in the thread…").waitFor();
  assert.deepEqual(writes.at(-1), [detail + "/reopen", { members: ["Bee"], fresh: true }]);
});

test("A mixed team never starts a fresh session silently", async (t) => {
  const { page, bar, writes } = await fixture(t, 390, [returning, fresh, checker]);
  const option = bar.getByRole("checkbox");
  await option.waitFor();
  assert.equal(await option.isChecked(), false);
  await option.check();
  await button(bar, "Reopen").click();
  await page.getByPlaceholder("Write to the room…").waitFor();
  assert.deepEqual(writes, [[detail + "/reopen", { members: ["Jay", "Bee"], fresh: true }]]);
});

test("A checker alone cannot be rejoined", async (t) => {
  const { page, bar, writes } = await fixture(t, 390, [checker]);
  await button(bar, "Members").click();
  await page.getByText("Check-1", { exact: true }).first().waitFor();
  assert.equal(await button(page, "Rejoin").count(), 0);
  assert.deepEqual(writes, []);
});

test("Archived while typing keeps the draft and never retries the post", async (t) => {
  const { page, bar, writes } = await fixture(t, 390, [returning], { open: true });
  const box = page.getByPlaceholder("Write to the room…");
  await box.fill("Unsent draft");
  await button(page, "Send").click();
  await button(bar, "Reopen").click();
  await box.waitFor();
  assert.equal(await box.inputValue(), "Unsent draft");
  assert.deepEqual(
    writes.map(([p]) => p),
    [detail + "/messages", detail + "/reopen"],
  );
});
test("A partial launch points to the failed member and retry only targets that member", async (t) => {
  const { page, bar, writes } = await fixture(t, 390, [{ ...returning, how: "rejoin" }, other, checker], {
    partial: true,
  });
  await button(bar, "Reopen").click();
  await page.getByText(/Bee: Missing folder/).waitFor();
  await button(page, "Show the members").click();
  await button(page, "Bring back Bee").click();
  assert.equal(writes.length, 1);
  await button(page, "Resume").click();
  await button(page, "Bring back Bee").waitFor({ state: "detached" });
  assert.deepEqual(writes, [
    [detail + "/reopen", { members: ["Jay", "Bee"], fresh: false }],
    [detail + "/reopen", { members: ["Bee"], fresh: false }],
  ]);
});

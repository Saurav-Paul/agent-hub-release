// Run after npm run build with Chrome and playwright-core on NODE_PATH.
// Every request is intercepted. No agents or real rooms are used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";

for (const width of [390, 1360])
  test("Room naming at " + width, async (t) => {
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
    const errors = [],
      changes = [],
      created = [];
    page.on("pageerror", (err) => errors.push(err.message));
    const now = new Date().toISOString();
    const room = {
      id: "room-test",
      title: "A long starting title that must leave the pencil accessible on a phone",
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
    const messages = [];
    const data = {
      "/api/access": { remote: false },
      "/api/version": { api: 1, version: "test" },
      "/api/rooms": [room],
      "/api/rooms/room-test": { room, tasks: [] },
      "/api/rooms/room-test/messages": messages,
      "/api/rooms/presets": [{ id: "pair", title: "Builder and reviewer", agents: [] }],
      "/api/settings/defaults": { defaults: { folder: "/tmp", team: "pair", purpose: "Review changes" } },
    };
    await page.route("**/*", (route) => {
      const req = route.request(),
        url = new URL(req.url());
      if (url.origin !== origin) return route.abort();
      const path = url.pathname;
      if (path === "/api/rooms/room-test/title" && req.method() === "PUT") {
        const body = req.postDataJSON();
        changes.push(body);
        room.title = body.title;
        room.title_by = "manager";
        messages.push({
          id: messages.length + 1,
          room: room.id,
          author: "agent-hub",
          to: "all",
          kind: "message",
          body: 'The manager renamed the room to "' + room.title + '".',
          created_at: now,
        });
        return route.fulfill({ status: 204 });
      }
      if (path === "/api/rooms" && req.method() === "POST") {
        created.push(req.postDataJSON());
        return route.fulfill({ json: room });
      }
      if (path.startsWith("/api/")) return route.fulfill({ json: data[path] ?? [] });
      const asset = path.startsWith("/assets/") || path === "/icon.svg" ? path : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });
    const button = (name) => page.getByRole("button", { name, exact: true });
    await page.goto(origin + "/rooms/room-test");
    const pencil = button("Rename room"),
      save = button("Save room title");
    const input = page.getByRole("textbox", { name: "Room title", exact: true });
    const header = page.locator("main header").first();
    const fits = async () => {
      assert.ok(await header.evaluate((el) => el.scrollWidth <= el.clientWidth));
      if (phone) {
        const action = await button("Room actions").boundingBox();
        const control = await ((await input.isVisible()) ? input : pencil).boundingBox();
        assert.ok(Math.abs(control.y + control.height / 2 - (action.y + action.height / 2)) < 3);
      }
    };
    await pencil.waitFor();
    await fits();
    await pencil.click();
    await input.waitFor();
    await fits();
    await input.fill("   ");
    assert.ok(await save.isDisabled());
    await input.fill("🌿".repeat(81));
    assert.ok(await save.isDisabled());
    await input.fill("🌿".repeat(80));
    assert.ok(await save.isEnabled());
    await input.press("Escape");
    await pencil.waitFor();
    assert.equal(changes.length, 0);
    await pencil.click();
    await input.fill("  Review  exports  ");
    if (process.env.TITLE_SCREENSHOTS)
      await page.screenshot({
        path: process.env.TITLE_SCREENSHOTS + "/edit-" + width + ".png",
        animations: "disabled",
      });
    await input.press("Enter");
    await header.getByRole("heading", { name: "Review exports" }).waitFor();
    const line = page.getByText('The manager renamed the room to "Review exports".', { exact: true });
    await line.waitFor();
    assert.equal(await line.evaluate((el) => el.tagName), "P");
    await pencil.click();
    await input.fill("Release notes");
    await save.click();
    await header.getByRole("heading", { name: "Release notes" }).waitFor();
    assert.deepEqual(changes, [{ title: "Review exports" }, { title: "Release notes" }]);
    // One line starts a room: its name comes from the brief, and the lead may rename it.
    await page.goto(origin + "/rooms");
    await button("New room").first().click();
    const quick = page.getByRole("dialog");
    await quick.getByLabel("What should be done?").fill("Fix the back button in rooms.\nThen run the tests.");
    assert.equal(await quick.getByLabel(/^Name/).inputValue(), "Fix the back button in rooms");
    if (process.env.ROOM_SCREENSHOTS) await page.waitForTimeout(600);
    if (process.env.ROOM_SCREENSHOTS)
      await page.screenshot({ path: `${process.env.ROOM_SCREENSHOTS}/new-room-${width}.png`, animations: "disabled" });
    await button("Start room").click();
    await page.waitForURL("**/rooms/room-test");
    const brief = "Fix the back button in rooms.\nThen run the tests.";
    assert.equal(created.at(-1).title, "Fix the back button in rooms");
    assert.equal(created.at(-1).manual_title, false);
    assert.equal(created.at(-1).folder, "/tmp");
    assert.equal(created.at(-1).purpose, brief);
    assert.equal(created.at(-1).task, brief);
    for (const manual of [true, false]) {
      await page.goto(origin + "/rooms");
      await button("New room").first().click();
      const dialog = page.getByRole("dialog");
      await button("More options").click();
      await dialog.getByLabel(/^Title/).fill("Manual name");
      if (!manual) {
        const select = dialog.getByRole("combobox", { name: /^Template/ });
        await select.selectOption("");
        await select.selectOption("pair");
      }
      await button("Create room").click();
      await page.waitForURL("**/rooms/room-test");
      assert.equal(created.at(-1).manual_title, manual);
      assert.equal(created.at(-1).title, manual ? "Manual name" : "Builder and reviewer");
    }
    assert.deepEqual(errors, []);
  });

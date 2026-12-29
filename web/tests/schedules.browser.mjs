// After npm run build, run node --test tests/schedules.browser.mjs with Chrome
// and playwright-core. All requests are intercepted. No live schedules are used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const path = "/api/room-schedules";
const source = {
  id: "weekly",
  template_id: "tmpl",
  template_title: "Weekly review",
  at: "08:45",
  days: [1],
  folder: "/tmp/work",
  enabled: true,
  auto_end: true,
  idle_hours: 3,
  next_run: "2031-01-06T06:45:00Z",
};
const once = {
  template_id: "",
  agent: { kind: "codex", access: "read", role: "reviewer", model: "gpt-5" },
  folder: source.folder,
  task: "Check one report",
  enabled: true,
  auto_end: true,
  idle_hours: 3,
  days: null,
  at: source.next_run,
};
for (const width of [390, 1360])
  test("Convert a repeating schedule at " + width + "px", async (t) => {
    const browser = await chromium.launch({ channel: "chrome" });
    t.after(() => browser.close());
    const page = await browser.newPage({
      viewport: { width, height: 844 },
      hasTouch: width === 390,
      isMobile: width === 390,
      timezoneId: "Europe/Helsinki",
      serviceWorkers: "block",
    });
    page.setDefaultTimeout(5000);
    let schedules = [
      source,
      { ...once, id: "existing", template_title: "Old one-off" },
      { ...source, id: "deleted", template_title: "" },
      { ...once, id: "check", agent: undefined, target_room: "room-test", template_title: "Approved check" },
    ];
    const saved = [];
    await page.route("**/*", (route) => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.origin !== origin) return route.abort();
      const p = url.pathname;
      if (req.method() !== "GET") {
        saved.push([p, req.postDataJSON()]);
        if (saved.length === 1) return route.fulfill({ status: 400, json: { error: "Time already passed" } });
        const created = { ...saved[1][1].once, id: "new", template_title: "Edited report" };
        schedules = [{ ...source, enabled: false, next_run: undefined }, created];
        return route.fulfill({ json: created });
      }
      if (p === path) return route.fulfill({ json: schedules });
      if (p === path + "/weekly/one-off") return route.fulfill({ json: { source, once } });
      if (p.startsWith("/api/"))
        return route.fulfill({
          json:
            {
              "/api/settings/defaults": { defaults: { once: { kind: "claude", access: "write" } } },
              "/api/rooms/models": { codex: ["gpt-5"] },
              "/api/access": { remote: false },
              "/api/version": { api: 1, version: "test" },
            }[p] ?? [],
        });
      const asset = p.startsWith("/assets/") ? p : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });
    await page.goto(origin + "/schedules");
    const actions = page.getByRole("button", { name: "Schedule actions" });
    await actions.waitFor();
    assert.equal(await actions.count(), 1);
    const dialog = page.getByRole("dialog", { name: "Make it a one-off" });
    const open = async () => {
      await actions.click();
      await page.getByRole("button", { name: "Make it a one-off" }).click();
      await dialog.waitFor();
    };
    await open();
    assert.equal(await dialog.locator("textarea").inputValue(), once.task);
    assert.equal(await dialog.locator('input[placeholder="/path/to/project"]').inputValue(), once.folder);
    assert.equal(await dialog.locator("input[type=date]").inputValue(), "2031-01-06");
    assert.equal(await dialog.locator("input[type=time]").inputValue(), "08:45");
    assert.equal(await dialog.locator("select").first().inputValue(), "codex");
    assert.equal(await dialog.getByText("Every day", { exact: true }).count(), 0);
    await dialog.getByRole("button", { name: "Back" }).click();
    assert.deepEqual(saved, []);
    await open();
    await dialog.locator("textarea").fill("Edited report");
    const save = dialog.getByRole("button", { name: "Save one-off" });
    await save.click();
    await page.getByText("Time already passed").waitFor();
    assert.ok(await dialog.isVisible());
    await save.click();
    await dialog.waitFor({ state: "hidden" });
    await page.locator("#weekly").getByText(/^Paused/).waitFor();
    await page.locator("#new").waitFor();
    assert.equal(saved.length, 2);
    const [endpoint, body] = saved[1];
    assert.equal(endpoint, path + "/weekly/one-off");
    assert.deepEqual(body.source, source);
    assert.deepEqual(body.once, {
      ...once,
      task: "Edited report",
      days: [],
      at: new Date(source.next_run).toISOString(),
    });
  });

test("Phone archives finished one-offs and links live and historical scheduled results", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
    serviceWorkers: "block",
  });
  page.setDefaultTimeout(5000);
  await page.addInitScript(() => {
    window.EventSource = class {
      constructor() {
        window.latestStream = this;
      }
      close() {}
    };
  });
  const at = new Date().toISOString();
  const archived = {
    ...once,
    id: "past",
    template_title: "Past check",
    enabled: false,
    last_run: at,
    last_room: "room-one",
    last_result: "started room-one",
  };
  const paused = { ...source, enabled: false, last_run: at, next_run: undefined };
  const upcoming = { ...once, id: "next", template_title: "Upcoming check" };
  const result = { room: "room-one", message: 34, task: "Past check", verdict: "done", body: "Report is ready.", at };
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    const p = url.pathname;
    if (p.startsWith("/api/"))
      return route.fulfill({
        json:
          {
            [path]: [
              archived,
              paused,
              upcoming,
              { ...archived, agent: undefined, target_room: "room-two", id: "past-follow-up" },
            ],
            [path + "/past/runs"]: [
              { at, state: "done", room: "room-one", title: "Past run", result: "started room-one" },
            ],
            "/api/digest": {
              rooms: [],
              failed: [],
              memory_check: 0,
              drafts: [],
              totals: { rooms: 0, tasks_done: 0 },
              waiting: 0,
              reviews: 0,
              follow_ups: [
                result,
                { ...result, room: "room-two", message: 0, verdict: "problem", body: "Finished without a result." },
              ],
            },
            "/api/access": { remote: false },
            "/api/version": { api: 1, version: "test" },
          }[p] ?? [],
      });
    const asset = p.startsWith("/assets/") ? p : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  await page.goto(origin + "/schedules");
  await page.getByText("Archived · 2").waitFor();
  await page.locator("#weekly").getByText(/^Paused/).waitFor();
  assert.ok(await page.locator("#next").isVisible());
  assert.equal(await page.locator("#past").isVisible(), false);
  await page.getByText("Archived · 2").click();
  const past = page.locator("#past");
  await past.getByRole("button", { name: "Open room" }).waitFor();
  await past.getByRole("button", { name: "Runs" }).click();
  await past.getByText("Past run", { exact: true }).waitFor();
  await page.goto(origin + "/schedules#past");
  await past.waitFor();
  await page.goto(origin + "/digest");
  await page.getByText("Scheduled results").waitFor();
  assert.equal(await page.getByRole("link", { name: /Report is ready/ }).getAttribute("href"), "/rooms/room-one#m-34");
  assert.equal(
    await page.getByRole("link", { name: /Finished without a result/ }).getAttribute("href"),
    "/rooms/room-two",
  );
  await page.evaluate(() =>
    window.latestStream.onmessage({
      data: JSON.stringify({
        type: "room.result",
        key: "room-one",
        id: "34",
        subtitle: "Scheduled result",
        title: "Past check",
      }),
    }),
  );
  await page.getByRole("button", { name: "Open result", exact: true }).click();
  await page.waitForURL(origin + "/rooms/room-one#m-34");
});

// Run after npm run build with Chrome and playwright-core on NODE_PATH.
// All APIs and live events are intercepted, including the room and settings.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const now = new Date().toISOString();
const data = {
  "/api/access": { remote: false },
  "/api/version": { api: 1, version: "test" },
  "/api/digest": {
    rooms: [],
    waiting: 0,
    reviews: 0,
    totals: { rooms: 0, tasks_done: 0 },
    drafts: [],
    memory_check: 0,
    failed: [],
    follow_ups: [],
    weeks: [],
  },
  "/api/awake": { supported: true },
  "/api/assistant/defaults": { kind: "claude", model: "sonnet", models: { claude: ["sonnet"], codex: [] } },
};

for (const width of [320, 390, 1360])
  test("Page headers at " + width, async (t) => {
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
    const errors = [];
    page.on("pageerror", (err) => errors.push(err.message));
    await page.route("**/*", (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname.startsWith("/api/"))
        return route.fulfill({
          json: data[url.pathname] ?? (url.pathname.startsWith("/api/docs/") ? data["/api/docs/welcome"] : []),
        });
      const asset = url.pathname.startsWith("/assets/") || url.pathname === "/icon.svg" ? url.pathname : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });

    Object.assign(data, {
      "/api/inbox": [],
      "/api/notifications": { notifications: [], unread: 0 },
      "/api/projects": [
        { slug: "manual", name: "Team manual", summary: "Check the release notes", counts: { suggested: 1, doing: 2 } },
      ],
      "/api/proposals": [],
      "/api/graph": { nodes: [], links: [], edges: [] },
      "/api/settings": { hooks: [], rules: [], status: [], approvals: [], events: [] },
      "/api/settings/preferences": { keep: 0, awake: { minutes: 240, charging: true } },
      "/api/alerts": { settings: { disk_percent: 10, enabled: {} }, active: [] },
      "/api/activity/facets": { kinds: [], agents: [], sources: [], errors: 0 },
      "/api/system": {
        at: now,
        mac: { model: "Mac" },
        vpn: { up: true },
        battery: { percent: 80 },
        cpu: { percent: 24 },
        memory: { total: 16000000000, used: 8000000000 },
        storage: { total: 512000000000, free: 112000000000 },
        idle: { seconds: 60 },
        tailscale: { up: false },
        hub: { version: "test", uptime: 600 },
      },
      "/api/docs/welcome": {
        slug: "welcome",
        title: "Welcome",
        body: "## Getting started\n\nLearn about rooms, agents, and shared knowledge.",
      },
      "/api/docs": [
        {
          order: 1,
          summary: "Learn about rooms, agents, and shared knowledge.",
          slug: "welcome",
          title: "Welcome",
          body: "Getting started",
        },
      ],
    });

    const pages =
      "digest rooms agents schedules projects notes memory skills graph subagents suggestions servers hooks vault settings system docs activity".split(
        " ",
      );
    for (const p of pages) {
      await page.goto(origin + "/" + p);
      const heading = page.locator("h1:visible").first();
      await heading.waitFor();
      await page.evaluate(() => document.fonts.ready);

      const stats = await heading.evaluate((h) => {
        const { x, y, width } = h.getBoundingClientRect();
        const header = h.parentElement;
        const overflow = [...header.querySelectorAll("button, a")].some(
          (el) => el.getBoundingClientRect().right > innerWidth + 1,
        );
        return { x, y, width, overflow, font: getComputedStyle(h).fontSize, clip: h.scrollWidth - h.clientWidth };
      });
      const pane = ["rooms", "notes", "skills", "subagents", "docs"].includes(p);
      assert.equal(stats.font, phone ? "22px" : pane ? "18px" : "24px", p);
      assert.ok(!stats.overflow && stats.clip <= 1 && stats.width > 0, p + " " + JSON.stringify(stats));
      if (phone) {
        assert.equal(stats.x, 16, p);
        assert.ok(stats.y >= 55 && stats.y <= 65, p + " " + JSON.stringify(stats));
      }
      assert.deepEqual(errors, [], p);
      if (process.env.LAYOUT_SCREENSHOTS)
        await page.screenshot({
          path: process.env.LAYOUT_SCREENSHOTS + "/" + width + "-" + p + ".png",
          animations: "disabled",
        });
    }
  });

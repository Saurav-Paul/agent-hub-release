// Run after npm run build with Chrome and playwright-core on NODE_PATH.
// Every request, including the key exchange and backup cleanup, is synthetic.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
import qrcode from "qrcode-generator";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const key = "ah1_synthetic-test-key";
const origin = "http://fixture.invalid";
const phoneURL = "http://100.77.88.99:7788/";
const secureURL = "https://machine.example.ts.net/";
for (const local of [true, false])
  test(local ? "Settings on Mac" : "Settings on phone", async (t) => {
    const browser = await chromium.launch({ channel: "chrome" });
    t.after(() => browser.close());
    const page = await browser.newPage({
      viewport: { width: local ? 1360 : 390, height: 844 },
      serviceWorkers: "block",
      hasTouch: !local,
    });
    page.setDefaultTimeout(5000);
    const errors = [],
      secrets = [],
      calls = [];
    page.on("pageerror", (err) => errors.push(err.message));
    const data = {
      "/api/version": { api: 1, version: "test" },
      "/api/access": { local, remote: true, addr: "127.0.0.1:7788" },
      "/api/awake": { supported: true },
      "/api/assistant/defaults": {
        kind: "claude",
        model: "sonnet",
        models: { claude: ["sonnet"], codex: ["example"] },
      },
      "/api/settings/preferences": { keep: 0, awake: { minutes: 240, charging: true } },
      "/api/settings/paths": { database: "/data/hub.db", backups: "/data/backups", log: "/test/service.log" },
      "/api/settings": { hooks: [], rules: [], status: [], approvals: [], events: [] },
      "/api/access/devices": {
        devices: [{ id: 1, label: "Safari on iOS", ip: "100.77.88.77", last_seen: 1700000000 }],
      },
      "/api/settings/backups": {
        backups: ["hub-new.db", "hub-old.db"].map((name) => ({
          name,
          modified: "2026-01-02T03:04:05Z",
          size: 500,
          sidecars: [],
          identity: name,
        })),
      },
      "/api/settings/alert-delivery": { lock_screen: "all", quiet: { on: false, from: "22:00", to: "08:00" } },
      "/api/alerts": { settings: { disk_percent: 10, enabled: {} }, active: [] },
      "/api/system": { tailscale: { up: true, ip: "100.77.88.99" }, hub: { version: "fixture123", uptime: 600 } },
      "/api/database": { total: 5000, activity: 1000, rooms: 2000, notes: 1000, other: 1000 },
    };
    let authorized = false;
    await page.route("**/*", (route) => {
      const req = route.request(),
        url = new URL(req.url()),
        p = url.pathname;
      if (url.origin !== origin) return route.abort();
      if (req.url().includes(key)) secrets.push(p);
      if (p.startsWith("/api/")) {
        calls.push(p);
        if (p === "/api/version") authorized = req.headers().authorization === "Bearer " + key;
        if (p === "/api/settings/connect/claude-desktop") {
          assert.deepEqual(req.postDataJSON(), { confirm: true });
          return route.fulfill({
            json: {
              agent: "claude-desktop",
              result: "added",
              detail: "Configured. Quit and restart Claude Desktop to load agent-hub.",
            },
          });
        }
        if (p === "/api/access/reveal") return route.fulfill({ json: { key } });
        if (p === "/api/settings/preferences" && req.method() === "PUT") Object.assign(data[p], req.postDataJSON());
        if (p === "/api/settings/alert-delivery" && req.method() === "PUT") data[p] = req.postDataJSON();
        if (p === "/api/settings/test-notification") return route.fulfill({ status: 204 });
        if (p === "/api/settings/backups/prune") {
          const b = data["/api/settings/backups"].backups;
          assert.deepEqual(req.postDataJSON(), { keep: 1, confirm: true, files: b.slice(1) });
          b.pop();
          return route.fulfill({ status: 204 });
        }
        if (p === "/api/access/devices/1") {
          data["/api/access/devices"].devices = [];
          return route.fulfill({ status: 204 });
        }
        return route.fulfill({ json: data[p] ?? [] });
      }
      const asset = p.startsWith("/assets/") ? p : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });
    const button = (name) => page.getByRole("button", { name, exact: true });
    const tab = async (id, name) => {
      if (local) await page.getByRole("link", { name, exact: true }).click();
      else await page.getByLabel("Settings section", { exact: true }).selectOption(id);
      await page.waitForURL(origin + "/settings/" + id);
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
    };
    const fits = async () =>
      assert.equal(
        await page
          .locator("main")
          .last()
          .evaluate((el) => el.scrollWidth - el.clientWidth),
        0,
      );
    await page.goto(origin + "/settings/access" + (local ? "" : "#key=" + key));
    await page.getByText("Safari on iOS").waitFor();
    assert.equal(page.url(), origin + "/settings/access");
    assert.equal(authorized, !local);
    assert.equal(await page.evaluate(() => localStorage.getItem("agent-hub.key")), local ? null : key);
    assert.equal(calls.includes("/api/access/reveal"), false);
    if (local) {
      await button("Connect Claude Desktop").click();
      assert.equal(calls.includes("/api/settings/connect/claude-desktop"), false);
      await button("Confirm: Connect Claude Desktop").click();
      await page.getByText("Configured. Quit and restart Claude Desktop to load agent-hub.").waitFor();
      await button("Reveal").click();
      await page.getByText(key, { exact: true }).waitFor();
      await button("Hide key").click();
      await button("Show QR code").click();
      const code = qrcode(0, "M");
      code.addData(phoneURL + "#key=" + key);
      code.make();
      const qr = page.getByRole("img", { name: "Scan to connect to agent-hub" });
      await qr.waitFor();
      assert.ok((await qr.getAttribute("src")) === code.createDataURL(6));
      await button("Hide QR code").click();
      data["/api/system"].tailscale.https = secureURL;
      await page.reload();
      await page.getByText(secureURL, { exact: true }).waitFor();
      await button("Show QR code").click();
      const secureCode = qrcode(0, "M");
      secureCode.addData(secureURL + "#key=" + key);
      secureCode.make();
      await qr.waitFor();
      assert.ok((await qr.getAttribute("src")) === secureCode.createDataURL(6));
      await button("Hide QR code").click();
    } else {
      assert.equal(await button("Set up this phone").count(), 0);
      // HTTP has no Clipboard API. Capture the selected text without touching the actual clipboard.
      await page.evaluate(() => {
        Object.defineProperty(navigator, "clipboard", { value: undefined });
        document.execCommand = (command) => {
          if (command !== "copy") return false;
          const field = document.activeElement;
          window.copied = field.value.slice(field.selectionStart, field.selectionEnd);
          return true;
        };
      });
      await button("Copy key").click();
      await page.getByText("Access key copied").waitFor();
      assert.equal(await page.evaluate(() => window.copied), key);
      assert.equal(calls.includes("/api/access/reveal"), false);
      assert.equal(await page.getByText(key, { exact: true }).count(), 0);
      for (const name of ["Reveal", "Show QR code", "Rotate access key", "Connect Claude Desktop"])
        assert.equal(await button(name).count(), 0);
    }
    await fits();
    await button("Forget").click();
    await page.getByText("No remote devices seen yet.").waitFor();
    await tab("storage", "Data & storage");
    await page.getByText("Rooms & messages").waitFor();
    await page.getByLabel("Keep newest").fill("1");
    await button("Save").click();
    await page.getByText("Files to remove").waitFor();
    assert.equal(await page.getByText("hub-old.db", { exact: true }).count(), 2);
    assert.equal(await page.getByText("hub-new.db", { exact: true }).count(), 1);
    await fits();
    await button("Remove 1 old backup").click();
    assert.equal(calls.includes("/api/settings/backups/prune"), false);
    await button("Confirm: Remove 1 old backup").click();
    await page.getByText("Files to remove").waitFor({ state: "hidden" });
    await tab("alerts", "Alerts");
    const levels = page.getByRole("region", { name: "Alert levels" });
    await levels.getByLabel("On the lock screen").selectOption("urgent");
    await levels.getByRole("switch", { name: "Quiet hours" }).click();
    const end = levels.getByLabel("Quiet hours end");
    await end.fill("22:00");
    await levels.getByText("Choose two different times.").waitFor();
    assert.equal(await button("Save alert levels").isDisabled(), true);
    await end.fill("07:30");
    await button("Save alert levels").click();
    await page.getByText("Alert levels saved").waitFor();
    assert.deepEqual(data["/api/settings/alert-delivery"], {
      lock_screen: "urgent",
      quiet: { on: true, from: "22:00", to: "07:30" },
    });
    await button("Send test notification").click();
    await page.getByText("Test notification sent").waitFor();
    await fits();
    await tab("mac", "Mac");
    await button("1 h").click();
    await page.getByRole("switch", { name: "Only while charging" }).click();
    await button("Save defaults").click();
    await page.waitForFunction(() => document.querySelector("[aria-pressed=true]") !== null);
    if (local) {
      await page.getByRole("button", { name: "Keep running", exact: true }).click();
      const dialog = page.getByRole("dialog");
      assert.equal(await dialog.getByRole("button", { name: "1 h", exact: true }).getAttribute("aria-pressed"), "true");
      assert.equal(await dialog.getByRole("switch").getAttribute("aria-checked"), "false");
      await page.keyboard.press("Escape");
    }
    await tab("about", "About");
    await page.getByText("/test/service.log").waitFor();
    await fits();
    await tab("general", "General");
    await page.getByLabel("Start page", { exact: true }).selectOption("/rooms");
    assert.equal(await page.evaluate(() => localStorage.getItem("agent-hub.start")), "/rooms");
    await page.getByRole("combobox", { name: "Model", exact: true }).waitFor();
    assert.equal(calls.includes("/api/assistant"), false);
    await fits();
    for (const target of ["/settings#hooks", "/settings?tab=permissions", "/settings/hooks"]) {
      await page.goto(origin + target);
      await page.waitForURL(origin + "/hooks");
      await page.getByRole("heading", { name: "Command permissions" }).waitFor();
    }
    assert.deepEqual(errors, []);
    assert.deepEqual(secrets, []);
  });

test("Safari handoff and installed app with or without a migrated cookie", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  let issued = 0,
    redemptions = 0;
  for (const mode of ["safari", "installed", "missing"]) {
    const page = await browser.newPage({ viewport: { width: 390, height: 844 }, serviceWorkers: "block" });
    page.setDefaultTimeout(5000);
    if (mode !== "safari")
      await page.addInitScript(() => Object.defineProperty(navigator, "standalone", { value: true }));
    await page.route("**/*", (route) => {
      const req = route.request(),
        url = new URL(req.url()),
        p = url.pathname;
      if (url.origin !== new URL(secureURL).origin) return route.abort();
      assert.ok(!req.url().includes(key));
      if (!p.startsWith("/api/"))
        return route.fulfill({
          path: fileURLToPath(new URL("../dist" + (p.startsWith("/assets/") ? p : "/index.html"), import.meta.url)),
        });
      if (p === "/api/pair/redeem") {
        assert.equal(req.method(), "POST");
        assert.equal(req.headers().authorization, undefined);
        redemptions++;
        return mode === "installed" ? route.fulfill({ json: { key } }) : route.fulfill({ status: 401 });
      }
      if (req.headers().authorization !== "Bearer " + key) return route.fulfill({ status: 401 });
      if (p === "/api/pair") {
        assert.equal(req.method(), "POST");
        issued++;
        return route.fulfill({ status: 204 });
      }
      const data = {
        "/api/version": { api: 1, version: "test" },
        "/api/access": { remote: true, local: false, addr: "127.0.0.1:7788" },
        "/api/access/devices": { devices: [] },
      };
      return route.fulfill({ json: data[p] ?? [] });
    });
    await page.goto(secureURL + (mode === "safari" ? "#key=" + key : "settings/access"));
    if (mode === "missing") {
      await page.getByLabel("Access key", { exact: true }).waitFor();
      assert.equal(await page.evaluate(() => localStorage.getItem("agent-hub.key")), null);
    } else {
      await page.getByRole("button", { name: "Copy key", exact: true }).waitFor();
      assert.equal(page.url(), secureURL + "settings/access");
      assert.equal(await page.evaluate(() => localStorage.getItem("agent-hub.key")), key);
      const setup = page.getByRole("button", { name: "Set up this phone" });
      if (mode === "safari") {
        assert.equal(redemptions, 0);
        await setup.click();
        await page.getByText(/Within 10 minutes/).waitFor();
      } else {
        assert.equal(await setup.count(), 0);
        await page.reload();
        await page.getByRole("button", { name: "Copy key", exact: true }).waitFor();
        assert.equal(redemptions, 1);
      }
    }
    await page.close();
  }
  assert.equal(issued, 1);
  assert.equal(redemptions, 2);
});

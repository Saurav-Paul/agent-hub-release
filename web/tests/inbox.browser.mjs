// Run against ../dist. The core is a local fixture.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import test from "node:test";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const ago = (mins) => new Date(Date.now() - mins * 60000).toISOString();

test("Needs you answers questions and approvals in place, and the bell leads there", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const inbox = [
    {
      room: "room-a",
      room_title: "Billing fix",
      message: 12,
      author: "Lark",
      kind: "question",
      body: "Keep the **old** API?",
      created_at: ago(30),
    },
    {
      room: "room-a",
      room_title: "Billing fix",
      message: 15,
      author: "Heron",
      kind: "approval",
      asks: "plan",
      body: "Plan:\n" + "- step\n".repeat(12),
      thread: 9,
      created_at: ago(5),
    },
  ];
  const writes = [];
  const errors = [];
  const digest = {
    since: ago(600),
    rooms: [
      {
        id: "room-b",
        title: "Nightly checks",
        status: "open",
        updated_at: ago(2),
        new: false,
        scheduled: false,
        messages: 1,
        tasks_done: [],
        tasks_open: 0,
        changes: { files: 0, add: 0, del: 0 },
        tokens: 0,
        cost: 0,
        errors: ["Finch"],
        waiting: 0,
        reviews: [],
      },
    ],
    failed: [],
    waiting: 1,
    reviews: 0,
    totals: { rooms: 1, messages: 1, tasks_done: 0, files: 0, add: 0, del: 0, tokens: 0, cost: 0 },
    drafts: [],
    drafts_open: 0,
    memory_check: 0,
  };
  const page = await browser.newPage({
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
    serviceWorkers: "block",
  });
  page.setDefaultTimeout(6000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.addInitScript(() => {
    window.EventSource = class {
      close() {}
    };
  });
  await page.route("**/*", (route) => {
    const req = route.request(),
      url = new URL(req.url()),
      p = url.pathname;
    if (url.origin !== origin) return route.abort();
    if (p === "/api/inbox") return route.fulfill({ json: inbox });
    if (p === "/api/digest") return route.fulfill({ json: digest });
    if (p === "/api/notifications")
      return route.fulfill({
        json: {
          notifications: [
            {
              id: 4,
              message: 18,
              title: "Report ready",
              body: "All passed",
              room: "room-b",
              created_at: ago(1),
              level: "info",
            },
          ],
          unread: 1,
        },
      });
    if (req.method() === "POST" && p.startsWith("/api/rooms/")) {
      writes.push([p, req.postDataJSON()]);
      inbox.splice(
        inbox.findIndex(
          (i) => p.includes(`/messages/${i.message}`) || (p.endsWith("/messages") && i.kind === "question"),
        ),
        1,
      );
      return route.fulfill({ json: { id: 99 } });
    }
    if (p.startsWith("/api/"))
      return route.fulfill({
        json: { "/api/access": { remote: false }, "/api/version": { api: 1, version: "test" } }[p] ?? [],
      });
    const asset = p.startsWith("/assets/") || p === "/icon.svg" ? p : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  await page.goto(origin + "/digest");
  const box = page.getByRole("region", { name: "Needs you" });
  await box.getByText("Needs you · 3").waitFor();
  await box.getByText("Finch: last turn failed").waitFor();
  assert.equal(await box.locator("strong", { hasText: "old" }).count(), 1, "the question renders as Markdown");
  await page.getByText("New results").waitFor();
  await page.locator('a[href="/rooms/room-b#m-18"]').waitFor();
  if (process.env.INBOX_SCREENSHOTS)
    await page.screenshot({ path: process.env.INBOX_SCREENSHOTS + "/inbox-390.png", fullPage: true });

  // A long plan folds; the reply goes to the asker in the question's thread.
  await box.getByRole("button", { name: "Show more" }).click();
  await box.getByRole("button", { name: "Show less" }).waitFor();
  await box.getByLabel("Reply to Lark").fill("Yes, keep it.");
  await box.getByRole("button", { name: "Send" }).click();
  await box.getByText("Needs you · 2").waitFor();
  assert.deepEqual(writes[0], ["/api/rooms/room-a/messages", { body: "Yes, keep it.", to: ["Lark"], reply_to: 12 }]);
  await box.getByRole("button", { name: "Approve" }).click();
  await box.getByText("Needs you · 1").waitFor();
  assert.deepEqual(writes[1], ["/api/rooms/room-a/messages/15/marks", { mark: "approve" }]);

  // The bell's first row opens the list.
  await page.goto(origin + "/schedules");
  await page.getByRole("button", { name: /^Notifications/ }).click();
  await page.getByRole("button", { name: /Needs you|waiting for you/ }).click();
  await page.waitForURL(/\/digest#needs-you$/);
  await box.waitFor();
  assert.deepEqual(errors, []);
});

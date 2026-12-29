// After npm run build, run node --test tests/phone.browser.mjs with Chrome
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
  title: "Review a long release summary on a very narrow display",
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
Object.assign(messages[19], {
  author: "Jay",
  to: "Lark,Another very long recipient name,Heron",
  kind: "review",
  created_at: new Date(Date.now() - 31 * 60000).toISOString(),
});
const data = {
  "/api/awake": { supported: true },
  "/api/notes/test": {
    slug: "test",
    title: "Sample note",
    area: "",
    tags: [],
    body: "Hello",
    version: 1,
    updated_at: now,
    updated_by: "web",
  },
  "/api/notes/test/links": { outgoing: [], backlinks: [], related: [] },
  "/api/access": { remote: false },
  "/api/rooms": [room],
  "/api/rooms/room-test/messages": messages,
  "/api/version": { api: 1, version: "test" },
};

async function roomPage(t, phone = true) {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: phone ? 390 : 1360, height: 844 },
    hasTouch: phone,
    isMobile: phone,
    serviceWorkers: "block",
  });
  page.setDefaultTimeout(5000);
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname === "/api/rooms/room-test") return route.fulfill({ json: { room, tasks: [] } });
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
    const asset = url.pathname.startsWith("/assets/") ? url.pathname : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });

  return page;
}

test("desktop paste holds Enter until the uploaded image is in the message", async (t) => {
  const page = await roomPage(t, false);
  const sent = [];
  let release;
  const hold = new Promise((r) => (release = r));
  await page.route("**/api/images", async (r) => {
    await hold;
    return r.fulfill({ json: { url: "/api/images/check.png" } });
  });
  await page.route("**/api/rooms/room-test/messages", (r) => {
    if (r.request().method() === "GET") return r.fallback();
    sent.push(r.request().postDataJSON());
    return r.fulfill({ json: messages[0] });
  });
  await page.goto(origin + "/rooms/room-test");
  const box = page.getByPlaceholder("Write to the room…");
  await box.fill("Please review");
  const uploading = page.waitForRequest("**/api/images");
  await box.evaluate(async (el) => {
    const dt = new DataTransfer();
    const png = await new Promise((r) => document.createElement("canvas").toBlob(r));
    dt.items.add(new File([png], "check.png", { type: png.type }));
    el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  });
  await uploading;
  const button = page.getByRole("button", { name: "Send", exact: true });
  const enabled = await button.isEnabled();
  await box.press("Enter");
  await page.waitForTimeout(100);
  release();
  assert.equal(sent.length, 0, "text was sent before the upload finished");
  assert.equal(enabled, false);
  await page.waitForFunction(() =>
    document.querySelector("textarea[placeholder^='Write to']")?.value.includes("/api/images/check.png"),
  );
  const posted = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/messages"));
  await button.click();
  await posted;
  assert.match(sent[0].body, /Please review\s+!\[check\]\(\/api\/images\/check.png\)/);
});
test("on a phone the return key makes a new line and only Send sends", async (t) => {
  const page = await roomPage(t);
  const sent = [];
  await page.route("**/api/rooms/room-test/messages", (r) => {
    if (r.request().method() === "GET") return r.fallback();
    sent.push(r.request().postDataJSON());
    return r.fulfill({ json: messages[0] });
  });
  await page.goto(origin + "/rooms/room-test");
  const box = page.getByPlaceholder("Write to the room…");
  await box.fill("First line");
  await box.press("Enter");
  await box.pressSequentially("second line");
  await page.waitForTimeout(100);
  assert.equal(sent.length, 0, "the return key sent the message");
  assert.equal(await box.inputValue(), "First line\nsecond line");
  const posted = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/messages"));
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await posted;
  assert.equal(sent[0].body, "First line\nsecond line");
});

test("fast typing around Return preserves both lines in a phone thread reply", async (t) => {
  const page = await roomPage(t);
  const sent = [];
  await page.route("**/api/rooms/room-test/messages", (r) => {
    if (r.request().method() === "GET") return r.fallback();
    sent.push(r.request().postDataJSON());
    return r.fulfill({ json: messages[0] });
  });
  await page.goto(origin + "/rooms/room-test");
  await page.locator('#m-20 [title="Open the thread"]').click();
  const thread = page.getByRole("complementary", { name: "Thread on #20" });
  const reply = thread.getByPlaceholder("Reply in the thread…");
  await reply.click();
  // Check before the cache can notify observers on a later tick.
  const immediate = await reply.evaluate((el) => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value").set.call(el, "First");
    el.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText", data: "First" }));
    return el.value;
  });
  assert.equal(immediate, "First");
  await reply.press("Enter");
  await reply.pressSequentially("Second");
  assert.equal(await reply.inputValue(), "First\nSecond");
  assert.deepEqual(sent, []);
  const posted = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/messages"));
  await thread.getByRole("button", { name: "Reply", exact: true }).click();
  await posted;
  assert.equal(sent.length, 1);
  assert.equal(sent[0].reply_to, 20);
  assert.equal(sent[0].body, "First\nSecond");
});

test("phone picker attaches PNG and JPEG to chat, thread and note", async (t) => {
  const page = await roomPage(t);
  const sent = [],
    uploads = [];
  await page.route("**/api/images", (r) => {
    const data = Buffer.from(r.request().postDataJSON().data, "base64");
    const ext = data[0] === 137 ? "png" : data[0] === 255 ? "jpg" : "unknown";
    uploads.push(ext);
    return r.fulfill({ json: { url: "/api/images/check." + ext } });
  });
  await page.route("**/api/rooms/room-test/messages", (r) => {
    if (r.request().method() === "GET") return r.fallback();
    sent.push(r.request().postDataJSON());
    return r.fulfill({ json: messages[0] });
  });
  await page.goto(origin + "/rooms/room-test");
  const images = await page.evaluate(() =>
    ["image/png", "image/jpeg"].map((type) => document.createElement("canvas").toDataURL(type).split(",")[1]),
  );
  const files = ["png", "jpeg"].map((kind, i) => ({
    name: "photo." + kind,
    mimeType: "image/" + kind,
    buffer: Buffer.from(images[i], "base64"),
  }));
  async function attach(scope, files) {
    const picker = page.waitForEvent("filechooser");
    await scope.getByRole("button", { name: "Attach image" }).click();
    const chooser = await picker;
    assert.ok(chooser.isMultiple());
    await chooser.setFiles(files);
    await scope.getByRole("button", { name: "Attach image" }).waitFor();
  }
  const post = async (scope, label) => {
    const posted = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/messages"));
    await scope.getByRole("button", { name: label, exact: true }).click();
    await posted;
  };
  await attach(page, files);
  await post(page, "Send");
  assert.match(sent[0].body, /check\.png\)[\s\S]*check\.jpg/);
  await page.locator('#m-20 [title="Open the thread"]').click();
  const thread = page.getByRole("complementary", { name: "Thread on #20" });
  await attach(thread, [files[1]]);
  await post(thread, "Reply");
  assert.equal(sent[1].reply_to, 20);
  assert.match(sent[1].body, /check\.jpg/);
  await page.goto(origin + "/notes/test");
  await page.getByTitle("Write", { exact: true }).click();
  await page.locator(".cm-content").waitFor();
  await attach(page, [files[0]]);
  await page
    .locator(".cm-content")
    .getByText(/check\.png/)
    .first()
    .waitFor();
  await attach(page, [{ ...files[0], buffer: Buffer.alloc(10 * 1024 * 1024 + 1) }]);
  await page.getByText("Choose an image up to 10 MB.").waitFor();
  assert.deepEqual(uploads, ["png", "jpg", "jpg", "png"]);
});

test("phone navigation, room actions and long message metadata fit one line", async (t) => {
  const page = await roomPage(t);
  await page.goto(origin + "/rooms/room-test");
  const menu = page.getByRole("button", { name: "Open navigation" });
  await menu.click();
  const nav = page.getByRole("dialog", { name: "Navigation" });
  await nav.getByText("Keep running", { exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await nav.waitFor({ state: "hidden" });
  const heading = page.getByTitle(room.title, { exact: true }).locator("visible=true").first();
  await heading.waitFor();
  assert.ok(await heading.evaluate((el) => el.scrollWidth > el.clientWidth && el.clientHeight < 30));
  const actions = page.getByRole("button", { name: "Room actions" });
  await actions.click();
  await page.getByRole("button", { name: "Draft room note" }).waitFor();
  await actions.click();
  const msg = page.locator("#m-20");
  await msg.scrollIntoViewIfNeeded();
  const age = msg.locator("time");
  assert.match(await age.innerText(), /31m/);
  const center = (el) => el.evaluate((n) => n.getBoundingClientRect().top + n.getBoundingClientRect().height / 2);
  const y = await center(age);
  for (const other of [
    msg.getByRole("button", { name: "Copy message #20" }),
    msg.getByText(/Another very long/),
    msg.getByText("review", { exact: true }),
  ]) {
    assert.ok(Math.abs(y - (await center(other))) < 3);
  }
  assert.ok(await msg.evaluate((n) => n.clientWidth > 340 && n.scrollWidth <= n.clientWidth));
  await msg.getByRole("button", { name: "Actions for message #20" }).click();
  await msg.getByRole("button", { name: "Reply", exact: true }).click();
  await page.getByRole("complementary", { name: "Thread on #20" }).waitFor();
});

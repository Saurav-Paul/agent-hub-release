// After npm run build, run node --test tests/agentsList.browser.mjs with Chrome
// and playwright-core available (locally or via NODE_PATH). No live core is used.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const now = new Date().toISOString();
const room = (id, title, task, members) => ({
  id,
  title,
  folder: "/tmp",
  task,
  status: "open",
  waiting: 0,
  waiting_ids: [],
  created_at: now,
  updated_at: now,
  members: members.map((m) => ({ kind: "codex", joined_at: now, last_read: 0, ...m })),
});
const rooms = [
  room("room-a", "Billing cleanup", "Tidy the billing code", [{ name: "Jay", status: "Writing the invoice tests" }]),
  room("room-b", "Docs pass", "Rewrite the setup guide", [{ name: "Kit" }]),
];
const agents = [
  {
    agent: "claude",
    cwd: "/tmp/c",
    where: "w1",
    terminal: "t2",
    status: "blocked",
    room: { id: "room-b", title: "", member: "Ola" },
  },
  {
    agent: "codex",
    cwd: "/tmp/a",
    where: "w1",
    terminal: "t1",
    status: "idle",
    room: { id: "room-b", title: "", member: "Kit" },
  },
  {
    agent: "codex",
    cwd: "/tmp/b",
    where: "Headless",
    headless: true,
    status: "working",
    room: { id: "room-a", title: "Billing cleanup", member: "Jay" },
  },
];

test("agents list puts working agents first with their room and task", async (t) => {
  const browser = await chromium.launch({ channel: "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 }, serviceWorkers: "block" });
  page.setDefaultTimeout(5000);
  // A hosted session waiting on a prompt, with no room.
  const terminals = [
    { id: "approval", kind: "claude", state: "live", status: "blocked", cwd: "/tmp", created_at: now },
  ];
  let sessions = agents;
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    const data = {
      "/api/access": { remote: false },
      "/api/rooms": rooms,
      "/api/agents": sessions,
      "/api/terminals": terminals,
      "/api/version": { api: 1, version: "test" },
    };
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
    const asset = url.pathname.startsWith("/assets/") ? url.pathname : "/index.html";
    return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
  });
  await page.goto(origin + "/agents");
  const main = page.locator("main");
  const working = main.locator("section", { has: page.getByRole("heading", { name: "Working now" }) });
  await working.getByText("Writing the invoice tests").waitFor();
  assert.equal(await working.getByRole("link").count(), 1);
  assert.match(
    await working.getByRole("link").innerText(),
    /Jay[\s\S]*Billing cleanup[\s\S]*Writing the invoice tests/,
  );
  const others = main.locator("section", { has: page.getByRole("heading", { name: "Others" }) });
  // A pane agent with no title from the core takes the room's title, and the room's task.
  assert.match(await others.getByRole("link").innerText(), /Kit · Docs pass[\s\S]*Rewrite the setup guide/);
  // A blocked agent waits for the manager: its own section, between the two.
  const waiting = main.locator("section", { has: page.getByRole("heading", { name: "Waiting for you" }) });
  assert.match(await waiting.getByRole("link").first().innerText(), /approval[\s\S]*Hosted/);
  assert.match(await waiting.getByRole("link").last().innerText(), /Ola · Docs pass/);
  assert.deepEqual(await main.locator("section h2").allInnerTexts(), ["WORKING NOW", "WAITING FOR YOU", "OTHERS"]);
  await others.getByRole("link").click();
  await page.waitForURL(/\/agents\/t1$/);
  await page.goBack();
  await working.getByRole("link").click();
  await page.waitForURL(/\/agents\/room\/room-a\/Jay$/);

  // With nobody working there is no Working now heading.
  sessions = agents.filter((a) => a.status !== "working");
  await page.goto(origin + "/agents");
  await others.getByRole("link").waitFor();
  assert.deepEqual(await main.locator("section h2").allInnerTexts(), ["WAITING FOR YOU", "OTHERS"]);
});

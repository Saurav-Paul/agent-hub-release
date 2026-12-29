// Run after npm run build with Chrome and playwright-core on NODE_PATH.
// All API responses are synthetic. No CLI, production server or live chat.
import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";

for (const width of [1440, 390])
  test("Ask chat at " + width + "px", async (t) => {
    const browser = await chromium.launch({ channel: "chrome" });
    t.after(() => browser.close());
    const page = await browser.newPage({
      viewport: { width, height: 844 },
      serviceWorkers: "block",
      hasTouch: width === 390,
    });
    page.setDefaultTimeout(4500);
    const errors = [],
      decisions = [];
    page.on("pageerror", (err) => errors.push(err.message));
    const view = {
      kind: "claude",
      model: "sonnet",
      models: { claude: ["opus", "sonnet", "haiku"], codex: ["small-mini", "gpt-large"] },
      messages: [],
    };
    function add(kind, body, extra = {}) {
      const m = {
        id: view.messages.length + 1,
        author: "Ask",
        kind,
        body,
        created_at: new Date().toISOString(),
        ...extra,
      };
      view.messages.push(m);
      return m;
    }
    add("navigate", "/rooms/room-old", { reply_to: 100 });
    add("summary", "Keep room-abc");
    add("message", "Here is the query.\n\n```sql\nSELECT " + "column_name, ".repeat(20) + "id FROM t;\n```");
    add(
      "proposal",
      JSON.stringify({ action: "add_task", title: "Investigate", project: "example", body: "Follow up" }),
    );
    add("message", "Run the requested lookup?", { state: "needs approval" });
    await page.route("**/*", (route) => {
      const req = route.request(),
        url = new URL(req.url()),
        p = url.pathname;
      if (url.origin !== origin) return route.abort();
      if (p === "/api/assistant") return route.fulfill({ json: view });
      if (p === "/api/assistant/defaults") {
        Object.assign(view, req.postDataJSON());
        return route.fulfill({ status: 204 });
      }
      if (p.startsWith("/api/assistant/decisions/")) {
        const index = Number(p.split("/").pop()) - 1;
        decisions.push(req.postDataJSON());
        view.messages[index].state = "confirmed";
        return route.fulfill({ status: 204 });
      }
      if (p === "/api/assistant/messages") {
        const m = add("message", req.postDataJSON().body, { author: "manager" });
        add("navigate", "/notes", { reply_to: m.id });
        return route.fulfill({ json: m });
      }
      if (p === "/api/version") return route.fulfill({ json: { api: 1, version: "test" } });
      if (p === "/api/access") return route.fulfill({ json: { remote: false } });
      if (p.startsWith("/api/")) return route.fulfill({ json: [] });
      const file = p.startsWith("/assets/") ? p : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + file, import.meta.url)) });
    });
    await page.goto(origin + "/rooms");
    const open = () => page.getByRole("button", { name: "Ask", exact: true }).click();
    const panel = page.getByRole("dialog", { name: "Ask" });
    const btn = (name) => panel.getByRole("button", { name, exact: true });
    const input = panel.getByLabel("Message Ask");
    await open();
    const agent = panel.getByRole("combobox", { name: "Agent" });
    const model = panel.getByRole("combobox", { name: "Model" });
    await agent.waitFor();
    assert.doesNotMatch(await panel.innerText(), /daily cap|raise cap|today \$/i);
    assert.equal(page.url(), origin + "/rooms");
    assert.equal((await panel.boundingBox()).width, Math.min(width, 640));
    assert.equal(await panel.evaluate((el) => el.scrollWidth - el.clientWidth), 0);
    await input.fill("open notes");
    await agent.selectOption("codex");
    await panel.locator("option[value='small-mini']").waitFor({ state: "attached" });
    await model.selectOption("small-mini");
    await page.waitForFunction(() => document.querySelectorAll("[role=dialog] select")[1]?.value === "small-mini");
    await btn("Close Ask").click();
    await page.keyboard.press("Meta+j");
    await panel.waitFor();
    assert.equal(await input.inputValue(), "open notes");
    assert.equal(await agent.inputValue(), "codex");
    assert.equal(view.model, "small-mini");
    assert.deepEqual(decisions, []);
    await btn("Confirm").click();
    await btn("Confirm").waitFor({ state: "hidden" });
    await btn("Decline").click();
    await btn("Decline").waitFor({ state: "hidden" });
    assert.deepEqual(decisions, [{ decision: "confirm" }, { decision: "decline" }]);
    await btn("Send").click();
    await page.waitForURL(origin + "/notes");
    await panel.waitFor({ state: "hidden" });
    await open();
    await panel.getByText("open notes", { exact: true }).waitFor();
    assert.equal(page.url(), origin + "/notes");
    await btn("Close Ask").click();
    Object.assign(view, { kind: "", model: "", models: {}, notice: "Install Claude Code or Codex to use Ask." });
    await open();
    await panel.getByText(view.notice).waitFor();
    await input.fill("keep draft");
    assert.equal(await btn("Send").isDisabled(), true);
    assert.equal(await panel.getByRole("combobox").count(), 0);
    assert.deepEqual(errors, []);
  });

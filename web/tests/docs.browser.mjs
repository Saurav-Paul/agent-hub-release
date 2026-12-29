// After npm run build, run node --test tests/docs.browser.mjs with Chrome
// and playwright-core available. Read the actual manual without a live core.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright-core");
const origin = "http://fixture.invalid";
const dir = new URL("../../docs/", import.meta.url);
const docs = readdirSync(dir)
  .filter((file) => file.endsWith(".md"))
  .map((file) => {
    const [, front, body] = readFileSync(new URL(file, dir), "utf8").replaceAll("\r\n", "\n").split(/^---$/m);
    const fields = Object.fromEntries(
      front
        .trim()
        .split("\n")
        .map((line) => {
          const i = line.indexOf(":");
          return [line.slice(0, i), JSON.parse(line.slice(i + 1))];
        }),
    );
    return { ...fields, slug: file.slice(0, -3), body };
  })
  .sort((a, b) => a.order - b.order);
const data = {
  "/api/access": { remote: false },
  "/api/version": { api: 1, version: "test" },
};

for (const width of [390, 1360]) {
  test("Docs navigation, search and heading links at width " + width, async (t) => {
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
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.route("**/*", (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname === "/api/docs") {
        const q = url.searchParams.get("q");
        const list =
          q === "release-checklist"
            ? docs.filter((d) => d.slug === "knowledge-and-memory").map((d) => ({ ...d, heading: "write-a-note" }))
            : q
              ? []
              : docs;
        return route.fulfill({ json: list });
      }
      if (url.pathname.startsWith("/api/docs/")) {
        const doc = docs.find((d) => url.pathname === "/api/docs/" + d.slug);
        return route.fulfill(doc ? { json: doc } : { status: 404, json: { error: "no such documentation page" } });
      }
      if (url.pathname.startsWith("/api/")) return route.fulfill({ json: data[url.pathname] ?? [] });
      const asset = url.pathname.startsWith("/assets/") ? url.pathname : "/index.html";
      return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) });
    });
    await page.goto(origin + "/schedules");
    if (phone) await page.getByRole("button", { name: "Open navigation" }).click();
    await page.getByRole("link", { name: "Docs", exact: true }).click();
    const nav = page.getByRole("navigation", { name: "Docs contents" });
    await nav.locator("#doc-link-getting-started").waitFor();
    assert.equal(await nav.getByRole("link").count(), docs.length);
    const search = nav.getByRole("textbox", { name: "Search Docs" });
    await search.fill("unknown-page");
    await nav.getByText("No pages found.", { exact: false }).waitFor();
    await search.fill("release-checklist");
    await nav.locator('a[href="/docs/knowledge-and-memory#write-a-note"]').click();
    const article = page.locator("article");
    await article.locator("code").getByText("[[release-checklist]]", { exact: true }).waitFor();
    assert.equal(await article.locator('a[href^="/notes/"]').count(), 0);
    await article.getByRole("link", { name: "Session hooks" }).click();
    await page.waitForURL("**/docs/connecting-agents#session-hooks");
    await page.waitForFunction(() => {
      const top = document.getElementById("session-hooks")?.getBoundingClientRect().top;
      return top > 0 && top < innerHeight;
    });
    if (phone) await page.getByRole("main").getByRole("link", { name: "Docs", exact: true }).click();
    await nav.getByRole("button", { name: "Clear search" }).click();
    await nav.locator("#doc-link-getting-started").click();
    await article.locator("summary").click();
    await article.getByRole("link", { name: "Phone or iPad", exact: true }).click();
    await page.waitForURL("**/docs/getting-started#phone-or-ipad");
    await page.reload();
    await article.locator("#phone-or-ipad").waitFor();
    const pos = await article.locator("#phone-or-ipad").boundingBox();
    assert.ok(pos.y > 0 && pos.y < 200, "deep link position " + pos.y);
    assert.ok(await article.evaluate((el) => el.scrollWidth <= el.clientWidth));
    if (process.env.DOCS_SCREENSHOTS)
      await page.screenshot({ path: process.env.DOCS_SCREENSHOTS + "/docs-" + width + ".png" });
    await page.goto(origin + "/docs/missing");
    await page.getByRole("link", { name: "Back to Docs" }).click();
    await nav.locator("#doc-link-getting-started").waitFor();
    assert.deepEqual(errors, []);
  });
}

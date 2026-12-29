// Run with node --test tests/threadLayout.test.mjs on Node 24.
import test from "node:test";
import assert from "node:assert/strict";
import { threadLayout } from "../src/lib/threadLayout.ts";

test("the default follows the room, with a minimum and a maximum", () => {
  assert.equal(threadLayout(850, null).width, 420);
  assert.equal(threadLayout(1200, null).width, 540);
  assert.equal(threadLayout(1900, null).width, 760);
  assert.equal(threadLayout(1200, "invalid").width, 540);
});

test("saved widths are clamped for this room without losing the wider preference", () => {
  assert.equal(threadLayout(1200, "210").width, 420);
  assert.equal(threadLayout(1200, "900").width, 760);
  const saved = "688";
  const narrow = threadLayout(610, saved);
  assert.ok(narrow.width < 610);
  assert.equal(narrow.width, narrow.max);
  assert.equal(threadLayout(1200, saved).width, 688);
});

test("phone threads always use the available width", () => {
  for (const saved of [null, "540", "760"]) {
    assert.equal(threadLayout(390, saved).width, 390);
    assert.equal(threadLayout(390, saved).full, true);
    assert.equal(threadLayout(1200, saved).full, false);
  }
});

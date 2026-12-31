import test from "node:test";
import assert from "node:assert/strict";
import { roomCodeLinks } from "../src/lib/roomCodeLinks.ts";

const text = (value) => ({ type: "text", value });
const el = (tagName, ...children) => ({ type: "element", tagName, properties: {}, children });
const render = (...children) => {
  const tree = { type: "root", children: [el("p", ...children)] };
  roomCodeLinks()(tree);
  return tree.children[0].children;
};
const button = (label, path, line) => ({
  ...el("button", text(label)),
  properties: { dataPath: path, dataLine: line },
});

test("links relative and absolute paths and preserves punctuation and range labels", () => {
  assert.deepEqual(render(text("See (api/foo.py:42), /work/a-b/x.go:10-20 and ./README.md:1.")), [
    text("See ("),
    button("api/foo.py:42", "api/foo.py", 42),
    text("), "),
    button("/work/a-b/x.go:10-20", "/work/a-b/x.go", 10),
    text(" and "),
    button("./README.md:1", "README.md", 1),
    text("."),
  ]);
});

test("works inside emphasis and inline code, leaving links and preformatted blocks alone", () => {
  const label = "src/käyttö.tsx:9";
  const anchor = el("a", el("code", text(label)));
  const block = el("pre", el("code", text(label)));
  const input = [anchor, block];
  const before = structuredClone(input);
  assert.deepEqual(render(el("strong", el("code", text(label))), ...input), [
    el("strong", el("code", button(label, "src/käyttö.tsx", 9))),
    ...before,
  ]);
});

test("a backtick-quoted worktree path may contain spaces", () => {
  const file = "/Projects/feature tree/src/my file.ts";
  const label = file + ":11";
  assert.deepEqual(render(el("code", text(label))), [el("code", button(label, file, 11))]);
});

test("a reference can introduce a review comment", () => {
  assert.deepEqual(render(text("main.go:15: check here")), [button("main.go:15", "main.go", 15), text(": check here")]);
});

test("ignores URLs, numbers, ambiguous paths, and invalid lines", () => {
  for (const value of [
    "https://example.com:8443/path/foo.ts:9",
    "www.example.org:443",
    "example.com:443",
    "developer@example.net:99",
    "127.0.0.1:8080",
    "v1.2:3",
    "12:45",
    "../main.go:3",
    "a/../main.go:3",
    "file.ts:0",
    "file.ts:9-4",
    "file.ts:34abc",
    "file.ts:9999999999999999999",
  ])
    assert.deepEqual(render(text(value)), [text(value)], value);
});

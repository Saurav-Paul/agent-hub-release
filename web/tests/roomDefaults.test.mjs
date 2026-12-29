// Run with node --test tests/roomDefaults.test.mjs on Node 24.
import test from "node:test";
import assert from "node:assert/strict";
import { draftAgent, draftFolder, draftSchedule, draftTeam, freeName } from "../src/lib/roomDefaults.ts";

const view = {
  defaults: {
    team: "build-pair",
    kind: "claude",
    role: "reviewer",
    access: "read",
    claude_model: "sonnet",
    codex_model: "",
    cost_cap: 5,
    token_cap: 100000,
    folder: "",
    purpose: "Agree on scope first.",
    once: { kind: "claude", access: "read", cost_cap: 1, role: "" },
    once_task: "Review recent changes.",
    recurring: "",
  },
  developments: "/home/user/Developments",
};
const pair = {
  id: "build-pair",
  title: "Builder and reviewer",
  agents: [
    { kind: "claude", role: "builder", access: "write" },
    { kind: "codex", role: "reviewer", access: "read" },
  ],
};

test("a fresh team has a title, purpose, models and operator-specific caps", () => {
  const draft = draftTeam(view.defaults, pair);
  assert.equal(draft.title, pair.title);
  assert.equal(draft.purpose, view.defaults.purpose);
  assert.equal(draft.agents[0].access, "write");
  assert.equal(draft.agents[0].model, "sonnet");
  assert.equal(draft.agents[0].cost_cap, 5);
  assert.equal(draft.agents[1].token_cap, 100000);
  assert.equal(draft.agents[1].cost_cap, undefined);
  draft.agents[0].cost_cap = 99;
  assert.equal(pair.agents[0].cost_cap, undefined);
  assert.deepEqual(draftTeam(view.defaults).agents, []);
});

test("changes apply only to the next draft and caps can be cleared", () => {
  const roles = ["builder", "reviewer"];
  const first = draftAgent(view.defaults, roles);
  const updated = {
    ...view.defaults,
    kind: "codex",
    role: "builder",
    token_cap: 0,
    codex_model: "example",
    cost_cap: 3,
  };
  const next = draftAgent(updated, roles);
  assert.equal(first.model, "sonnet");
  assert.equal(first.cost_cap, 5);
  assert.equal(first.role, "reviewer");
  assert.equal(next.model, "example");
  assert.equal(next.role, "builder");
  assert.equal(next.token_cap, undefined);
  assert.equal(next.cost_cap, undefined);
  assert.equal(draftTeam(updated, pair).agents[0].cost_cap, 3);
  assert.equal(draftAgent(updated, []).role, "");
});

test("names skip current and former members regardless of case", () => {
  const members = [{ name: "tOTORO" }, { name: "Ponyo", left_at: "yesterday" }];
  assert.equal(freeName(members), "Kiki");
  for (let n = 0; n < 25; n++) members.push({ name: freeName(members) });
  assert.equal(new Set(members.map((m) => m.name.toLowerCase())).size, members.length);
  assert.ok(members.some((m) => m.name === "Totoro2"));
});

test("rooms and one-offs use an explicit folder, most recent room or host fallback", () => {
  const rooms = [
    { folder: "/a", created_at: "2026-01-01" },
    { folder: "/b", created_at: "2026-01-03" },
    { folder: "", created_at: "2026-02-01" },
  ];
  assert.equal(draftFolder(view, []), view.developments);
  assert.equal(draftFolder(view, rooms), "/b");
  assert.equal(draftFolder({ ...view, defaults: { ...view.defaults, folder: "/override" } }, rooms), "/override");
  const now = new Date(2026, 1, 1, 12);
  const run = draftSchedule(view, rooms, now);
  assert.equal(run.folder, "/b");
  assert.equal(run.agent.access, "read");
  assert.equal(run.agent.cost_cap, 1);
  assert.equal(run.task, view.defaults.once_task);
  assert.ok(new Date(run.at) > now);
  run.agent.role = "other";
  assert.equal(view.defaults.once.role, "");
});

test("A one-line brief picks its folder and name", async () => {
  const { briefFolder, briefTitle } = await import("../src/lib/roomDefaults.ts");
  const projects = [
    { name: "agent-hub", folders: ["/u/dev/agent-hub"] },
    { name: "Studio", folders: ["/u/dev/Studio/studio", "/u/dev/Studio/studio/ai-ops"] },
    { name: "Mail", folders: ["/u/dev/Studio/studio"] },
  ];
  const rooms = [{ folder: "/u/dev/notes-site" }, { folder: "" }];
  assert.equal(briefFolder("Fix the agent-hub inbox", "/u/dev", projects, rooms), "/u/dev/agent-hub");
  assert.equal(briefFolder("mail: welcome emails", "/u/dev", projects, rooms), "/u/dev/Studio/studio");
  assert.equal(briefFolder("tidy notes-site css", "/u/dev", projects, rooms), "/u/dev/notes-site");
  assert.equal(briefFolder("look at ai-ops scripts", "/u/dev", projects, rooms), "/u/dev/Studio/studio/ai-ops");
  // Parts of words and unknown names keep the default.
  assert.equal(briefFolder("hubris and proper names", "/u/dev", projects, rooms), "/u/dev");
  assert.equal(briefTitle("  Fix the back button.\nMore detail"), "Fix the back button");
  assert.equal(briefTitle("## Plan: x"), "Plan: x");
  const long = briefTitle("Make the room list load faster on the phone when there are many rooms and threads open");
  assert.ok(long.length <= 61 && long.endsWith("…") && !long.includes("  "), long);
});

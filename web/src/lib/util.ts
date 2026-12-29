import { clsx, type ClassValue } from "clsx";

export const cn = (...v: ClassValue[]) => clsx(v);

export function slugify(title: string): string {
  return (
    title
      .normalize("NFKD")
      .replace(/[̀-ͯ]/g, "")
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 80) || "note"
  );
}

const rtf = new Intl.RelativeTimeFormat("en", { numeric: "auto" });

export function relTime(iso: string, now = Date.now()): string {
  const diff = (new Date(iso).getTime() - now) / 1000;
  const abs = Math.abs(diff);
  if (abs < 45) return "just now";
  if (abs < 3600) return rtf.format(Math.round(diff / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(diff / 3600), "hour");
  if (abs < 86400 * 7) return rtf.format(Math.round(diff / 86400), "day");
  return new Date(iso).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });
}

export type SourceInfo = { label: string; color: string };

/** Who changed something, from the MCP client name or "web". */
export function sourceInfo(source: string | undefined): SourceInfo {
  const s = (source ?? "").toLowerCase();
  if (s === "web") return { label: "You", color: "var(--accent)" };
  if (s.includes("claude")) return { label: "Claude", color: "var(--claude)" };
  if (s.includes("codex")) return { label: "Codex", color: "var(--codex)" };
  if (s === "disk") return { label: "Edited on disk", color: "var(--warn)" };
  if (!s || s === "imported") return { label: "Imported", color: "var(--ink-3)" };
  return { label: source!, color: "var(--ink-3)" };
}

/** Splits a command line into words, honouring single and double quotes. */
export function parseCommand(line: string): string[] {
  const out: string[] = [];
  let cur = "";
  let quote: string | null = null;
  let has = false;
  let escaped = false;
  for (const ch of line) {
    // A backslash keeps the next character as it is, as a shell does, except
    // inside single quotes. joinCommand writes \" inside double quotes.
    if (escaped) {
      cur += ch;
      escaped = false;
    } else if (ch === "\\" && quote !== "'") {
      escaped = true;
      has = true;
    } else if (quote) {
      if (ch === quote) quote = null;
      else cur += ch;
    } else if (ch === '"' || ch === "'") {
      quote = ch;
      has = true;
    } else if (/\s/.test(ch)) {
      if (has || cur) out.push(cur);
      cur = "";
      has = false;
    } else {
      cur += ch;
    }
  }
  if (has || cur) out.push(cur);
  return out;
}

export function joinCommand(words: string[]): string {
  return words.map((w) => (w === "" || /[\s"'\\]/.test(w) ? `"${w.replace(/["\\]/g, "\\$&")}"` : w)).join(" ");
}

export const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);
export const modKey = isMac ? "⌘" : "Ctrl";

/** True while the user is typing in a field, so single-key shortcuts stay out of the way. */
export function isTyping(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null;
  return !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || !!t.closest(".cm-editor"));
}

/** Shortens a path in the user's home to ~. */
export const tilde = (p: string) => p.replace(/^\/(Users|home)\/[^/]+/, "~");

// Herdr terminal addresses on this Mac. Remote panes have a host prefix.
export const isLocalPane = (terminal: string) => /^t[0-9a-z]+$/.test(terminal);

/** Where a session page's back arrow returns to, when a room opened it. */
export type SessionBack = { to: string; label: string };

export const headlessSessionPath = (roomId: string, member: string) =>
  `/agents/room/${encodeURIComponent(roomId)}/${encodeURIComponent(member)}`;

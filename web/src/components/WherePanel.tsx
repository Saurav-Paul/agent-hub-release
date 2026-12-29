import { useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { Folder, FolderPlus, Globe, Loader2, X } from "lucide-react";
import { api, type ScopeKind } from "../lib/api";
import { useScopes } from "../lib/queries";
import { cn, tilde } from "../lib/util";
import { Button, Segmented } from "./ui";

const help: Record<ScopeKind, string> = {
  skill:
    "Copies go into each folder’s .claude and .agents folders, kept out of git. Agents working anywhere else don’t see it.",
  agent:
    "Copies go into each folder’s .claude and .codex folders, kept out of git. Agents working anywhere else don’t see it.",
  server: "Agents working anywhere else don’t see it, and agent-hub refuses their calls to it.",
  memory:
    "Sessions there, and in worktrees of those repositories, start knowing it. Agents working anywhere else aren’t told.",
};

/** Where an item may be used: everywhere, or only in some folders and below. */
export function WherePanel({ kind, name, folders }: { kind: ScopeKind; name: string; folders: string[] }) {
  const qc = useQueryClient();
  const scopes = useScopes();
  const [mode, setMode] = useState<"all" | "folders">(folders.length ? "folders" : "all");
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [focused, setFocused] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const [last, setLast] = useState(folders.join("\n"));
  if (folders.join("\n") !== last) {
    setLast(folders.join("\n"));
    if (folders.length) setMode("folders");
  }

  const save = async (next: string[], what: string) => {
    setBusy(true);
    try {
      await api.setScope(kind, name, next);
      qc.invalidateQueries({ queryKey: ["scopes"] });
      qc.invalidateQueries({ queryKey: ["library"] });
      qc.invalidateQueries({ queryKey: ["servers"] });
      qc.invalidateQueries({ queryKey: ["memories"] });
      toast.success(what);
      return true;
    } catch (e) {
      toast.error("Couldn’t change where it works", { description: e instanceof Error ? e.message : String(e) });
      return false;
    } finally {
      setBusy(false);
    }
  };

  const add = async (f: string) => {
    const path = f.trim();
    if (!path) return;
    if (await save([...folders, path], `${name} now works in ${tilde(path)}`)) setDraft("");
  };

  const suggestions = useMemo(() => {
    const q = draft.trim().toLowerCase();
    return (scopes.data?.seen ?? [])
      .concat(scopes.data?.suggest ?? [])
      .filter((f, i, all) => all.indexOf(f) === i && !folders.includes(f))
      .filter((f) => !q || f.toLowerCase().includes(q) || tilde(f).toLowerCase().includes(q))
      .slice(0, 8);
  }, [scopes.data, draft, folders]);

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-3">
        <Segmented
          value={mode}
          onChange={(v) => {
            setMode(v);
            if (v === "all" && folders.length) void save([], `${name} works everywhere again`);
            if (v === "folders") setTimeout(() => input.current?.focus(), 50);
          }}
          options={[
            {
              value: "all",
              label: (
                <>
                  <Globe size={13} /> Everywhere
                </>
              ),
            },
            {
              value: "folders",
              label: (
                <>
                  <Folder size={13} /> Only in folders
                </>
              ),
            },
          ]}
        />
        {busy && <Loader2 size={14} className="animate-spin text-ink-3" />}
      </div>

      <AnimatePresence initial={false}>
        {mode === "folders" && (
          <motion.div
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            className="flex flex-col gap-2"
          >
            {folders.map((f) => (
              <div key={f} className="group flex h-9 items-center gap-2 rounded-lg border border-line bg-panel px-3">
                <Folder size={14} className="shrink-0 text-accent" />
                <span className="min-w-0 flex-1 truncate font-mono text-meta" title={f}>
                  {tilde(f)}
                </span>
                <button
                  onClick={() =>
                    save(
                      folders.filter((x) => x !== f),
                      folders.length === 1 ? `${name} works everywhere again` : `Removed ${tilde(f)}`,
                    ).then((ok) => ok && folders.length === 1 && setMode("all"))
                  }
                  disabled={busy}
                  className="rounded p-1 text-ink-3 hover:bg-hover hover:text-danger"
                  title={folders.length === 1 ? "Remove: it works everywhere again" : "Remove this folder"}
                >
                  <X size={13} />
                </button>
              </div>
            ))}
            <div className="relative">
              <div className="flex gap-2">
                <div className="relative flex-1">
                  <FolderPlus size={14} className="absolute top-1/2 left-3 -translate-y-1/2 text-ink-3" />
                  <input
                    ref={input}
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    onFocus={() => setFocused(true)}
                    onBlur={() => setTimeout(() => setFocused(false), 150)}
                    onKeyDown={(e) => e.key === "Enter" && void add(draft)}
                    placeholder="~/Developments/project"
                    spellCheck={false}
                    className="h-9 w-full rounded-lg border border-line bg-bg pr-3 pl-9 font-mono text-meta outline-none placeholder:text-ink-3/60 focus:border-accent/60"
                  />
                </div>
                <Button onClick={() => add(draft)} disabled={busy || !draft.trim()}>
                  Add
                </Button>
              </div>
              <AnimatePresence>
                {focused && suggestions.length > 0 && (
                  <motion.div
                    initial={{ opacity: 0, y: -4 }}
                    animate={{ opacity: 1, y: 0 }}
                    exit={{ opacity: 0, y: -4 }}
                    transition={{ duration: 0.12 }}
                    className="absolute top-10.5 right-0 left-0 z-30 rounded-xl border border-line bg-panel p-1 shadow-float"
                  >
                    <div className="px-2.5 pt-1.5 pb-1 text-micro font-medium text-ink-3">
                      Where your agents worked lately
                    </div>
                    {suggestions.map((f) => (
                      <button
                        key={f}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => add(f)}
                        className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left font-mono text-meta hover:bg-hover"
                      >
                        <Folder size={12} className="shrink-0 text-ink-3" />
                        <span className="truncate">{tilde(f)}</span>
                      </button>
                    ))}
                  </motion.div>
                )}
              </AnimatePresence>
            </div>
            <p className={cn("text-meta leading-relaxed text-ink-3", !folders.length && "text-warn")}>
              {folders.length
                ? `Works in these folders and every folder inside them. ${help[kind]}`
                : "Add a folder to limit it. Until then it still works everywhere."}
            </p>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

/** A small marker for lists: where an item is limited to. */
export function WhereChip({ folders }: { folders?: string[] }) {
  if (!folders?.length) return null;
  const label = folders.length === 1 ? tilde(folders[0]).split("/").pop() : `${folders.length} folders`;
  return (
    <span
      className="flex h-5 shrink-0 items-center gap-1 rounded bg-raised px-1.5 text-micro text-ink-2"
      title={`Only in ${folders.map(tilde).join(", ")}`}
    >
      <Folder size={10} /> {label}
    </span>
  );
}

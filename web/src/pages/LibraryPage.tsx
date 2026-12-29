import { WhereChip } from "../components/WherePanel";
import { useMemo, useRef, useState } from "react";
import { Outlet, useNavigate, useParams, useSearchParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import * as Dialog from "@radix-ui/react-dialog";
import { toast } from "sonner";
import { AlertTriangle, Bot, Download, Lightbulb, Waypoints, Loader2, Plus, Sparkles, X } from "lucide-react";
import { api, type ItemSummary, type Kind, type Target, type TargetStatus } from "../lib/api";
import { useLibrary } from "../lib/queries";
import { useQueryClient } from "@tanstack/react-query";
import { cn, modKey, relTime } from "../lib/util";
import { EmptyState } from "../components/states";
import { Button, Kbd, SourceAvatar } from "../components/ui";
import { DocSkeleton, ListSkeleton } from "../components/doc";
import { LoadError, ListPane, ListRow, useListKeys, useMinuteTick } from "../components/ListPane";

export const kindInfo = {
  skill: {
    title: "Skills",
    one: "skill",
    path: "/skills",
    icon: Sparkles,
    blurb: "Instructions and scripts your agents load when a task calls for them.",
    template: (name: string) =>
      `\n# ${titleCase(name)}\n\n## When to use\n\nDescribe the situations this skill is for.\n\n## Steps\n\n1. \n`,
  },
  agent: {
    title: "Subagents",
    one: "agent",
    path: "/subagents",
    icon: Bot,
    blurb: "Subagents with their own role and instructions, for Claude Code and Codex to hand work to.",
    template: (name: string) =>
      `\nYou are ${titleCase(name).toLowerCase()}, a specialist subagent.\n\n## What you do\n\n## How you report back\n`,
  },
} as const;

function titleCase(name: string) {
  return name.replace(/-/g, " ").replace(/^\w/, (c) => c.toUpperCase());
}

export const targetInfo: Record<Target, { label: string; color: string }> = {
  claude: { label: "Claude Code", color: "var(--claude)" },
  codex: { label: "Codex", color: "var(--codex)" },
};

/** States that need the user's attention. */
export const needsAttention = (t: TargetStatus) =>
  t.enabled && (t.state === "modified" || t.state === "missing" || t.state === "behind" || t.state === "error");

export function AgentDot({ target, muted, size = 7 }: { target: Target; muted?: boolean; size?: number }) {
  return (
    <span
      className="inline-block shrink-0 rounded-full"
      style={{ width: size, height: size, background: muted ? "var(--line-strong)" : targetInfo[target].color }}
    />
  );
}

export function LibraryPage({ kind }: { kind: Kind }) {
  const info = kindInfo[kind];
  const items = useLibrary(kind);
  const { name } = useParams();
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const [filter, setFilter] = useState("");
  const filterRef = useRef<HTMLInputElement>(null);
  const importing = useImport();
  useMinuteTick();

  const visible = useMemo(() => {
    const f = filter.trim().toLowerCase();
    const list = items.data ?? [];
    return f ? list.filter((x) => x.name.includes(f) || x.description.toLowerCase().includes(f)) : list;
  }, [items.data, filter]);

  const open = (n: string) => navigate(`${info.path}/${n}`);
  useListKeys(
    visible.map((x) => x.name),
    name,
    open,
    filterRef,
    (n) => `${kind}-${n}`,
  );

  const creating = params.get("new") === "1";
  const setCreating = (v: boolean) => setParams(v ? { new: "1" } : {}, { replace: true });

  return (
    <div className="@container/browser flex min-w-0 flex-1">
      <ListPane
        selected={!!name}
        title={info.title}
        actions={
          <>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => importing.run()}
              disabled={importing.busy}
              title="Import skills and agents installed in Claude Code or Codex"
              className="w-7 touch:w-10 px-0"
            >
              {importing.busy ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />}
            </Button>
            <Button size="sm" variant="primary" onClick={() => setCreating(true)} title={`New ${info.one} (N)`}>
              <Plus size={14} /> New
            </Button>
          </>
        }
        filter={filter}
        setFilter={setFilter}
        filterRef={filterRef}
        placeholder={`Filter ${info.title.toLowerCase()}`}
      >
        {items.isLoading && <ListSkeleton />}
        {items.isError && <LoadError what={info.title.toLowerCase()} retry={() => items.refetch()} />}
        {items.isSuccess && visible.length === 0 && (
          <EmptyState title={filter ? `Nothing matches “${filter}”` : `No ${info.title.toLowerCase()} yet`} />
        )}
        <AnimatePresence initial={false}>
          {visible.map((x) => (
            <ListRow
              key={x.name}
              id={`${kind}-${x.name}`}
              active={x.name === name}
              group={`${kind}-active`}
              onClick={() => open(x.name)}
            >
              <ItemRow item={x} />
            </ListRow>
          ))}
        </AnimatePresence>
      </ListPane>

      <main
        className={cn(
          "@container/document min-w-0 flex-1 flex-col overflow-y-auto bg-panel",
          name ? "flex" : "hidden @[740px]/browser:flex",
        )}
      >
        {!name && items.isLoading ? (
          <DocSkeleton />
        ) : !name && items.isError && !items.data ? null : !name && !items.data?.length ? (
          <LibraryEmpty kind={kind} onNew={() => setCreating(true)} importing={importing} />
        ) : (
          <Outlet />
        )}
      </main>
      <NewItemDialog kind={kind} open={creating} onClose={() => setCreating(false)} />
    </div>
  );
}

function ItemRow({ item }: { item: ItemSummary }) {
  const attention = item.targets.some(needsAttention);
  const on = item.targets.filter((t) => t.enabled);
  return (
    <>
      <span className="flex items-center gap-2">
        <span className="truncate text-[14px] font-medium text-ink">
          {item.kind === "skill" && <span className="mr-px text-ink-3">/</span>}
          {item.name}
        </span>
        {item.builtin && (
          <span className="shrink-0 rounded-full bg-accent-soft px-1.5 text-micro font-medium text-accent-ink">
            Built in
          </span>
        )}
        <span className="ml-auto shrink-0 text-meta text-ink-3">{relTime(item.updated_at)}</span>
      </span>
      {item.description ? (
        <span className="line-clamp-2 text-meta leading-[1.5] text-ink-2">{item.description}</span>
      ) : (
        <span className="text-meta text-ink-3 italic">No description</span>
      )}
      <span className="mt-0.5 flex flex-wrap items-center gap-2 text-meta text-ink-3">
        <SourceAvatar source={item.updated_by} size={15} />
        {on.length === 0 && !item.served ? (
          <span>Not installed</span>
        ) : (
          <span className="flex items-center gap-1.5">
            {on.map((t) => (
              <span key={t.target} className="flex items-center gap-1">
                <AgentDot target={t.target} />
                {targetInfo[t.target].label}
              </span>
            ))}
            <WhereChip folders={item.folders} />
            {item.served && (
              <span className="flex items-center gap-1" title="Served to agents by agent-hub">
                <Waypoints size={10} className="text-accent" />
                Served
              </span>
            )}
          </span>
        )}
        {item.files > 0 && <span>· {item.files === 1 ? "1 file" : `${item.files} files`}</span>}
        <span className="ml-auto flex items-center gap-1.5">
          {item.suggestions > 0 && (
            <span
              className="flex items-center gap-0.5 rounded-full bg-accent-soft px-1.5 text-micro font-medium text-accent-ink"
              title={`${item.suggestions} suggestion${item.suggestions > 1 ? "s" : ""} from your agents`}
            >
              <Lightbulb size={10} /> {item.suggestions}
            </span>
          )}
          {attention && <AlertTriangle size={12} className="text-warn" />}
        </span>
      </span>
    </>
  );
}

/** Imports what Claude Code and Codex already have, and says what happened. */
function useImport() {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      const r = await api.importLibrary();
      qc.invalidateQueries({ queryKey: ["library"] });
      const skills = r.imported.filter((x) => x.startsWith("skill/")).length;
      const agents = r.imported.length - skills;
      const parts = [
        skills && `${skills} skill${skills > 1 ? "s" : ""}`,
        agents && `${agents} agent${agents > 1 ? "s" : ""}`,
      ]
        .filter(Boolean)
        .join(" and ");
      if (parts) toast.success(`Imported ${parts}`, { description: "They stay installed where they were found." });
      else toast("Nothing new to import", { description: "Everything installed is already here." });
      if (r.failed.length)
        toast.error(`${r.failed.length} could not be imported`, { description: r.failed.join("\n") });
    } catch (e) {
      toast.error("Import failed", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };
  return { busy, run };
}

function LibraryEmpty({
  kind,
  onNew,
  importing,
}: {
  kind: Kind;
  onNew: () => void;
  importing: { busy: boolean; run: () => void };
}) {
  const info = kindInfo[kind];
  const Icon = info.icon;
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-5 p-6 text-center">
      <motion.div
        initial={{ scale: 0.85, opacity: 0 }}
        animate={{ scale: 1, opacity: 1 }}
        transition={{ type: "spring", bounce: 0.4 }}
        className="flex size-14 items-center justify-center rounded-2xl bg-accent-soft text-accent"
      >
        <Icon size={26} />
      </motion.div>
      <div>
        <p className="text-[16px] font-semibold">Bring your {info.title.toLowerCase()} together</p>
        <p className="mt-1.5 max-w-md text-body leading-relaxed text-ink-2">
          {info.blurb} Keep one copy here and agent-hub installs it into Claude Code and Codex for you.
        </p>
      </div>
      <div className="flex flex-wrap gap-2">
        <Button variant="primary" onClick={importing.run} disabled={importing.busy}>
          {importing.busy ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />}
          Import from Claude Code and Codex
        </Button>
        <Button onClick={onNew}>
          <Plus size={14} /> New {info.one}
        </Button>
      </div>
    </div>
  );
}

export function LibraryHome({ kind }: { kind: Kind }) {
  const info = kindInfo[kind];
  const items = useLibrary(kind);
  const Icon = info.icon;
  const total = items.data?.length ?? 0;
  const attention = (items.data ?? []).filter((x) => x.targets.some(needsAttention)).length;
  const served = kind === "skill" ? (items.data?.filter((x) => x.served).length ?? 0) : 0;
  const counts = (t: Target) =>
    (items.data ?? []).filter((x) => x.targets.some((s) => s.target === t && s.enabled)).length;
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-5 p-6 text-center">
      <div className="flex size-14 items-center justify-center rounded-2xl bg-accent-soft text-accent">
        <Icon size={26} />
      </div>
      <div>
        <p className="text-[16px] font-semibold">
          {total} {total === 1 ? info.one : info.title.toLowerCase()}
        </p>
        <p className="mt-1.5 max-w-sm text-body leading-relaxed text-ink-2">{info.blurb}</p>
      </div>
      <div className="flex flex-wrap justify-center gap-3">
        {served > 0 && (
          <div className="flex min-w-36 flex-col items-start gap-1 rounded-xl border border-accent/20 bg-accent-soft px-4 py-3">
            <span className="flex items-center gap-1.5 text-meta text-accent-ink">
              <Waypoints size={13} /> agent-hub
            </span>
            <span className="text-[20px] font-semibold tabular-nums">{served}</span>
            <span className="text-meta text-ink-2">served over MCP</span>
          </div>
        )}
        {(["claude", "codex"] as const)
          .filter((t) => !served || counts(t) > 0)
          .map((t) => (
            <div key={t} className="flex min-w-36 flex-col items-start gap-1 rounded-xl border border-line px-4 py-3">
              <span className="flex items-center gap-1.5 text-meta text-ink-3">
                <AgentDot target={t} /> {targetInfo[t].label}
              </span>
              <span className="text-[20px] font-semibold tabular-nums">{counts(t)}</span>
              <span className="text-meta text-ink-3">installed</span>
            </div>
          ))}
      </div>
      {attention > 0 && (
        <p className="flex items-center gap-1.5 text-body text-warn">
          <AlertTriangle size={14} /> {attention} need{attention === 1 ? "s" : ""} attention
        </p>
      )}
      <div className="grid grid-cols-2 gap-x-6 gap-y-2 text-meta text-ink-3">
        {[
          ["N", `New ${info.one}`],
          ["J / K", "Next / previous"],
          ["E", "Edit"],
          [`${modKey}.`, "Focus mode"],
        ].map(([k, label]) => (
          <span key={k} className="flex items-center gap-2">
            <Kbd>{k}</Kbd> {label}
          </span>
        ))}
      </div>
    </div>
  );
}

function NewItemDialog({ kind, open, onClose }: { kind: Kind; open: boolean; onClose: () => void }) {
  const info = kindInfo[kind];
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [targets, setTargets] = useState<Record<Target, boolean>>({ claude: true, codex: true });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const valid = /^[a-z0-9][a-z0-9-]{0,63}$/.test(name);
  const reset = () => {
    setName("");
    setDescription("");
    setError("");
    setTargets({ claude: true, codex: true });
  };

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError("");
    try {
      await api.createItem(kind, name, { description: description.trim(), extra: "", body: info.template(name) });
      const failed: string[] = [];
      for (const t of ["claude", "codex"] as const) {
        if (!targets[t]) continue;
        try {
          await api.setTarget(kind, name, t, true);
        } catch (err) {
          failed.push(`${targetInfo[t].label}: ${err instanceof Error ? err.message : String(err)}`);
        }
      }
      if (failed.length) toast.error("Created, but not installed everywhere", { description: failed.join("\n") });
      qc.invalidateQueries({ queryKey: ["library"] });
      onClose();
      reset();
      navigate(`${info.path}/${name}`, { state: { fresh: true } });
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && (onClose(), reset())}>
      <AnimatePresence>
        {open && (
          <Dialog.Portal forceMount>
            <Dialog.Overlay asChild>
              <motion.div
                className="fixed inset-0 z-40 bg-black/25 backdrop-blur-[2px] dark:bg-black/50"
                initial={{ opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={{ opacity: 0 }}
                transition={{ duration: 0.15 }}
              />
            </Dialog.Overlay>
            <Dialog.Content asChild aria-describedby={undefined}>
              <motion.form
                onSubmit={create}
                className="fixed top-[8vh] left-1/2 z-50 w-[min(520px,calc(100vw-32px))] max-h-[84dvh] overflow-y-auto rounded-2xl bg-panel shadow-float"
                initial={{ opacity: 0, scale: 0.97, x: "-50%", y: -8 }}
                animate={{ opacity: 1, scale: 1, x: "-50%", y: 0 }}
                exit={{ opacity: 0, scale: 0.98, x: "-50%", y: -4 }}
                transition={{ type: "spring", bounce: 0.15, duration: 0.3 }}
              >
                <div className="flex items-center justify-between px-6 pt-5">
                  <Dialog.Title className="text-[16px] font-semibold">New {info.one}</Dialog.Title>
                  <Dialog.Close type="button" className="rounded-md p-1.5 text-ink-3 hover:bg-hover hover:text-ink">
                    <X size={16} />
                  </Dialog.Close>
                </div>
                <div className="flex flex-col gap-4 px-6 pt-4 pb-5">
                  <label className="flex flex-col gap-1.5">
                    <span className="text-meta font-medium text-ink-2">Name</span>
                    <div className="flex h-10 items-center rounded-lg border border-line bg-bg px-3 font-mono text-[14px] transition-colors focus-within:border-accent/60">
                      {kind === "skill" && <span className="text-ink-3">/</span>}
                      <input
                        autoFocus
                        value={name}
                        onChange={(e) =>
                          setName(
                            e.target.value
                              .toLowerCase()
                              .replace(/[\s_]+/g, "-")
                              .replace(/[^a-z0-9-]/g, ""),
                          )
                        }
                        placeholder={kind === "skill" ? "deploy-preview" : "code-reviewer"}
                        className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-ink-3/70"
                      />
                    </div>
                    <span className="text-meta text-ink-3">
                      Lowercase letters, digits and dashes. It can’t be changed later.
                    </span>
                  </label>
                  <label className="flex flex-col gap-1.5">
                    <span className="text-meta font-medium text-ink-2">Description</span>
                    <textarea
                      value={description}
                      onChange={(e) => setDescription(e.target.value)}
                      rows={3}
                      placeholder={
                        kind === "skill"
                          ? "What it does and when to use it. Agents read this to decide when to load the skill."
                          : "What this agent is for. The main agent reads this to decide when to hand work to it."
                      }
                      className="resize-none rounded-lg border border-line bg-bg px-3 py-2 text-body leading-relaxed outline-none transition-colors placeholder:text-ink-3/70 focus:border-accent/60"
                    />
                  </label>
                  <div className="flex flex-col gap-1.5">
                    <span className="text-meta font-medium text-ink-2">Install in</span>
                    <div className="flex flex-wrap gap-2">
                      {(["claude", "codex"] as const).map((t) => (
                        <button
                          key={t}
                          type="button"
                          onClick={() => setTargets((x) => ({ ...x, [t]: !x[t] }))}
                          className={cn(
                            "flex h-9 flex-1 items-center gap-2 rounded-lg border px-3 text-body transition-all",
                            targets[t] ? "border-accent/50 bg-accent-soft text-ink" : "border-line text-ink-3",
                          )}
                        >
                          <AgentDot target={t} muted={!targets[t]} size={8} />
                          {targetInfo[t].label}
                        </button>
                      ))}
                    </div>
                  </div>
                  {error && <p className="text-meta text-danger">{error}</p>}
                </div>
                <div className="flex justify-end gap-2 border-t border-line px-6 py-4">
                  <Button type="button" variant="ghost" onClick={() => (onClose(), reset())}>
                    Cancel
                  </Button>
                  <Button type="submit" variant="primary" disabled={!valid || busy}>
                    {busy && <Loader2 size={14} className="animate-spin" />}
                    Create {info.one}
                  </Button>
                </div>
              </motion.form>
            </Dialog.Content>
          </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
}

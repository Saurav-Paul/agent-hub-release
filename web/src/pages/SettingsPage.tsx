import { useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Download, Loader2, Pencil, Plus, ShieldCheck, Trash2, Webhook } from "lucide-react";
import { api, type Hook, type Rule, type Target } from "../lib/api";
import { keys, useSettings } from "../lib/queries";
import { cn } from "../lib/util";
import { ConfirmButton, EmptyState, StateGate } from "../components/states";
import { Button, Segmented, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { Sheet } from "../components/Sheet";
import { AgentDot, targetInfo } from "./LibraryPage";

const eventHelp: Record<string, string> = {
  SessionStart: "when a session starts or resumes",
  SessionEnd: "when a session ends",
  UserPromptSubmit: "when you send a message",
  PreToolUse: "before a tool runs; can block it",
  PostToolUse: "after a tool runs",
  Stop: "when the agent finishes its turn",
  SubagentStop: "when a subagent finishes",
  PreCompact: "before the conversation is compacted",
};

const tilde = (p: string) => p.replace(/^\/(Users|home)\/[^/]+/, "~");

function useRefresh() {
  const qc = useQueryClient();
  return () => qc.invalidateQueries({ queryKey: keys.settings });
}

async function attempt(fn: () => Promise<unknown>, what: string) {
  try {
    await fn();
    return true;
  } catch (e) {
    toast.error(`Couldn’t ${what}`, { description: e instanceof Error ? e.message : String(e) });
    return false;
  }
}

export function HooksPage() {
  const settings = useSettings();
  const refresh = useRefresh();
  const [editing, setEditing] = useState<Partial<Hook> | null>(null);
  const [importing, setImporting] = useState(false);
  const s = settings.data;

  const importHooks = async () => {
    setImporting(true);
    try {
      const r = await api.importSettings();
      refresh();
      toast(r.hooks ? `Took over ${r.hooks} hook${r.hooks > 1 ? "s" : ""}` : "No new hooks found", {
        description: r.hooks ? "They keep running as before; edit them here from now on." : undefined,
      });
    } catch (e) {
      toast.error("Import failed", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setImporting(false);
    }
  };

  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-y-auto bg-panel">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="Hooks & permissions"
          description="Manage hooks and command permissions for Claude Code and Codex. Agent-hub backs up their settings before the first change."
        />
        <StateGate query={settings} what="hooks and permissions">
          {s?.status
            .filter((x) => x.error)
            .map((x) => (
              <div key={x.target} className="mt-5 flex items-start gap-2 rounded-xl bg-warn-soft px-4 py-3 text-body">
                <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warn" />
                <span>
                  <b>{targetInfo[x.target].label}</b>: {x.error}
                </span>
              </div>
            ))}

          <Section
            icon={<Webhook size={16} />}
            title="Hooks"
            blurb="Commands the agents run at moments in a session: notify you when they finish, set up the terminal, check a tool call."
            actions={
              <>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={importHooks}
                  disabled={importing}
                  title="Take over the hooks already set in Claude Code and Codex"
                >
                  {importing ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />} Import
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  onClick={() => setEditing({ event: "Stop", claude: true, codex: true })}
                >
                  <Plus size={14} /> Add hook
                </Button>
              </>
            }
          >
            {s && s.hooks.length === 0 && (
              <EmptyState inline title="No hooks yet." hint="Import the hooks Claude Code and Codex already run." />
            )}
            <AnimatePresence initial={false}>
              {s?.hooks.map((h) => (
                <HookRow key={h.id} h={h} onEdit={() => setEditing(h)} />
              ))}
            </AnimatePresence>
          </Section>

          <Section
            icon={<ShieldCheck size={16} />}
            title="Command permissions"
            blurb="Commands the agents may run without asking, must ask about, or may never run. Each rule matches commands that start with it."
          >
            <RuleAdder />
            {s && s.rules.length === 0 && <EmptyState inline title="No shared rules yet." />}
            <AnimatePresence initial={false}>
              {s?.rules.map((r) => (
                <RuleRow key={r.id} r={r} />
              ))}
            </AnimatePresence>
            {!!s?.approvals.length && <Approvals list={s.approvals} />}
          </Section>

          {s && (
            <p className="mt-10 text-meta leading-relaxed text-ink-3">
              Written to{" "}
              {s.status
                .flatMap((x) => x.files)
                .map(tilde)
                .map((f, i, all) => (
                  <span key={f}>
                    <code className="font-mono">{f}</code>
                    {i < all.length - 1 ? ", " : "."}
                  </span>
                ))}
            </p>
          )}
        </StateGate>
      </div>
      <HookSheet hook={editing} events={s?.events ?? []} onClose={() => setEditing(null)} />
    </main>
  );
}

function Section({
  icon,
  title,
  blurb,
  actions,
  children,
}: {
  icon: React.ReactNode;
  title: string;
  blurb: string;
  actions?: React.ReactNode;
  children?: React.ReactNode;
}) {
  return (
    <section className="mt-10">
      <div className="flex flex-col items-start justify-between gap-3 sm:flex-row sm:items-end">
        <div>
          <h2 className="flex items-center gap-2 text-[16px] font-semibold">
            <span className="text-accent">{icon}</span>
            {title}
          </h2>
          <p className="mt-1 max-w-lg text-body text-ink-3">{blurb}</p>
        </div>
        {actions && <div className="flex shrink-0 gap-1.5">{actions}</div>}
      </div>
      {children && <div className="mt-4 flex flex-col gap-2">{children}</div>}
    </section>
  );
}

/** Two dots that switch an entry on or off for each agent. */
function TargetToggles({
  value,
  onChange,
}: {
  value: Record<Target, boolean>;
  onChange: (t: Target, on: boolean) => void;
}) {
  return (
    <div className="flex gap-1">
      {(["claude", "codex"] as const).map((t) => (
        <button
          key={t}
          aria-pressed={value[t]}
          onClick={() => onChange(t, !value[t])}
          title={`${value[t] ? "On" : "Off"} for ${targetInfo[t].label}`}
          className={cn(
            "flex h-6.5 touch:min-h-10 items-center gap-1.5 rounded-md border px-1.5 text-meta transition-all",
            value[t]
              ? "border-line bg-panel text-ink-2 shadow-soft"
              : "border-transparent text-ink-3 opacity-60 hover:opacity-100",
          )}
        >
          <AgentDot target={t} muted={!value[t]} />
          {t === "claude" ? "Claude" : "Codex"}
        </button>
      ))}
    </div>
  );
}

function HookRow({ h, onEdit }: { h: Hook; onEdit: () => void }) {
  const refresh = useRefresh();
  const toggle = async (t: Target, on: boolean) => {
    if (await attempt(() => api.putHook({ ...h, [t]: on }), "update the hook")) refresh();
  };
  const remove = async () => {
    if (await attempt(() => api.deleteHook(h.id), "delete the hook")) refresh();
  };
  return (
    <motion.div
      layout
      initial={{ opacity: 0, y: -4 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0 }}
      className="group flex flex-wrap justify-between items-center gap-x-3 gap-y-2 rounded-xl border border-line px-4 py-3 lg:flex-nowrap"
    >
      <div className="flex min-w-0 shrink-0 flex-col max-lg:w-full lg:w-36">
        <span className="text-body font-medium">{h.event}</span>
        <span className="truncate text-meta text-ink-3">
          {h.matcher && h.matcher !== "*" ? `tools: ${h.matcher}` : eventHelp[h.event]}
        </span>
      </div>
      <div className="min-w-0 flex-1 max-lg:basis-full">
        <code className="block wrap-anywhere font-mono text-meta text-ink lg:truncate" title={h.command}>
          {h.command}
        </code>
        {h.description && <span className="block truncate text-meta text-ink-3">{h.description}</span>}
      </div>
      <TargetToggles value={{ claude: h.claude, codex: h.codex }} onChange={toggle} />
      <div className="flex items-center transition-opacity pointer-fine:opacity-0 group-hover:opacity-100 focus-within:opacity-100">
        <button
          onClick={onEdit}
          className="grid place-items-center rounded-md p-1.5 touch:size-10 text-ink-3 hover:bg-hover hover:text-ink"
          title="Edit"
        >
          <Pencil size={14} />
        </button>
        <ConfirmButton
          onConfirm={remove}
          icon={<Trash2 size={14} />}
          label=""
          confirmLabel="Delete?"
          className="max-sm:[&>svg:not(:only-child)]:hidden"
          aria-label={`Delete ${h.event} hook`}
        />
      </div>
    </motion.div>
  );
}

function HookSheet({ hook, events, onClose }: { hook: Partial<Hook> | null; events: string[]; onClose: () => void }) {
  const refresh = useRefresh();
  const [form, setForm] = useState<Partial<Hook>>({});
  const [busy, setBusy] = useState(false);
  const [lastHook, setLastHook] = useState<Partial<Hook> | null>(null);
  if (hook !== lastHook) {
    setLastHook(hook);
    setForm(hook ?? {});
  }
  const set = (p: Partial<Hook>) => setForm((f) => ({ ...f, ...p }));
  const save = async () => {
    setBusy(true);
    const ok = await attempt(
      () =>
        api.putHook({
          id: form.id,
          event: form.event ?? "Stop",
          matcher: form.matcher ?? "",
          command: form.command ?? "",
          timeout: Number(form.timeout) || 0,
          description: form.description ?? "",
          claude: form.claude ?? true,
          codex: form.codex ?? true,
        }),
      "save the hook",
    );
    setBusy(false);
    if (ok) {
      refresh();
      onClose();
    }
  };
  const toolEvent = form.event === "PreToolUse" || form.event === "PostToolUse";
  return (
    <Sheet
      open={!!hook}
      onClose={onClose}
      title={form.id ? "Edit hook" : "Add hook"}
      subtitle="Runs a shell command; the agent passes details as JSON on its input."
      width={500}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" onClick={save} disabled={busy || !form.command?.trim()}>
            {busy && <Loader2 size={14} className="animate-spin" />}
            Save hook
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-5 px-6 py-5">
        <Field label="When">
          <div className="grid grid-cols-2 gap-1.5">
            {events.map((e) => (
              <button
                key={e}
                onClick={() => set({ event: e })}
                className={cn(
                  "flex flex-col items-start rounded-lg border px-3 py-2 text-left transition-all",
                  form.event === e ? "border-accent/60 bg-accent-soft" : "border-line hover:border-line-strong",
                )}
              >
                <span className="text-meta font-medium">{e}</span>
                <span className="text-micro text-ink-3">{eventHelp[e]}</span>
              </button>
            ))}
          </div>
        </Field>
        {toolEvent && (
          <Field label="For tools matching" hint="A tool name or pattern such as Bash or Edit|Write. Empty means all.">
            <Input value={form.matcher ?? ""} onChange={(matcher) => set({ matcher })} placeholder="Bash" mono />
          </Field>
        )}
        <Field label="Command">
          <Input
            value={form.command ?? ""}
            onChange={(command) => set({ command })}
            placeholder={'$HOME/bin/notify.sh "done"'}
            mono
            autoFocus
          />
        </Field>
        <div className="grid grid-cols-[1fr_120px] gap-3">
          <Field label="Note" hint="For you; agents don't see it.">
            <Input
              value={form.description ?? ""}
              onChange={(description) => set({ description })}
              placeholder="Ping me when done"
            />
          </Field>
          <Field label="Timeout (s)">
            <Input
              value={String(form.timeout || "")}
              onChange={(t) => set({ timeout: Number(t.replace(/\D/g, "")) })}
              placeholder="60"
              mono
            />
          </Field>
        </div>
        <Field label="Run in">
          <TargetToggles
            value={{ claude: form.claude ?? true, codex: form.codex ?? true }}
            onChange={(t, on) => set({ [t]: on })}
          />
        </Field>
      </div>
    </Sheet>
  );
}

function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <label className="flex flex-col gap-1.5">
      <span className="text-meta font-medium text-ink-2">{label}</span>
      {children}
      {hint && <span className="text-meta text-ink-3">{hint}</span>}
    </label>
  );
}

function Input({
  value,
  onChange,
  placeholder,
  mono,
  autoFocus,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  mono?: boolean;
  autoFocus?: boolean;
}) {
  return (
    <input
      value={value}
      autoFocus={autoFocus}
      onChange={(e) => onChange(e.target.value)}
      placeholder={placeholder}
      className={cn(
        "h-9 rounded-lg border border-line bg-bg px-3 text-body outline-none transition-colors placeholder:text-ink-3/70 focus:border-accent/60",
        mono && "font-mono text-meta",
      )}
    />
  );
}

const decisions = [
  { value: "allow" as const, label: "Allow", title: "Runs without asking" },
  { value: "ask" as const, label: "Ask", title: "Always asks first" },
  { value: "deny" as const, label: "Never", title: "Never runs" },
];

function RuleAdder() {
  const refresh = useRefresh();
  const [pattern, setPattern] = useState("");
  const [decision, setDecision] = useState<Rule["decision"]>("allow");
  const add = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pattern.trim()) return;
    if (await attempt(() => api.putRule({ pattern, decision, claude: true, codex: true }), "add the rule")) {
      setPattern("");
      refresh();
    }
  };
  return (
    <form
      onSubmit={add}
      className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line bg-bg/60 p-2 pl-3 md:flex-nowrap"
    >
      <span className="font-mono text-body text-ink-3">$</span>
      <input
        aria-label="Command prefix"
        value={pattern}
        onChange={(e) => setPattern(e.target.value)}
        placeholder="git status"
        className="h-8 min-w-0 flex-1 basis-[85%] rounded-md bg-transparent font-mono text-body outline-none placeholder:text-ink-3/70 focus-visible:ring-2 focus-visible:ring-accent md:basis-0 touch:min-h-10"
      />
      <Segmented value={decision} onChange={setDecision} options={decisions} />
      <Button size="sm" variant="primary" type="submit" disabled={!pattern.trim()}>
        <Plus size={14} /> Add
      </Button>
    </form>
  );
}

function RuleRow({ r }: { r: Rule }) {
  const refresh = useRefresh();
  const put = async (p: Partial<Rule>) => {
    if (await attempt(() => api.putRule({ ...r, ...p }), "update the rule")) refresh();
  };
  return (
    <motion.div
      layout
      initial={{ opacity: 0, y: -4 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0 }}
      className="group flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line px-4 py-3 lg:flex-nowrap"
    >
      <code className="min-w-0 flex-1 basis-full wrap-anywhere font-mono text-body lg:basis-0 lg:truncate">
        <span className="text-ink-3">$ </span>
        {r.pattern}
        <span className="text-ink-3"> …</span>
      </code>
      <div className="max-lg:w-full">
        <Segmented value={r.decision} onChange={(decision) => put({ decision })} options={decisions} />
      </div>
      <TargetToggles value={{ claude: r.claude, codex: r.codex }} onChange={(t, on) => put({ [t]: on })} />
      <ConfirmButton
        label=""
        confirmLabel="Delete?"
        icon={<Trash2 size={14} />}
        aria-label={`Delete rule for ${r.pattern}`}
        onConfirm={async () => {
          if (await attempt(() => api.deleteRule(r.id), "delete the rule")) refresh();
        }}
        className="pointer-fine:opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
      />
    </motion.div>
  );
}

/** Generic commands Codex already learned to allow, one click from shared. */
function Approvals({ list }: { list: string[] }) {
  const refresh = useRefresh();
  const share = async (p: string) => {
    if (
      await attempt(() => api.putRule({ pattern: p, decision: "allow", claude: true, codex: true }), "share the rule")
    ) {
      toast.success(`Claude can run “${p}” without asking too`);
      refresh();
    }
  };
  return (
    <div className="mt-3 rounded-xl border border-dashed border-line px-4 py-3.5">
      <div className="text-meta font-medium text-ink-2">Codex already allows these</div>
      <p className="mt-0.5 text-meta text-ink-3">You approved them in Codex. Share one to allow it in both agents.</p>
      <div className="mt-2.5 flex flex-wrap gap-1.5">
        {list.map((p) => (
          <button
            key={p}
            onClick={() => share(p)}
            className="flex min-h-7 touch:min-h-10 min-w-0 items-center gap-1.5 rounded-md border border-line px-2 py-1 font-mono wrap-anywhere text-meta text-ink-2 transition-all hover:border-accent/50 hover:bg-accent-soft hover:text-ink"
          >
            <Plus size={11} /> {p}
          </button>
        ))}
      </div>
    </div>
  );
}

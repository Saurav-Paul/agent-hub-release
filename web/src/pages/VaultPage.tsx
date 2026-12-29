import { copyText } from "../lib/clipboard";
import { useState } from "react";
import { Link } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Check,
  Copy,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  Plus,
  Lock,
  Server,
  ShieldCheck,
  Trash2,
} from "lucide-react";
import { api, type VaultEntry } from "../lib/api";
import { useVault } from "../lib/queries";
import { cn, relTime, sourceInfo } from "../lib/util";
import { ConfirmButton, EmptyState, StateGate } from "../components/states";
import { Button, SourceAvatar, Switch, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { Sheet } from "../components/Sheet";

const field =
  "h-9 w-full rounded-lg border border-line bg-bg px-3 text-body outline-none transition-colors placeholder:text-ink-3/70 focus:border-accent/60";

const toName = (s: string) => s.toUpperCase().replace(/[^A-Z0-9_]+/g, "_");

export function VaultPage() {
  const vault = useVault();
  const [editing, setEditing] = useState<VaultEntry | { name: string; fresh: true } | null>(null);
  const entries = vault.data?.entries ?? [];
  const missing = Object.entries(vault.data?.missing ?? {});

  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-y-auto bg-panel">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="Vault"
          description={
            <>
              Secrets for your MCP servers. Use one in a server&rsquo;s variables or headers as{" "}
              <code className="font-mono text-meta">{"{{vault:NAME}}"}</code>. Values are encrypted and never given to
              agents.
            </>
          }
          actions={
            <Button variant="primary" disabled={!vault.data} onClick={() => setEditing({ name: "", fresh: true })}>
              <Plus size={14} /> Add secret
            </Button>
          }
        />

        {missing.length > 0 && (
          <div className="mt-6 flex flex-col gap-2 rounded-xl bg-warn-soft px-4 py-3">
            {missing.map(([name, servers]) => (
              <div key={name} className="flex items-center gap-2 text-body">
                <AlertTriangle size={14} className="shrink-0 text-warn" />
                <span className="flex-1">
                  <code className="font-mono">{name}</code> is used by {servers.join(", ")} but isn&rsquo;t in the
                  vault, so {servers.length > 1 ? "they" : "it"} can&rsquo;t start.
                </span>
                <Button size="sm" onClick={() => setEditing({ name, fresh: true })}>
                  Add it
                </Button>
              </div>
            ))}
          </div>
        )}

        <div className="mt-8 flex flex-col gap-2">
          <StateGate query={vault} what="secrets">
            {entries.length === 0 && (
              <EmptyState
                title="No secrets yet"
                hint="Add a password or API key here instead of pasting it into a server’s settings. Agents can add entries and see their names, but never read a value."
              />
            )}
            {entries.length > 0 && (
              <div className="overflow-hidden rounded-xl border border-line bg-bg">
                <AnimatePresence initial={false}>
                  {entries.map((e) => (
                    <EntryRow key={e.name} e={e} onEdit={() => setEditing(e)} />
                  ))}
                </AnimatePresence>
              </div>
            )}
          </StateGate>
        </div>

        <p className="mt-10 flex items-start gap-2 text-meta leading-relaxed text-ink-3">
          <ShieldCheck size={14} className="mt-px shrink-0" />
          The encryption key is kept beside agent-hub&rsquo;s database, readable only by your user. Secrets go to
          servers as environment variables or headers, never on the command line, where any program could read them with
          ps.
        </p>
      </div>
      <EntrySheet entry={editing} onClose={() => setEditing(null)} />
    </main>
  );
}

function EntryRow({ e, onEdit }: { e: VaultEntry; onEdit: () => void }) {
  const [copied, setCopied] = useState(false);
  const ref = `{{vault:${e.name}}}`;
  const copy = async () => {
    if (!(await copyText(ref, "Reference copied"))) return;
    setCopied(true);
    setTimeout(() => setCopied(false), 1400);
  };
  return (
    <motion.div
      layout
      initial={{ opacity: 0, y: -4 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0 }}
      className="group relative flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-line px-4 py-3 transition-colors last:border-b-0 hover:bg-hover/40"
    >
      <div
        className={cn(
          "flex size-9 shrink-0 items-center justify-center rounded-lg",
          e.set ? "bg-accent-soft text-accent" : "bg-warn-soft text-warn",
        )}
      >
        <KeyRound size={16} />
      </div>
      <div className="min-w-0 flex-1 basis-[200px]">
        <div className="flex flex-wrap items-center gap-x-2">
          <button
            type="button"
            aria-label={`Edit ${e.name}`}
            onClick={onEdit}
            className="text-left font-mono text-body font-medium break-all after:absolute after:inset-0"
          >
            {e.name}
          </button>
          {!e.set && <span className="rounded bg-warn-soft px-1.5 text-micro font-medium text-warn">No value yet</span>}
        </div>
        <div className="truncate text-meta text-ink-3">{e.description || "No description"}</div>
      </div>
      <div className="ml-auto flex max-w-[45%] flex-wrap justify-end gap-1 max-sm:hidden">
        {e.used_by.map((s) => (
          <Link
            key={s}
            to="/servers"
            className="relative flex h-6 items-center gap-1 rounded-md bg-raised px-1.5 text-meta text-ink-2 hover:text-ink"
          >
            <Server size={10} /> {s}
          </Link>
        ))}
      </div>
      <span
        className="flex shrink-0 items-center gap-1.5 text-meta text-ink-3"
        title={`Last changed by ${sourceInfo(e.updated_by).label}`}
      >
        <SourceAvatar source={e.updated_by} size={16} />
        {relTime(e.updated_at)}
      </span>
      <button
        onClick={copy}
        className="relative flex h-7 touch:min-h-10 shrink-0 items-center gap-1 rounded-md px-2 font-mono text-micro text-ink-3 transition-opacity group-hover:opacity-100 hover:bg-hover hover:text-ink focus-visible:opacity-100 sm:opacity-0 [@media(hover:none)]:opacity-100"
        title={`Copy ${ref}`}
      >
        {copied ? <Check size={12} className="text-ok" /> : <Copy size={12} />}
        {copied ? "Copied" : "Copy ref"}
      </button>
    </motion.div>
  );
}

function EntrySheet({
  entry,
  onClose,
}: {
  entry: VaultEntry | { name: string; fresh: true } | null;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const fresh = !!entry && "fresh" in entry;
  const existing = entry && !fresh ? (entry as VaultEntry) : null;
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [value, setValue] = useState("");
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [viewable, setViewable] = useState(false);
  const [changing, setChanging] = useState(false);
  const [last, setLast] = useState<typeof entry>(null);
  if (entry !== last) {
    setLast(entry);
    setName(entry?.name ?? "");
    setDescription(existing?.description ?? "");
    setValue("");
    setShow(false);
    setViewable(existing?.viewable ?? false);
    setChanging(false);
  }

  const save = async () => {
    setBusy(true);
    try {
      await api.putVault(name, {
        description,
        viewable,
        ...(value ? { value } : {}),
      });
      qc.invalidateQueries({ queryKey: ["vault"] });
      toast.success(fresh ? `Added ${name}` : `Saved ${name}`, {
        description:
          value && existing?.used_by.length ? `${existing.used_by.join(", ")} will use the new value.` : undefined,
      });
      onClose();
    } catch (e) {
      toast.error("Couldn’t save it", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    try {
      await api.deleteVault(name);
      qc.invalidateQueries({ queryKey: ["vault"] });
      toast(`Deleted ${name}`);
      onClose();
    } catch (e) {
      toast.error("Couldn’t delete it", { description: e instanceof Error ? e.message : String(e) });
    }
  };

  return (
    <Sheet
      open={!!entry}
      onClose={onClose}
      width={480}
      title={fresh ? "Add secret" : <span className="font-mono">{name}</span>}
      subtitle={
        existing
          ? `Added by ${sourceInfo(existing.created_by).label}, changed ${relTime(existing.updated_at)} by ${sourceInfo(existing.updated_by).label}`
          : "The value is stored encrypted."
      }
      footer={
        <>
          {existing && (
            <ConfirmButton
              key={existing.name}
              confirmLabel="Delete?"
              onConfirm={remove}
              disabled={busy}
              className="mr-auto"
              icon={<Trash2 size={14} />}
              aria-label={`Delete ${existing.name}`}
            />
          )}
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" onClick={save} disabled={busy || !name || (fresh && !value && !description)}>
            {busy && <Loader2 size={14} className="animate-spin" />}
            Save
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-5 px-6 py-5">
        {fresh && (
          <label className="flex flex-col gap-1.5">
            <span className="text-meta font-medium text-ink-2">Name</span>
            <input
              value={name}
              autoFocus={!name}
              onChange={(e) => setName(toName(e.target.value))}
              placeholder="OY_PROD_DB_PASSWORD"
              className={cn(field, "font-mono")}
            />
            {name && <span className="font-mono text-meta text-ink-3">{`Use it as {{vault:${name}}}`}</span>}
          </label>
        )}
        <label className="flex flex-col gap-1.5">
          <span className="text-meta font-medium text-ink-2">What it is</span>
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Password of the mcp_readonly role on OY production"
            className={field}
          />
        </label>
        <div className="flex flex-col gap-1.5">
          <span className="text-meta font-medium text-ink-2">{changing ? "New value" : "Value"}</span>
          {existing?.set && !changing ? (
            <StoredValue entry={existing} onChange={() => setChanging(true)} />
          ) : (
            <div className="flex items-center gap-2">
              <div className="relative flex-1">
                <input
                  type={show ? "text" : "password"}
                  value={value}
                  autoFocus={!!name}
                  onChange={(e) => setValue(e.target.value)}
                  onKeyDown={(e) => e.key === "Enter" && name && void save()}
                  placeholder="Paste the secret"
                  autoComplete="off"
                  spellCheck={false}
                  className={cn(field, "pr-9 font-mono")}
                />
                <button
                  type="button"
                  onClick={() => setShow((v) => !v)}
                  className="absolute top-1/2 right-2 -translate-y-1/2 rounded p-1 text-ink-3 hover:text-ink"
                  title={show ? "Hide what you typed" : "Show what you typed"}
                >
                  {show ? <EyeOff size={14} /> : <Eye size={14} />}
                </button>
              </div>
              {changing && (
                <Button
                  variant="ghost"
                  onClick={() => {
                    setChanging(false);
                    setValue("");
                  }}
                >
                  Keep current
                </Button>
              )}
            </div>
          )}
          {existing && !existing.set && (
            <span className="text-meta text-warn">An agent created this entry for you to fill in.</span>
          )}
        </div>
        <label className="flex cursor-pointer items-start gap-3 rounded-xl bg-raised/60 px-3.5 py-3">
          <div className="min-w-0 flex-1">
            <div className="text-body font-medium">Viewable here</div>
            <div className="mt-0.5 text-meta leading-relaxed text-ink-3">
              {viewable
                ? "You can show and copy the value on this page. Agents still never get it."
                : "The value can't be shown or copied here, only replaced."}
            </div>
          </div>
          <Switch checked={viewable} onChange={setViewable} />
        </label>
        {existing && existing.used_by.length > 0 && (
          <div>
            <p className="text-meta font-medium text-ink-2">
              Deleting this secret will stop these servers from working.
            </p>
            <div className="mt-1.5 flex flex-wrap gap-1.5">
              {existing.used_by.map((s) => (
                <span key={s} className="flex h-6.5 items-center gap-1 rounded-md bg-raised px-2 text-meta text-ink-2">
                  <Server size={11} /> {s}
                </span>
              ))}
            </div>
          </div>
        )}
      </div>
    </Sheet>
  );
}

/** A value that is already set: masked, revealable when viewable, replaceable. */
function StoredValue({ entry, onChange }: { entry: VaultEntry; onChange: () => void }) {
  const [shown, setShown] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const reveal = async () => {
    if (shown !== null) return setShown(null);
    try {
      setShown((await api.revealVault(entry.name)).value);
    } catch (e) {
      toast.error("Couldn’t show it", { description: e instanceof Error ? e.message : String(e) });
    }
  };
  const copy = async () => {
    try {
      const v = shown ?? (await api.revealVault(entry.name)).value;
      if (!(await copyText(v, "Value copied"))) return;
    } catch {
      toast.error("Couldn’t read this value to copy it.");
      return;
    }
    setCopied(true);
    setTimeout(() => setCopied(false), 1400);
  };
  return (
    <div className="flex items-center gap-2">
      <div className="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-lg border border-line bg-bg/50 px-3">
        {entry.viewable ? (
          <span
            className={cn(
              "min-w-0 flex-1 truncate font-mono text-body",
              shown === null && "tracking-[0.2em] text-ink-3",
            )}
          >
            {shown ?? "••••••••••••"}
          </span>
        ) : (
          <span className="flex min-w-0 flex-1 items-center gap-1.5 text-meta text-ink-3">
            <Lock size={12} /> Set {relTime(entry.updated_at)}, hidden
          </span>
        )}
        {entry.viewable && (
          <>
            <button
              type="button"
              onClick={reveal}
              className="rounded p-1 text-ink-3 hover:text-ink"
              title={shown === null ? "Show the value" : "Hide the value"}
            >
              {shown === null ? <Eye size={14} /> : <EyeOff size={14} />}
            </button>
            <button
              type="button"
              onClick={copy}
              className="rounded p-1 text-ink-3 hover:text-ink"
              title="Copy the value"
            >
              {copied ? <Check size={14} className="text-ok" /> : <Copy size={14} />}
            </button>
          </>
        )}
      </div>
      <Button onClick={onChange}>Change</Button>
    </div>
  );
}

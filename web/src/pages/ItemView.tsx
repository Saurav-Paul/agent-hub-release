import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate, useParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { Check, ChevronRight, FileCode2, FilePlus2, FileText, Loader2, Trash2, Waypoints } from "lucide-react";
import {
  api,
  ApiError,
  type Item,
  type ItemConflict,
  type ItemFields,
  type Kind,
  type LibFile,
  type TargetStatus,
} from "../lib/api";
import { onHubEvent } from "../lib/live";
import { keys, useApplyItem, useItem, useLibFile } from "../lib/queries";
import { useDraft, type SaveState } from "../lib/useDraft";
import { cn, isTyping, relTime, sourceInfo, tilde } from "../lib/util";
import { ConfirmButton } from "../components/states";
import { WherePanel } from "../components/WherePanel";
import { LoadError } from "../components/ListPane";
import { Markdown } from "../components/Markdown";
import {
  Banner,
  ConflictBanner,
  DocSkeleton,
  docKeys,
  Editor,
  EditorFooter,
  FocusToggle,
  ModeSwitch,
  SaveStatus,
  useEditMode,
  useVim,
  VimToggle,
  wordCount,
  type Mode,
} from "../components/doc";
import { Button, Kbd, SourceAvatar, Switch } from "../components/ui";
import { useFocusMode } from "./focus";
import { AgentDot, kindInfo, targetInfo } from "./LibraryPage";
import { BehaviourPanel, HistoryButton, HistorySheet, SuggestionBanner } from "./ItemExtras";

const MAIN = "";
const emptyFields: ItemFields = { description: "", extra: "", body: "" };
const toFields = (it: Item): ItemFields => ({ description: it.description, extra: it.extra, body: it.body });
const sameFields = (a: ItemFields, b: ItemFields) =>
  a.description === b.description && a.extra === b.extra && a.body === b.body;

/** The current item when a save failed on a stale version, else null. */
const itemConflict = (e: unknown) =>
  e instanceof ApiError && e.status === 409 ? (e.data as ItemConflict).current : null;

type DocHandle = { state: SaveState; save: () => Promise<void> };

export function ItemView({ kind }: { kind: Kind }) {
  const { name = "" } = useParams();
  const info = kindInfo[kind];
  const location = useLocation();
  const navigate = useNavigate();
  const query = useItem(kind, name);
  const item = query.data;
  const applyItem = useApplyItem();
  const [showHistory, setShowHistory] = useState(false);
  const qc = useQueryClient();

  const fresh = !!(location.state as { fresh?: boolean } | null)?.fresh;
  const { mode, setMode, lastMode, reset: resetMode } = useEditMode(fresh ? "last" : "read");
  const [vimMode, setVimMode] = useVim();
  const [focus, setFocus] = useFocusMode();
  const [tab, setTab] = useState(MAIN);
  const fileDoc = useRef<DocHandle | null>(null);
  const [fileState, setFileState] = useState<SaveState>("saved");

  useEffect(() => {
    setTab(MAIN);
    resetMode(fresh ? "last" : "read");
  }, [kind, name, fresh, resetMode]);

  const doc = useDraft<Item, ItemFields>({
    server: item,
    empty: emptyFields,
    resetKey: `${kind}/${name}`,
    toDraft: toFields,
    same: sameFields,
    canSave: () => !!item,
    persist: async (d, b) => {
      const put = (version: number) => api.updateItem(kind, name, { ...d, version });
      let saved: Item;
      try {
        saved = await put(b!.version);
      } catch (e) {
        // Only a file changed since (the version is shared): save on top.
        const current = itemConflict(e);
        if (!current || !sameFields(toFields(current), toFields(b!))) throw e;
        saved = await put(current.version);
      }
      applyItem(saved);
      return saved;
    },
    conflictOf: itemConflict,
  });

  const active: DocHandle = tab === MAIN ? doc : (fileDoc.current ?? { state: fileState, save: async () => {} });
  const activeState = tab === MAIN ? doc.state : fileState;

  // Leaving a tab saves it first.
  const switchTab = async (t: string) => {
    if (t === tab) return;
    await active.save();
    setTab(t);
  };

  // Changes from elsewhere refresh a clean copy; a deletion closes it.
  useEffect(
    () =>
      onHubEvent((e) => {
        if (e.key !== `${kind}/${name}`) return;
        if (e.type === "library.removed" && e.source !== "web") {
          toast(`${sourceInfo(e.source).label} deleted this ${info.one}`);
          navigate(info.path);
        }
      }),
    [kind, name, navigate, info],
  );

  const remove = async (force = false) => {
    if (!item) return;
    try {
      await api.deleteItem(kind, name, force);
      qc.invalidateQueries({ queryKey: keys.library(kind) });
      toast(`Deleted ${name}`, { description: "Removed from agent-hub and from every agent it was installed in." });
      navigate(info.path);
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        toast.error("Edited on disk", {
          description: "An installed copy was changed outside agent-hub, so it was left alone.",
          action: { label: "Delete anyway", onClick: () => remove(true) },
        });
      } else {
        toast.error("Couldn’t delete", { description: e instanceof Error ? e.message : String(e) });
      }
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) =>
      docKeys(
        e,
        {
          save: () => void active.save(),
          toggleFocus: () => setFocus(!focus),
          edit: mode === "read" ? () => setMode(lastMode) : undefined,
        },
        isTyping(e),
      );
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [active, mode, lastMode, setMode, focus, setFocus]);

  const leaveEditor = useCallback(() => {
    void active.save();
    setMode("read");
  }, [active, setMode]);

  if (query.isError && !item) {
    if (query.error instanceof ApiError && query.error.status === 404) return <NotFound kind={kind} />;
    return (
      <>
        <FocusToggle what={`${info.one} list`} backTo={info.path} />
        <LoadError what={`this ${info.one}`} retry={() => query.refetch()} />
      </>
    );
  }
  if (!item) return <DocSkeleton />;

  const editing = mode !== "read";
  const modified = item.targets.filter((t) => t.enabled && t.state === "modified");

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="@container flex min-h-13 shrink-0 flex-wrap items-center gap-1 border-b border-line px-2 py-2 @lg/document:gap-2 @lg/document:px-3">
        <FocusToggle what={`${info.one} list`} backTo={info.path} />
        <SaveStatus state={activeState} />
        <div className="flex-1" />
        {editing && <VimToggle on={vimMode} onChange={setVimMode} />}
        <ModeSwitch
          mode={mode}
          onChange={(m) => {
            if (m === "read") void active.save();
            setMode(m);
          }}
        />
        <HistoryButton onClick={() => setShowHistory(true)} />
        <ConfirmButton
          key={name}
          icon={<Trash2 size={14} />}
          onConfirm={() => remove()}
          label=""
          aria-label={`Delete ${info.one}`}
          confirmLabel="Delete?"
          className="ml-auto @sm/document:ml-0 max-sm:[&>svg:not(:only-child)]:hidden"
        />
      </div>

      <SuggestionBanner item={item} />
      <HistorySheet
        item={item}
        open={showHistory}
        onClose={() => setShowHistory(false)}
        onRestored={(it) => {
          applyItem(it);
          setShowHistory(false);
        }}
      />
      <ConflictBanner
        show={tab === MAIN && doc.state === "conflict" && !!doc.conflict}
        who={sourceInfo(doc.conflict?.updated_by).label}
        what={info.one}
        onResolve={doc.resolve}
      />
      {modified.map((t) => (
        <DiskBanner key={t.target} item={item} status={t} onDone={applyItem} />
      ))}

      {kind === "skill" && (item.files.length > 0 || editing) && (
        <FileTabs item={item} tab={tab} onTab={switchTab} onNewFile={(p) => (setTab(p), setMode(lastMode))} />
      )}

      {tab === MAIN ? (
        <MainDoc
          item={item}
          mode={mode}
          setMode={setMode}
          lastMode={lastMode}
          fields={doc.draft}
          edit={doc.edit}
          save={doc.save}
          leave={leaveEditor}
          vim={vimMode}
        />
      ) : (
        <FileDoc
          key={tab}
          item={item}
          path={tab}
          mode={mode}
          vim={vimMode}
          leave={leaveEditor}
          handle={fileDoc}
          onState={setFileState}
          onDeleted={() => setTab(MAIN)}
        />
      )}
    </div>
  );
}

// ---- SKILL.md / the agent file ----

function MainDoc({
  item,
  mode,
  setMode,
  lastMode,
  fields,
  edit,
  save,
  leave,
  vim,
}: {
  item: Item;
  mode: Mode;
  setMode: (m: Mode) => void;
  lastMode: Mode;
  fields: ItemFields;
  edit: (p: Partial<ItemFields>) => void;
  save: () => Promise<void>;
  leave: () => void;
  vim: boolean;
}) {
  const previewRef = useRef<HTMLDivElement>(null);
  const [showFront, setShowFront] = useState(!!fields.extra.trim());
  const syncPreview = useCallback((ratio: number) => {
    const el = previewRef.current;
    if (el) el.scrollTop = ratio * (el.scrollHeight - el.clientHeight);
  }, []);
  const info = kindInfo[item.kind];
  const Icon = info.icon;

  if (mode === "read") {
    return (
      <motion.div
        key="read"
        initial={{ opacity: 0, y: 4 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.18 }}
        className="min-h-0 flex-1 overflow-y-auto"
        onDoubleClick={(e) => !(e.target as HTMLElement).closest("button, input") && setMode(lastMode)}
      >
        <article className="mx-auto max-w-[760px] px-5 pt-6 pb-16 wrap-anywhere @lg/document:px-8 @lg/document:pt-10">
          <span className="flex items-center gap-1.5 text-meta font-medium tracking-wide text-ink-3 uppercase">
            <Icon size={13} /> {info.one}
          </span>
          <h1 className="mt-2 font-mono text-[22px] @lg/document:text-[27px] leading-[1.2] font-semibold tracking-[-0.02em]">
            {item.kind === "skill" && <span className="text-ink-3">/</span>}
            {item.name}
          </h1>
          {fields.description ? (
            <p className="mt-3 text-[15px] leading-relaxed text-pretty text-ink-2">{fields.description}</p>
          ) : (
            <button onClick={() => setMode(lastMode)} className="mt-3 text-[15px] text-warn hover:underline">
              Add a description: it is how agents decide when to use this {info.one}.
            </button>
          )}
          <div className="mt-4 flex flex-wrap items-center gap-x-3 gap-y-2 text-body text-ink-3">
            <span className="flex items-center gap-1.5">
              <SourceAvatar source={item.updated_by} />
              {sourceInfo(item.updated_by).label} · {relTime(item.updated_at)}
            </span>
            <span className="tabular-nums">v{item.version}</span>
            <Frontmatter extra={fields.extra} />
          </div>

          <InstallPanel item={item} />
          <BehaviourPanel
            item={item}
            extra={fields.extra}
            onExtra={(extra) => {
              edit({ extra });
              setTimeout(() => void save(), 0);
            }}
          />

          <div className="mt-7 border-t border-line pt-6">
            {fields.body.trim() ? (
              <Markdown source={fields.body} />
            ) : (
              <button onClick={() => setMode(lastMode)} className="text-[15px] text-ink-3 hover:text-ink-2">
                No instructions yet. Press <Kbd>E</Kbd> to write them.
              </button>
            )}
          </div>
        </article>
      </motion.div>
    );
  }

  return (
    <motion.div
      key="write"
      initial={{ opacity: 0 }}
      animate={{ opacity: 1 }}
      transition={{ duration: 0.15 }}
      className="flex min-h-0 flex-1 flex-col"
    >
      <div className="shrink-0 border-b border-line max-h-[36dvh] overflow-y-auto px-5 @lg/document:px-8 pt-5 pb-3">
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 wrap-anywhere">
          <span className="font-mono text-[20px] font-semibold tracking-[-0.01em]">
            {item.kind === "skill" && <span className="text-ink-3">/</span>}
            {item.name}
          </span>
          <button
            onClick={() => setShowFront(!showFront)}
            className="flex items-center gap-1 text-meta text-ink-3 transition-colors hover:text-ink-2"
          >
            <ChevronRight size={13} className={cn("transition-transform", showFront && "rotate-90")} />
            Frontmatter
          </button>
        </div>
        <AutoTextarea
          value={fields.description}
          onChange={(description) => edit({ description })}
          placeholder={`Describe what this ${info.one} does and when to use it…`}
          className="mt-2 text-[14px] leading-relaxed text-ink-2"
        />
        <AnimatePresence initial={false}>
          {showFront && (
            <motion.div
              initial={{ height: 0, opacity: 0 }}
              animate={{ height: "auto", opacity: 1 }}
              exit={{ height: 0, opacity: 0 }}
              className="overflow-hidden"
            >
              <AutoTextarea
                value={fields.extra}
                onChange={(extra) => edit({ extra })}
                placeholder={item.kind === "agent" ? "model: sonnet\ncolor: blue" : "allowed-tools: Bash, Read"}
                className="mt-2 rounded-lg border border-line bg-bg px-3 py-2 font-mono text-meta leading-relaxed"
              />
              <p className="mt-1 text-meta text-ink-3">
                Other YAML keys, written under name and description.
                {item.kind === "agent" && " Codex ignores Claude-only keys like model and tools."}
              </p>
            </motion.div>
          )}
        </AnimatePresence>
      </div>
      <div className="flex min-h-0 flex-1 flex-col @[680px]/document:flex-row">
        <div
          className={cn(
            "min-h-0 min-w-0 flex-1",
            mode === "split" && "border-b border-line @[680px]/document:border-r @[680px]/document:border-b-0",
          )}
        >
          <div className={cn("h-full", mode === "edit" && "mx-auto max-w-[820px]")}>
            <Suspense fallback={null}>
              <Editor
                value={fields.body}
                onChange={(body) => edit({ body })}
                onSave={() => void save()}
                onEscape={leave}
                vimMode={vim}
                autoFocus
                onScroll={mode === "split" ? syncPreview : undefined}
                placeholder={`The ${info.one}’s instructions, in Markdown…`}
              />
            </Suspense>
          </div>
        </div>
        {mode === "split" && (
          <div ref={previewRef} className="min-h-0 min-w-0 flex-1 overflow-y-auto bg-bg/40">
            <div className="mx-auto max-w-[680px] px-5 pt-5 pb-[40vh]">
              {fields.body.trim() ? (
                <Markdown source={fields.body} className="prose-sm" />
              ) : (
                <p className="text-body text-ink-3">The preview appears here as you write.</p>
              )}
            </div>
          </div>
        )}
      </div>
      <EditorFooter words={wordCount(fields.body)} vim={vim} />
    </motion.div>
  );
}

function AutoTextarea({
  value,
  onChange,
  placeholder,
  className,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  className?: string;
}) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "0";
    el.style.height = `${el.scrollHeight}px`;
  }, [value]);
  return (
    <textarea
      ref={ref}
      value={value}
      rows={1}
      onChange={(e) => onChange(e.target.value)}
      placeholder={placeholder}
      className={cn("block w-full resize-none bg-transparent outline-none placeholder:text-ink-3/70", className)}
    />
  );
}

/** Top-level frontmatter keys as quiet chips. */
function Frontmatter({ extra }: { extra: string }) {
  const pairs = useMemo(
    () =>
      extra
        .split("\n")
        .map((l) => /^([A-Za-z0-9_-]+):\s*(.*)$/.exec(l))
        .filter((m): m is RegExpExecArray => !!m)
        .map((m) => [m[1], m[2].replace(/^["']|["']$/g, "")] as const),
    [extra],
  );
  return (
    <>
      {pairs.map(([k, v]) => (
        <span
          key={k}
          className="inline-flex h-5.5 items-center gap-1.5 rounded-md bg-raised px-1.5 font-mono text-meta"
        >
          <span className="text-ink-3">{k}</span>
          {v && <span className="max-w-60 truncate text-ink-2">{v}</span>}
        </span>
      ))}
    </>
  );
}

// ---- where it is installed ----

function InstallPanel({ item }: { item: Item }) {
  return (
    <div className="mt-6">
      <div className="mb-2.5 text-meta font-medium tracking-wide text-ink-3 uppercase">
        {item.kind === "skill" ? "Where agents get it" : "Installed in"}
      </div>
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,210px),1fr))] gap-3">
        {item.targets.map((t) => (
          <InstallCard key={t.target} item={item} status={t} />
        ))}
        {item.kind === "skill" && <ServeCard item={item} />}
      </div>
      <div className="mt-5 mb-2.5 text-meta font-medium tracking-wide text-ink-3 uppercase">Where it works</div>
      <WherePanel kind={item.kind} name={item.name} folders={item.folders ?? []} />
    </div>
  );
}

/** Serving: no files installed; agent-hub lists the skill over MCP. */
function ServeCard({ item }: { item: Item }) {
  const applyItem = useApplyItem();
  const [busy, setBusy] = useState(false);
  const installed = item.targets.filter((t) => t.enabled).map((t) => targetInfo[t.target].label);
  const set = async (on: boolean) => {
    setBusy(true);
    try {
      applyItem(await api.setServed(item.kind, item.name, on));
      if (on) toast.success("Served by agent-hub", { description: "Agents see it in sessions started from now on." });
    } catch (e) {
      toast.error("Couldn’t change it", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };
  return (
    <motion.div
      layout
      className={cn(
        "flex flex-col gap-2 rounded-xl border px-4 py-3 transition-colors",
        item.served ? "border-line bg-panel shadow-soft" : "border-dashed border-line",
      )}
    >
      <div className="flex items-center gap-2.5">
        <Waypoints size={13} className={item.served ? "text-accent" : "text-ink-3"} />
        <span className={cn("flex-1 text-body font-medium", !item.served && "text-ink-2")}>Served by agent-hub</span>
        {busy && <Loader2 size={13} className="animate-spin text-ink-3" />}
        <Switch
          checked={item.served}
          onChange={set}
          disabled={busy}
          title={item.served ? "Stop serving it" : "Serve it to every connected agent"}
        />
      </div>
      <div className="text-meta text-ink-3">Any agent connected over MCP, no files</div>
      <div className="text-meta leading-snug text-ink-3">
        {!item.served
          ? "Not served"
          : item.files.length
            ? "Listed to agents · scripts run from a cache folder"
            : "Listed to agents · read live from here"}
        {item.served && installed.length > 0 && (
          <span className="block">
            {installed.join(" and ")} use{installed.length === 1 ? "s" : ""} the installed copy.
          </span>
        )}
      </div>
    </motion.div>
  );
}

const stateText: Record<TargetStatus["state"], string> = {
  synced: "In sync",
  behind: "Not updated yet",
  modified: "Edited on disk",
  missing: "Files are missing",
  off: "Not installed",
  present: "Another copy is there",
  error: "Can’t read it",
};

function InstallCard({ item, status }: { item: Item; status: TargetStatus }) {
  const applyItem = useApplyItem();
  const [busy, setBusy] = useState(false);
  // Turning on over a foreign copy, or off over an edited one, asks first.
  const [confirm, setConfirm] = useState<null | "on" | "off">(null);
  const t = targetInfo[status.target];
  const warn = status.enabled && status.state !== "synced";

  const set = async (on: boolean, force = false) => {
    setBusy(true);
    try {
      applyItem(await api.setTarget(item.kind, item.name, status.target, on, force));
      setConfirm(null);
      if (on) toast.success(`Installed in ${t.label}`, { description: "New sessions pick it up." });
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) setConfirm(on ? "on" : "off");
      else toast.error(`Couldn’t update ${t.label}`, { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <motion.div
      layout
      className={cn(
        "flex flex-col gap-2 rounded-xl border px-4 py-3 transition-colors",
        status.enabled ? "border-line bg-panel shadow-soft" : "border-dashed border-line",
        warn && "border-warn/40",
      )}
    >
      <div className="flex items-center gap-2.5">
        <AgentDot target={status.target} muted={!status.enabled} size={9} />
        <span className={cn("flex-1 text-body font-medium", !status.enabled && "text-ink-2")}>{t.label}</span>
        {busy && <Loader2 size={13} className="animate-spin text-ink-3" />}
        <Switch
          checked={status.enabled}
          onChange={(v) => set(v)}
          disabled={busy}
          title={status.enabled ? `Remove from ${t.label}` : `Install in ${t.label}`}
        />
      </div>
      {status.places?.length ? (
        <div className="flex flex-col gap-0.5" title={status.places.map((p) => p.path).join("\n")}>
          {status.places.slice(0, 3).map((p) => (
            <div
              key={p.path}
              className={cn(
                "truncate font-mono text-meta",
                p.state !== "synced" && status.enabled ? "text-warn" : "text-ink-3",
              )}
            >
              {tilde(p.path)}
            </div>
          ))}
          {status.places.length > 3 && <div className="text-meta text-ink-3">and {status.places.length - 3} more</div>}
        </div>
      ) : (
        <div className="truncate font-mono text-meta text-ink-3" title={status.path}>
          {tilde(status.path)}
        </div>
      )}
      <div className={cn("flex items-center gap-1.5 text-meta", warn ? "text-warn" : "text-ink-3")}>
        {status.state === "synced" && <Check size={12} className="text-ok" />}
        {stateText[status.state]}
        {status.state === "synced" && <span className="text-ink-3">· new sessions load it</span>}
      </div>
      {status.error && <div className="text-meta leading-snug text-danger">{status.error}</div>}
      <AnimatePresence initial={false}>
        {confirm && (
          <motion.div
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            className="overflow-hidden"
          >
            <div className="flex flex-wrap items-center gap-2 rounded-lg bg-warn-soft px-3 py-2 text-meta">
              <span className="flex-1 leading-snug">
                {confirm === "on"
                  ? "A different copy is already there. Replace it with this one?"
                  : "That copy was edited outside agent-hub. Delete it anyway?"}
              </span>
              <Button size="sm" variant="ghost" onClick={() => setConfirm(null)}>
                Cancel
              </Button>
              <Button size="sm" variant="primary" onClick={() => set(confirm === "on", true)}>
                {confirm === "on" ? "Replace" : "Delete"}
              </Button>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </motion.div>
  );
}

function DiskBanner({ item, status, onDone }: { item: Item; status: TargetStatus; onDone: (it: Item) => void }) {
  const [busy, setBusy] = useState<null | "adopt" | "overwrite">(null);
  const label = targetInfo[status.target].label;
  const run = async (what: "adopt" | "overwrite") => {
    setBusy(what);
    try {
      const it =
        what === "adopt"
          ? await api.adopt(item.kind, item.name, status.target)
          : await api.setTarget(item.kind, item.name, status.target, true, true);
      onDone(it);
      toast.success(what === "adopt" ? `Took ${label}’s version` : `Rewrote ${label}’s copy`);
    } catch (e) {
      toast.error("Couldn’t resolve it", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(null);
    }
  };
  return (
    <Banner show>
      <span className="flex-1">
        <b className="font-semibold">{label}</b>’s copy was edited outside agent-hub, so changes here aren’t written to
        it. Which one should win?
      </span>
      <Button
        size="sm"
        onClick={() => run("adopt")}
        disabled={!!busy || (item.kind === "agent" && status.target === "codex")}
      >
        {busy === "adopt" && <Loader2 size={14} className="animate-spin" />}
        Use {label}’s
      </Button>
      <Button size="sm" variant="primary" onClick={() => run("overwrite")} disabled={!!busy}>
        {busy === "overwrite" && <Loader2 size={14} className="animate-spin" />}
        Keep agent-hub’s
      </Button>
    </Banner>
  );
}

// ---- a skill's other files ----

function FileTabs({
  item,
  tab,
  onTab,
  onNewFile,
}: {
  item: Item;
  tab: string;
  onTab: (t: string) => void;
  onNewFile: (path: string) => void;
}) {
  const applyItem = useApplyItem();
  const [adding, setAdding] = useState(false);
  const [path, setPath] = useState("");

  const add = async () => {
    const p = path.trim().replace(/^\/+/, "");
    if (!p) return setAdding(false);
    try {
      const exec = /\.(sh|bash|zsh|py|rb|pl)$/.test(p);
      applyItem(await api.putFile(item.kind, item.name, p, { content: "", exec, version: item.version }));
      setAdding(false);
      setPath("");
      onNewFile(p);
    } catch (e) {
      toast.error("Couldn’t add the file", { description: e instanceof Error ? e.message : String(e) });
    }
  };

  const tabs = [{ path: MAIN, label: "SKILL.md" }, ...item.files.map((f) => ({ path: f.path, label: f.path }))];
  return (
    <div className="flex h-10 shrink-0 items-center gap-1 overflow-x-auto border-b border-line px-3">
      {tabs.map((t) => {
        const active = t.path === tab;
        const isMd = t.path === MAIN || t.path.endsWith(".md");
        const FileIcon = isMd ? FileText : FileCode2;
        return (
          <button
            key={t.path || "main"}
            onClick={() => onTab(t.path)}
            className={cn(
              "relative flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2.5 font-mono text-meta transition-colors",
              active ? "text-ink" : "text-ink-3 hover:bg-hover hover:text-ink-2",
            )}
          >
            {active && (
              <motion.span
                layoutId="file-tab"
                className="absolute inset-0 rounded-md bg-raised ring-1 ring-line"
                transition={{ type: "spring", bounce: 0.15, duration: 0.3 }}
              />
            )}
            <FileIcon size={13} className="relative" />
            <span className="relative">{t.label}</span>
          </button>
        );
      })}
      {adding ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void add();
          }}
          className="flex h-7 touch:h-10 items-center gap-1 rounded-md border border-accent/50 px-2"
        >
          <input
            autoFocus
            value={path}
            onChange={(e) => setPath(e.target.value)}
            onKeyDown={(e) => e.key === "Escape" && setAdding(false)}
            onBlur={() => !path && setAdding(false)}
            placeholder="scripts/run.sh"
            className="w-40 bg-transparent font-mono text-meta outline-none placeholder:text-ink-3"
          />
          <button
            type="submit"
            aria-label="Add file"
            className="grid touch:size-10 place-items-center text-ink-3 hover:text-ink"
          >
            <Check size={14} />
          </button>
        </form>
      ) : (
        <button
          onClick={() => setAdding(true)}
          title="Add a file to this skill"
          className="flex h-7 touch:h-10 shrink-0 items-center gap-1 rounded-md px-2 text-meta text-ink-3 transition-colors hover:bg-hover hover:text-ink-2"
        >
          <FilePlus2 size={13} /> Add file
        </button>
      )}
    </div>
  );
}

type FileVer = LibFile & { version: number };

function FileDoc({
  item,
  path,
  mode,
  vim,
  leave,
  handle,
  onState,
  onDeleted,
}: {
  item: Item;
  path: string;
  mode: Mode;
  vim: boolean;
  leave: () => void;
  handle: React.MutableRefObject<DocHandle | null>;
  onState: (s: SaveState) => void;
  onDeleted: () => void;
}) {
  const qc = useQueryClient();
  const applyItem = useApplyItem();
  const file = useLibFile(item.kind, item.name, path);
  // The version is the item's: any change to the skill bumps it.
  const server = useMemo<FileVer | undefined>(
    () => (file.data ? { ...file.data, version: item.version } : undefined),
    [file.data, item.version],
  );
  const lastConflict = useRef<FileVer | null>(null);

  const doc = useDraft<FileVer, { content: string }>({
    server,
    empty: { content: "" },
    resetKey: `${item.kind}/${item.name}/${path}`,
    toDraft: (f) => ({ content: f.content }),
    same: (a, b) => a.content === b.content,
    persist: async (d, b) => {
      const put = (version: number) =>
        api.putFile(item.kind, item.name, path, { content: d.content, exec: b!.exec, version });
      let it: Item;
      try {
        it = await put(b!.version);
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 409)) throw e;
        // Something else in the skill changed; if not this file, save on top.
        const [current, now] = await Promise.all([
          api.item(item.kind, item.name),
          api.file(item.kind, item.name, path),
        ]);
        if (now.content !== b!.content) {
          lastConflict.current = { ...now, version: current.version };
          throw e;
        }
        it = await put(current.version);
      }
      const saved: FileVer = { ...b!, content: d.content, size: d.content.length, version: it.version };
      qc.setQueryData(keys.file(item.kind, item.name, path), { ...saved });
      applyItem(it);
      return saved;
    },
    conflictOf: () => lastConflict.current,
  });

  handle.current = doc;
  useEffect(() => onState(doc.state), [doc.state, onState]);
  useEffect(() => () => void (handle.current = null), [handle]);

  const remove = async () => {
    try {
      applyItem(await api.deleteFile(item.kind, item.name, path, item.version));
      toast(`Deleted ${path}`);
      onDeleted();
    } catch (e) {
      toast.error("Couldn’t delete the file", { description: e instanceof Error ? e.message : String(e) });
    }
  };

  const info = item.files.find((f) => f.path === path);
  const header = (
    <div className="flex min-h-9 shrink-0 flex-wrap items-center gap-2 border-b border-line px-5 text-meta text-ink-3">
      <span className="truncate font-mono text-ink-2" title={path}>
        {path}
      </span>
      {info && <span className="tabular-nums">{formatSize(info.size)}</span>}
      {info?.exec && <span className="rounded bg-raised px-1.5 font-mono text-micro">executable</span>}
      <span className="flex-1" />
      <ConfirmButton
        key={path}
        icon={<Trash2 size={14} />}
        onConfirm={remove}
        label=""
        aria-label={`Delete file ${path}`}
        confirmLabel="Delete file?"
      />
    </div>
  );

  if (file.isError && !server) return <LoadError what="this file" retry={() => file.refetch()} />;
  if (file.isLoading || !server) return <DocSkeleton />;
  if (!server.text) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        {header}
        <div className="flex flex-1 items-center justify-center text-body text-ink-3">
          Binary file. It is installed as is, and can’t be edited here.
        </div>
      </div>
    );
  }

  const isMd = path.endsWith(".md");
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {header}
      <ConflictBanner show={doc.state === "conflict"} who="Someone" what="file" onResolve={doc.resolve} />
      {mode === "read" ? (
        <div className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-[860px] px-8 pt-8 pb-32">
            {isMd ? <Markdown source={doc.draft.content} /> : <Markdown source={fence(path, doc.draft.content)} />}
          </div>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="flex min-h-0 flex-1 flex-col @[680px]/document:flex-row">
            <div className={cn("min-w-0", mode === "split" && isMd ? "w-1/2 border-r border-line" : "flex-1")}>
              <Suspense fallback={null}>
                <Editor
                  value={doc.draft.content}
                  onChange={(content) => doc.edit({ content })}
                  onSave={() => void doc.save()}
                  onEscape={leave}
                  vimMode={vim}
                  autoFocus
                  filename={path}
                  placeholder={isMd ? undefined : "Empty file"}
                />
              </Suspense>
            </div>
            {mode === "split" && isMd && (
              <div className="min-h-0 min-w-0 flex-1 overflow-y-auto bg-bg/40">
                <div className="mx-auto max-w-[680px] px-5 pt-5 pb-[40vh]">
                  <Markdown source={doc.draft.content} className="prose-sm" />
                </div>
              </div>
            )}
          </div>
          <EditorFooter vim={vim}>
            <span className="tabular-nums">{doc.draft.content.split("\n").length} lines</span>
          </EditorFooter>
        </div>
      )}
    </div>
  );
}

const fenceLang: Record<string, string> = {
  sh: "bash",
  bash: "bash",
  zsh: "bash",
  py: "python",
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  ts: "typescript",
  tsx: "tsx",
  json: "json",
  yaml: "yaml",
  yml: "yaml",
  toml: "toml",
  go: "go",
  rb: "ruby",
  sql: "sql",
  html: "html",
  css: "css",
};

/** Shows a code file through the Markdown renderer, for highlighting and the copy button. */
function fence(path: string, content: string) {
  const ext = path.split(".").pop()?.toLowerCase() ?? "";
  let ticks = "```";
  while (content.includes(ticks)) ticks += "`";
  return `${ticks}${fenceLang[ext] ?? ""}\n${content}\n${ticks}`;
}

function formatSize(n: number) {
  return n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`;
}

function NotFound({ kind }: { kind: Kind }) {
  const navigate = useNavigate();
  const info = kindInfo[kind];
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 p-5 text-center">
      <p className="text-[15px] font-medium">This {info.one} doesn’t exist</p>
      <p className="text-body text-ink-3">It may have been deleted.</p>
      <Button onClick={() => navigate(info.path)}>Back to {info.title.toLowerCase()}</Button>
    </div>
  );
}

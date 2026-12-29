// Parts of a skill or agent page around its text: the suggestions waiting for
// it, its history, and how it behaves in each agent.
import { useMemo, useState } from "react";
import { Link } from "react-router";
import { toast } from "sonner";
import { useQuery } from "@tanstack/react-query";
import { History, Lightbulb, Loader2, RotateCcw } from "lucide-react";
import { api, ApiError, type Item, type VersionRef } from "../lib/api";
import { useHistory, useProposals } from "../lib/queries";
import { cn, relTime, sourceInfo } from "../lib/util";
import { Button, SourceAvatar, Switch } from "../components/ui";
import { Sheet } from "../components/Sheet";
import { Diff } from "../components/Diff";
import { AgentDot, kindInfo } from "./LibraryPage";

export function SuggestionBanner({ item }: { item: Item }) {
  const proposals = useProposals();
  const mine = (proposals.data ?? []).filter((p) => p.kind === item.kind && p.name === item.name);
  if (!mine.length) return null;
  const who = [...new Set(mine.map((p) => sourceInfo(p.source).label))].join(" and ");
  return (
    <Link
      to={`/suggestions?item=${item.kind}/${item.name}`}
      className="flex items-center gap-2.5 border-b border-line bg-accent-soft/60 px-5 py-2 text-body transition-colors hover:bg-accent-soft"
    >
      <Lightbulb size={14} className="text-accent" />
      <span className="flex-1">
        {who} suggested {mine.length === 1 ? "an improvement" : `${mine.length} improvements`} to this{" "}
        {kindInfo[item.kind].one}.
      </span>
      <span className="font-medium text-accent-ink">Review</span>
    </Link>
  );
}

export function HistoryButton({ onClick }: { onClick: () => void }) {
  return (
    <Button variant="ghost" size="sm" onClick={onClick} title="History">
      <History size={14} />
    </Button>
  );
}

/** Every saved version, each one a diff against the one before, and a way back. */
export function HistorySheet({
  item,
  open,
  onClose,
  onRestored,
}: {
  item: Item;
  open: boolean;
  onClose: () => void;
  onRestored: (it: Item) => void;
}) {
  const history = useHistory(item.kind, item.name, open);
  const list = history.data ?? [];
  const [picked, setPicked] = useState<number | null>(null);
  const selected = picked ?? list[0]?.version ?? null;
  const index = list.findIndex((v) => v.version === selected);
  const previous = index >= 0 ? list[index + 1] : undefined;

  return (
    <Sheet
      open={open}
      onClose={onClose}
      width={880}
      title="History"
      subtitle={`Each save of ${item.kind === "skill" ? "/" : ""}${item.name}, by whoever made it. Restoring adds a new version, so nothing is lost.`}
    >
      <div className="flex h-full min-h-0">
        <ol className="w-60 shrink-0 overflow-y-auto border-r border-line p-2">
          {history.isLoading && <li className="m-2 h-16 animate-pulse rounded-lg bg-raised" />}
          {list.map((v) => (
            <li key={v.version}>
              <button
                onClick={() => setPicked(v.version)}
                className={cn(
                  "flex w-full items-start gap-2.5 rounded-lg px-2.5 py-2 text-left transition-colors",
                  v.version === selected ? "bg-active" : "hover:bg-hover",
                )}
              >
                <SourceAvatar source={v.source} size={18} />
                <span className="min-w-0 flex-1">
                  <span className="flex items-baseline justify-between gap-2 text-meta font-medium">
                    v{v.version}
                    <span className="text-micro font-normal text-ink-3">{relTime(v.at)}</span>
                  </span>
                  <span className="line-clamp-2 text-meta text-ink-3">{v.note || sourceInfo(v.source).label}</span>
                </span>
              </button>
            </li>
          ))}
        </ol>
        <div className="min-w-0 flex-1 overflow-y-auto p-5">
          {selected !== null && (
            <VersionDiff
              item={item}
              version={selected}
              previous={previous}
              current={item.version}
              onRestored={onRestored}
            />
          )}
        </div>
      </div>
    </Sheet>
  );
}

function VersionDiff({
  item,
  version,
  previous,
  current,
  onRestored,
}: {
  item: Item;
  version: number;
  previous?: VersionRef;
  current: number;
  onRestored: (it: Item) => void;
}) {
  const snap = useQuery({
    queryKey: ["history", item.kind, item.name, version],
    queryFn: () => api.snapshot(item.kind, item.name, version),
    staleTime: Infinity,
  });
  const prev = useQuery({
    queryKey: ["history", item.kind, item.name, previous?.version],
    queryFn: () => api.snapshot(item.kind, item.name, previous!.version),
    enabled: !!previous,
    staleTime: Infinity,
  });
  const [busy, setBusy] = useState(false);

  const files = useMemo(() => {
    const decode = (b64: string) => {
      try {
        return new TextDecoder().decode(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)));
      } catch {
        return "(binary)";
      }
    };
    const a = new Map((prev.data?.files ?? []).map((f) => [f.path, decode(f.content)]));
    const b = new Map((snap.data?.files ?? []).map((f) => [f.path, decode(f.content)]));
    return [...new Set([...a.keys(), ...b.keys()])]
      .filter((p) => a.get(p) !== b.get(p))
      .map((p) => ({ path: p, before: a.get(p) ?? "", after: b.get(p) ?? "" }));
  }, [snap.data, prev.data]);

  const restore = async () => {
    setBusy(true);
    try {
      const it = await api.restore(item.kind, item.name, version, current);
      onRestored(it);
      toast.success(`Restored v${version}`, { description: `Saved as v${it.version}.` });
    } catch (e) {
      const msg =
        e instanceof ApiError && e.status === 409
          ? "It changed meanwhile; try again."
          : e instanceof Error
            ? e.message
            : String(e);
      toast.error("Couldn’t restore", { description: msg });
    } finally {
      setBusy(false);
    }
  };

  if (!snap.data || (previous && !prev.data)) return <div className="h-40 animate-pulse rounded-xl bg-raised" />;
  const s = snap.data;
  const p = prev.data;
  const label = item.kind === "skill" ? "SKILL.md" : `${item.name}.md`;
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-3">
        <div className="min-w-0 flex-1 text-body text-ink-2">
          <b className="text-ink">v{s.version}</b> by {sourceInfo(s.source).label}
          {s.note && <span className="text-ink-3"> · {s.note}</span>}
          {!p && <span className="text-ink-3"> · the first version kept</span>}
        </div>
        {version !== current && (
          <Button size="sm" onClick={restore} disabled={busy}>
            {busy ? <Loader2 size={13} className="animate-spin" /> : <RotateCcw size={13} />} Restore this version
          </Button>
        )}
      </div>
      {p ? (
        <>
          {p.description !== s.description && <Diff label="description" before={p.description} after={s.description} />}
          {p.extra !== s.extra && <Diff label="frontmatter" before={p.extra} after={s.extra} />}
          {p.body !== s.body && <Diff label={label} before={p.body} after={s.body} />}
          {files.map((f) => (
            <Diff key={f.path} label={f.path} before={f.before} after={f.after} />
          ))}
          {p.description === s.description && p.extra === s.extra && p.body === s.body && files.length === 0 && (
            <p className="text-body text-ink-3">Same content as the version before.</p>
          )}
        </>
      ) : (
        <Diff label={label} before="" after={s.body} />
      )}
    </div>
  );
}

// ---- behaviour ----

const manualKey = "disable-model-invocation";

export function isManual(extra: string) {
  return new RegExp(`^${manualKey}:\\s*true\\s*$`, "m").test(extra);
}

export function setManual(extra: string, on: boolean) {
  const rest = extra
    .split("\n")
    .filter((l) => !l.startsWith(`${manualKey}:`))
    .join("\n")
    .trim();
  return on ? `${rest ? rest + "\n" : ""}${manualKey}: true` : rest;
}

/** Skill: whether agents may pick it themselves. Agent: what Codex gets. */
export function BehaviourPanel({
  item,
  extra,
  onExtra,
}: {
  item: Item;
  extra: string;
  onExtra: (extra: string) => void;
}) {
  if (item.kind === "skill") {
    const manual = isManual(extra);
    return (
      <div className="mt-3 flex items-center gap-3 rounded-xl border border-line px-4 py-3">
        <div className="min-w-0 flex-1">
          <div className="text-body font-medium">Only when I call it</div>
          <div className="text-meta text-ink-3">
            {manual
              ? `Agents won't use it on their own. Call it with /${item.name} in Claude Code or $${item.name} in Codex.`
              : "Agents use it whenever the description fits the task."}
          </div>
        </div>
        <Switch checked={manual} onChange={(on) => onExtra(setManual(extra, on))} />
      </div>
    );
  }
  return <CodexNote extra={extra} />;
}

function CodexNote({ extra }: { extra: string }) {
  const model = /^model:\s*(\S+)/m.exec(extra)?.[1];
  const tools = /^tools:/m.test(extra);
  const explicit = /^codex:/m.test(extra);
  const effort = { opus: "high", sonnet: "medium", haiku: "low" }[model ?? ""];
  if (!model && !tools && !explicit) return null;
  return (
    <div className="mt-3 flex gap-3 rounded-xl border border-line px-4 py-3 text-meta leading-relaxed text-ink-2">
      <AgentDot target="codex" />
      <div>
        <span className="font-medium text-ink">In Codex</span>{" "}
        {explicit ? (
          <>
            it uses the settings in the <code className="font-mono">codex:</code> block of the frontmatter.
          </>
        ) : (
          <>
            {effort && (
              <>
                <code className="font-mono">model: {model}</code> becomes reasoning effort <b>{effort}</b>
                {tools ? "; " : "."}
              </>
            )}
            {tools && (
              <>
                a <code className="font-mono">tools</code> list without editing tools makes it read-only.
              </>
            )}{" "}
            Add a <code className="font-mono">codex:</code> block (for example{" "}
            <code className="font-mono">model: gpt-5-codex</code>) to choose yourself.
          </>
        )}
      </div>
    </div>
  );
}

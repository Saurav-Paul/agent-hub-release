import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Check, Loader2, X } from "lucide-react";
import { api, type Proposal, type Target } from "../lib/api";
import { keys, useCaptures, useProposals } from "../lib/queries";
import { cn, relTime, sourceInfo } from "../lib/util";
import { EmptyState, StateGate } from "../components/states";
import { Button, SourceAvatar, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { Diff } from "../components/Diff";
import { Markdown } from "../components/Markdown";
import { AgentDot, kindInfo, targetInfo } from "./LibraryPage";
import { CaptureCard } from "./CaptureCard";

export function SuggestionsPage() {
  const proposals = useProposals();
  const captures = useCaptures();
  const [params, setParams] = useSearchParams();
  const only = params.get("item"); // kind/name
  const capture = params.get("capture");
  const list = capture ? [] : (proposals.data ?? []).filter((p) => !only || `${p.kind}/${p.name}` === only);
  const kept = only ? [] : (captures.data ?? []).filter((c) => !capture || String(c.id) === capture);

  return (
    <main className="flex min-w-0 flex-1 flex-col overflow-y-auto bg-panel">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="Suggestions"
          description="Notes and memories found in your finished sessions, and fixes your agents propose to skills and agents. Nothing is saved or changed until you accept it."
          actions={
            (only || capture) && (
              <Button size="sm" variant="ghost" onClick={() => setParams({})}>
                <X size={14} /> Show all
              </Button>
            )
          }
        />

        <div className="mt-8 flex flex-col gap-5">
          {!only && (
            <StateGate query={captures} what="drafts">
              {kept.length > 0 && (
                <h2 className="-mb-1 px-1 text-meta font-medium tracking-wide text-ink-3 uppercase">
                  {capture ? "Review draft" : `From sessions and rooms · ${kept.length}`}
                </h2>
              )}
              <AnimatePresence initial={false}>
                {kept.map((c) => (
                  <CaptureCard key={`c${c.id}`} c={c} />
                ))}
              </AnimatePresence>
            </StateGate>
          )}
          {!capture && (
            <StateGate query={proposals} what="skill and agent suggestions">
              {kept.length > 0 && list.length > 0 && (
                <h2 className="-mb-1 mt-4 px-1 text-meta font-medium tracking-wide text-ink-3 uppercase">
                  Skills and agents · {list.length}
                </h2>
              )}
              <AnimatePresence initial={false}>
                {list.map((p) => (
                  <SuggestionCard key={p.id} p={p} />
                ))}
              </AnimatePresence>
            </StateGate>
          )}
          {(only || captures.data) &&
            (capture || proposals.data) &&
            !kept.length &&
            !list.length &&
            (capture || only ? (
              <EmptyState title="This suggestion is no longer waiting for review." />
            ) : (
              <EmptyState
                title="Nothing to review"
                hint="Draft notes, memories and suggested fixes from your agents will appear here."
              />
            ))}
        </div>
      </div>
    </main>
  );
}

function SuggestionCard({ p }: { p: Proposal }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState<null | "accept" | "dismiss">(null);
  const [targets, setTargets] = useState<Record<Target, boolean>>({ claude: true, codex: true });
  const info = kindInfo[p.kind];
  const who = sourceInfo(p.source).label;

  const decide = async (what: "accept" | "dismiss") => {
    setBusy(what);
    try {
      if (what === "accept") {
        await api.accept(
          p.id,
          (Object.keys(targets) as Target[]).filter((t) => targets[t]),
        );
        toast.success(p.new ? `Created ${p.name}` : `Updated ${p.name}`, {
          description: "Installed wherever it is switched on. Undo it from its history.",
        });
      } else {
        await api.dismiss(p.id);
      }
      qc.setQueryData<Proposal[]>(keys.proposals, (l) => l?.filter((x) => x.id !== p.id));
      qc.invalidateQueries({ queryKey: ["library"] });
    } catch (e) {
      toast.error("Couldn’t do that", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(null);
    }
  };

  const descChanged = p.before && p.after && p.before.description !== p.after.description;
  const files = Object.keys(p.after?.files ?? {});

  return (
    <motion.article
      layout
      initial={{ opacity: 0, y: 8 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0, marginBottom: -20 }}
      transition={{ type: "spring", bounce: 0, duration: 0.4 }}
      className="overflow-hidden rounded-2xl border border-line bg-panel shadow-soft"
    >
      <header className="flex items-center gap-3 px-5 pt-4">
        <SourceAvatar source={p.source} size={22} />
        <div className="min-w-0 flex-1 text-body">
          <span className="font-semibold">{who}</span>{" "}
          <span className="text-ink-2">{p.new ? `suggests a new ${info.one}` : "suggests a change to"}</span>{" "}
          {p.new ? (
            <span className="font-mono font-medium">
              {p.kind === "skill" && "/"}
              {p.name}
            </span>
          ) : (
            <Link to={`${info.path}/${p.name}`} className="font-mono font-medium text-accent-ink hover:underline">
              {p.kind === "skill" && "/"}
              {p.name}
            </Link>
          )}
        </div>
        <span className="text-meta text-ink-3">{relTime(p.created_at)}</span>
      </header>

      <blockquote className="mx-5 mt-3 rounded-lg border-l-2 border-accent bg-accent-soft/50 px-3.5 py-2.5 text-body leading-relaxed text-ink">
        {p.reason}
      </blockquote>

      <div className="flex flex-col gap-3 px-5 pt-4">
        {p.error && (
          <div className="flex items-start gap-2 rounded-lg bg-warn-soft px-3 py-2.5 text-body">
            <AlertTriangle size={14} className="mt-0.5 shrink-0 text-warn" />
            <span>This can’t be applied any more: {p.error}. Dismiss it, or ask the agent again.</span>
          </div>
        )}
        {p.new && p.after && (
          <>
            <p className="text-body text-ink-2">{p.after.description}</p>
            <div className="max-h-96 overflow-y-auto rounded-xl border border-line px-5 py-4">
              <Markdown source={p.after.body} className="prose-sm" />
            </div>
          </>
        )}
        {!p.new && descChanged && (
          <Diff label="description" before={p.before!.description} after={p.after!.description} />
        )}
        {!p.new && p.before && p.after && p.before.body !== p.after.body && (
          <Diff label={p.kind === "skill" ? "SKILL.md" : `${p.name}.md`} before={p.before.body} after={p.after.body} />
        )}
        {files.map((f) => (
          <Diff
            key={f}
            label={p.before?.files?.[f] ? f : `${f} (new file)`}
            before={p.before?.files?.[f] ?? ""}
            after={p.after!.files![f]}
          />
        ))}
      </div>

      <footer className="mt-4 flex items-center gap-2 border-t border-line px-5 py-3">
        {p.new && (
          <div className="flex items-center gap-1.5">
            <span className="mr-1 text-meta text-ink-3">Install in</span>
            {(["claude", "codex"] as const).map((t) => (
              <button
                key={t}
                onClick={() => setTargets((x) => ({ ...x, [t]: !x[t] }))}
                className={cn(
                  "flex h-7 items-center gap-1.5 rounded-md border px-2 text-meta transition-all",
                  targets[t] ? "border-accent/50 bg-accent-soft text-ink" : "border-line text-ink-3",
                )}
              >
                <AgentDot target={t} muted={!targets[t]} />
                {targetInfo[t].label}
              </button>
            ))}
          </div>
        )}
        <span className="flex-1" />
        <Button variant="ghost" onClick={() => decide("dismiss")} disabled={!!busy}>
          {busy === "dismiss" ? <Loader2 size={14} className="animate-spin" /> : <X size={14} />}
          Dismiss
        </Button>
        <Button variant="primary" onClick={() => decide("accept")} disabled={!!busy || !!p.error}>
          {busy === "accept" ? <Loader2 size={14} className="animate-spin" /> : <Check size={14} />}
          {p.new ? `Create ${info.one}` : "Accept"}
        </Button>
      </footer>
    </motion.article>
  );
}

import { useState } from "react";
import { Link } from "react-router";
import { motion } from "motion/react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { Brain, Check, FileText, Folder, Globe, Loader2, Pencil, X } from "lucide-react";
import { api, MEMORY_TYPES, type Capture, type MemoryType } from "../lib/api";
import { keys } from "../lib/queries";
import { cn, relTime, sourceInfo, tilde } from "../lib/util";
import { Button, Segmented, SourceAvatar, TagInput } from "../components/ui";
import { Markdown } from "../components/Markdown";
import { TypeChip, typeInfo } from "./MemoryPage";

const field =
  "w-full rounded-lg border border-line bg-bg px-3 text-body outline-none transition-colors placeholder:text-ink-3/70 focus:border-accent/60";

/** How an agent appears as author, as internal/sessions.Source names it. */
const sourceOf = (agent: Capture["agent"]) => (agent === "codex" ? "codex-mcp-client" : "claude-code");

/** Something a finished session proposes keeping, to keep (as is or edited) or drop. */
export function CaptureCard({ c }: { c: Capture }) {
  const qc = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState({
    title: c.title,
    body: c.body,
    type: (c.type ?? "project") as MemoryType,
    scope: c.scope ?? "project",
    area: c.area ?? "",
    tags: c.tags,
  });
  const [busy, setBusy] = useState<null | "keep" | "drop">(null);
  const who = sourceInfo(sourceOf(c.agent)).label;
  const memory = c.kind === "memory";
  // A note draft from a headless agent may change a note: update_of is slug@version.
  const noteSlug = !memory && c.update_of ? c.update_of.slice(0, c.update_of.lastIndexOf("@")) : "";
  const room = !memory && /^(room|pair)-/.test(c.session);

  const decide = async (what: "keep" | "drop") => {
    setBusy(what);
    try {
      if (what === "keep") {
        const done = await api.acceptCapture(
          c.id,
          editing || draft.scope !== c.scope || draft.type !== c.type ? draft : {},
        );
        toast.success(memory ? (c.update_of ? `Updated ${done.result}` : "Remembered") : "Note saved", {
          description: done.title,
        });
        qc.invalidateQueries({ queryKey: memory ? ["memories"] : ["notes"] });
      } else {
        await api.dismissCapture(c.id);
      }
      qc.setQueryData<Capture[]>(keys.captures, (l) => l?.filter((x) => x.id !== c.id));
    } catch (e) {
      toast.error("Couldn’t do that", { description: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(null);
    }
  };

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
        <SourceAvatar source={sourceOf(c.agent)} size={22} />
        <div className="min-w-0 flex-1">
          <div className="text-body">
            <span className="font-semibold">{who}</span>{" "}
            <span className="text-ink-2">
              {memory
                ? c.update_of
                  ? "suggests correcting a memory"
                  : "suggests remembering"
                : noteSlug
                  ? "suggests changing a note"
                  : "suggests a note"}
            </span>
            {c.update_of && (
              <Link
                to={memory ? "/memory" : `/notes/${encodeURIComponent(noteSlug)}`}
                className="ml-1 font-mono text-meta text-accent-ink hover:underline"
              >
                {memory ? c.update_of : noteSlug}
              </Link>
            )}
          </div>
          <div className="flex items-center gap-1 truncate text-meta text-ink-3" title={c.folder}>
            {memory ? <Brain size={11} /> : <FileText size={11} />}
            {room ? (
              <Link to={`/rooms/${c.session}`} className="text-accent-ink hover:underline">
                {c.session}
              </Link>
            ) : (
              <>After a session in {tilde(c.folder)}</>
            )}{" "}
            · {relTime(c.created_at)}
          </div>
        </div>
      </header>

      <blockquote className="mx-5 mt-3 rounded-lg border-l-2 border-accent bg-accent-soft/50 px-3.5 py-2.5 text-body leading-relaxed text-ink">
        {c.why}
      </blockquote>

      <div className="flex flex-col gap-3 px-5 pt-4">
        {editing ? (
          <>
            <input
              value={draft.title}
              onChange={(e) => setDraft({ ...draft, title: e.target.value })}
              className={cn(field, "h-9 font-medium")}
              placeholder={memory ? "What it says, in one line" : "Title"}
            />
            <textarea
              value={draft.body}
              onChange={(e) => setDraft({ ...draft, body: e.target.value })}
              rows={Math.min(14, Math.max(4, draft.body.split("\n").length + 1))}
              className={cn(field, "py-2 font-mono text-meta leading-relaxed")}
            />
          </>
        ) : (
          <>
            <div className="flex items-start gap-2">
              {memory && <TypeChip type={draft.type} />}
              <p className="text-[14px] leading-snug font-medium">{draft.title}</p>
            </div>
            <div className="max-h-72 overflow-y-auto rounded-xl border border-line px-4 py-3">
              <Markdown source={draft.body} className="prose-sm" />
            </div>
          </>
        )}

        {memory ? (
          <div className="flex flex-wrap items-center gap-2">
            <Segmented
              value={draft.type}
              onChange={(type) => setDraft({ ...draft, type })}
              options={MEMORY_TYPES.map((t) => ({ value: t, label: typeInfo[t].label }))}
            />
            {!c.update_of && (
              <Segmented
                value={draft.scope}
                onChange={(scope) => setDraft({ ...draft, scope })}
                options={[
                  { value: "project", label: <Where icon={<Folder size={12} />} text="This project" /> },
                  { value: "everywhere", label: <Where icon={<Globe size={12} />} text="Everywhere" /> },
                ]}
              />
            )}
          </div>
        ) : (
          editing && (
            <div className="flex flex-wrap items-center gap-2">
              <input
                value={draft.area}
                onChange={(e) => setDraft({ ...draft, area: e.target.value })}
                placeholder="Area"
                className={cn(field, "h-8 w-40")}
              />
              <div className="min-w-[200px] flex-1">
                <TagInput tags={draft.tags} onChange={(tags) => setDraft({ ...draft, tags })} />
              </div>
            </div>
          )
        )}
        {!memory && !editing && (draft.area || draft.tags.length > 0) && (
          <p className="text-meta text-ink-3">
            {draft.area && <>In {draft.area}</>}
            {draft.tags.length > 0 && <> · {draft.tags.map((t) => `#${t}`).join(" ")}</>}
          </p>
        )}
      </div>

      <footer className="mt-4 flex flex-wrap items-center gap-2 border-t border-line px-5 py-3">
        <Button variant="ghost" onClick={() => setEditing(!editing)} disabled={!!busy}>
          <Pencil size={14} /> {editing ? "Preview" : "Edit"}
        </Button>
        <span className="flex-1" />
        <Button variant="ghost" onClick={() => decide("drop")} disabled={!!busy}>
          {busy === "drop" ? <Loader2 size={14} className="animate-spin" /> : <X size={14} />}
          Dismiss
        </Button>
        <Button
          variant="primary"
          className="max-sm:w-full"
          onClick={() => decide("keep")}
          disabled={!!busy || !draft.title.trim() || !draft.body.trim()}
        >
          {busy === "keep" ? <Loader2 size={14} className="animate-spin" /> : <Check size={14} />}
          {memory ? (c.update_of ? "Update memory" : "Remember") : noteSlug ? "Update note" : "Save note"}
        </Button>
      </footer>
    </motion.article>
  );
}

function Where({ icon, text }: { icon: React.ReactNode; text: string }) {
  return (
    <span className="flex items-center gap-1.5">
      {icon}
      {text}
    </span>
  );
}

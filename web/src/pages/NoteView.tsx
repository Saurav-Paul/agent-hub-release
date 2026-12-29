import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import type { ReactCodeMirrorRef } from "@uiw/react-codemirror";
import { Trash2 } from "lucide-react";
import { api, ApiError, NO_AREA, type Conflict, type Note } from "../lib/api";
import { onHubEvent } from "../lib/live";
import { useApplyNote, useDeleteNote, useNote } from "../lib/queries";
import { useDraft } from "../lib/useDraft";
import { cn, isTyping, relTime, slugify, sourceInfo } from "../lib/util";
import { ConfirmButton } from "../components/states";
import { LoadError } from "../components/ListPane";
import { Markdown } from "../components/Markdown";
import {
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
} from "../components/doc";
import { Button, Kbd, SourceAvatar, Tag, TagInput } from "../components/ui";
import { useFocusMode } from "./focus";
import { NoteLinksPanel, addRelatedLink } from "./NoteLinks";
import { EditorImages, RemovedImage } from "./NoteImages";
import { ImagePicker } from "../components/ImagePicker";
import { insertAt, uploadImages, type NoteImage } from "../lib/images";
import { AreaPicker } from "../components/AreaPicker";

type Draft = { title: string; body: string; tags: string[]; area: string };

const emptyDraft: Draft = { title: "", body: "", tags: [], area: "" };
const sameDraft = (a: Draft, b: Draft) =>
  a.title === b.title && a.body === b.body && a.tags.join() === b.tags.join() && a.area === b.area;
export function NoteView() {
  const { slug: routeSlug } = useParams();
  const [searchParams] = useSearchParams();
  const seedTitle = searchParams.get("title") ?? "";
  // A note started while viewing an area goes into that area.
  const seedArea = searchParams.get("area") ?? "";
  const isNew = routeSlug === "new";
  const navigate = useNavigate();
  const applyNote = useApplyNote();
  const del = useDeleteNote();

  // The slug of the note being edited. A new note gets one on first save and
  // keeps this component (and the cursor) while the URL catches up.
  const [slug, setSlug] = useState<string | undefined>(isNew ? undefined : routeSlug);
  const [docKey, setDocKey] = useState(routeSlug ?? "");
  const createdRef = useRef<string | null>(null);
  const query = useNote(slug);

  const { mode, setMode, lastMode, reset: resetMode } = useEditMode(isNew ? "last" : "read");
  const [vimMode, setVimMode] = useVim();
  const [focus, setFocus] = useFocusMode();
  const [removed, setRemoved] = useState<NoteImage | null>(null);
  const previewRef = useRef<HTMLDivElement>(null);
  const editorRef = useRef<ReactCodeMirrorRef>(null);
  const [uploading, setUploading] = useState(false);
  async function attach(files: File[]) {
    const view = editorRef.current?.view;
    if (!view) return;
    setUploading(true);
    const md = await uploadImages(files);
    setUploading(false);
    if (!md || editorRef.current?.view !== view) return;
    const { head } = view.state.selection.main;
    insertAt(view, head, head, md);
  }

  const { draft, edit, base, state, conflict, save, resolve, saving } = useDraft<Note, Draft>({
    server: query.data,
    empty: { ...emptyDraft, title: seedTitle, area: seedArea === NO_AREA ? "" : seedArea },
    resetKey: docKey,
    toDraft: (n) => ({ title: n.title, body: n.body, tags: n.tags, area: n.area }),
    same: sameDraft,
    canSave: (d) => !!d.title.trim(), // a note needs a title before it can exist
    persist: async (d, b) => {
      let saved: Note;
      if (!b) {
        // First save: pick a free slug from the title.
        const root = slugify(d.title);
        for (let attempt = 0; ; attempt++) {
          const candidate = attempt ? `${root}-${attempt + 1}` : root;
          try {
            saved = await api.createNote({ slug: candidate, ...d });
            break;
          } catch (e) {
            if (e instanceof ApiError && e.status === 409 && attempt < 20) continue;
            throw e;
          }
        }
        createdRef.current = saved.slug;
        setSlug(saved.slug);
        navigate(`/notes/${saved.slug}`, { replace: true });
      } else {
        saved = await api.updateNote(b.slug, { ...d, version: b.version });
      }
      applyNote(saved);
      return saved;
    },
    conflictOf: (e) => (e instanceof ApiError && e.status === 409 ? (e.data as Conflict).current : null),
  });

  // Route changed to another note: start over, unless it is the URL of the
  // note this view just created.
  useEffect(() => {
    if (routeSlug === createdRef.current) return;
    createdRef.current = null;
    setSlug(isNew ? undefined : routeSlug);
    setDocKey(routeSlug ?? "");
    setRemoved(null);
    resetMode(isNew ? "last" : "read");
  }, [routeSlug, isNew, resetMode]);

  // Changes from elsewhere: refresh a clean note in place; a deleted note closes.
  useEffect(
    () =>
      onHubEvent((e) => {
        if (!slug || e.key !== slug) return;
        if (e.type === "note.deleted" && e.source !== "web") {
          toast(`${sourceInfo(e.source).label} deleted this note`);
          navigate("/notes");
        } else if (e.type === "note.saved" && !saving.current) {
          query.refetch();
        }
      }),
    [slug, navigate, query, saving],
  );

  const removeImage = useCallback(
    (image: NoteImage) => {
      const { start, end } = image;
      edit({ body: draft.body.slice(0, start) + draft.body.slice(end) });
      setRemoved(image);
      if (state !== "conflict") setTimeout(() => void save(), 0);
    },
    [draft.body, edit, save, state],
  );

  const remove = async () => {
    if (!base) return;
    try {
      await del.mutateAsync({ slug: base.slug, version: base.version });
      toast(`Deleted “${base.title}”`);
      navigate("/notes");
    } catch (e) {
      toast.error("Couldn’t delete", { description: e instanceof Error ? e.message : String(e) });
    }
  };

  // Keyboard: e = edit, ⌘S = save now, ⌘. = focus mode.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) =>
      docKeys(
        e,
        { save, toggleFocus: () => setFocus(!focus), edit: mode === "read" ? () => setMode(lastMode) : undefined },
        isTyping(e),
      );
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [save, mode, lastMode, setMode, focus, setFocus]);

  const syncPreview = useCallback((ratio: number) => {
    const el = previewRef.current;
    if (el) el.scrollTop = ratio * (el.scrollHeight - el.clientHeight);
  }, []);
  const leaveEditor = useCallback(() => {
    save();
    setMode("read");
  }, [save, setMode]);

  if (!isNew && query.isError && !base) {
    if (!(query.error instanceof ApiError && query.error.status === 404))
      return (
        <>
          <FocusToggle what="note list" backTo="/notes" />
          <LoadError what="this note" retry={() => query.refetch()} />
        </>
      );
    return <NotFound />;
  }
  if (!isNew && !base && query.isLoading) {
    return <DocSkeleton />;
  }

  const editing = mode !== "read";

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* Toolbar */}
      <div className="@container flex min-h-13 shrink-0 flex-wrap items-center gap-1 border-b border-line px-2 py-2 @lg/document:gap-2 @lg/document:px-3">
        <FocusToggle what="note list" backTo={`/notes?${searchParams}`} />
        <SaveStatus state={state} hint={!draft.title.trim() && state === "dirty" ? "Add a title to save" : undefined} />
        <div className="flex-1" />
        {editing && <EditorImages source={draft.body} onRemove={removeImage} />}
        {editing && <VimToggle on={vimMode} onChange={setVimMode} />}
        <ModeSwitch
          mode={mode}
          onChange={(m) => {
            if (m === "read") save();
            setMode(m);
          }}
        />
        {base && (
          <ConfirmButton
            key={base.slug}
            icon={<Trash2 size={14} />}
            onConfirm={remove}
            label=""
            aria-label="Delete note"
            confirmLabel="Delete?"
            className="ml-auto @sm/document:ml-0 max-sm:[&>svg:not(:only-child)]:hidden"
          />
        )}
      </div>

      <ConflictBanner
        show={state === "conflict" && !!conflict}
        who={sourceInfo(conflict?.updated_by).label}
        what="note"
        onResolve={resolve}
      />

      {removed &&
        state === "saved" &&
        base &&
        base.slug === slug &&
        !base.body.includes("/api/images/" + removed.id) && (
          <RemovedImage key={removed.id} image={removed} onClose={() => setRemoved(null)} />
        )}

      {/* Body */}
      <AnimatePresence mode="wait" initial={false}>
        {mode === "read" ? (
          <motion.div
            key="read"
            initial={{ opacity: 0, y: 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.18 }}
            className="min-h-0 flex-1 overflow-y-auto"
            onDoubleClick={() => setMode(lastMode)}
          >
            <article className="mx-auto max-w-[740px] px-5 pt-6 pb-16 wrap-anywhere @lg/document:px-8 @lg/document:pt-10">
              <h1 className="text-[25px] @lg/document:text-[30px] leading-[1.2] font-bold tracking-[-0.025em] text-balance">
                {draft.title}
              </h1>
              <div className="mt-3 mb-7 flex flex-wrap items-center gap-x-3 gap-y-2 text-body text-ink-3">
                {base && (
                  <span className="flex items-center gap-1.5">
                    <SourceAvatar source={base.updated_by} />
                    {sourceInfo(base.updated_by).label} · {relTime(base.updated_at)}
                  </span>
                )}
                {base && <span className="tabular-nums">v{base.version}</span>}
                <AreaPicker
                  area={draft.area}
                  onChange={(area) => {
                    edit({ area });
                    setTimeout(() => void save(), 0);
                  }}
                />
                {draft.tags.length > 0 && (
                  <span className="flex flex-wrap gap-1">
                    {draft.tags.map((t) => (
                      <Tag key={t} onClick={() => navigate(`/notes?tag=${encodeURIComponent(t)}`)}>
                        {t}
                      </Tag>
                    ))}
                  </span>
                )}
              </div>
              {draft.body.trim() ? (
                <Markdown caseNote={draft.tags.includes("case")} onRemoveImage={removeImage} source={draft.body} />
              ) : (
                <button onClick={() => setMode(lastMode)} className="text-[15px] text-ink-3 hover:text-ink-2">
                  This note is empty. Press <Kbd>E</Kbd> to start writing.
                </button>
              )}
              {slug && (
                <NoteLinksPanel
                  slug={slug}
                  onLink={(target) => {
                    edit({ body: addRelatedLink(draft.body, target) });
                    setTimeout(() => void save(), 0);
                  }}
                />
              )}
              <p className="mt-10 text-center text-meta text-ink-3">
                Double-click or press <Kbd>E</Kbd> to edit
              </p>
            </article>
          </motion.div>
        ) : (
          <motion.div
            key="write"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.15 }}
            className="flex min-h-0 flex-1 flex-col"
          >
            <div className="shrink-0 border-b border-line max-h-[36dvh] overflow-y-auto px-5 @lg/document:px-8 pt-6 pb-3">
              <input
                value={draft.title}
                onChange={(e) => edit({ title: e.target.value })}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === "ArrowDown") {
                    e.preventDefault();
                    editorRef.current?.view?.focus();
                  }
                }}
                autoFocus={isNew}
                placeholder="Untitled"
                className="w-full bg-transparent text-[26px] font-bold tracking-[-0.02em] outline-none placeholder:text-ink-3/60"
              />
              <div className="mt-2 flex flex-wrap items-center gap-2">
                <AreaPicker area={draft.area} onChange={(area) => edit({ area })} />
                <TagInput tags={draft.tags} onChange={(tags) => edit({ tags })} />
              </div>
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
                      pasteImages
                      editorRef={editorRef}
                      value={draft.body}
                      onChange={(body) => edit({ body })}
                      onSave={save}
                      onEscape={leaveEditor}
                      vimMode={vimMode}
                      autoFocus={!isNew}
                      onScroll={mode === "split" ? syncPreview : undefined}
                    />
                  </Suspense>
                </div>
              </div>
              {mode === "split" && (
                <div ref={previewRef} className="min-h-0 min-w-0 flex-1 overflow-y-auto bg-bg/40">
                  <div className="mx-auto max-w-[680px] px-5 pt-5 pb-[40vh]">
                    {draft.body.trim() ? (
                      <Markdown
                        caseNote={draft.tags.includes("case")}
                        onRemoveImage={removeImage}
                        source={draft.body}
                        className="prose-sm"
                      />
                    ) : (
                      <p className="text-body text-ink-3">The preview appears here as you write.</p>
                    )}
                  </div>
                </div>
              )}
            </div>
            <EditorFooter words={wordCount(draft.body)} vim={vimMode}>
              <ImagePicker add={attach} pending={uploading} />
            </EditorFooter>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

function NotFound() {
  const navigate = useNavigate();
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 p-5 text-center">
      <p className="text-[15px] font-medium">This note doesn’t exist</p>
      <p className="text-body text-ink-3">It may have been deleted or renamed.</p>
      <Button onClick={() => navigate("/notes")}>Back to knowledge</Button>
    </div>
  );
}

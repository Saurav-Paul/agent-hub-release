import { useMemo, useRef, useState } from "react";
import { Outlet, useNavigate, useParams, useSearchParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { BookMarked, Check, Pencil, Plus, X } from "lucide-react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { useNotes } from "../lib/queries";
import { api, NO_AREA } from "../lib/api";
import { cn, modKey, relTime } from "../lib/util";
import { EmptyState } from "../components/states";
import { Button, Kbd, SourceAvatar, Tag } from "../components/ui";
import { CaseBadge } from "../components/CaseBadge";
import { ListSkeleton } from "../components/doc";
import { LoadError, ListPane, ListRow, useListKeys, useMinuteTick } from "../components/ListPane";

export function NotesPage() {
  const [params, setParams] = useSearchParams();
  const tag = params.get("tag") ?? undefined;
  const area = params.get("area") ?? undefined;
  const cases = tag === "case";
  const notes = useNotes(tag, area);
  const areaName = area === NO_AREA ? "No area" : area;
  const { slug } = useParams();
  const navigate = useNavigate();
  const [filter, setFilter] = useState("");
  const filterRef = useRef<HTMLInputElement>(null);
  useMinuteTick();

  const visible = useMemo(() => {
    const f = filter.trim().toLowerCase();
    const list = notes.data ?? [];
    if (!f) return list;
    return list.filter(
      (n) =>
        n.title.toLowerCase().includes(f) || n.excerpt.toLowerCase().includes(f) || n.tags.some((t) => t.includes(f)),
    );
  }, [notes.data, filter]);

  const query = params.toString();
  const open = (s: string) => navigate(`/notes/${s}${query ? `?${query}` : ""}`);
  const filterTag = (value?: string) => {
    const next = new URLSearchParams(params);
    if (value) next.set("tag", value);
    else next.delete("tag");
    setParams(next);
  };
  useListKeys(
    visible.map((n) => n.slug),
    slug,
    open,
    filterRef,
    (s) => `note-${s}`,
  );

  return (
    <div className="@container/browser flex min-w-0 flex-1">
      <ListPane
        selected={!!slug}
        title={areaName ?? "Notes"}
        actions={
          <Button
            size="sm"
            variant="primary"
            onClick={() => navigate(`/notes/new${area ? `?area=${encodeURIComponent(area)}` : ""}`)}
            title={area && area !== NO_AREA ? `New note in ${area} (N)` : "New note (N)"}
          >
            <Plus size={14} /> New
          </Button>
        }
        filter={filter}
        setFilter={setFilter}
        filterRef={filterRef}
        placeholder="Filter notes"
        extra={
          <div className="flex flex-wrap items-center gap-2 text-meta text-ink-3">
            <button
              type="button"
              aria-pressed={cases}
              onClick={() => filterTag(cases ? undefined : "case")}
              className={cn(
                "inline-flex touch:min-h-10 items-center gap-1.5 rounded-md border px-2 py-1 font-medium transition-colors",
                cases
                  ? "border-accent/30 bg-accent-soft text-accent-ink"
                  : "border-line bg-panel text-ink-2 hover:bg-hover hover:text-ink",
              )}
            >
              <BookMarked size={13} /> Cases
            </button>
            {area && area !== NO_AREA && <AreaRename area={area} />}
            {tag && !cases && (
              <>
                Tagged
                <Tag active onRemove={() => filterTag()}>
                  {tag}
                </Tag>
              </>
            )}
          </div>
        }
      >
        {notes.isLoading && <ListSkeleton />}
        {notes.isError && <LoadError what={"notes"} retry={() => notes.refetch()} />}
        {notes.isSuccess && visible.length === 0 && (
          <EmptyState
            title={
              filter
                ? `Nothing matches “${filter}”`
                : cases
                  ? area
                    ? "No cases in this area"
                    : "Notes tagged “case” will appear here."
                  : "No notes yet"
            }
          />
        )}
        <AnimatePresence initial={false}>
          {visible.map((n) => (
            <ListRow
              key={n.slug}
              id={`note-${n.slug}`}
              active={n.slug === slug}
              group="note-active"
              onClick={() => open(n.slug)}
            >
              <span className="line-clamp-2 text-[14px] leading-5 font-medium text-ink">{n.title}</span>
              {n.excerpt && <span className="line-clamp-2 text-meta leading-[1.5] text-ink-2">{n.excerpt}</span>}
              <span className="mt-0.5 flex items-center gap-1.5 overflow-hidden">
                <SourceAvatar source={n.updated_by} size={15} />
                {n.tags.includes("case") && <CaseBadge />}
                {n.tags
                  .filter((t) => t !== "case")
                  .slice(0, n.tags.includes("case") ? 2 : 3)
                  .map((t) => (
                    <span key={t} className="truncate text-meta text-ink-3">
                      #{t}
                    </span>
                  ))}
                <span className="ml-auto shrink-0 text-meta text-ink-3">{relTime(n.updated_at)}</span>
              </span>
            </ListRow>
          ))}
        </AnimatePresence>
      </ListPane>

      <main
        className={cn(
          "@container/document min-w-0 flex-1 flex-col overflow-y-auto bg-panel",
          slug ? "flex" : "hidden @[740px]/browser:flex",
        )}
      >
        <Outlet />
      </main>
    </div>
  );
}

/** Rename the area being viewed; naming it after another area merges the two. */
function AreaRename({ area }: { area: string }) {
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState(area);
  const [params, setParams] = useSearchParams();
  const qc = useQueryClient();

  const submit = async () => {
    const to = name.trim().replace(/\s+/g, " ");
    if (!to || to === area) return setEditing(false);
    try {
      const { moved } = await api.renameArea(area, to);
      await qc.invalidateQueries();
      const areas = await qc.fetchQuery({ queryKey: ["areas"], queryFn: api.areas });
      const now = areas.find((a) => a.area.toLowerCase() === to.toLowerCase())?.area ?? to;
      toast(`Moved ${moved} note${moved === 1 ? "" : "s"} to ${now}`);
      const next = new URLSearchParams(params);
      next.set("area", now);
      setParams(next);
      setEditing(false);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not rename the area");
    }
  };

  if (!editing)
    return (
      <button
        onClick={() => {
          setName(area);
          setEditing(true);
        }}
        className="inline-flex items-center gap-1 rounded-md px-1 py-0.5 hover:bg-hover hover:text-ink-2"
        title="Rename this area, or merge it into another"
      >
        <Pencil size={11} /> Rename area
      </button>
    );
  return (
    <span className="flex flex-1 items-center gap-1">
      <input
        autoFocus
        value={name}
        maxLength={40}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") void submit();
          if (e.key === "Escape") setEditing(false);
        }}
        className="h-6.5 touch:min-h-10 min-w-0 flex-1 rounded-md bg-raised px-2 text-meta text-ink outline-none focus-visible:ring-2 focus-visible:ring-accent"
      />
      <button onClick={() => void submit()} className="rounded p-1 text-accent hover:bg-hover" title="Rename">
        <Check size={13} />
      </button>
      <button onClick={() => setEditing(false)} className="rounded p-1 hover:bg-hover" title="Cancel">
        <X size={13} />
      </button>
    </span>
  );
}

export function NoteEmpty() {
  const navigate = useNavigate();
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-5 p-6 text-center">
      <motion.img
        src="/icon.svg"
        alt=""
        className="size-14 rounded-2xl opacity-90"
        initial={{ scale: 0.9, opacity: 0 }}
        animate={{ scale: 1, opacity: 0.9 }}
        transition={{ type: "spring", bounce: 0.4 }}
      />
      <div>
        <p className="text-[16px] font-semibold">Your shared knowledge</p>
        <p className="mt-1.5 max-w-sm text-body leading-relaxed text-ink-2">
          Choose a note to read or edit it. Claude and Codex can search these notes and add what they learn.
        </p>
      </div>
      <Button variant="primary" onClick={() => navigate("/notes/new")}>
        Write a note
      </Button>
      <div className="grid grid-cols-2 gap-x-6 gap-y-2 text-meta text-ink-3">
        {[
          [`${modKey}K`, "Search everything"],
          ["N", "New note"],
          ["J / K", "Next / previous"],
          ["E", "Edit note"],
          [`${modKey}.`, "Focus mode"],
          ["/", "Filter list"],
        ].map(([k, label]) => (
          <span key={k} className="flex items-center gap-2">
            <Kbd>{k}</Kbd> {label}
          </span>
        ))}
      </div>
    </div>
  );
}

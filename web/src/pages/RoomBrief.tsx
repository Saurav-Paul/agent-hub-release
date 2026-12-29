import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, Sparkles, Target } from "lucide-react";
import { toast } from "sonner";
import { api, type Room } from "../lib/api";
import { useFlag } from "../lib/flags";
import { keys } from "../lib/queries";
import { cn, relTime } from "../lib/util";
import { Markdown } from "../components/Markdown";
import { gist } from "./roomLook";

/** What the room is for and where it stands: its purpose and its latest
 * summary. Folded, one line; opened, both in full. The choice is kept. */
export function RoomBrief({ room, summary: withSummary, focused }: { room: Room; summary: boolean; focused: boolean }) {
  const saved = useFlag("rooms.brief");
  // A peek in Focus lasts only until the room or mode changes.
  const peek = useState(false);
  const [open, setOpen] = focused ? peek : saved;
  const qc = useQueryClient();
  const summary = withSummary ? room.summary : undefined;
  const run = useMutation({
    mutationFn: () => api.summarizeRoom(room.id),
    onSuccess: () => setOpen(true),
    onError: (e) => toast.error(e.message),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.room(room.id), exact: true }),
  });
  const busy = run.isPending || room.summary?.busy;
  const line = room.task ? gist(room.task) : "";
  if (!room.task && !withSummary) return null;
  return (
    <section className="shrink-0 border-b border-line bg-bg/60 px-3 py-2 touch:py-0 @lg:px-5 text-meta">
      {/* Sized by its own width, not the window's: the panels beside it vary. */}
      <div className="@container mx-auto max-w-[820px]">
        <div className="flex items-center gap-2">
          <button
            onClick={() => setOpen(!open)}
            aria-expanded={open}
            title={open ? "Fold the purpose and summary" : "Show the purpose and summary in full"}
            className="flex min-w-0 flex-1 touch:min-h-10 items-center gap-1.5 overflow-hidden text-left text-ink-2 hover:text-ink"
          >
            <Target size={12} className="shrink-0 text-ink-3" />
            {line ? (
              <span className={cn("min-w-0", open ? "font-medium" : "truncate")}>{open ? "Purpose" : line}</span>
            ) : (
              <span className="min-w-0 truncate text-ink-3">No purpose set</span>
            )}
            {summary?.body && !open && (
              <span className="hidden shrink-0 text-ink-3 @[540px]:inline">· summary {relTime(summary.at)}</span>
            )}
          </button>
          {withSummary && room.summary?.failed && !busy && (
            <span className="shrink-0 text-warn" title="The last summary failed">
              <span className="@[540px]:hidden">Failed</span>
              <span className="hidden @[540px]:inline">Summary failed</span>
            </span>
          )}
          {withSummary && (
            <button
              className="flex shrink-0 items-center justify-center touch:min-h-10 touch:min-w-10 gap-1 text-accent hover:underline disabled:opacity-60"
              disabled={busy}
              onClick={() => run.mutate()}
              title="Summarize now. Automatic summaries run every 60 messages."
              aria-label={busy ? "Summarizing" : "Summarize now"}
            >
              <Sparkles size={12} />
              <span className="hidden @[420px]:inline">{busy ? "Summarizing…" : "Summarize now"}</span>
            </button>
          )}
          <button
            onClick={() => setOpen(!open)}
            aria-label={open ? "Fold" : "Show in full"}
            className="grid place-items-center shrink-0 touch:size-10 rounded p-0.5 text-ink-3 hover:bg-hover hover:text-ink"
          >
            <ChevronDown size={13} className={cn("transition-transform", open && "rotate-180")} />
          </button>
        </div>
        {open && (
          <div className="max-h-[26dvh] @lg:max-h-[40dvh] overflow-y-auto pt-1.5 pb-1">
            <div className="mb-2 space-y-1 break-words text-ink-2 sm:hidden">
              <h3 className="text-body font-semibold text-ink">{room.title}</h3>
              <p className="font-mono text-micro wrap-anywhere">
                {room.id} · {room.folder}
              </p>
              <p>
                {room.status} · {room.used}/{room.budget} messages since you wrote
              </p>
            </div>
            {room.task && <Markdown source={room.task} className="text-meta" />}
            {summary?.body && (
              <>
                <p className="mt-2 font-medium text-ink-2">Summary · {relTime(summary.at)}</p>
                <p className="mt-0.5 leading-relaxed break-words whitespace-pre-wrap text-ink-2">{summary.body}</p>
              </>
            )}
            {withSummary && !summary?.body && (
              <p className="mt-2 text-ink-3">Summaries appear every 60 messages or when you request one.</p>
            )}
          </div>
        )}
      </div>
    </section>
  );
}

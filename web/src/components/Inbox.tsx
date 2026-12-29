import { useEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { AlertTriangle, CheckCircle2, ChevronRight, Inbox as InboxIcon, MessageCircleQuestion } from "lucide-react";
import { api, type DigestRoom, type HubNotification, type InboxItem } from "../lib/api";
import { keys } from "../lib/queries";
import { markNotificationsRead, notificationTarget } from "../lib/notifications";
import { cn, relTime } from "../lib/util";
import { Markdown } from "./Markdown";
import { Button } from "./ui";

const inboxQuery = { queryKey: ["inbox"], queryFn: api.inbox };

const asks: Record<string, string> = {
  plan: "asks you to approve",
  tool: "asks to run a tool",
  "follow-up": "proposes a follow-up",
};

const messageLink = (it: InboxItem) => `/rooms/${encodeURIComponent(it.room)}#m-${it.message}`;

/**
 * Everything that waits for the manager, each with its answer at hand:
 * questions to reply to, approvals to give, failed or held turns, and
 * results not read yet. The bell links here.
 */
export function NeedsYou({ rooms }: { rooms: DigestRoom[] }) {
  const inbox = useQuery({ ...inboxQuery, refetchInterval: 60_000 });
  const notes = useQuery({ queryKey: ["notifications", 20], queryFn: () => api.notifications(20) });
  const results = (notes.data?.notifications ?? []).filter((n) => !n.read_at && n.level !== "urgent").slice(0, 5);
  const held = rooms.filter((r) => r.reviews.length > 0 || r.errors.length > 0);
  const items = inbox.data ?? [];
  const count = items.length + held.length;
  // The bell opens /digest#needs-you: bring the list into view once it is there.
  const { hash } = useLocation();
  const ref = useRef<HTMLElement>(null);
  const ready = !inbox.isPending;
  useEffect(() => {
    if (ready && hash === "#needs-you") ref.current?.scrollIntoView({ block: "start" });
  }, [ready, hash]);
  if (inbox.isPending) return null;
  return (
    <section ref={ref} id="needs-you" className="mb-6 scroll-mt-4" aria-label="Needs you">
      <h2
        className={cn(
          "mb-2 flex items-center gap-1.5 text-meta font-medium tracking-wide uppercase",
          count ? "text-warn" : "text-ink-3",
        )}
      >
        <InboxIcon size={14} />
        Needs you{count > 0 && ` · ${count}`}
      </h2>
      {inbox.isError && (
        <p role="alert" className="mb-2 text-body text-danger">
          Couldn’t load what waits for you.{" "}
          <button className="text-accent-ink hover:underline" onClick={() => void inbox.refetch()}>
            Retry
          </button>
        </p>
      )}
      {count === 0 && !inbox.isError ? (
        <div className="flex items-center gap-2 rounded-xl border border-line bg-bg px-3 py-3 text-body text-ink-2">
          <CheckCircle2 size={16} className="shrink-0 text-ok" />
          Nothing waits for you. Agents will ask here when they need you.
        </div>
      ) : (
        <div className="space-y-2">
          {items.map((it) => (
            <WaitingCard key={`${it.room}:${it.message}`} it={it} />
          ))}
          {held.map((r) => (
            <Link
              key={r.id}
              to={`/rooms/${encodeURIComponent(r.id)}`}
              className="flex items-center gap-2 rounded-xl border border-line bg-panel px-3 py-2.5 text-body hover:border-accent"
            >
              <AlertTriangle size={15} className={cn("shrink-0", r.errors.length ? "text-danger" : "text-warn")} />
              <span className="min-w-0 flex-1">
                <span className="font-medium wrap-anywhere">{r.title}</span>
                <span className="block text-meta text-ink-2 wrap-anywhere">
                  {[
                    r.errors.length > 0 && `${r.errors.join(", ")}: last turn failed`,
                    r.reviews.length > 0 && `${r.reviews.join(", ")}: turn waits for your review`,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </span>
              <ChevronRight size={16} className="shrink-0 text-ink-3" />
            </Link>
          ))}
        </div>
      )}
      {results.length > 0 && <Results results={results} />}
    </section>
  );
}

function WaitingCard({ it }: { it: InboxItem }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [reply, setReply] = useState("");
  const [busy, setBusy] = useState(false);
  const act = async (run: () => Promise<unknown>, done: string) => {
    if (busy) return;
    setBusy(true);
    try {
      await run();
      toast.success(done);
      setReply("");
      await Promise.all([
        qc.invalidateQueries({ queryKey: inboxQuery.queryKey }),
        qc.invalidateQueries({ queryKey: keys.rooms }),
        qc.invalidateQueries({ queryKey: ["digest"] }),
      ]);
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const send = () =>
    reply.trim() &&
    act(() => api.postToRoom(it.room, reply.trim(), [it.author], undefined, it.thread || it.message), "Reply sent");
  const long = it.body.length > 280 || it.body.split("\n").length > 5;
  return (
    <article className="rounded-xl border border-warn/40 bg-panel p-3">
      <div className="flex flex-wrap items-baseline gap-x-2 text-meta text-ink-2">
        <MessageCircleQuestion size={14} className="shrink-0 self-center text-warn" />
        <span className="font-medium text-ink">{it.author}</span>
        <span>{it.kind === "question" ? "asks you" : (asks[it.asks ?? "plan"] ?? asks.plan)}</span>
        <span aria-hidden="true">·</span>
        <Link to={messageLink(it)} className="min-w-0 truncate hover:underline">
          {it.room_title}
        </Link>
        <time className="ml-auto text-ink-3" dateTime={it.created_at} title={new Date(it.created_at).toLocaleString()}>
          {relTime(it.created_at)}
        </time>
      </div>
      <div className={cn("relative mt-1.5", long && !open && "max-h-28 overflow-hidden")}>
        <Markdown source={it.body} className="prose-sm" />
        {long && !open && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-8 bg-linear-to-t from-panel" />
        )}
      </div>
      {long && (
        <button className="mt-1 text-meta font-medium text-accent-ink hover:underline" onClick={() => setOpen(!open)}>
          {open ? "Show less" : "Show more"}
        </button>
      )}
      {it.kind === "approval" ? (
        <div className="mt-2.5 flex flex-wrap gap-2">
          <Button
            size="sm"
            variant="primary"
            disabled={busy}
            onClick={() => act(() => api.markMessage(it.room, it.message, "approve"), "Approved")}
          >
            Approve
          </Button>
          <Button
            size="sm"
            disabled={busy}
            onClick={() => act(() => api.markMessage(it.room, it.message, "disagree"), "Changes requested")}
          >
            Request changes
          </Button>
          <Link to={messageLink(it)} className="self-center text-meta font-medium text-accent-ink hover:underline">
            Open thread →
          </Link>
        </div>
      ) : (
        <form
          className="mt-2.5 flex flex-wrap items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            void send();
          }}
        >
          <textarea
            aria-label={`Reply to ${it.author}`}
            rows={1}
            value={reply}
            disabled={busy}
            onChange={(e) => setReply(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                void send();
              }
            }}
            placeholder={`Reply to ${it.author}…`}
            className="min-h-10 min-w-0 flex-1 basis-56 resize-y rounded-lg border border-line-strong bg-bg px-3 py-2 text-body focus:border-accent focus:ring-2 focus:ring-accent-soft focus:outline-none"
          />
          <Button size="sm" variant="primary" type="submit" disabled={busy || !reply.trim()}>
            Send
          </Button>
          <Link to={messageLink(it)} className="self-center text-meta font-medium text-accent-ink hover:underline">
            Open thread →
          </Link>
        </form>
      )}
    </article>
  );
}

function Results({ results }: { results: HubNotification[] }) {
  const qc = useQueryClient();
  return (
    <div className="mt-4">
      <div className="mb-1.5 flex items-center justify-between text-meta text-ink-3">
        <span>New results</span>
        <button
          className="font-medium text-accent-ink hover:underline"
          onClick={() =>
            void markNotificationsRead(
              qc,
              results.map((n) => n.id),
            )
          }
        >
          Mark read
        </button>
      </div>
      <ul className="divide-y divide-line rounded-xl border border-line bg-bg">
        {results.map((n) => (
          <li key={n.id} className="flex items-center gap-2 px-3 py-2 text-body">
            <span className="min-w-0 flex-1">
              <span className="font-medium wrap-anywhere">{n.title}</span>
              {(n.subtitle || n.body) && (
                <span className="block truncate text-meta text-ink-2">
                  {[n.subtitle, n.body].filter(Boolean).join(" · ")}
                </span>
              )}
            </span>
            {n.room ? (
              <Link
                to={notificationTarget(n.room, n.message)}
                onClick={() => void markNotificationsRead(qc, [n.id])}
                className="shrink-0 text-meta font-medium text-accent-ink hover:underline"
              >
                Open
              </Link>
            ) : (
              <button
                className="shrink-0 text-meta font-medium text-accent-ink hover:underline"
                onClick={() => void markNotificationsRead(qc, [n.id])}
              >
                Dismiss
              </button>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

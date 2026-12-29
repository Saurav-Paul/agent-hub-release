import { useState } from "react";
import { useNavigate } from "react-router";
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, CheckCheck, ChevronRight, Inbox } from "lucide-react";
import { api } from "../lib/api";
import { markNotificationsRead, notificationTarget } from "../lib/notifications";
import { cn, relTime } from "../lib/util";
import { Sheet } from "./Sheet";

const pageSize = 30;

export function NotificationBell() {
  const [open, setOpen] = useState(false);
  const [limit, setLimit] = useState(pageSize);
  const [reading, setReading] = useState(false);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const inbox = useQuery({
    queryKey: ["notifications", limit],
    queryFn: () => api.notifications(limit + 1),
    placeholderData: keepPreviousData,
  });
  const rows = inbox.data?.notifications ?? [];
  const count = inbox.data?.unread ?? 0;
  const waiting = useQuery({ queryKey: ["inbox"], queryFn: api.inbox, enabled: open }).data?.length ?? 0;
  function close() {
    setOpen(false);
    setLimit(pageSize);
  }
  return (
    <>
      <button
        type="button"
        aria-label={count ? `Notifications (${count} unread)` : "Notifications"}
        aria-haspopup="dialog"
        aria-expanded={open}
        title={count ? `Notifications (${count} unread)` : "Notifications"}
        className="relative grid size-7 shrink-0 place-items-center rounded-lg text-ink-2 hover:bg-hover touch:size-10"
        onClick={() => setOpen(true)}
      >
        <Bell size={17} />
        {count > 0 && (
          <span
            className="absolute -top-1 -right-1 grid h-4 min-w-4 place-items-center rounded-full bg-accent px-1 text-[10px] font-semibold leading-none text-white ring-2 ring-bg touch:top-0 touch:right-0"
            aria-hidden="true"
          >
            {count > 99 ? "99+" : count}
          </span>
        )}
      </button>
      <Sheet open={open} onClose={close} title="Notifications" width={440}>
        {/* What still waits for an answer lives in one place: the Digest's Needs you list. */}
        <button
          type="button"
          className="flex w-full items-center gap-2 border-b border-line px-6 py-3 text-left text-body hover:bg-hover"
          onClick={() => {
            close();
            navigate("/digest#needs-you");
          }}
        >
          <Inbox size={16} className={waiting ? "text-warn" : "text-ink-3"} />
          <span className="flex-1 font-medium">{waiting ? `${waiting} waiting for you` : "Needs you"}</span>
          <span className="text-meta text-ink-3">Answer and approve</span>
          <ChevronRight size={16} className="text-ink-3" />
        </button>
        {inbox.isError && (
          <button className="w-full p-5 text-body text-accent-ink hover:bg-hover" onClick={() => void inbox.refetch()}>
            Couldn’t load notifications. Retry
          </button>
        )}
        {inbox.isPending && <div className="p-6 text-body text-ink-3">Loading notifications…</div>}
        {inbox.isSuccess && !rows.length && (
          <div className="flex flex-col items-center gap-3 px-6 py-16 text-body text-ink-3">
            <Bell size={24} />
            No notifications yet
          </div>
        )}
        {rows.length > 0 && (
          <div className="sticky top-0 z-10 flex min-h-11 items-center justify-between border-b border-line bg-panel px-6 text-meta">
            <span className="text-ink-3">{count ? `${count} unread` : "All caught up"}</span>
            {count > 0 && (
              <button
                type="button"
                className="flex items-center gap-1.5 py-3 font-medium text-accent-ink hover:underline"
                disabled={reading}
                onClick={async () => {
                  setReading(true);
                  await markNotificationsRead(qc, "all");
                  setReading(false);
                }}
              >
                <CheckCheck size={15} /> Mark all read
              </button>
            )}
          </div>
        )}
        <ul className="divide-y divide-line">
          {rows.slice(0, limit).map((n) => (
            <li key={n.id}>
              <button
                type="button"
                disabled={!!n.read_at && !n.room}
                className="group relative flex w-full items-center gap-3 px-6 py-4 text-left enabled:hover:bg-hover"
                onClick={() => {
                  if (!n.read_at) void markNotificationsRead(qc, [n.id]);
                  if (n.room) {
                    close();
                    navigate(notificationTarget(n.room, n.message));
                  }
                }}
              >
                {!n.read_at && (
                  <span className="absolute top-[23px] left-2.5 size-1.5 rounded-full bg-accent">
                    <span className="sr-only">Unread</span>
                  </span>
                )}
                <span className="flex min-w-0 flex-1 flex-col gap-1 [overflow-wrap:anywhere]">
                  <span className={cn("text-body", n.read_at ? "font-medium text-ink-2" : "font-semibold text-ink")}>
                    {n.title}
                  </span>
                  {n.subtitle && <span className="text-meta font-medium text-ink-2">{n.subtitle}</span>}
                  {n.body && <span className="whitespace-pre-line text-body text-ink-2">{n.body}</span>}
                  <span className="mt-0.5 text-meta text-ink-3">
                    {n.level === "urgent" && <span className="font-medium text-danger">Urgent · </span>}
                    {n.author && n.author !== "agent-hub" && <>{n.author} · </>}
                    <time dateTime={n.created_at} title={new Date(n.created_at).toLocaleString()}>
                      {relTime(n.created_at)}
                    </time>
                  </span>
                </span>
                {n.room && <ChevronRight className="shrink-0 text-ink-3 group-hover:text-accent-ink" size={16} />}
              </button>
            </li>
          ))}
        </ul>
        {rows.length > limit && (
          <button
            type="button"
            className="w-full border-t border-line p-4 text-body font-medium text-accent-ink hover:bg-hover"
            onClick={() => setLimit(limit + pageSize)}
          >
            Show older
          </button>
        )}
      </Sheet>
    </>
  );
}

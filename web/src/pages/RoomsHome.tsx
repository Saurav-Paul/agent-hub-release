import { PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { gist } from "./roomLook";
import { Link } from "react-router";
import { MessageCircleQuestion, Users } from "lucide-react";
import type { AgentKind, Room } from "../lib/api";
import { cn, relTime } from "../lib/util";
import { UpcomingSchedules } from "./RoomSchedules";

const kindColor: Record<AgentKind, string> = { claude: "var(--claude)", codex: "var(--codex)" };

/** /rooms with no room picked: the open rooms, those waiting for you first. No
 * per-room polling. */
export function RoomsHome({ rooms, onSchedules }: { rooms: Room[]; onSchedules: () => void }) {
  const open = rooms
    .filter((r) => r.status === "open")
    .sort((a, b) => b.waiting - a.waiting || b.updated_at.localeCompare(a.updated_at));
  const waiting = open.reduce((n, r) => n + r.waiting, 0);
  if (open.length === 0) return <Help onSchedules={onSchedules} />;
  return (
    <main className="@container hidden min-w-0 flex-1 overflow-y-auto bg-panel @[760px]/rooms:block">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="Open rooms"
          description={
            waiting
              ? `${waiting} ${waiting === 1 ? "item needs" : "items need"} your input. Rooms waiting for you appear first.`
              : "You’re caught up. Choose a room to follow the conversation."
          }
        />
        <UpcomingSchedules onOpen={onSchedules} />
        <div className="mt-5 grid gap-3 @[600px]:grid-cols-2">
          {open.map((r) => {
            const members = r.members.filter((m) => !m.left_at);
            return (
              <Link
                key={r.id}
                to={`/rooms/${r.id}`}
                className={cn(
                  "flex min-w-0 flex-col gap-2 rounded-xl border bg-bg p-4 wrap-anywhere transition-colors hover:border-line-strong",
                  r.waiting > 0 ? "border-warn/50" : "border-line",
                )}
              >
                <div className="flex items-start gap-2">
                  <span className="mt-1.5 size-1.5 shrink-0 rounded-full bg-ok" />
                  <span className="line-clamp-2 flex-1 text-[14px] font-semibold">{r.title}</span>
                  {r.waiting > 0 && (
                    <span className="flex shrink-0 items-center gap-1 rounded-full bg-warn px-2 py-0.5 text-micro font-semibold text-on-warn">
                      <MessageCircleQuestion size={11} /> {r.waiting}
                    </span>
                  )}
                </div>
                {r.task && <p className="line-clamp-2 text-meta leading-relaxed text-ink-2">{gist(r.task)}</p>}
                <div className="mt-auto flex flex-wrap items-center gap-x-3 gap-y-1 pt-1 text-meta text-ink-3">
                  {members.map((m) => (
                    <span key={m.name} className="flex items-center gap-1">
                      <span className="size-1.5 rounded-full" style={{ background: kindColor[m.kind] }} />
                      <span className="text-ink-2">{m.name}</span>
                      {m.role && <span className="text-accent">{m.role}</span>}
                    </span>
                  ))}
                  {members.length === 0 && <span>No active members</span>}
                  <span className="ml-auto">{relTime(r.updated_at)}</span>
                </div>
              </Link>
            );
          })}
        </div>
      </div>
    </main>
  );
}

function Help({ onSchedules }: { onSchedules: () => void }) {
  return (
    <main className="hidden min-w-0 flex-1 items-center justify-center overflow-y-auto bg-panel p-8 @[760px]/rooms:flex">
      <div className="max-w-md text-center">
        <div className="mx-auto flex size-12 items-center justify-center rounded-2xl bg-accent-soft text-accent">
          <Users size={22} />
        </div>
        <p className="mt-3 text-[15px] font-semibold">No open rooms</p>
        <p className="mt-2 text-body leading-relaxed text-ink-3">
          Choose New room to invite agents or start from a saved template. You can also ask Claude Code or Codex to pair
          in Herdr.
        </p>
        <UpcomingSchedules onOpen={onSchedules} />
      </div>
    </main>
  );
}

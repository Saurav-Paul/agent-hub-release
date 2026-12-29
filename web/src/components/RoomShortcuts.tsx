import type { ReactNode } from "react";
import { Link } from "react-router";
import { Pin, History } from "lucide-react";
import type { Room } from "../lib/api";
import { toggleRoomPin } from "../lib/roomNavigation";
import { cn } from "../lib/util";

export function RoomListEntry({
  room,
  active,
  pinned,
  children,
}: {
  room: Room;
  active: boolean;
  pinned: boolean;
  children: ReactNode;
}) {
  const label = (pinned ? "Unpin " : "Pin ") + room.title;
  return (
    <div className="relative mb-1">
      <Link
        to={`/rooms/${room.id}`}
        aria-current={active ? "page" : undefined}
        className={cn(
          "relative flex flex-col gap-1 rounded-lg py-2.5 pr-10 pl-3 hover:bg-hover touch:pr-12",
          active && "bg-accent-soft ring-1 ring-inset ring-accent/20 hover:bg-accent-soft",
          room.status !== "open" && "text-ink-2",
        )}
      >
        {active && <span className="absolute inset-y-2 left-0 w-0.5 rounded-full bg-accent" />}
        {children}
      </Link>
      <button
        type="button"
        aria-label={label}
        title={label}
        onClick={() => toggleRoomPin(room.id)}
        className={cn(
          "absolute top-1/2 right-1 grid size-8 -translate-y-1/2 place-items-center rounded-lg hover:bg-raised hover:text-accent-ink focus-visible:opacity-100 touch:size-10",
          pinned ? "text-accent-ink" : "text-ink-3",
        )}
      >
        <Pin size={14} aria-hidden fill={pinned ? "currentColor" : "none"} />
      </button>
    </div>
  );
}

export function RecentRooms({ rooms }: { rooms: Room[] }) {
  if (!rooms.length) return null;
  return (
    <nav aria-label="Recent rooms" className="px-2 pt-3 @[760px]/rooms:hidden">
      <h2 className="flex items-center gap-1.5 text-micro font-medium tracking-wider text-ink-3 uppercase">
        <History aria-hidden size={13} /> Recent
      </h2>
      <div className="-mx-2 flex gap-2 overflow-x-auto px-2 py-2">
        {rooms.slice(0, 6).map((room) => (
          <Link
            key={room.id}
            to={"/rooms/" + room.id}
            title={room.title}
            className="flex min-h-10 max-w-[11rem] shrink-0 items-center gap-2 rounded-lg border border-line bg-panel px-3 text-body font-medium shadow-soft active:bg-hover"
          >
            <span className={cn("size-1.5 shrink-0 rounded-full", room.status === "open" ? "bg-ok" : "bg-ink-3")} />
            <span className="truncate">{room.title}</span>
          </Link>
        ))}
      </div>
    </nav>
  );
}

import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router";
import { Loading } from "../components/states";
import { LoadError } from "../components/ListPane";
import { Markdown } from "../components/Markdown";
import type { Room, RoomMessage } from "../lib/api";
import { keys, useRoom, useRoomMessages } from "../lib/queries";
import { cn, relTime } from "../lib/util";
import { AnswerBox, ApprovalBox, KindTag, QuickReply } from "./RoomReplies";
import { needsApproval, useQuestions } from "./useRoomReplies";
import { labelOf } from "./roomLook";

/** Messages between the manager and this member, plus approval requests addressed to the whole room. */
const between = (name: string) => (m: RoomMessage) => {
  const to = m.to.split(",");
  if (m.author === "manager") return to.includes(name);
  if (m.author !== name) return false;
  return (
    to.includes("manager") ||
    (m.to === "all" && [needsApproval, "approved", "changes requested"].includes(m.state ?? ""))
  );
};

export function SessionMessages({ id, name }: { id: string; name: string }) {
  const room = useRoom(id);
  const messages = useRoomMessages(id);
  const history = useMemo(() => messages.data?.filter(between(name)) ?? [], [messages.data, name]);
  const { answerAt, pendingIds } = useQuestions(room.data?.room, history);
  const qc = useQueryClient();
  const refresh = () => void qc.invalidateQueries({ queryKey: keys.rooms });
  const box = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const current = room.data?.room;
  const loaded = !!current && !!messages.data;
  const present = current?.status === "open" && current.members.some((m) => m.name === name && !m.left_at);
  useLayoutEffect(() => {
    const el = box.current;
    if (el && following.current) el.scrollTop = el.scrollHeight;
  }, [history.length, loaded]);

  if ((room.isError || messages.isError) && !loaded) return <LoadError what="room messages" retry={refresh} />;
  if (!current || !messages.data) return <Loading what="room messages" />;
  return (
    <>
      <header className="border-b border-line px-3 py-2">
        <h2 className="hidden text-body font-semibold @[960px]/session:block">Room messages</h2>
        <p className="text-xs text-ink-2">Everyone in the room can read your messages with {name}.</p>
        {!present && (
          <p className="text-xs text-ink-3">
            {current.status !== "open" ? "The room has ended." : `${name} has left the room.`}
          </p>
        )}
      </header>
      <div
        ref={box}
        className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto overscroll-contain px-3 py-3"
        onScroll={(e) => {
          const el = e.currentTarget;
          following.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
        }}
      >
        {history.map((m) => (
          <HistoryMessage
            key={m.id}
            room={current}
            name={name}
            m={m}
            present={present}
            pending={pendingIds.has(m.id)}
            answers={answerAt.get(m.id)}
            refresh={refresh}
          />
        ))}
        {!history.length && <p className="py-8 text-center text-xs text-ink-3">Nothing between you and {name} yet.</p>}
      </div>
    </>
  );
}

function HistoryMessage({
  room,
  name,
  m,
  present,
  pending,
  answers,
  refresh,
}: {
  room: Room;
  name: string;
  m: RoomMessage;
  present: boolean;
  pending: boolean;
  answers?: number;
  refresh: () => void;
}) {
  const [reply, setReply] = useState<number>();
  const mine = m.author === "manager";
  const others = m.to.split(",").filter((n) => n !== name && n !== "manager");
  return (
    <div className={cn("flex flex-col", mine ? "items-end" : "items-start")}>
      <div
        className={cn(
          "min-w-0 rounded-xl px-3 py-2 wrap-anywhere",
          pending || reply ? "w-full" : "max-w-[88%]",
          mine ? "rounded-br-sm bg-accent-soft" : "rounded-bl-sm border border-line bg-bg",
          pending && "border-warn bg-warn-soft",
        )}
      >
        {(m.kind !== "message" || others.length > 0 || m.state) && (
          <div className="mb-1 flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
            {m.kind !== "message" && <KindTag kind={m.kind} />}
            {m.state && <span>{m.state}</span>}
            {m.to === "all"
              ? "To everyone"
              : others.length > 0 && <span>also to {others.map((n) => labelOf(room, n)).join(", ")}</span>}
          </div>
        )}
        <Markdown source={m.body} className="text-meta leading-relaxed" />
        {present && !mine && m.state === needsApproval && (
          <ApprovalBox room={room} m={m} onThread={setReply} onAnswered={refresh} />
        )}
        {present && !mine && answers !== undefined && <AnswerBox room={room} q={m} clears={answers} onSent={refresh} />}
        {present && reply && (
          <div className="mt-2">
            <QuickReply
              room={room}
              to={name}
              replyTo={reply}
              kind="message"
              label="Reply"
              placeholder={`Explain the changes to ${name}…`}
              onSent={() => {
                setReply(undefined);
                refresh();
              }}
              autoFocus
            />
          </div>
        )}
      </div>
      <Link
        to={`/rooms/${room.id}#m-${m.id}`}
        className="mt-0.5 px-1 text-[10.5px] text-ink-3 hover:underline"
        title={`Open message #${m.id} in the room`}
      >
        #{m.id} · {relTime(m.created_at)}
      </Link>
    </div>
  );
}

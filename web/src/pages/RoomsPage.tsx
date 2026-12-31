import { copyText } from "../lib/clipboard";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
} from "react";
import { taskPath } from "../lib/projects";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  Archive,
  ArrowDown,
  ArrowLeft,
  CalendarClock,
  Check,
  CheckCheck,
  CornerDownRight,
  FilePenLine,
  Pencil,
  Loader2,
  Lock,
  Maximize2,
  MessageCircleQuestion,
  Send,
  Users,
  Ellipsis,
  Copy,
  X,
  LoaderCircle,
  Clock3,
  Crown,
  Hand,
  CircleCheck,
  CircleAlert,
  CircleStop,
  SquareTerminal,
} from "lucide-react";
import { api, type Room, type RoomMark, type RoomMember, type RoomMessage, type RoomReaction } from "../lib/api";
import {
  keys,
  useHostedTerminals,
  useLibrary,
  useLiveAgents,
  useRoom,
  useRoomMessages,
  useRooms,
} from "../lib/queries";
import { cn, headlessSessionPath, isLocalPane, relTime, type SessionBack } from "../lib/util";
import { EmptyState, Loading, StateGate } from "../components/states";
import { Button, Kbd, PageHeader, Segmented } from "../components/ui";
import { Markdown } from "../components/Markdown";
import { useVisible } from "../lib/visibility";
import { minThreadWidth, threadLayout } from "../lib/threadLayout";
import { useFlag, useWorkFocus } from "../lib/flags";
import { ImagePicker } from "../components/ImagePicker";
import { useImagePaste } from "../lib/images";
import { LoadError } from "../components/ListPane";
import { RoomsHome } from "./RoomsHome";
import { UpcomingSchedules } from "./RoomSchedules";
import { RoomBrief } from "./RoomBrief";
import { Board } from "./RoomBoard";
import { CodeView, openCodeEvent, type CodeTarget } from "./RoomCode";
import { colorOf, gist, kindInfo, labelOf } from "./roomLook";
import { usePinnedRooms, useRoomSwitch } from "../lib/roomNavigation";
import { RoomListEntry, RecentRooms } from "../components/RoomShortcuts";
import { RoomSearch } from "./RoomSearch";
import { AddAgentButton, HeadlessControls, JoinPromptButton, OpenInTerminalButton, RejoinButton } from "./RoomAgents";
import { CleanRoomsButton } from "./Maintenance";
import { NewRoomButton, SaveTemplateButton } from "./RoomTemplates";
import { AnswerBox, ApprovalBox, KindTag, QuickReply, ReplySuggestions } from "./RoomReplies";
import { ReopenRoom } from "./ReopenRoom";
import {
  needsApproval,
  sendKey,
  useDraftRooms,
  useGrow,
  useQuestions,
  useRoomDraft,
  useRoomPostError,
} from "./useRoomReplies";
import { roomPlace, saveRoomPlace } from "../lib/roomPlace";
import { Sheet } from "../components/Sheet";

/** What a member's pane is doing, as the room shows it. */
const stateInfo: Record<NonNullable<Exclude<RoomMember["state"], "">>, { label: string; dot: string; hint: string }> = {
  working: {
    label: "Working",
    dot: "bg-accent animate-pulse",
    hint: "Busy in its pane; it reads new messages after this step",
  },
  idle: { label: "Idle", dot: "bg-ok", hint: "Waiting; a message to it wakes it" },
  blocked: { label: "Needs you", dot: "bg-warn", hint: "Waiting for you in its own pane" },
  queued: {
    label: "Queued",
    dot: "bg-ink-3 animate-pulse",
    hint: "It has work, but 3 headless turns are running already; it starts when one ends",
  },
  stopping: {
    label: "Stopping",
    dot: "bg-ink-3 animate-pulse",
    hint: "It left the room; its last turn is still ending. Rejoin and opening its session wait for that",
  },
};

const home = (folder: string) => folder.replace(/^\/Users\/[^/]+/, "~");

const inRoom = (r: Room) => r.members.filter((m) => !m.left_at);

// back takes the session page's arrow to the room and thread it was opened from.
type Session = { title: string; path?: string; back?: SessionBack };
type Sessions = Map<string, Session>;

/** Resolve once per room, including for the messages in an open thread.
 * A saved pane address can outlive its agent, and a live pane can lack a status. */
function useMemberSessions(room: Room | undefined, visible: boolean): Sessions {
  const active = visible && room?.status === "open" ? inRoom(room).filter((m) => !m.headless) : [];
  const panes = useLiveAgents(active.some((m) => m.terminal && isLocalPane(m.terminal)));
  const hosted = useHostedTerminals(active.some((m) => !m.terminal || m.terminal.startsWith("ah-")));
  const { pathname, hash } = useLocation();
  const sessions: Sessions = new Map();
  if (!room) return sessions;
  const { id, status } = room;
  const back: SessionBack = { to: pathname + hash, label: room.title };

  function resolve(m: RoomMember): Session {
    const title = `Open ${m.name}'s session`;
    if (m.left_at) return { title: `${m.name} has left the room` };
    if (status !== "open") return { title: "This room has ended" };
    if (m.headless) return { title, path: headlessSessionPath(id, m.name) };
    const matchesMember = (ref: { id: string; member?: string }) =>
      ref.id === id && ref.member?.toLowerCase() === m.name.toLowerCase();
    const terminal = m.terminal;
    if (terminal && isLocalPane(terminal)) {
      if (panes.isPending) return { title: "Checking the agent's pane…" };
      if (!panes.isSuccess || panes.isPaused) return { title: "Couldn’t check the agent's pane" };
      const live = panes.data.some(
        (a) => !a.headless && a.terminal === terminal && a.agent === m.kind && (!a.room || matchesMember(a.room)),
      );
      return live ? { title, path: `/agents/${terminal}` } : { title: `${m.name}'s pane is no longer available` };
    }
    if (terminal && !terminal.startsWith("ah-")) return { title: "This pane is on another host" };
    if (hosted.isPending) return { title: "Checking the hosted session…" };
    if (!hosted.isSuccess || hosted.isPaused) return { title: "Couldn’t check the hosted session" };
    const live = hosted.data.find(
      (t) =>
        t.state === "live" &&
        t.kind === m.kind &&
        (terminal ? t.id === terminal && (!t.room || matchesMember(t.room)) : t.room && matchesMember(t.room)),
    );
    return live
      ? { title, path: `/agents/term/${encodeURIComponent(live.id)}` }
      : { title: `${m.name} has no live session` };
  }
  for (const m of room.members) {
    const s = resolve(m);
    sessions.set(m.name.toLowerCase(), s.path ? { ...s, back } : s);
  }
  return sessions;
}

function SessionName({
  session,
  color,
  className,
  children,
}: {
  session?: Session;
  color: string;
  className?: string;
  children: ReactNode;
}) {
  const props = {
    title: session?.title,
    style: { color },
    className: cn(
      "font-semibold",
      session?.path && "hover:underline touch:inline-flex touch:min-h-10 touch:items-center",
      className,
    ),
  };
  return session?.path ? (
    <Link {...props} to={session.path} state={{ back: session.back }}>
      {children}
    </Link>
  ) : (
    <span {...props}>{children}</span>
  );
}

/** readers is who a message is for among the members in the room: they get read receipts. */
function readers(r: Room, m: RoomMessage): RoomMember[] {
  const members = inRoom(r).filter((x) => x.name !== m.author);
  if (m.to === "all") return members;
  if (m.to === "manager") return [];
  const named = m.to.split(",").map((n) => n.toLowerCase());
  return members.filter((x) => named.includes(x.name.toLowerCase()));
}

/** Leading @names address members, as in the terminal chat pane: "@Lark @Otter text"
 * goes to Lark and Otter. Parsing stops at the first @word that names nobody who
 * was ever in the room; names of members who left are kept, so the caller can refuse them. */
function leadingNames(text: string, members: RoomMember[]): { names: string[]; body: string } {
  const names: string[] = [];
  let rest = text;
  for (;;) {
    const m = /^\s*@(\S+)\s*/.exec(rest);
    const hit = m && members.find((x) => x.name.toLowerCase() === m[1].toLowerCase());
    if (!m || !hit) break;
    if (!names.includes(hit.name)) names.push(hit.name);
    rest = rest.slice(m[0].length);
  }
  return { names, body: rest };
}

/** Messages the manager most needs to see: to them, questions, answers, finished work and what waits for approval. */
const forManager = (m: RoomMessage) =>
  m.to === "manager" ||
  m.author === "manager" ||
  m.kind === "question" ||
  m.kind === "answer" ||
  m.kind === "done" ||
  m.state === "needs approval";

export function RoomsPage() {
  const { id } = useParams();
  const rooms = useRooms();
  const navigate = useNavigate();
  const list = rooms.data ?? [];
  const { pinned, rest } = usePinnedRooms(list);
  const recent = useRoomSwitch(id, list);
  const open = rest.filter((r) => r.status === "open");
  const archived = rest.filter((r) => r.status !== "open");
  return (
    <div className="@container/rooms flex min-w-0 flex-1">
      <aside
        className={cn(
          "w-full shrink-0 flex-col border-line bg-bg @[760px]/rooms:w-[300px] @[760px]/rooms:border-r",
          id ? "hidden @[760px]/rooms:flex" : "flex",
        )}
      >
        <PageHeader
          pane
          title="Rooms"
          className="px-4 py-3 sm:pt-4"
          actions={
            <>
              <CleanRoomsButton />
              <NewRoomButton rooms={rooms.data} />
            </>
          }
        />
        <RoomSearch>
          <StateGate query={rooms} what="rooms">
            {!id && list.length > 1 && <RecentRooms rooms={recent.length ? recent : open} />}
            {!id && (
              <div className="px-3 @[760px]/rooms:hidden">
                <UpcomingSchedules onOpen={() => navigate("/schedules")} />
              </div>
            )}
            <RoomGroup label="Pinned" rooms={pinned} current={id} pinned />
            <RoomGroup label="Open" rooms={open} current={id} />
            <RoomGroup label="Archived" rooms={archived} current={id} />
            {rooms.isSuccess && list.length === 0 && (
              <EmptyState title="No rooms yet" hint="Choose New room to start a conversation with your agents." />
            )}
          </StateGate>
        </RoomSearch>
      </aside>
      {id ? (
        <RoomView key={id} id={id} />
      ) : (
        rooms.data && <RoomsHome rooms={list} onSchedules={() => navigate("/schedules")} />
      )}
    </div>
  );
}

function RoomGroup({
  label,
  rooms,
  current,
  pinned = false,
}: {
  label: string;
  rooms: Room[];
  current?: string;
  pinned?: boolean;
}) {
  const drafts = useDraftRooms();
  if (rooms.length === 0) return null;
  return (
    <section className="mb-4">
      <h2 className="px-3 pt-3 pb-1.5 text-micro font-medium tracking-wider text-ink-3 uppercase">
        {label} · {rooms.length}
      </h2>
      {rooms.map((r) => {
        const members = inRoom(r);
        const live = r.status === "open";
        return (
          <RoomListEntry key={r.id} room={r} active={r.id === current} pinned={pinned}>
            <div className="flex items-center gap-2">
              <span className={cn("size-1.5 shrink-0 rounded-full", live ? "bg-ok" : "bg-ink-3")} title={r.status} />
              <span className="line-clamp-2 text-body leading-5 font-medium wrap-anywhere">{r.title}</span>
              {drafts.has(r.id) && (
                <span className="shrink-0 text-ink-3" title="Unsent draft" aria-label="Unsent draft">
                  <Pencil size={12} />
                </span>
              )}
              {live && !r.waiting && !!r.unread && r.id !== current && (
                <span
                  className="ml-auto shrink-0 rounded-full bg-accent-fill px-1.5 text-[10.5px] font-semibold text-on-accent tabular-nums"
                  title="New messages since you last looked"
                >
                  {r.unread > 99 ? "99+" : r.unread}
                </span>
              )}
              {live && r.waiting > 0 && (
                <span
                  className="ml-auto flex shrink-0 items-center gap-1 rounded-full bg-warn px-1.5 text-[10.5px] font-semibold text-on-warn"
                  title="Questions waiting for your answer"
                >
                  <MessageCircleQuestion size={10} /> {r.waiting}
                </span>
              )}
            </div>
            <div className="flex items-center gap-1 truncate pl-3.5 text-meta text-ink-3">
              {members.length > 0 ? (
                <span className="flex min-w-0 items-center gap-1 truncate">
                  {members.map((m, i) => (
                    <span key={m.name} className={cn("flex items-center gap-1", i > 0 && "ml-1.5")}>
                      <span className="size-1 rounded-full" style={{ background: kindInfo[m.kind].color }} />
                      {m.name}
                      {m.role && <span className="text-accent">({m.role})</span>}
                    </span>
                  ))}
                </span>
              ) : (
                <span>{live ? "empty" : "archived"}</span>
              )}
              <span className="shrink-0">· {relTime(r.updated_at)}</span>
            </div>
          </RoomListEntry>
        );
      })}
    </section>
  );
}

function RoomTitle({ room }: { room: Room }) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState<string | null>(null);
  const rename = useMutation({
    mutationFn: (title: string) => api.setRoomTitle(room.id, title),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: keys.rooms });
      setDraft(null);
    },
    onError: (e) => toast.error("Couldn’t rename this room", { description: e.message }),
  });
  const button =
    "grid size-7 shrink-0 place-items-center rounded-md text-ink-3 hover:bg-hover hover:text-ink disabled:opacity-40 max-sm:size-10 touch:size-10";
  if (draft === null)
    return (
      <>
        <h2
          className="line-clamp-2 min-w-0 text-[16px] leading-snug font-semibold tracking-tight wrap-anywhere max-sm:line-clamp-none max-sm:truncate"
          title={room.title}
        >
          {room.title}
        </h2>
        <button
          type="button"
          aria-label="Rename room"
          title={
            room.title_by === "manager"
              ? "Rename room · Only you can change this name"
              : "Rename room · Keep this name until you change it"
          }
          onClick={() => setDraft(room.title)}
          className={button}
        >
          <Pencil size={14} />
        </button>
      </>
    );
  const title = draft.trim().replace(/\s+/gu, " ");
  const tooLong = Array.from(title).length > 80;
  return (
    <form
      className="flex min-w-0 flex-1 items-center gap-1 max-sm:gap-0"
      onSubmit={(e) => {
        e.preventDefault();
        if (title && !tooLong && !rename.isPending) rename.mutate(title);
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape" && !e.nativeEvent.isComposing && !rename.isPending) {
          e.preventDefault();
          setDraft(null);
        }
      }}
    >
      <input
        autoFocus
        aria-label="Room title"
        aria-invalid={tooLong}
        value={draft}
        disabled={rename.isPending}
        onFocus={(e) => e.target.select()}
        onChange={(e) => setDraft(e.target.value)}
        className="h-8 min-w-0 flex-1 rounded-md border border-line bg-panel px-2 text-[16px] outline-none focus:border-accent aria-invalid:border-danger"
      />
      {tooLong && (
        <span role="alert" className="shrink-0 text-meta text-danger">
          {Array.from(title).length}/80
        </span>
      )}
      <button
        type="submit"
        className={cn(button, "text-accent-ink")}
        disabled={!title || tooLong || rename.isPending}
        aria-label="Save room title"
        title="Save room title (Enter)"
      >
        {rename.isPending ? <Loader2 size={16} className="animate-spin" /> : <Check size={16} />}
      </button>
      <button
        type="button"
        className={button}
        disabled={rename.isPending}
        onClick={() => setDraft(null)}
        aria-label="Cancel rename"
        title="Cancel rename (Esc)"
      >
        <X size={16} />
      </button>
    </form>
  );
}

function RoomView({ id }: { id: string }) {
  const [workFocus] = useWorkFocus();
  const qc = useQueryClient();
  const room = useRoom(id);
  const messages = useRoomMessages(id);
  const draft = useMutation({
    mutationFn: () => api.draftRoomNote(id),
    onSuccess: draftQueued,
    onError: (e) => toast.error("Couldn’t queue the room note", { description: e.message }),
  });
  const r = room.data?.room;
  const tasks = room.data?.tasks ?? [];
  const list = useMemo(() => messages.data ?? [], [messages.data]);
  const [view, setView] = useState<"chat" | "board" | "code">("chat");
  // A file:line link in a message opens the Code tab at that line.
  const [codeTarget, setCodeTarget] = useState<CodeTarget>();
  const leaveThread = useRef(() => {});
  useEffect(() => {
    const open = (e: Event) => {
      const d = (e as CustomEvent<{ path?: string; line?: number }>).detail;
      if (!d?.path) return;
      setCodeTarget({ path: d.path, line: d.line, at: Date.now() });
      setView("code");
      leaveThread.current(); // on a phone the thread would cover the code
    };
    window.addEventListener(openCodeEvent, open);
    return () => window.removeEventListener(openCodeEvent, open);
  }, []);
  const [filter, setFilter] = useState<"all" | "you">("all");
  const [to, setTo] = useRoomDraft<string[]>(id, "to", []); // the composer's recipients; empty is the whole room
  const [actionsOpen, setActionsOpen] = useState(false);
  const [membersOpen, setMembersOpen] = useFlag("rooms.members");
  const content = useRef<HTMLDivElement>(null);
  const ready = !!r;
  const navigate = useNavigate();
  const { pathname, hash, key, state } = useLocation();
  const match = Number(/^#m-(\d+)$/.exec(hash)?.[1]) || 0;
  const target = match ? list.find((m) => m.id === match) : undefined;
  const thread = target?.reply_to || Number(/^#thread-(\d+)$/.exec(hash)?.[1]) || null;
  const openThread = (root: number) => {
    navigate({ pathname, hash: "#thread-" + root }, { replace: thread !== null, state: { roomThread: id } });
  };
  const closeThread = () => {
    if (state?.roomThread === id && history.state?.idx > 0) navigate(-1);
    else navigate(pathname, { replace: true });
  };
  leaveThread.current = () => {
    if (thread !== null) closeThread();
  };

  // Coming back to a room reopens the thread left open in it, unless a link
  // asked for a message or thread; once known, follow the open thread.
  const placed = useRef(false);
  useEffect(() => {
    if (placed.current || !r || !messages.data) return;
    placed.current = true;
    if (hash) return saveRoomPlace(id, { thread: thread ?? undefined });
    const saved = roomPlace(id).thread;
    if (saved && messages.data.some((m) => m.id === saved))
      navigate({ pathname, hash: "#thread-" + saved }, { replace: true });
  }, [r, messages.data, id, hash, pathname, navigate, thread]);
  useEffect(() => {
    if (placed.current) saveRoomPlace(id, { thread: thread ?? undefined });
  }, [id, thread]);

  // A notification or search can arrive without a room entry underneath.
  // Insert the parent once, so browser Back and the thread arrow agree.
  const seeded = useRef<string | null>(null);
  const parentIndex = useRef<number | null>(null);
  useEffect(() => {
    if (!thread) {
      if (!hash || target) parentIndex.current = history.state?.idx;
      return;
    }
    if (state?.roomThread === id || seeded.current === key || !r) return;
    seeded.current = key;
    const fromRoom = parentIndex.current === history.state?.idx - 1;
    if (!fromRoom) navigate(pathname, { replace: true });
    navigate({ pathname, hash }, { replace: fromRoom, state: { roomThread: id } });
  }, [thread, state, key, pathname, hash, navigate, id, r, target]);

  // On iOS the keyboard resizes the visual viewport but not the layout.
  // Follow its lower edge, leaving pinch zoom to the browser.
  useLayoutEffect(() => {
    const vv = window.visualViewport;
    const el = content.current;
    if (!vv || !el) return;
    const fit = () => {
      const bottom = vv.offsetTop + vv.height;
      el.style.marginBottom =
        window.innerWidth < 640 && vv.scale === 1 && window.innerHeight - vv.height > 100
          ? Math.max(0, window.innerHeight - bottom) + "px"
          : "";
    };
    fit();
    vv.addEventListener("resize", fit);
    vv.addEventListener("scroll", fit);
    return () => {
      vv.removeEventListener("resize", fit);
      vv.removeEventListener("scroll", fit);
    };
  }, [ready]);
  const [expanded, setExpanded] = useFlag("rooms.threadExpanded");
  const [roomWidth, setRoomWidth] = useState(0);
  const hasThread = !!r && thread !== null;
  useLayoutEffect(() => {
    const el = content.current;
    if (!hasThread || !el) return;
    const measure = () => setRoomWidth(el.clientWidth);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [hasThread]);

  // Replies by thread, oldest first: the main line shows each thread once.
  const threads = useMemo(() => {
    const out = new Map<number, RoomMessage[]>();
    for (const m of list) if (m.reply_to) out.set(m.reply_to, [...(out.get(m.reply_to) ?? []), m]);
    return out;
  }, [list]);
  const agents = useLibrary("agent");
  const visible = useVisible();
  const open = r?.status === "open";
  const sessions = useMemberSessions(r, visible);

  // Pane states change without a room event, so poll the room (not its messages) while it is open.
  useEffect(() => {
    if (!visible || (!open && !r?.summary?.busy)) return;
    const t = setInterval(() => qc.invalidateQueries({ queryKey: keys.room(id), exact: true }), 5000);
    return () => clearInterval(t);
  }, [visible, open, id, qc, r?.summary?.busy]);

  // Seeing the room marks its messages read on every device. An older core
  // sends no manager_read and is left alone.
  const latest = list.length ? list[list.length - 1].id : 0;
  const read = r?.manager_read;
  useEffect(() => {
    if (!visible || read === undefined || latest <= read) return;
    api.roomSeen(id, latest).then(
      () => qc.invalidateQueries({ queryKey: keys.rooms }),
      () => {}, // the count just stays until the next visit
    );
  }, [visible, read, latest, id, qc]);

  const { pending, answerAt, pendingIds } = useQuestions(r, list);
  // "For you" keeps replies meant for you; the whole room shows threads under their first message.
  const shown = useMemo(
    () => (filter === "you" ? list.filter(forManager) : list.filter((m) => !m.reply_to)),
    [list, filter],
  );

  const refresh = () => qc.invalidateQueries({ queryKey: keys.rooms });

  // A message to bring into view; n makes a second jump to the same one fire again.
  const [focus, setFocus] = useState<{ id: number; n: number } | null>(null);
  const threadFocus = useMemo(() => (target?.reply_to ? { id: match, key } : null), [target?.reply_to, match, key]);
  const [lastJump, setLastJump] = useState("");
  if (r && target && lastJump !== key) {
    setLastJump(key);
    setFilter("all");
    setView("chat");
    setFocus((prev) => ({ id: target.reply_to ?? target.id, n: (prev?.n ?? 0) + 1 }));
  }
  const jumpTo = (msg: number) => {
    const reply = list.find((m) => m.id === msg)?.reply_to;
    if (reply) navigate({ pathname, hash: "#m-" + msg }, { replace: thread !== null, state: { roomThread: id } });
    else {
      if (thread) closeThread();
      setView("chat");
      setFocus((prev) => ({ id: msg, n: (prev?.n ?? 0) + 1 }));
    }
  };

  const canGoBack = history.state?.idx > 0;
  const back = (
    <Link
      to="/rooms"
      replace
      onClick={(event) => {
        if (canGoBack && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey) {
          event.preventDefault();
          navigate(-1);
        }
      }}
      aria-label={canGoBack ? "Back" : "Back to rooms"}
      className="inline-flex touch:min-h-10 items-center gap-1.5 rounded-md p-1 text-body text-ink-2 hover:bg-hover max-sm:size-10 max-sm:justify-center @[760px]/rooms:hidden"
    >
      <ArrowLeft size={15} /> <span className="max-sm:hidden">{canGoBack ? "Back" : "Rooms"}</span>
    </Link>
  );
  if (!r)
    return (
      <main className="flex min-w-0 flex-1 flex-col items-start gap-4 bg-panel p-4">
        {back}
        {room.isError ? <LoadError what="this room" retry={() => room.refetch()} /> : <Loading what="room" />}
      </main>
    );
  const roles = (agents.data ?? []).map((a) => a.name);
  const members = inRoom(r);
  const showMembers = () => {
    if (thread) closeThread();
    setMembersOpen(true);
  };
  const archived = !open && <ReopenRoom room={r} onMembers={showMembers} />;
  const root = thread === null ? undefined : list.find((m) => m.id === thread);
  const activity = root ? workingOn(r, [root, ...(threads.get(root.id) ?? [])]) : "";
  return (
    <div ref={content} className="relative flex min-w-0 flex-1">
      <main
        inert={hasThread && (expanded || threadLayout(roomWidth, null).full)}
        className="@container flex min-w-0 flex-1 flex-col bg-panel"
      >
        <header className="shrink-0 border-b border-line px-3 pt-3 pb-2.5 max-sm:pt-1 max-sm:pb-2 @lg:px-5">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 max-sm:gap-x-1">
            <div className="flex min-w-0 basis-full items-center gap-2 max-sm:-ml-2 max-sm:flex-1 max-sm:gap-0 @2xl:min-w-48 @2xl:flex-1">
              {back}
              <RoomTitle room={r} />
            </div>
            <button
              type="button"
              aria-label="Room actions"
              aria-expanded={actionsOpen}
              onClick={() => setActionsOpen(!actionsOpen)}
              className="order-last grid size-10 place-items-center rounded-lg text-ink-2 aria-expanded:bg-raised sm:hidden"
            >
              <Ellipsis size={18} />
            </button>
            <div
              className={cn(
                "sm:contents",
                actionsOpen
                  ? "max-sm:order-last max-sm:flex max-sm:basis-full max-sm:flex-wrap max-sm:items-center"
                  : "max-sm:hidden",
              )}
            >
              <Button
                size="sm"
                variant="ghost"
                title="Ask Claude to summarise this room for review in Suggestions"
                aria-label="Draft room note"
                disabled={draft.isPending}
                onClick={() => draft.mutate()}
              >
                {draft.isPending ? <Loader2 className="animate-spin" size={14} /> : <FilePenLine size={14} />}
                <span className="hidden max-sm:inline @[830px]:inline">
                  {draft.isPending ? "Drafting…" : "Draft note"}
                </span>
              </Button>
              <SaveTemplateButton room={r} />
              {open && <EndRoom id={id} />}
            </div>
            <MembersToggle
              members={members}
              on={membersOpen && thread === null}
              onClick={() => {
                if (thread) closeThread();
                setMembersOpen(thread !== null || !membersOpen);
              }}
            />
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1.5 max-sm:mt-1 max-sm:[&>*:last-child]:ml-auto">
            {!workFocus && (
              <p
                className="min-w-0 basis-full truncate text-meta text-ink-3 max-sm:hidden @[660px]:flex-1"
                title={`${r.folder} · ${r.used} of ${r.budget} messages since you wrote`}
              >
                <span className="font-mono">{r.id}</span> · {home(r.folder)} · {r.status} · {r.used}/{r.budget} messages
              </p>
            )}
            {view === "chat" && (
              <Segmented
                value={filter}
                onChange={setFilter}
                options={[
                  { value: "all", label: `All · ${list.length}` },
                  { value: "you", label: "For you", title: "To you, questions, answers and finished work" },
                ]}
              />
            )}
            <Segmented
              value={view}
              onChange={setView}
              options={[
                {
                  value: "chat",
                  label: (
                    <>
                      <span className="hidden @lg:inline">Conversation</span>
                      <span className="@lg:hidden">Chat</span>
                    </>
                  ),
                },
                { value: "board", label: `Board · ${tasks.filter((task) => task.status !== "done").length}` },
                { value: "code", label: "Code", title: "What the agents changed, and the files they work in" },
              ]}
            />
          </div>
          {r.project_task && (
            <Link
              className="mt-1 block truncate text-meta text-accent-ink hover:underline"
              to={taskPath(r.project_task)}
            >
              {r.project_task.project} #{r.project_task.id} · {r.project_task.title}
            </Link>
          )}
          {r.schedule && <ScheduleStatus id={id} run={r.schedule} />}
        </header>

        {view !== "code" && (
          <RoomBrief key={r.id + String(workFocus)} focused={workFocus} room={r} summary={view === "chat"} />
        )}

        {view === "board" ? (
          <Board room={r} tasks={tasks} />
        ) : view === "code" ? (
          <CodeView room={r} target={codeTarget} />
        ) : messages.isError && !messages.data ? (
          <div className="flex-1 overflow-y-auto">
            <LoadError what="messages" retry={() => messages.refetch()} />
          </div>
        ) : messages.isLoading ? (
          <Loading what="messages" className="flex-1 px-5" />
        ) : (
          <Conversation
            room={r}
            list={shown}
            filter={filter}
            pendingIds={pendingIds}
            answerAt={answerAt}
            onAnswered={refresh}
            threads={threads}
            onThread={openThread}
            sessions={sessions}
            focus={focus}
          />
        )}
        {open && view === "chat" && <Activity room={r} />}

        {open && pending.length > 0 && (
          <button
            onClick={() => jumpTo(pending[0].id)}
            className="flex touch:min-h-10 items-center gap-2 border-t border-line bg-warn-soft px-3 py-2 text-left @lg:px-5 text-meta hover:brightness-[0.98]"
          >
            <MessageCircleQuestion size={14} className="shrink-0 text-warn" />
            <span className="min-w-0 flex-1 truncate">
              {waitingWords(pending)}
              <span className="text-ink-3"> · {labelOf(r, pending[0].author)} · </span>
              <span className="text-ink-2">{gist(pending[0].body)}</span>
            </span>
            <span className="shrink-0 font-medium text-warn">Show →</span>
          </button>
        )}
        {open && <Composer room={r} to={to} setTo={setTo} onSent={refresh} />}
        {!hasThread && archived}
      </main>
      {thread !== null ? (
        <ThreadFrame
          key={thread}
          roomWidth={roomWidth}
          expanded={expanded}
          setExpanded={setExpanded}
          title={root ? `Thread on #${root.id}` : "Thread"}
          activity={activity}
          onClose={closeThread}
        >
          <ThreadPanel
            activity={activity}
            sessions={sessions}
            room={r}
            root={root}
            replies={threads.get(thread) ?? []}
            pendingIds={pendingIds}
            answerAt={answerAt}
            focus={threadFocus}
            onSent={refresh}
          />
          {archived}
        </ThreadFrame>
      ) : (
        membersOpen && (
          <MemberPanel
            room={r}
            list={list}
            roles={roles}
            onChange={refresh}
            sessions={sessions}
            onClose={() => setMembersOpen(false)}
          />
        )
      )}
    </div>
  );
}

function ScheduleStatus({ id, run }: { id: string; run: NonNullable<Room["schedule"]> }) {
  const qc = useQueryClient();
  const keep = useMutation({
    mutationFn: () => api.keepRoomOpen(id),
    onSuccess: () => toast.success("This room will stay open. Future runs are unchanged."),
    onError: (e) => toast.error(e.message),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.room(id) }),
  });
  const ends = [
    run.auto_end && "when every agent is done",
    run.idle_hours > 0 && `after ${run.idle_hours} idle ${run.idle_hours === 1 ? "hour" : "hours"}`,
  ].filter(Boolean);
  return (
    <div className="mt-1 flex items-center gap-2 text-meta text-ink-3">
      <CalendarClock size={13} className="shrink-0" />
      <span className="min-w-0 [overflow-wrap:anywhere]">
        Started by schedule <span className="text-ink-2">{run.template || run.id}</span>.
        {run.ending && ` Ends and queues a note draft ${ends.join(" or ")}.`}
      </span>
      {run.ending && (
        <Button size="sm" onClick={() => keep.mutate()} disabled={keep.isPending} title="Only for this run">
          Keep open
        </Button>
      )}
    </div>
  );
}

function draftQueued() {
  toast.success("Room note queued", {
    description: "You’ll be notified when the draft is ready in Suggestions or if it fails.",
  });
}

function EndRoom({ id }: { id: string }) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(false);
  const qc = useQueryClient();
  const close = useMutation({
    mutationFn: (withDraft: boolean) => api.closeRoom(id, withDraft),
    onSuccess: (_, withDraft) => {
      setOpen(false);
      if (withDraft) draftQueued();
    },
    onError: (e) => toast.error(e.message),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.rooms }),
  });
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        onClick={() => {
          setDraft(false);
          setOpen(true);
        }}
      >
        <Archive size={14} /> End room
      </Button>
      <Sheet
        open={open}
        onClose={() => setOpen(false)}
        title="End room?"
        width={440}
        subtitle="Everyone leaves and agent-hub closes the panes it opened. The conversation and board stay in the archive."
        footer={
          <>
            <Button variant="ghost" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button variant="danger" disabled={close.isPending} onClick={() => close.mutate(draft)}>
              {close.isPending ? "Ending…" : draft ? "End and draft note" : "End room"}
            </Button>
          </>
        }
      >
        <label className="flex items-start gap-3 px-6 py-5 text-body">
          <input
            type="checkbox"
            className="mt-1 accent-accent"
            checked={draft}
            onChange={(e) => setDraft(e.target.checked)}
          />
          <span>
            Ask Claude to draft a room note
            <span className="mt-1 block text-meta leading-relaxed text-ink-2">
              Claude summarises the purpose, decisions and open items in the background. Review the draft in Suggestions
              before saving it.
            </span>
          </span>
        </label>
      </Sheet>
    </>
  );
}

/** The conversation. It follows new messages only while you are at the bottom;
 * scrolled up, a pill counts what arrived instead of pulling you down. */
function Conversation({
  room,
  list,
  filter,
  pendingIds,
  answerAt,
  onAnswered,
  threads,
  onThread,
  sessions,
  focus,
}: {
  room: Room;
  list: RoomMessage[];
  filter: "all" | "you";
  pendingIds: Set<number>;
  answerAt: Map<number, number>;
  focus: { id: number; n: number } | null;
  onAnswered: () => void;
  threads: Map<number, RoomMessage[]>;
  onThread: (root: number) => void;
  sessions: Sessions;
}) {
  const box = useRef<HTMLDivElement>(null);
  const atBottom = useRef(true);
  // A turn can stop here after replying to the manager under another root.
  // Show the latest such reply once per agent, without marking this turn answered.
  const laterReplies = useMemo(() => {
    const latest = new Map<string, RoomMessage>();
    for (const replies of threads.values())
      for (const reply of replies) {
        if (reply.to !== "manager" || reply.author === "agent-hub") continue;
        const name = reply.author.toLowerCase();
        if ((latest.get(name)?.id ?? 0) < reply.id) latest.set(name, reply);
      }
    const links = new Map<number, RoomMessage[]>();
    for (let i = list.length - 1; i >= 0 && latest.size; i--) {
      const m = list[i];
      if (m.author !== "manager" || m.reply_to) continue;
      for (const work of room.work?.[m.id] ?? []) {
        const name = work.name.toLowerCase();
        const reply = latest.get(name);
        if (!reply || work.state !== "stopped" || reply.id <= m.id || reply.reply_to === m.id) continue;
        links.set(m.id, [...(links.get(m.id) ?? []), reply]);
        latest.delete(name);
      }
    }
    return links;
  }, [list, room.work, threads]);
  const seen = useRef(list.length);
  const [fresh, setFresh] = useState(0);

  const toBottom = useCallback((smooth = false) => {
    const el = box.current;
    if (el) el.scrollTo({ top: el.scrollHeight, behavior: smooth ? "smooth" : "auto" });
    setFresh(0);
  }, []);

  // The first time messages show, go back to where this room was left.
  const placed = useRef(false);
  useLayoutEffect(() => {
    const added = list.length - seen.current;
    seen.current = list.length;
    if (!placed.current && list.length > 0) {
      placed.current = true;
      const { anchor, offset = 0 } = roomPlace(room.id);
      const el = box.current;
      const at = anchor ? document.getElementById(`m-${anchor}`) : null;
      if (el && at && el.contains(at)) {
        atBottom.current = false;
        el.scrollTop += at.getBoundingClientRect().top - el.getBoundingClientRect().top - offset;
        return;
      }
    }
    if (atBottom.current) toBottom();
    else if (added > 0) setFresh((n) => n + added);
  }, [list.length, toBottom]);

  // Markdown and diagrams can grow after the first paint, and the box itself
  // shrinks when the activity line appears; keep the bottom pinned through both.
  useEffect(() => {
    const el = box.current;
    const content = el?.firstElementChild;
    if (!el || !content) return;
    const ro = new ResizeObserver(() => atBottom.current && toBottom());
    ro.observe(el);
    ro.observe(content);
    return () => ro.disconnect();
  }, [toBottom]);

  // Runs after the mount's pin to the bottom, so a jump from the board wins;
  // instant, since a smooth scroll passes the bottom zone and would re-pin.
  useEffect(() => {
    if (!focus) return;
    const el = document.getElementById(`m-${focus.id}`);
    if (!el) return;
    atBottom.current = false;
    el.scrollIntoView({ block: "center" });
    el.animate([{ boxShadow: "0 0 0 3px var(--warn)" }, { boxShadow: "0 0 0 0 transparent" }], { duration: 1400 });
  }, [focus]);

  // Remember the message at the top, a moment after scrolling stops; at the
  // bottom there is nothing to remember, so the room reopens at the bottom.
  const remember = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(remember.current), []);
  const keepPlace = () => {
    const el = box.current;
    if (!el) return;
    if (atBottom.current) return saveRoomPlace(room.id, { anchor: undefined, offset: undefined });
    const top = el.getBoundingClientRect().top;
    for (const m of el.querySelectorAll<HTMLElement>("[id^='m-']")) {
      if (!/^m-\d+$/.test(m.id)) continue;
      const rect = m.getBoundingClientRect();
      if (rect.bottom > top) return saveRoomPlace(room.id, { anchor: Number(m.id.slice(2)), offset: rect.top - top });
    }
  };

  const onScroll = () => {
    const el = box.current;
    if (!el) return;
    atBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
    if (atBottom.current && fresh) setFresh(0);
    clearTimeout(remember.current);
    remember.current = setTimeout(keepPlace, 200);
  };

  return (
    <div className="relative flex min-h-0 flex-1 flex-col">
      <div ref={box} onScroll={onScroll} className="flex-1 overflow-y-auto px-3 py-4 @lg:px-5">
        <div className="mx-auto flex max-w-[820px] flex-col gap-2.5">
          {list.map((m) => (
            <Bubble
              key={m.id}
              room={room}
              m={m}
              pending={pendingIds.has(m.id)}
              answers={answerAt.get(m.id)}
              onAnswered={onAnswered}
              replies={m.reply_to ? undefined : threads.get(m.id)}
              laterReplies={laterReplies.get(m.id)}
              onThread={onThread}
              sessions={sessions}
            />
          ))}
          {list.length === 0 && (
            <p className="py-10 text-center text-meta text-ink-3">
              {filter === "you" ? "Nothing for you yet." : "No messages yet."}
            </p>
          )}
        </div>
      </div>
      {fresh > 0 && (
        <button
          onClick={() => toBottom(true)}
          className="absolute bottom-3 left-1/2 flex -translate-x-1/2 items-center gap-1.5 rounded-full bg-accent-fill px-3 py-1 text-meta font-medium text-on-accent shadow-float"
        >
          <ArrowDown size={12} /> {fresh} new {fresh === 1 ? "message" : "messages"}
        </button>
      )}
    </div>
  );
}

/** A member, with its role. You pick a role for it here, and a role you
 * pick sticks: the member cannot change or drop it. */
function RolePicker({
  room,
  m,
  roles,
  onChange,
}: {
  room: Room;
  m: RoomMember;
  roles: string[];
  onChange: () => void;
}) {
  const set = (role: string) => api.setRole(room.id, m.name, role).then(onChange, (e: Error) => toast.error(e.message));
  const open = room.status === "open";
  return (
    <span className="flex items-center gap-1">
      {m.role_by === "manager" && (
        <span title="You gave this role: it sticks until you change it">
          <Lock size={10} className="text-accent" />
        </span>
      )}
      {/* The label shows the role; the select over it, invisible, picks one. */}
      <span
        className={cn(
          "relative rounded-full px-1.5 hover:bg-raised",
          m.role ? "font-medium text-accent" : "text-ink-3",
          !open && "pointer-events-none",
        )}
        title={m.role ? (m.role_by === "manager" ? "Role you gave" : "Role it took itself") : "Give it a role"}
      >
        {m.role ?? "No role"}
        {open && <span className="ml-1 text-[9px] text-ink-3">▾</span>}
        <select
          value={m.role ?? ""}
          disabled={!open}
          onChange={(e) => set(e.target.value || "none")}
          aria-label={`Role of ${m.name}`}
          className="absolute inset-0 cursor-pointer opacity-0"
        >
          <option value="">No role</option>
          {roles.map((r) => (
            <option key={r} value={r}>
              {r}
            </option>
          ))}
        </select>
      </span>
    </span>
  );
}

/** What a member is doing, as an icon in its kind's colour: spinning while it
 * works, a clock while queued, amber when it needs you in its pane, and its
 * plain dot when idle or when there is no telling. */
function StatusIcon({ m, size = 11 }: { m: RoomMember; size?: number }) {
  const s = m.state ? stateInfo[m.state] : undefined;
  const title = s ? `${m.name}: ${s.label}. ${s.hint}` : `${m.name}: ${kindInfo[m.kind].label}`;
  const color = kindInfo[m.kind].color;
  const icon = {
    working: <LoaderCircle size={size} className="animate-spin" style={{ color }} />,
    queued: <Clock3 size={size} className="text-ink-3" />,
    blocked: <CircleAlert size={size} className="text-warn" />,
    stopping: <CircleStop size={size} className="animate-pulse text-ink-3" />,
  }[m.state as string];
  return (
    <span role="img" aria-label={title} title={title} className="flex shrink-0 items-center">
      {icon ?? <span className="size-1.5 rounded-full" style={{ background: color }} />}
    </span>
  );
}

const activityWords: Record<string, string> = {
  working: "is working",
  queued: "is queued",
  blocked: "needs you in its pane",
  stopping: "is stopping",
};

/** Who is busy right now, under the conversation, like a "typing…" line.
 * Idle members are left out: no line means nobody is doing anything. */
function Activity({ room }: { room: Room }) {
  const busy = room.members.filter(
    (m) => (m.state && m.state in activityWords && (!m.left_at || m.state === "stopping")) || (!m.left_at && m.status),
  );
  if (busy.length === 0) return null;
  return (
    <div role="status" aria-live="polite" className="px-5 pt-1.5 pb-0.5 text-meta text-ink-3">
      <div className="mx-auto flex max-w-[820px] flex-wrap items-center gap-x-4 gap-y-1">
        {busy.map((m) => (
          <span key={m.name} className="flex items-center gap-1.5">
            <StatusIcon m={m} size={12} />
            <span>
              <span className={m.state === "blocked" ? "font-medium text-warn" : "font-medium text-ink-2"}>
                {m.name}
              </span>{" "}
              {m.state && m.state in activityWords && activityWords[m.state]}
              {m.state === "working" && !m.status && "…"}
              {m.status && (
                <span className="text-ink-2">
                  {m.state && m.state in activityWords ? ": " : ""}
                  {m.status}
                </span>
              )}
            </span>
          </span>
        ))}
      </div>
    </div>
  );
}

function StateDot({ m, className }: { m: RoomMember; className?: string }) {
  const s = m.state ? stateInfo[m.state] : undefined;
  return (
    <span
      className={cn("size-1.5 shrink-0 rounded-full", s?.dot, className)}
      style={s ? undefined : { background: kindInfo[m.kind].color }}
      title={s ? `${s.label}: ${s.hint}` : kindInfo[m.kind].label}
    />
  );
}

/** The right panels sit beside the room on wide screens, and over it, as a
 * drawer, on narrower ones (below 2xl), where beside it they would squeeze
 * the header's controls into the panel's. */
const sidePanel =
  "absolute inset-y-0 right-0 z-30 flex max-w-full shrink-0 flex-col border-l border-line bg-panel shadow-float 2xl:static 2xl:z-auto 2xl:shadow-none";

/** Who is in the room, what each is doing and how far it has read, and the message budget. */
function MemberPanel({
  room,
  list,
  roles,
  onChange,
  sessions,
  onClose,
}: {
  room: Room;
  list: RoomMessage[];
  roles: string[];
  onChange: () => void;
  sessions: Sessions;
  onClose: () => void;
}) {
  const members = inRoom(room);
  const left = room.members.filter((m) => m.left_at);
  const [bringBack, setBringBack] = useState<string>();
  const pct = Math.min(100, Math.round((room.used / Math.max(1, room.budget)) * 100));
  return (
    <aside className={cn("w-[264px]", sidePanel)}>
      <div className="flex-1 overflow-y-auto px-4 py-3">
        <div className="mb-2 flex items-center justify-between">
          <h3 className="text-micro font-medium tracking-wider text-ink-3 uppercase">In the room · {members.length}</h3>
          <button
            onClick={onClose}
            title="Hide the members"
            aria-label="Hide the members"
            className="-mr-1 rounded p-1 text-ink-3 hover:bg-hover hover:text-ink"
          >
            <X size={13} />
          </button>
        </div>
        {/* Bringing agents in: one agent-hub runs, or any agent given the prompt. */}
        <div className="mb-3 grid grid-cols-2 gap-1.5">
          <AddAgentButton room={room} roles={roles} className="w-full justify-center border border-line" />
          <JoinPromptButton room={room} className="w-full justify-center border border-line" />
        </div>
        <div className="flex flex-col gap-1.5">
          {members.map((m) => {
            const session = sessions.get(m.name.toLowerCase());
            const unread = list.filter((x) => x.id > m.last_read && x.author !== m.name).length;
            const s = m.state ? stateInfo[m.state] : undefined;
            return (
              <div key={m.name} className="group/member rounded-lg border border-line bg-bg px-3 py-2">
                <div className="flex items-center gap-2">
                  <StateDot m={m} className="size-2" />
                  <SessionName session={session} className="truncate text-body" color={kindInfo[m.kind].color}>
                    {m.name}
                  </SessionName>
                  <LeadBadge room={room} m={m} onChange={onChange} badge />
                  <span className="ml-auto text-micro text-ink-3">{kindInfo[m.kind].label}</span>
                  <OpenInTerminalButton room={room} m={m} />
                </div>
                {m.status && (
                  <p className="mt-1 truncate text-meta text-ink-2" title={m.status}>
                    {m.status}
                  </p>
                )}
                <div className="mt-1 flex items-center justify-between gap-2 text-meta">
                  <RolePicker room={room} m={m} roles={roles} onChange={onChange} />
                  <LeadBadge room={room} m={m} onChange={onChange} />
                  {s && (
                    <span className={cn(m.state === "blocked" ? "font-medium text-warn" : "text-ink-3")} title={s.hint}>
                      {s.label}
                    </span>
                  )}
                </div>
                <div
                  className={cn("mt-1 flex items-center gap-1 text-micro", unread ? "text-ink-3" : "text-ok")}
                  title={`Read up to #${m.last_read}${m.terminal ? ` · pane ${m.terminal}` : ""} · joined ${relTime(m.joined_at)}`}
                >
                  {unread ? (
                    <>
                      <Check size={11} /> {unread} unread
                    </>
                  ) : (
                    <>
                      <CheckCheck size={11} /> Up to date
                    </>
                  )}
                </div>
                {session?.path && (
                  <Link
                    to={session.path}
                    state={{ back: session.back }}
                    title={session.title}
                    className="mt-1 inline-flex min-h-8 items-center gap-1.5 text-xs font-medium text-accent-ink hover:underline"
                  >
                    <SquareTerminal size={14} /> Open session
                  </Link>
                )}
                {m.headless && <HeadlessControls room={room} m={m} onChange={onChange} />}
              </div>
            );
          })}
          {members.length === 0 && <p className="text-meta text-ink-3">Nobody is in the room.</p>}
        </div>
        {left.length > 0 && (
          <>
            <h3 className="mt-5 mb-1.5 text-micro font-medium tracking-wider text-ink-3 uppercase">Left</h3>
            {left.map((m) => (
              <div key={m.name}>
                <p className="flex items-center gap-2 py-0.5 text-meta text-ink-3">
                  <span
                    className="size-1.5 shrink-0 rounded-full opacity-60"
                    style={{ background: kindInfo[m.kind].color }}
                  />
                  <span
                    className="min-w-0 truncate"
                    title={`${m.name}${m.role ? ` (${m.role})` : ""}, left ${relTime(m.left_at!)}`}
                  >
                    {m.name}
                    {m.role && <span className="text-ink-3/80"> ({m.role})</span>}
                  </span>
                  <span className="ml-auto flex shrink-0 items-center gap-1 text-micro whitespace-nowrap">
                    <RejoinButton room={room} m={m} onChange={onChange} />
                    {!m.headless && !m.checker && room.status === "open" ? (
                      <button
                        className="text-accent-ink hover:underline touch:min-h-10"
                        aria-label={`Bring back ${m.name}`}
                        aria-expanded={bringBack === m.name}
                        onClick={() => setBringBack(bringBack === m.name ? undefined : m.name)}
                      >
                        Bring back
                      </button>
                    ) : !m.headless ? (
                      relTime(m.left_at!)
                    ) : null}
                  </span>
                </p>
                {room.status === "open" && bringBack === m.name && <ReopenRoom member={m.name} room={room} />}
              </div>
            ))}
          </>
        )}
      </div>
      <div className="border-t border-line px-4 py-3">
        <div className="flex items-center justify-between text-meta text-ink-3">
          <span title="Messages the agents sent each other since you last wrote. At the limit they stop and ask you; your next message starts the count again.">
            Since you last wrote
          </span>
          <span className={cn(pct >= 90 && "font-medium text-warn")}>
            {room.used} / {room.budget}
          </span>
        </div>
        <div className="mt-1.5 h-1 overflow-hidden rounded-full bg-raised">
          <div
            className={cn("h-full rounded-full", pct >= 90 ? "bg-warn" : "bg-accent")}
            style={{ width: `${pct}%` }}
          />
        </div>
      </div>
    </aside>
  );
}

function shortAge(iso: string) {
  const seconds = Math.max(0, (Date.now() - Date.parse(iso)) / 1000);
  if (seconds < 45) return "now";
  if (seconds < 3600) return Math.round(seconds / 60) + "m";
  if (seconds < 86400) return Math.round(seconds / 3600) + "h";
  return Math.floor(seconds / 86400) + "d";
}

function LongPost({ body }: { body: string }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <>
      {!expanded && (
        <p className="line-clamp-4 text-body leading-relaxed whitespace-pre-line sm:hidden">
          {body
            .split("\n")
            .map((line) => gist(line))
            .filter(Boolean)
            .slice(0, 5)
            .join("\n")
            .trimEnd()}
          …
        </p>
      )}
      <div className={expanded ? undefined : "max-sm:hidden"}>
        <Markdown source={body} className="text-body leading-relaxed" roomCode />
      </div>
      <button
        type="button"
        aria-expanded={expanded}
        onClick={() => setExpanded(!expanded)}
        className="min-h-10 text-meta font-medium text-accent-ink sm:hidden"
      >
        {expanded ? "Show less" : "Show more"}
      </button>
    </>
  );
}

function Bubble({
  room,
  m,
  pending,
  answers,
  onAnswered,
  replies,
  laterReplies,
  onThread,
  sessions,
  domId,
}: {
  /** Its element id; the thread panel uses its own, so one message is not two m-N. */
  domId?: string;
  room: Room;
  m: RoomMessage;
  pending: boolean;
  /** Set on the asker's latest waiting question: how many of theirs an answer clears. */
  answers?: number;
  onAnswered: () => void;
  /** The replies to show as a link to its thread; none inside the thread itself. */
  replies?: RoomMessage[];
  laterReplies?: RoomMessage[];
  /** Opens a message's thread; unset inside the thread panel. */
  onThread?: (root: number) => void;
  sessions: Sessions;
}) {
  const [showActions, setShowActions] = useState(false);
  if (m.author === "agent-hub" && m.kind !== "limit" && !m.body.startsWith("Task from the manager")) {
    return (
      <p id={domId ?? `m-${m.id}`} className="px-6 text-center text-meta leading-relaxed text-ink-3 wrap-anywhere">
        {m.body}
      </p>
    );
  }
  const toManager = m.to === "manager";
  const mine = m.author === "manager";
  const color = colorOf(room, m.author);
  const readBy = readers(room, m);
  const recipient = m.to
    .split(",")
    .map((n) => labelOf(room, n))
    .join(", ");
  const present = inRoom(room).some((x) => x.name.toLowerCase() === m.author.toLowerCase());
  // Anyone's message can be replied to in its thread; an older core has no threads (nor a lead).
  const canReply = room.status === "open" && room.lead !== undefined;
  const canMark = canReply && m.author !== "agent-hub";
  return (
    <div
      id={domId ?? `m-${m.id}`}
      className={cn(
        "group relative min-w-0 rounded-xl border px-3.5 py-2.5 wrap-anywhere max-sm:px-3 max-sm:pt-1",
        // One look each, never mixed: amber is kept for what needs you, an open question.
        pending
          ? "border-warn bg-warn-soft"
          : mine
            ? cn(
                "border-accent/25 bg-accent-soft",
                onThread && "ml-auto w-fit max-w-[85%] min-w-[40%] max-sm:w-full max-sm:max-w-full",
              )
            : "border-line/70 bg-bg",
      )}
    >
      <div className="mb-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-meta max-sm:mb-0 max-sm:gap-x-1.5">
        <div className="contents max-sm:flex max-sm:min-w-0 max-sm:flex-1 max-sm:items-center max-sm:gap-1.5 max-sm:whitespace-nowrap">
          <span className="size-1.5 shrink-0 rounded-full" style={{ background: color }} />
          <SessionName
            session={sessions.get(m.author.toLowerCase())}
            color={color}
            className="max-sm:min-w-0 max-sm:max-w-[42%]"
          >
            <span className="max-sm:truncate sm:contents">{labelOf(room, m.author)}</span>
          </SessionName>
          {m.to !== "all" && (
            <span
              title={recipient}
              className={cn(
                "max-sm:min-w-0 max-sm:shrink-[8] max-sm:truncate",
                toManager ? "font-medium text-accent" : "text-ink-3",
              )}
            >
              → {recipient}
            </span>
          )}
          <Receipt
            readBy={readBy}
            id={m.id}
            answered={(room.work?.[m.id] ?? [])
              .filter((w) => w.state !== "working" && w.state !== "stopped")
              .map((w) => w.name)}
          />
          {m.kind !== "message" && <KindTag kind={m.kind} />}
        </div>
        <div className="contents max-sm:order-last max-sm:mb-1 max-sm:flex max-sm:basis-full max-sm:flex-wrap max-sm:items-center max-sm:gap-1.5 max-sm:empty:hidden">
          {m.state && <StateTag room={room} m={m} />}
          {(!room.work?.[m.id] || picked(m)?.by === "manager") && <PickBadge m={m} />}
        </div>
        <span className="ml-auto flex flex-wrap items-center justify-end gap-2 text-ink-3 max-sm:-mr-2 max-sm:shrink-0 max-sm:flex-nowrap max-sm:gap-0 max-sm:whitespace-nowrap">
          <button
            type="button"
            aria-label={`Copy message #${m.id}`}
            title="Copy message"
            onClick={() => copyText(m.body, "Message copied")}
            className="grid place-items-center rounded p-1 max-sm:size-10 touch:size-10 hover:bg-raised hover:text-ink-2 focus-visible:opacity-100 sm:pointer-fine:opacity-0 group-hover:opacity-100"
          >
            <Copy size={14} />
          </button>
          {canReply && !pending && onThread && (
            <button
              onClick={() => onThread(m.reply_to || m.id)}
              className="flex items-center gap-1 rounded px-1 max-sm:hidden pointer-fine:opacity-0 touch:min-h-10 group-hover:opacity-100 hover:bg-raised hover:text-ink-2 focus:opacity-100"
              title="Reply in this message's thread"
            >
              <CornerDownRight size={11} /> Reply
            </button>
          )}
          {m.reply_to && onThread ? (
            <button
              onClick={() => onThread(m.reply_to!)}
              className="rounded px-1 touch:min-h-10 max-sm:hidden hover:bg-raised hover:text-ink-2"
              title="Open the thread"
            >
              in thread #{m.reply_to}
            </button>
          ) : null}
          <span className="max-sm:hidden" title={new Date(m.created_at).toLocaleString()}>
            #{m.id} · {relTime(m.created_at)}
          </span>
          <time
            className="order-first text-micro tabular-nums sm:hidden"
            dateTime={m.created_at}
            title={new Date(m.created_at).toLocaleString()}
            aria-label={`Message #${m.id}, ${relTime(m.created_at)}`}
          >
            #{m.id} · {shortAge(m.created_at)}
          </time>
          {canMark && (
            <button
              type="button"
              aria-label={`Actions for message #${m.id}`}
              aria-expanded={showActions}
              onClick={() => setShowActions(!showActions)}
              className="hidden size-10 place-items-center rounded-lg aria-expanded:bg-raised touch:grid max-sm:grid"
            >
              <Ellipsis size={16} />
            </button>
          )}
        </span>
      </div>
      {canMark && <MarkBar room={room} m={m} onThread={onThread} expanded={showActions} />}
      {m.kind === "limit" ? (
        <p className="whitespace-pre-line text-body leading-relaxed">{m.body}</p>
      ) : (m.kind === "plan" || m.kind === "review") &&
        !pending &&
        (m.body.length > 300 || m.body.split("\n").length > 6) ? (
        <LongPost body={m.body} />
      ) : (
        <Markdown source={m.body} className="text-body leading-relaxed" roomCode />
      )}
      <WorkChips room={room} message={m.id} />
      {laterReplies?.map((reply) => (
        <Link
          key={reply.id}
          to={`/rooms/${room.id}#m-${reply.id}`}
          className="mt-1 flex min-w-0 items-center gap-1.5 rounded-md py-1 text-meta font-medium text-accent-ink hover:underline touch:min-h-10"
        >
          <CornerDownRight aria-hidden size={14} className="shrink-0" />
          {reply.author} replied in thread #{reply.reply_to}
        </Link>
      ))}
      <Reactions room={room} m={m} />
      {m.state === needsApproval && room.status === "open" && (
        <ApprovalBox room={room} m={m} onThread={onThread} onAnswered={onAnswered} />
      )}
      {replies && replies.length > 0 && onThread && (
        <ThreadLink room={room} replies={replies} onOpen={() => onThread(m.id)} />
      )}
      {answers !== undefined &&
        room.status === "open" &&
        (present ? (
          <AnswerBox room={room} q={m} clears={answers} onSent={onAnswered} />
        ) : (
          <p className="mt-3 border-t border-warn/30 pt-2 text-meta text-ink-3">
            {m.author} has left the room, so it can no longer get an answer.
          </p>
        ))}
    </div>
  );
}

function WorkChips({ room, message }: { room: Room; message: number }) {
  const work = room.work?.[message];
  if (!work?.length) return null;
  return (
    <ul className="mt-2 flex flex-wrap gap-1.5" aria-label="Agent activity">
      {work.map(({ name, state }) => (
        <li
          key={name}
          className={cn(
            "inline-flex min-w-0 max-w-full items-center gap-1 rounded-full bg-panel px-2 py-1 text-meta ring-1 ring-inset ring-line/70",
            state === "working"
              ? "text-accent"
              : state === "done"
                ? "text-ok"
                : state === "stopped"
                  ? "text-ink-3"
                  : "text-ink-2",
          )}
        >
          <span
            aria-hidden
            className="grid size-4 shrink-0 place-items-center rounded-full bg-raised text-micro font-semibold"
            style={{ color: colorOf(room, name) }}
          >
            {name[0]?.toUpperCase()}
          </span>
          <span className="min-w-0 font-medium wrap-anywhere">{name}</span>
          {state === "working" ? (
            <LoaderCircle aria-hidden size={12} className="shrink-0 animate-spin motion-reduce:animate-none" />
          ) : state === "done" ? (
            <CircleCheck aria-hidden size={12} />
          ) : state === "replied" ? (
            <CornerDownRight aria-hidden size={12} />
          ) : (
            <CircleStop aria-hidden size={12} />
          )}
          {state}
        </li>
      ))}
    </ul>
  );
}

function workingOn(room: Room, messages: RoomMessage[]) {
  const names = new Set<string>();
  for (const m of messages) {
    for (const w of room.work?.[m.id] ?? []) if (w.state === "working") names.add(w.name);
  }
  if (!names.size) return "";
  return new Intl.ListFormat("en").format(names) + (names.size === 1 ? " is" : " are") + " working on this";
}

function ThreadActivity({ text }: { text: string }) {
  if (!text) return null;
  return (
    <p className="flex items-center gap-1.5 text-meta text-accent wrap-anywhere">
      <LoaderCircle aria-hidden size={12} className="shrink-0 animate-spin motion-reduce:animate-none" />
      {text}
    </p>
  );
}

const reactionInfo: Record<RoomReaction, { emoji: string; label: string }> = {
  approve: { emoji: "✅", label: "Approve" },
  agree: { emoji: "👍", label: "Agree" },
  looking: { emoji: "👀", label: "Looking at it" },
  disagree: { emoji: "❌", label: "Disagree" },
  unclear: { emoji: "❓", label: "Unclear" },
};
const reactionNames = Object.keys(reactionInfo) as RoomReaction[];

/** Who has picked a message, and whether it is handled. */
function picked(m: RoomMessage) {
  const pick = m.marks?.find((x) => x.mark === "pick");
  return pick ? { by: pick.by, done: !!m.marks?.some((x) => x.mark === "done" && x.by === pick.by) } : undefined;
}

/** "Wren is on it", or "Wren handled it": the others wait for a picker. */
function PickBadge({ m }: { m: RoomMessage }) {
  const p = picked(m);
  if (!p) return null;
  const who = p.by === "manager" ? "You" : p.by;
  return p.done ? (
    <span className="flex items-center gap-1 font-medium text-ok" title={`${who} picked this up and handled it`}>
      <CircleCheck size={11} /> {who} handled it
    </span>
  ) : (
    <span
      className="flex items-center gap-1 rounded bg-accent-soft px-1.5 py-px font-medium text-accent"
      title={`${who} picked this up; the others wait for them`}
    >
      <Hand size={11} /> {who} {who === "You" ? "are" : "is"} on it
    </span>
  );
}

/** The reactions on a message, by kind, with who gave them on hover. Yours
 * toggle on click. */
function Reactions({ room, m }: { room: Room; m: RoomMessage }) {
  const qc = useQueryClient();
  const groups = reactionNames
    .map((r) => ({ r, by: (m.marks ?? []).filter((x) => x.mark === r).map((x) => x.by) }))
    .filter((g) => g.by.length > 0);
  if (groups.length === 0) return null;
  const toggle = (r: RoomReaction, mine: boolean) =>
    api
      .markMessage(room.id, m.id, r, { remove: mine })
      .then(() => qc.invalidateQueries({ queryKey: keys.roomMessages(room.id) }))
      .catch((e: Error) => toast.error(e.message));
  return (
    <div className="mt-1.5 flex flex-wrap gap-1">
      {groups.map(({ r, by }) => {
        const mine = by.includes("manager");
        const names = by.map((b) => (b === "manager" ? "you" : b)).join(", ");
        const label = `${reactionInfo[r].label}: ${names}`;
        return (
          <button
            key={r}
            onClick={() => room.status === "open" && m.author !== "manager" && toggle(r, mine)}
            title={label}
            aria-label={label}
            className={cn(
              "flex items-center gap-1 rounded-full border px-1.5 py-px text-meta",
              mine ? "border-accent/40 bg-accent-soft text-accent" : "border-line bg-raised text-ink-2",
            )}
          >
            <span aria-hidden>{reactionInfo[r].emoji}</span>
            <span className="max-w-[160px] truncate">{by.length > 2 ? by.length : names}</span>
          </button>
        );
      })}
    </div>
  );
}

/** On hover: react to a message, or pick it for a member. Disagreeing or
 * finding it unclear also opens a reply to its author. */
function MarkBar({
  room,
  m,
  onThread,
  expanded,
}: {
  room: Room;
  m: RoomMessage;
  onThread?: (root: number) => void;
  expanded: boolean;
}) {
  const qc = useQueryClient();
  // Where the member list opens: fixed to the window, so the chat's scroll
  // area never clips it, on whichever side of the button has more room.
  const [picking, setPicking] = useState<{
    top?: number;
    bottom?: number;
    right: number;
    /** Which list it shows: members to pick for, or states. */
    of: "pick" | "state";
  } | null>(null);
  const place = (e: ReactMouseEvent<HTMLButtonElement>, of: "pick" | "state") => {
    const b = e.currentTarget.getBoundingClientRect();
    const right = Math.min(window.innerWidth - b.right, Math.max(0, window.innerWidth - 168));
    const below = window.innerHeight - b.bottom;
    setPicking((x) =>
      x?.of === of
        ? null
        : below >= 200 || below >= b.top
          ? { top: b.bottom + 4, right, of }
          : { bottom: window.innerHeight - b.top + 4, right, of },
    );
  };
  const setState = (state: string) =>
    api
      .setMessageState(room.id, m.id, state)
      .then(() => qc.invalidateQueries({ queryKey: keys.roomMessages(room.id) }))
      .catch((e: Error) => toast.error(e.message));
  const menu = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!picking) return;
    // Fixed in place, it would drift from its message: scrolling the chat
    // closes it. Scrolling its own long list does not.
    const close = (e: Event) => {
      if (e.target instanceof Node && menu.current?.contains(e.target)) return;
      setPicking(null);
    };
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    return () => {
      window.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
    };
  }, [picking]);
  const p = picked(m);
  const mark = (r: RoomMark, opts: { remove?: boolean; for?: string } = {}) =>
    api
      .markMessage(room.id, m.id, r, opts)
      .then(() => qc.invalidateQueries({ queryKey: keys.roomMessages(room.id) }))
      .catch((e: Error) => toast.error(e.message));
  const mine = (r: RoomReaction) => !!m.marks?.some((x) => x.mark === r && x.by === "manager");
  const own = m.author === "manager";
  const present = inRoom(room).some((x) => x.name.toLowerCase() === m.author.toLowerCase());
  return (
    <span
      className={cn(
        "absolute -top-3 right-3 z-10 flex items-center gap-0.5 rounded-md border border-line bg-panel px-1 py-0.5 text-ink-3 shadow-float group-focus-within:opacity-100 group-hover:opacity-100",
        picking ? "opacity-100" : "opacity-0",
        expanded
          ? "touch:static touch:mb-2 touch:flex-wrap touch:opacity-100 touch:[&_button]:min-h-10 touch:[&_button]:min-w-10 max-sm:static max-sm:mb-2 max-sm:flex-wrap max-sm:opacity-100 max-sm:[&_button]:min-h-10 max-sm:[&_button]:min-w-10"
          : "touch:hidden max-sm:hidden",
      )}
    >
      {onThread && (
        <button
          type="button"
          className="hidden items-center gap-1 px-1 text-meta text-accent-ink max-sm:flex"
          onClick={() => onThread(m.reply_to || m.id)}
        >
          <CornerDownRight size={14} /> {m.reply_to ? `Thread #${m.reply_to}` : "Reply"}
        </button>
      )}
      {!own &&
        reactionNames.map((r) => (
          <button
            key={r}
            onClick={() => {
              void mark(r, { remove: mine(r) });
              // Say why in the thread, where the author can answer.
              if (!mine(r) && (r === "disagree" || r === "unclear") && present) onThread?.(m.reply_to || m.id);
            }}
            title={`${reactionInfo[r].label}${r === "approve" ? `: tells ${m.author}` : ""}`}
            aria-label={`${reactionInfo[r].label} #${m.id}`}
            className={cn("rounded px-0.5 text-meta hover:bg-raised", mine(r) && "bg-accent-soft")}
          >
            {reactionInfo[r].emoji}
          </button>
        ))}
      {p && !p.done ? (
        <button
          onClick={() => void mark("pick", { remove: true })}
          className="ml-1 rounded px-1 text-micro hover:bg-raised hover:text-ink-2"
          title={`Release: ${p.by} is no longer on it`}
        >
          Release
        </button>
      ) : (
        !p && (
          <button
            onClick={(e) => place(e, "pick")}
            className="ml-1 flex items-center gap-1 rounded px-1 text-micro hover:bg-raised hover:text-ink-2"
            title="Give this to one member; the others wait for them"
            aria-expanded={picking?.of === "pick"}
          >
            <Hand size={11} /> Pick for…
          </button>
        )
      )}
      {room.states && (
        <button
          onClick={(e) => place(e, "state")}
          className="ml-0.5 rounded px-1 text-micro hover:bg-raised hover:text-ink-2"
          title="Say where this stands; it wakes no one"
          aria-expanded={picking?.of === "state"}
        >
          State
        </button>
      )}
      {picking?.of === "state" && (
        <span
          ref={menu}
          style={{ top: picking.top, bottom: picking.bottom, right: picking.right }}
          className="fixed z-50 flex max-h-56 min-w-[160px] flex-col overflow-y-auto rounded-lg border border-line bg-panel py-1 shadow-float"
        >
          {Object.keys(knownStates)
            .filter((x) => x !== needsApproval && x !== m.state)
            .map((x) => (
              <button
                key={x}
                onClick={() => {
                  setPicking(null);
                  void setState(x);
                }}
                className="flex items-center gap-2 px-3 py-1 text-left text-meta text-ink hover:bg-raised"
              >
                <span className={cn("size-1.5 rounded-full", stateDots[x])} /> {x}
              </button>
            ))}
          {m.state && (
            <button
              onClick={() => {
                setPicking(null);
                void setState("");
              }}
              className="border-t border-line px-3 py-1 text-left text-meta text-ink-3 hover:bg-raised"
            >
              Clear
            </button>
          )}
        </span>
      )}
      {picking?.of === "pick" && (
        <span
          ref={menu}
          style={{ top: picking.top, bottom: picking.bottom, right: picking.right }}
          className="fixed z-50 flex max-h-48 min-w-[140px] flex-col overflow-y-auto rounded-lg border border-line bg-panel py-1 shadow-float"
        >
          {inRoom(room).map((x) => (
            <button
              key={x.name}
              onClick={() => {
                setPicking(null);
                void mark("pick", { for: x.name });
              }}
              className="flex items-center gap-2 px-3 py-1 text-left text-meta text-ink hover:bg-raised"
            >
              <StatusIcon m={x} /> {x.name}
            </button>
          ))}
        </span>
      )}
    </span>
  );
}

/** The lead answers the manager's messages to everyone first. The badge
 * shows on it; on the others, a button makes them lead. */
function LeadBadge({ room, m, onChange, badge }: { room: Room; m: RoomMember; onChange: () => void; badge?: boolean }) {
  if (room.lead === undefined) return null; // an older core: no leads
  const lead = room.lead.toLowerCase() === m.name.toLowerCase();
  // The badge sits beside the name; the button to make one lead, lower down.
  if (!!badge !== lead) return null;
  const set = (name: string) => api.setLead(room.id, name).then(onChange, (e: Error) => toast.error(e.message));
  if (lead) {
    const chosen = !!room.lead_choice && room.lead_choice.toLowerCase() === m.name.toLowerCase();
    return (
      <button
        onClick={() => chosen && void set("")}
        title={`The lead answers messages to everyone first. ${chosen ? "Click to restore the default." : ""} The default is the planner or the longest-standing member.`}
        className="flex items-center gap-0.5 rounded bg-warn/15 px-1 py-px text-[10.5px] font-medium text-warn"
      >
        <Crown size={10} /> Lead
      </button>
    );
  }
  if (room.status !== "open") return null;
  return (
    <button
      onClick={() => void set(m.name)}
      title={`Make ${m.name} the lead: it answers your messages to everyone first`}
      className="hidden shrink-0 rounded px-1 text-[10.5px] text-ink-3 group-focus-within/member:block group-hover/member:block hover:bg-raised hover:text-ink-2"
    >
      Make lead
    </button>
  );
}

/** Who has read a message: one tick until everyone it is for has read it,
 * two after; with several readers, how many, and their names on hover. */
function Receipt({ readBy, id, answered = [] }: { readBy: RoomMember[]; id: number; answered?: string[] }) {
  if (readBy.length === 0) return null;
  // A member who answered a message has read it, even if it caught up
  // some other way than room_read (a pane agent reading the database).
  const seen = (x: RoomMember) => x.last_read >= id || answered.includes(x.name);
  const read = readBy.filter(seen);
  const all = read.length === readBy.length;
  const names = (xs: RoomMember[]) => xs.map((x) => x.name).join(", ");
  const unread = readBy.filter((x) => !seen(x));
  const label = [read.length ? `Read by ${names(read)}` : "", unread.length ? `not yet by ${names(unread)}` : ""]
    .filter(Boolean)
    .join("; ");
  return (
    <span className={cn("flex items-center gap-0.5", all ? "text-ok" : "text-ink-3")} title={label} aria-label={label}>
      {all ? <CheckCheck size={12} /> : <Check size={12} />}
      {readBy.length > 1 && (
        <span className="tabular-nums">
          {read.length}/{readBy.length}
        </span>
      )}
    </span>
  );
}

/** The states the room colours; any other is a member's own words. */
const knownStates: Record<string, string> = {
  [needsApproval]: "bg-warn/15 text-warn",
  approved: "bg-ok/15 text-ok",
  "changes requested": "bg-danger/15 text-danger",
  "in progress": "bg-accent-soft text-accent",
  ready: "bg-ok/15 text-ok",
  blocked: "bg-danger/15 text-danger",
  done: "bg-ok/15 text-ok",
};
const stateDots: Record<string, string> = {
  approved: "bg-ok",
  "changes requested": "bg-danger",
  "in progress": "bg-accent",
  ready: "bg-ok",
  blocked: "bg-danger",
  done: "bg-ok",
};

function waitingWords(pending: RoomMessage[]) {
  const approvals = pending.filter((m) => m.state === needsApproval).length;
  const questions = pending.length - approvals;
  return [
    questions && `${questions} ${questions === 1 ? "question" : "questions"} to answer`,
    approvals && `${approvals} to approve`,
  ]
    .filter(Boolean)
    .join(" · ");
}

/** Where a message stands, and who said so. */
function StateTag({ room, m }: { room: Room; m: RoomMessage }) {
  return (
    <span
      className={cn("rounded px-1.5 py-px text-[10.5px] font-medium", knownStates[m.state!] ?? "bg-raised text-ink-2")}
      title={m.state_by ? `Set by ${m.state_by === "manager" ? "you" : labelOf(room, m.state_by)}` : undefined}
    >
      {m.state}
    </span>
  );
}

/** Under a thread's first message: how many replies, from whom, and when the last came. */
function ThreadLink({ room, replies, onOpen }: { room: Room; replies: RoomMessage[]; onOpen: () => void }) {
  const who = [...new Set(replies.map((r) => r.author))];
  const last = replies[replies.length - 1];
  const active = workingOn(room, replies);
  return (
    <button
      onClick={onOpen}
      className="mt-2 flex max-w-full min-w-0 flex-col gap-1 rounded-md px-1.5 py-1 text-left text-meta text-accent hover:bg-raised touch:min-h-10"
      title="Open the thread"
    >
      <span className="flex w-full min-w-0 items-center gap-2">
        <span className="flex shrink-0 -space-x-1">
          {who.slice(0, 4).map((n) => (
            <span key={n} className="size-2 rounded-full ring-1 ring-bg" style={{ background: colorOf(room, n) }} />
          ))}
        </span>
        <span className="shrink-0 font-medium whitespace-nowrap">
          {replies.length} {replies.length === 1 ? "reply" : "replies"}
        </span>
        <span className="min-w-0 truncate text-ink-3">
          {active || (
            <>
              {who.map((n) => (n === "manager" ? "you" : n)).join(", ")} · {relTime(last.created_at)}
            </>
          )}
        </span>
      </span>
      {last.to === "manager" && last.author !== "agent-hub" && (
        <span className="block w-full truncate text-ink-2">
          <span className="font-medium">{last.author}</span> · {gist(last.body)}
        </span>
      )}
    </button>
  );
}

const threadWidthKey = "rooms.threadWidth";

/** Only this frame rerenders on each drag. The chat keeps its split-view
 * geometry underneath the expanded panel, so neither scroll nor drafts reset. */
function ThreadFrame({
  activity,
  roomWidth,
  expanded,
  setExpanded,
  title,
  onClose,
  children,
}: {
  activity: string;
  roomWidth: number;
  expanded: boolean;
  setExpanded: (expanded: boolean) => void;
  title: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const [saved, setSaved] = useState(() => localStorage.getItem(threadWidthKey));
  const [drag, setDrag] = useState<number | null>(null);
  const start = useRef(0);
  const { width, max, full } = threadLayout(roomWidth, drag === null ? saved : String(drag));
  const resize = (next: number) => {
    const value = String(Math.max(minThreadWidth, Math.min(max, Math.round(next))));
    localStorage.setItem(threadWidthKey, value);
    setSaved(value);
  };

  useEffect(() => {
    function escape(e: KeyboardEvent) {
      if (e.key !== "Escape" || e.repeat || e.isComposing || e.defaultPrevented) return;
      if (document.querySelector('dialog[open], [role="dialog"], [role="alertdialog"]')) return;
      if (expanded && !full) setExpanded(false);
      else onClose();
    }
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  }, [expanded, full, setExpanded, onClose]);

  return (
    <>
      {/* On wide screens reserve the same space in both modes. Narrower screens use a drawer. */}
      <div aria-hidden className="hidden shrink-0 2xl:block" style={{ width }} />
      <aside
        aria-label={title}
        className="absolute inset-y-0 right-0 z-30 flex max-w-full flex-col border-l border-line bg-panel shadow-float 2xl:shadow-none"
        style={{ width: expanded || full ? "100%" : width }}
      >
        {!full && !expanded && (
          <div
            role="separator"
            aria-label="Resize thread"
            aria-orientation="vertical"
            aria-valuemin={minThreadWidth}
            aria-valuemax={max}
            aria-valuenow={width}
            aria-valuetext={`${width} pixels`}
            tabIndex={0}
            title="Drag or use the left and right arrow keys to resize the thread"
            className="group absolute inset-y-0 -left-2 z-10 flex w-4 touch-none cursor-col-resize items-center justify-center select-none"
            onPointerDown={(e) => {
              if (!e.isPrimary || e.button !== 0) return;
              e.currentTarget.setPointerCapture(e.pointerId);
              start.current = e.clientX + width;
              setDrag(width);
            }}
            onPointerMove={(e) => {
              if (e.currentTarget.hasPointerCapture(e.pointerId)) {
                setDrag(Math.max(minThreadWidth, start.current - e.clientX));
              }
            }}
            onLostPointerCapture={() => {
              resize(width);
              setDrag(null);
            }}
            onKeyDown={(e) => {
              const step = e.shiftKey ? 50 : 10;
              if (e.key === "ArrowLeft") resize(width + step);
              else if (e.key === "ArrowRight") resize(width - step);
              else if (e.key === "Home") resize(minThreadWidth);
              else if (e.key === "End") resize(max);
              else return;
              e.preventDefault();
            }}
          >
            <span
              className={cn(
                "h-12 w-1 rounded-full group-hover:bg-accent group-focus-visible:bg-accent",
                drag === null ? "bg-line-strong" : "bg-accent",
              )}
            />
          </div>
        )}
        <div className="flex shrink-0 items-center gap-2 border-b border-line px-4 py-2.5">
          <div className="mr-auto min-w-0">
            <h3 className="text-body font-semibold">{title}</h3>
            <ThreadActivity text={activity} />
          </div>
          {!full && (
            <Button size="sm" variant="ghost" onClick={() => setExpanded(!expanded)}>
              {expanded ? <ArrowLeft size={14} /> : <Maximize2 size={14} />}
              {expanded ? "Back" : "Expand"}
            </Button>
          )}
          <button
            onClick={onClose}
            aria-label="Close the thread"
            className={cn(
              "rounded p-1 text-ink-3 hover:bg-hover hover:text-ink",
              full && "order-first -ml-2 grid size-10 place-items-center",
            )}
          >
            {full ? <ArrowLeft size={18} /> : <X size={14} />}
          </button>
        </div>
        {children}
      </aside>
    </>
  );
}

/** A thread beside the room: its first message, the replies, and a reply
 * box, which writes to the people in the thread rather than the room. */
function ThreadPanel({
  activity,
  sessions,
  room,
  root,
  replies,
  pendingIds,
  answerAt,
  focus,
  onSent,
}: {
  room: Room;
  activity: string;
  sessions: Sessions;
  root?: RoomMessage;
  replies: RoomMessage[];
  pendingIds: Set<number>;
  answerAt: Map<number, number>;
  focus: { id: number; key: string } | null;
  onSent: () => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const shown = useRef<string | null>(null);
  const pinned = useRef(true);
  // Who a reply goes to by default, as the server works it out: everyone in
  // the thread still in the room. With nobody, you choose; it never widens
  // to the room by itself.
  const present = inRoom(room);
  const inThread = root
    ? present.filter((x) =>
        [root.author, ...root.to.split(","), ...replies.map((r) => r.author)].some(
          (n) => n.trim().toLowerCase() === x.name.toLowerCase(),
        ),
      )
    : [];
  const [pick, setPick] = useState<string | null>(null);
  // New replies keep it at the bottom, unless a jump asked for one reply.
  useLayoutEffect(() => {
    const el = focus && focus.key !== shown.current ? document.getElementById(`t-${focus.id}`) : null;
    if (el && focus) {
      shown.current = focus.key;
      pinned.current = false;
      el.scrollIntoView({ block: "center" });
      el.animate([{ boxShadow: "0 0 0 3px var(--warn)" }, { boxShadow: "0 0 0 0 transparent" }], { duration: 1400 });
      return;
    }
    if (pinned.current) box.current?.scrollTo({ top: box.current.scrollHeight });
  }, [replies.length, focus]);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const observer = new ResizeObserver(() => {
      if (pinned.current) el.scrollTop = el.scrollHeight;
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const bubble = (m: RoomMessage) => (
    <Bubble
      key={m.id}
      domId={`t-${m.id}`}
      room={room}
      m={m}
      pending={pendingIds.has(m.id)}
      answers={answerAt.get(m.id)}
      onAnswered={onSent}
      sessions={sessions}
    />
  );
  return (
    <>
      <div
        ref={box}
        onScroll={(e) => {
          const el = e.currentTarget;
          pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
        }}
        className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto px-3 py-3"
      >
        {root ? (
          <>
            {bubble(root)}
            <p className="px-1 text-micro text-ink-3">
              {replies.length === 0
                ? "No replies yet."
                : `${replies.length} ${replies.length === 1 ? "reply" : "replies"}`}
            </p>
            {replies.map(bubble)}
          </>
        ) : (
          <p className="text-meta text-ink-3">This message is no longer in the room.</p>
        )}
      </div>
      {root && room.status === "open" && (
        <div className="shrink-0 border-t border-line px-3 py-3">
          {activity && (
            <div role="status" className="mb-2 max-sm:hidden">
              <ThreadActivity text={activity} />
            </div>
          )}
          {inThread.length === 0 && (
            <div className="mb-2 flex flex-wrap items-center gap-1.5 text-meta">
              <span className="text-ink-3">Nobody in this thread is in the room. Send to</span>
              <Pill on={pick === "all"} onClick={() => setPick("all")}>
                Everyone
              </Pill>
              {present.map((x) => (
                <Pill key={x.name} on={pick === x.name} onClick={() => setPick(x.name)}>
                  {x.name}
                </Pill>
              ))}
            </div>
          )}
          {/* Always mounted, so a draft survives the last one in the thread leaving. */}
          <QuickReply
            room={room}
            to={inThread.length > 0 ? "" : (pick ?? "")}
            blocked={inThread.length === 0 && !pick}
            replyTo={root.id}
            kind="message"
            placeholder="Reply in the thread…"
            label="Reply"
            onSent={onSent}
            autoFocus
          />
          <p className="mt-1.5 text-micro text-ink-3">
            {inThread.length > 0
              ? `Goes to ${inThread.map((x) => x.name).join(", ")}, not the whole room.`
              : pick === "all"
                ? "Goes to everyone in the room, in this thread."
                : pick
                  ? `Goes to ${pick}, in this thread.`
                  : "Choose who the reply is for."}
          </p>
        </div>
      )}
    </>
  );
}

/** The header button that shows or hides the right panel, with how many are in the room. */
function MembersToggle({ members, on, onClick }: { members: RoomMember[]; on: boolean; onClick: () => void }) {
  const blocked = members.some((m) => m.state === "blocked");
  return (
    <button
      onClick={onClick}
      title={on ? "Hide the members" : "Show the members"}
      aria-label={on ? "Hide the members" : "Show the members"}
      aria-pressed={on}
      className={cn(
        "relative flex h-7 touch:min-h-10 items-center gap-1.5 rounded-md border px-2 text-meta transition-colors max-sm:min-h-10 max-sm:border-0 max-sm:px-1",
        on ? "border-accent/40 bg-accent-soft text-accent" : "border-line text-ink-2 hover:bg-hover hover:text-ink",
      )}
    >
      <Users size={13} />
      <span className="tabular-nums">{members.length}</span>
      {/* One dot per member, in its state's colour, so a glance tells who is busy. */}
      <span className="flex -space-x-0.5">
        {members.slice(0, 4).map((m) => (
          <StateDot key={m.name} m={m} className="ring-1 ring-panel" />
        ))}
      </span>
      {blocked && <span className="absolute -top-1 -right-1 size-2 rounded-full bg-warn ring-2 ring-panel" />}
    </button>
  );
}

/** Keep snippets literal in room Markdown, including links, images and
 * code fences from the source note. Strip the FTS highlight markers. */
function useKnowledgePost(query: string) {
  const [result, setResult] = useState<{ query: string; body?: string; error?: string }>();
  useEffect(() => {
    if (!query) return;
    let live = true;
    const timer = setTimeout(async () => {
      try {
        const hits = await api.search(query);
        if (!live) return;
        const clean = (s: string) => s.replaceAll("\x02", "").replaceAll("\x03", "").replace(/\s+/g, " ").trim();
        const lines = (hits ?? []).slice(0, 5).map((hit) => {
          const snippet = clean(hit.snippet);
          return `    ${clean(hit.title)} [[${hit.slug}]]\n    ${snippet.length > 240 ? snippet.slice(0, 240) + "…" : snippet}`;
        });
        setResult(
          lines.length
            ? { query, body: "Knowledge base results\n\n" + lines.join("\n\n") }
            : { query, error: "No notes found." },
        );
      } catch (e) {
        if (live) setResult({ query, error: (e as Error).message });
      }
    }, 250);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [query]);
  return query && result?.query === query ? result : undefined;
}

function Composer({
  room,
  to,
  setTo,
  onSent,
}: {
  room: Room;
  to: string[];
  setTo: (f: (t: string[]) => string[]) => void;
  onSent: () => void;
}) {
  const postError = useRoomPostError(room.id);
  const [text, setText] = useRoomDraft<string>(room.id, "composer", "");
  const [busy, setBusy] = useState(false);
  const [pick, setPick] = useState(0);
  const ref = useGrow(text);
  const { pending, add, ...paste } = useImagePaste(ref, setText);
  const members = inRoom(room);
  const kb = /^\s*\/kb(?:\s|$)/i.test(text);
  const query = kb ? text.trim().slice(3).trim() : "";
  const result = useKnowledgePost(query);

  // The caret can sit in the middle of a name. Replace the whole token
  // on completion, preserving punctuation and the rest of the draft.
  const [caret, setCaret] = useState<number | null>(null);
  const at = kb || caret === null ? null : /(?:^|\s)@([\p{L}\p{N}_-]*)$/u.exec(text.slice(0, caret));
  const matches = at ? members.filter((m) => m.name.toLowerCase().startsWith(at[1].toLowerCase())) : [];
  const active = matches.length ? pick % matches.length : -1;
  const selected = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    selected.current?.scrollIntoView({ block: "nearest" });
  }, [active, matches.length]);

  // Place the caret before the next keystroke, even on a slow frame.
  const completion = useRef<number | null>(null);
  useLayoutEffect(() => {
    const pos = completion.current;
    if (pos !== null) {
      ref.current?.setSelectionRange(pos, pos);
      completion.current = null;
    }
  }, [text, caret, ref]);

  const complete = (name: string) => {
    if (!at || caret === null) return;
    const start = caret - at[1].length;
    const rest = text.slice(caret).replace(/^[\p{L}\p{N}_-]*/u, "");
    const after = rest || " ";
    const pos = start + name.length + (/^\s/.test(after) ? 1 : 0);
    setText(text.slice(0, start) + name + after);
    setCaret(null);
    completion.current = pos;
  };

  // Leading names still act as addresses. Inline mentions stay in the
  // body, and route only this draft, even when typed without the menu.
  const routed = leadingNames(text, room.members);
  const inline = /(?<!\S)@([\p{L}\p{N}_-]+)(?=$|\s|[.,!?:;)])/gu;
  const recipients = new Set([...to, ...routed.names]);
  for (const [, name] of routed.body.matchAll(inline)) {
    const member = room.members.find((m) => m.name.toLowerCase() === name.toLowerCase());
    if (member) recipients.add(member.name);
  }
  // Never silently broadcast when a recipient leaves.
  const gone = [...recipients].filter((n) => !members.some((m) => m.name === n));
  // Removing a recipient strips its address, but keeps its name in prose.
  const drop = (name?: string) => {
    setTo((t) => (name ? t.filter((x) => x !== name) : []));
    const remove = (n: string) =>
      name
        ? n.toLowerCase() === name.toLowerCase()
        : room.members.some((m) => m.name.toLowerCase() === n.toLowerCase());
    const head = text.slice(0, text.length - routed.body.length);
    setText(
      head.replace(/@(\S+)\s*/g, (all, n) => (remove(n) ? "" : all)) +
        routed.body.replace(inline, (all, n) => (remove(n) ? n : all)),
    );
  };

  const body = kb ? result?.body : routed.body;
  const disabled = busy || pending || !body?.trim() || (!kb && gone.length > 0);
  const send = async () => {
    if (!body || disabled) return;
    setBusy(true);
    try {
      await api.postToRoom(room.id, body, kb ? [] : [...recipients]);
      setText((now) => (now === text ? "" : now));
      onSent();
    } catch (e) {
      postError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="group/reply shrink-0 border-t border-line px-3 py-2.5 @lg:px-5">
      <div className="mx-auto flex max-w-[820px] flex-col gap-2">
        {!text && !busy && !pending && (
          <ReplySuggestions
            choose={(value) => {
              setText(value);
              ref.current?.focus({ preventScroll: true });
            }}
          />
        )}
        {kb ? (
          <div className="text-meta text-ink-2">
            <p className="font-medium">Post search results to everyone</p>
            {result?.body ? (
              <pre className="mt-1 max-h-40 overflow-auto rounded-lg bg-raised p-2 text-micro whitespace-pre-wrap break-words">
                {result.body}
              </pre>
            ) : (
              <p role="status" className="text-ink-3">
                {result?.error ?? (query ? "Searching…" : "Type /kb followed by your search.")}
              </p>
            )}
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-1.5 text-meta touch:flex-nowrap touch:overflow-x-auto touch:py-1 touch:px-1 touch:[&>button]:shrink-0">
            <span className="text-ink-3">To</span>
            <Pill on={recipients.size === 0} onClick={() => drop()}>
              Everyone
            </Pill>
            {members.map((m) => (
              <Pill
                key={m.name}
                on={recipients.has(m.name)}
                onClick={() => (recipients.has(m.name) ? drop(m.name) : setTo((t) => [...t, m.name]))}
              >
                <StatusIcon m={m} />
                {m.name}
              </Pill>
            ))}
            {gone.map((n) => (
              <button
                key={n}
                onClick={() => drop(n)}
                title="Left the room; click to remove"
                className="rounded-full touch:min-h-10 border border-danger/40 px-2.5 py-0.5 text-danger line-through hover:bg-danger/10"
              >
                {n} left ×
              </button>
            ))}
            <span className="ml-auto hidden items-center gap-1 text-micro text-ink-3 @[600px]:flex">
              <Kbd>↵</Kbd> send · <Kbd>⇧↵</Kbd> new line · <Kbd>@</Kbd> name · <Kbd>/kb</Kbd> search · paste images
            </span>
          </div>
        )}
        <div className="relative flex items-end gap-2">
          {matches.length > 0 && (
            <div
              id="room-mentions"
              role="listbox"
              aria-label="Room members"
              className="absolute bottom-full left-0 z-20 mb-1 max-h-48 min-w-[180px] overflow-y-auto rounded-lg border border-line bg-panel py-1 shadow-float"
            >
              {matches.map((m, i) => (
                <button
                  key={m.name}
                  id={`room-mention-${i}`}
                  role="option"
                  aria-selected={i === active}
                  ref={i === active ? selected : undefined}
                  tabIndex={-1}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => complete(m.name)}
                  className={cn(
                    "flex w-full items-center gap-2 px-3 py-1.5 text-left text-meta",
                    i === active ? "bg-accent-soft text-accent" : "hover:bg-raised",
                  )}
                >
                  <span className="size-1.5 rounded-full" style={{ background: kindInfo[m.kind].color }} />
                  {m.name}
                  {m.role && <span className="text-ink-3">{m.role}</span>}
                </button>
              ))}
            </div>
          )}
          {!kb && <ImagePicker add={add} pending={pending} disabled={busy} />}
          <textarea
            ref={ref}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setCaret(e.target.selectionStart);
              setPick(0);
            }}
            aria-autocomplete="list"
            aria-controls={matches.length ? "room-mentions" : undefined}
            aria-activedescendant={matches.length ? `room-mention-${active}` : undefined}
            onBlur={() => setCaret(null)}
            onSelect={({ currentTarget: el }) =>
              setCaret(el.selectionStart === el.selectionEnd ? el.selectionStart : null)
            }
            {...paste}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (matches.length > 0) {
                if (e.key === "Escape") {
                  e.preventDefault();
                  setCaret(null);
                  return;
                }
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  e.preventDefault();
                  setPick((p) => p + (e.key === "ArrowDown" ? 1 : matches.length - 1));
                  return;
                }
                if (
                  (e.key === "Tab" && !e.shiftKey) ||
                  (e.key === "Enter" && !e.shiftKey && !e.metaKey && !e.ctrlKey)
                ) {
                  e.preventDefault();
                  complete(matches[active].name);
                  return;
                }
              }
              sendKey(e, send);
            }}
            rows={1}
            placeholder={
              recipients.size === 0
                ? "Write to the room…"
                : `Write to ${[...recipients].join(", ")} (everyone can read it)…`
            }
            className="min-h-9 min-w-0 max-sm:max-h-[18dvh] flex-1 resize-none rounded-lg border border-line bg-bg px-3 py-2 text-body outline-none focus:border-accent"
          />
          <Button variant="primary" onClick={send} disabled={disabled}>
            <Send size={14} /> {kb ? "Post to all" : "Send"}
          </Button>
        </div>
      </div>
    </div>
  );
}

function Pill({ on, onClick, children }: { on: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button
      onClick={onClick}
      aria-pressed={on}
      className={cn(
        "flex touch:min-h-10 items-center gap-1.5 rounded-full border px-2.5 py-0.5",
        on ? "border-accent bg-accent-soft text-accent" : "border-line text-ink-2 hover:bg-raised",
      )}
    >
      {children}
    </button>
  );
}

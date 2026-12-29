import { lazy, Suspense, useLayoutEffect, useRef, useState, type MouseEvent, type ReactNode } from "react";
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  Bot,
  ChevronRight,
  CircleStop,
  Keyboard,
  Send,
  SquareTerminal,
  Users,
} from "lucide-react";
import { EmptyState, Loading } from "../components/states";
import { LoadError } from "../components/ListPane";
import { Button, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { api, ApiError, type HostedTerminal, type LiveAgent, type PaneKey, type Room } from "../lib/api";
import { keys, useHostedTerminals, useLiveAgents, useRooms } from "../lib/queries";
import { useAgentLog } from "../lib/useAgentLog";
import { AgentLogView } from "./RoomAgents";
import { cn, headlessSessionPath, isLocalPane, tilde, type SessionBack } from "../lib/util";
import { useVisible } from "../lib/visibility";
import { NewSession } from "./NewSession";
import { SessionMessages } from "./SessionMessages";
import { kindInfo } from "./roomLook";

const TerminalView = lazy(() => import("./HostedTerminal"));

const dot = { working: "bg-accent", idle: "bg-ink-3", done: "bg-ok", blocked: "bg-warn", "": "bg-ink-3" };

function Status({ status }: { status: LiveAgent["status"] }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 text-xs text-ink-2 capitalize">
      <span className={cn("size-2 rounded-full", dot[status])} />
      {status || "Unknown"}
    </span>
  );
}

export function AgentsPage() {
  const { terminal, roomId, member, hostedId } = useParams();
  const [params] = useSearchParams();
  const visible = useVisible();
  // Preserve links from when the subagent library lived at /agents.
  const library = !roomId && !hostedId && (terminal ? !isLocalPane(terminal) : params.has("new"));
  const agents = useLiveAgents(visible && !library && !hostedId);
  const hosted = useHostedTerminals(visible && !terminal && !roomId && !library);
  const terminals = hosted.data ?? [];
  const rooms = useRooms();
  if (hostedId) {
    const current = terminals.find((t) => t.id === hostedId);
    if (current?.state === "live") return <HostedSession key={hostedId} terminal={current} />;
    return <Unavailable error={hosted.isError} pending={hosted.isPending} retry={hosted.refetch} />;
  }
  if (library)
    return (
      <Navigate
        replace
        to={{
          pathname: terminal ? `/subagents/${encodeURIComponent(terminal)}` : "/subagents",
          search: params.toString(),
        }}
      />
    );
  if (roomId && member) {
    const agent = agents.data?.find((a) => a.headless && a.room.id === roomId && a.room.member === member);
    if (agent?.headless)
      return (
        <HeadlessSession
          key={headlessSessionPath(roomId, member)}
          agent={agent}
          available={agents.isSuccess && !agents.isPaused}
        />
      );
    return <Unavailable error={agents.isError} pending={agents.isPending} retry={agents.refetch} />;
  }
  if (terminal) {
    const agent = agents.data?.find((a) => !a.headless && a.terminal === terminal);
    return <PaneSession key={terminal} terminal={terminal} agent={agent} />;
  }

  const live = terminals.filter((t) => t.state === "live");
  const ended = terminals.filter((t) => t.state === "ended");
  const other = agents.data ?? [];
  const rows = agentRows(live, other, rooms.data ?? []);
  const working = rows.filter((r) => r.status === "working");
  const blocked = rows.filter((r) => r.status === "blocked");
  const rest = rows.filter((r) => r.status !== "working" && r.status !== "blocked");
  return (
    <main className="min-w-0 flex-1 overflow-y-auto bg-panel">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="Agents"
          description="Start a session or open a running agent."
          actions={<NewSession folders={[...terminals, ...other].map((t) => t.cwd)} />}
          className="mb-5"
        />
        {hosted.isError && <LoadError what="hosted sessions" retry={hosted.refetch} />}
        {agents.isError && <LoadError what="other agents" retry={agents.refetch} />}
        {!rows.length &&
          (agents.isPending || hosted.isPending ? (
            <Loading what="agents" />
          ) : (
            !agents.isError &&
            !hosted.isError && (
              <EmptyState
                title="No agent sessions available"
                hint="Start a new session to work with Claude or Codex."
              />
            )
          ))}
        {!!working.length && <AgentGroup title="Working now" rows={working} />}
        {!!blocked.length && <AgentGroup title="Waiting for you" rows={blocked} />}
        {!!rest.length && <AgentGroup title={working.length || blocked.length ? "Others" : undefined} rows={rest} />}
        {!!ended.length && (
          <details className="mt-5 text-body text-ink-2">
            <summary className="cursor-pointer">Recently ended ({ended.length})</summary>
            {ended.map((t) => (
              <div key={t.id} className="mt-3 wrap-anywhere">
                <strong>{t.title || t.id}</strong> · {kindInfo[t.kind].label}
                <div className="font-mono text-xs">{tilde(t.cwd)}</div>
              </div>
            ))}
          </details>
        )}
      </div>
    </main>
  );
}

/** The way back from a session: to the room and thread that opened it, by
 * stepping back in history so the room's own Back still works; else Agents. */
function useSessionBack() {
  const back = (useLocation().state as { back?: SessionBack } | null)?.back;
  const navigate = useNavigate();
  if (!back) return { to: "/agents", label: "Back to agents" };
  return {
    to: back.to,
    label: `Back to ${back.label}`,
    onClick: (e: MouseEvent) => {
      if (history.state?.idx > 0) {
        e.preventDefault();
        navigate(-1);
      }
    },
  };
}

function Unavailable({ error, pending, retry }: { error: boolean; pending: boolean; retry: () => void }) {
  const back = useSessionBack();
  return (
    <main className="min-w-0 flex-1 p-4 text-sm">
      <Link to={back.to} onClick={back.onClick} className="inline-flex items-center gap-2 text-accent-ink">
        <ArrowLeft size={16} /> {back.label}
      </Link>
      {error ? (
        <LoadError what="sessions" retry={retry} />
      ) : pending ? (
        <Loading what="session" />
      ) : (
        <p className="mt-5" role="status">
          This agent session is no longer available.
        </p>
      )}
    </main>
  );
}

type Row = {
  path: string;
  kind: LiveAgent["agent"];
  status: LiveAgent["status"];
  title: string;
  badge: string;
  where: string;
  cwd: string;
  room?: { id: string; title: string; member?: string };
  task?: string;
};

const order = { working: 0, blocked: 1, done: 2, idle: 3, "": 4 };

/** One row per open session, with the room it works in and what it is on:
 * its own status line, else the room's task. */
function agentRows(live: HostedTerminal[], other: LiveAgent[], rooms: Room[]): Row[] {
  const byId = new Map(rooms.map((r) => [r.id, r]));
  const place = (ref?: { id: string; title?: string; member?: string }) => {
    if (!ref) return {};
    const r = byId.get(ref.id);
    const said = r?.members.find((m) => m.name === ref.member && !m.left_at)?.status;
    return {
      room: { id: ref.id, title: ref.title || r?.title || ref.id, member: ref.member },
      task: said || r?.task || undefined,
    };
  };
  const rows: Row[] = [
    ...live.map((t) => ({
      path: `/agents/term/${encodeURIComponent(t.id)}`,
      kind: t.kind,
      status: t.status,
      title: t.title || t.id,
      badge: "Hosted",
      where: kindInfo[t.kind].label,
      cwd: t.cwd,
      ...place(t.room),
    })),
    ...other.map((a) => {
      const label = kindInfo[a.agent].label;
      return {
        path: a.headless ? headlessSessionPath(a.room.id, a.room.member) : `/agents/${a.terminal}`,
        kind: a.agent,
        status: a.status,
        title: a.headless ? a.room.member : label,
        badge: a.headless ? "Headless" : a.terminal,
        where: a.headless ? label : a.where,
        cwd: a.cwd,
        ...place(a.room),
      };
    }),
  ];
  // Stable: rows with the same status keep the core's order.
  return rows.sort((x, y) => order[x.status] - order[y.status]);
}

function AgentGroup({ title, rows }: { title?: string; rows: Row[] }) {
  return (
    <section className="mb-5">
      {title && <h2 className="mb-2 text-xs font-semibold tracking-wide text-ink-2 uppercase">{title}</h2>}
      <ul className="divide-y divide-line overflow-hidden rounded-xl border border-line bg-panel">
        {rows.map((r) => (
          <AgentRow key={r.path} {...r} />
        ))}
      </ul>
    </section>
  );
}

function AgentRow({ path, kind, status, title, badge, where, cwd, room, task }: Row) {
  const Icon = badge === "Headless" ? Bot : SquareTerminal;
  return (
    <li>
      <Link
        to={path}
        className="flex items-center gap-2 p-3 hover:bg-hover focus-visible:-outline-offset-2 sm:gap-4 sm:p-4"
      >
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Icon size={16} style={{ color: kindInfo[kind].color }} />
            <span className="text-sm font-semibold wrap-anywhere">{title}</span>
            <span className="text-xs text-ink-2">{badge}</span>
            <span className="ml-auto flex">
              <Status status={status} />
            </span>
          </div>
          {room && (
            <div className="mt-1 flex items-center gap-1.5 text-sm text-accent-ink">
              <Users size={14} className="shrink-0" />
              <span className="font-medium wrap-anywhere">
                {[badge !== "Headless" && room.member, room.title].filter(Boolean).join(" · ")}
              </span>
            </div>
          )}
          {task && <div className="mt-1 line-clamp-2 text-body wrap-anywhere">{task}</div>}
          <div className="mt-1 text-xs text-ink-2 wrap-anywhere">
            {where} ·{" "}
            <span className="font-mono" title={cwd}>
              {tilde(cwd)}
            </span>
          </div>
        </div>
        <ChevronRight className="shrink-0 text-ink-3" size={16} />
      </Link>
    </li>
  );
}

function HostedSession({ terminal: t }: { terminal: HostedTerminal }) {
  const [connected, setConnected] = useState(false);
  const focusTerminal = useRef<(() => void) | null>(null);
  const navigate = useNavigate();
  const qc = useQueryClient();
  return (
    <SessionLayout
      room={t.room}
      heading={
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-sm font-semibold" title={t.title}>
            {t.title || t.id}
          </h1>
          <div className="flex flex-wrap items-center gap-x-2 text-xs text-ink-2">
            {kindInfo[t.kind].label} <Status status={t.status} />
          </div>
          <p className="truncate text-xs text-ink-2" title={t.cwd}>
            {tilde(t.cwd)}
          </p>
          {t.room && (
            <Link
              className="block truncate text-xs text-accent-ink hover:underline touch:min-h-10 touch:py-3"
              to={`/rooms/${t.room.id}`}
            >
              {[t.room.member, t.room.id].filter(Boolean).join(" · ")}
            </Link>
          )}
        </div>
      }
      enabled={connected}
      onType={() => focusTerminal.current?.()}
      onSend={(text) => api.sendToTerminal(t.id, text)}
      onKey={(key) => api.terminalKey(t.id, key)}
      onStop={() => api.interruptTerminal(t.id)}
      onEnd={async () => {
        await api.endTerminal(t.id);
        void qc.invalidateQueries({ queryKey: keys.terminals });
        navigate("/agents", { replace: true });
      }}
    >
      <Suspense fallback={<Loading what="terminal" />}>
        <TerminalView id={t.id} onReady={setConnected} focusRef={focusTerminal} />
      </Suspense>
    </SessionLayout>
  );
}

function Screen({ text }: { text: string }) {
  const box = useRef<HTMLPreElement>(null);
  const [following, setFollowing] = useState(true);
  useLayoutEffect(() => {
    const el = box.current!;
    if (!following) return;
    const bottom = () => {
      el.scrollTop = el.scrollHeight;
    };
    bottom();
    const observer = new ResizeObserver(bottom);
    observer.observe(el);
    return () => observer.disconnect();
  }, [text, following]);
  return (
    <div className="relative min-h-0 flex-1">
      <pre
        ref={box}
        tabIndex={0}
        aria-label="Agent screen"
        className="h-full overflow-auto overscroll-contain bg-[#15151b] p-2.5 font-mono text-xs leading-relaxed wrap-anywhere whitespace-pre-wrap text-[#ededf0] sm:p-5 sm:text-body"
        onScroll={(e) => {
          const el = e.currentTarget;
          setFollowing(el.scrollHeight - el.scrollTop - el.clientHeight < 24);
        }}
      >
        {text}
      </pre>
      {!following && (
        <Button className="absolute right-3 bottom-3" onClick={() => setFollowing(true)}>
          <ArrowDown size={14} /> Latest
        </Button>
      )}
    </div>
  );
}

// Tab accepts the prompt Claude Code suggests in grey.
const quickKeys: PaneKey[] = ["1", "2", "3", "enter", "tab", "esc", "up", "down"];

function PaneSession({ terminal, agent }: { terminal: string; agent?: LiveAgent }) {
  const visible = useVisible();
  const screen = useQuery({
    queryKey: ["agent-screen", terminal],
    queryFn: () => api.agentScreen(terminal),
    enabled: visible,
    refetchInterval: (q) => (q.state.error instanceof ApiError && q.state.error.status === 404 ? false : 2000),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
  const ended = screen.error instanceof ApiError && screen.error.status === 404;
  return (
    <SessionLayout
      room={agent?.room}
      heading={
        <div className="min-w-0 flex-1">
          <h1 className="flex flex-wrap items-center gap-x-2 text-sm font-semibold">
            {agent && kindInfo[agent.agent].label}
            <code className="text-xs font-normal text-ink-2">{terminal}</code>
            {agent && !ended && <Status status={agent.status} />}
          </h1>
          {agent && (
            <p className="truncate text-xs text-ink-2" title={agent.cwd}>
              {agent.where} · {tilde(agent.cwd)}
            </p>
          )}
          {agent?.room && (
            <Link
              className="block truncate text-xs text-accent-ink hover:underline touch:min-h-10 touch:py-3"
              to={`/rooms/${agent.room.id}`}
            >
              {agent.room.member} · {agent.room.title || agent.room.id}
            </Link>
          )}
        </div>
      }
      enabled={screen.isSuccess && !screen.isPaused}
      onSend={(text) => api.sendToAgent(terminal, text)}
      onStop={() => api.interruptAgent(terminal)}
      onKey={(key) => api.pressAgentKey(terminal, key)}
      refresh={() => void screen.refetch()}
    >
      {ended ? (
        <p role="alert" className="m-auto p-4 text-sm text-ink-2">
          This agent session is no longer available.
        </p>
      ) : screen.data ? (
        <Screen text={screen.data.text} />
      ) : screen.isPending ? (
        <Loading what="screen" className="px-3" />
      ) : (
        <p className="m-auto text-sm text-ink-2" role="status">
          Screen unavailable
        </p>
      )}
      {!ended && (screen.isError || screen.isPaused) && (
        <div role="alert" className="mb-2 flex items-center justify-between gap-2 text-xs text-warn">
          Screen offline
          <Button size="sm" onClick={() => screen.refetch()}>
            Try again
          </Button>
        </div>
      )}
    </SessionLayout>
  );
}

function HeadlessSession({ agent, available }: { agent: Extract<LiveAgent, { headless: true }>; available: boolean }) {
  const { id, member, title } = agent.room;
  const log = useAgentLog(id, member);
  const qc = useQueryClient();
  return (
    <SessionLayout
      room={agent.room}
      headless
      heading={
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-sm font-semibold">{member}</h1>
          <p className="text-xs text-ink-2">{kindInfo[agent.agent].label} · Headless</p>
          <Link
            className="block truncate text-xs text-accent-ink hover:underline touch:min-h-10 touch:py-3"
            to={`/rooms/${id}`}
          >
            {title || id}
          </Link>
        </div>
      }
      enabled={available && log.running !== undefined && !log.error}
      onSend={async (text) => {
        await api.postToRoom(id, text, [member]);
        void qc.invalidateQueries({ queryKey: keys.room(id) });
      }}
      onStop={log.running && !log.error ? () => api.stopAgent(id, member) : undefined}
      refresh={log.refresh}
      hint={<>Sending a room message wakes {member} for the next turn. Everyone in the room can read it.</>}
    >
      <div className="min-h-0 flex-1 border-y border-line">
        <AgentLogView log={log} />
      </div>
      {!available && (
        <p role="alert" className="px-3 py-1 text-xs text-warn">
          Agent list offline
        </p>
      )}
    </SessionLayout>
  );
}

function SessionLayout({
  room,
  headless,
  heading,
  children,
  enabled,
  onSend,
  onType,
  onStop,
  onEnd,
  onKey,
  refresh,
  hint,
}: {
  room?: HostedTerminal["room"];
  headless?: boolean;
  heading: ReactNode;
  children: ReactNode;
  enabled: boolean;
  onSend: (text: string) => Promise<unknown>;
  onType?: () => void;
  onStop?: () => Promise<unknown>;
  onEnd?: () => Promise<void>;
  onKey?: (key: PaneKey) => Promise<unknown>;
  refresh?: () => void;
  hint?: ReactNode;
}) {
  const visible = useVisible();
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [ending, setEnding] = useState(false);
  const [messages, setMessages] = useState(false);
  const showMessages = !!room?.member && messages;
  const ready = visible && enabled && !busy && !ending;
  // Composer and quick keys send only on an explicit press. Never queue or retry.
  async function press(action: PaneKey | "stop" | "send") {
    if (!ready) return;
    setBusy(true);
    setError("");
    try {
      if (action === "send") {
        await onSend(draft);
        setDraft((current) => (current === draft ? "" : current));
      } else if (action === "stop") await onStop?.();
      else await onKey?.(action);
      refresh?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn’t send input.");
    } finally {
      setBusy(false);
    }
  }

  async function end() {
    if (!onEnd || busy || !ending) return;
    setBusy(true);
    setError("");
    try {
      await onEnd();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn’t end the session.");
      setEnding(false);
    } finally {
      setBusy(false);
    }
  }

  // The phone keyboard shrinks only the visual viewport on some browsers.
  const panel = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const viewport = window.visualViewport;
    if (!viewport) return;
    const fit = () => {
      const el = panel.current!;
      el.style.height =
        viewport.scale === 1
          ? `${Math.max(0, viewport.height - (el.parentElement?.getBoundingClientRect().top ?? 0))}px`
          : "";
      el.style.top = viewport.scale === 1 ? `${viewport.offsetTop}px` : "";
    };
    fit();
    viewport.addEventListener("resize", fit);
    viewport.addEventListener("scroll", fit);
    return () => {
      viewport.removeEventListener("resize", fit);
      viewport.removeEventListener("scroll", fit);
    };
  }, []);

  const back = useSessionBack();
  return (
    <main ref={panel} className="@container/session relative flex min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-1 px-1 py-2 sm:gap-3 sm:px-4">
        <Link
          to={back.to}
          onClick={back.onClick}
          aria-label={back.label}
          title={back.label}
          className="grid size-10 shrink-0 place-items-center rounded-lg hover:bg-hover"
        >
          <ArrowLeft size={18} />
        </Link>
        {heading}
        {onStop && (
          <Button
            variant="danger"
            className={cn("min-h-10", showMessages && "invisible @[960px]/session:visible")}
            disabled={!ready}
            onClick={() => press("stop")}
          >
            <CircleStop size={14} /> Stop
          </Button>
        )}
      </header>
      {room?.member && (
        <div
          className="flex border-y border-line text-body @[960px]/session:hidden"
          role="group"
          aria-label="Session view"
        >
          {[headless ? "Turn log" : "Terminal", "Room messages"].map((label, index) => (
            <button
              type="button"
              key={label}
              aria-pressed={messages === (index === 1)}
              className="min-h-10 flex-1 border-b-2 border-transparent font-medium text-ink-2 hover:bg-hover aria-pressed:border-accent aria-pressed:text-accent-ink"
              onClick={() => setMessages(index === 1)}
            >
              {label}
            </button>
          ))}
        </div>
      )}
      {/* Keep both views mounted and sized so a tab switch preserves drafts, scroll position and the terminal connection. */}
      <div
        className={cn(
          "grid min-h-0 flex-1 grid-cols-1 grid-rows-1",
          room?.member && "@[960px]/session:grid-cols-[minmax(0,1fr)_360px]",
        )}
      >
        <section
          aria-label={headless ? "Turn log" : "Terminal"}
          className={cn(
            "col-start-1 row-start-1 flex min-w-0 flex-col",
            showMessages && "invisible @[960px]/session:visible",
          )}
        >
          {onEnd && (
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line px-3 py-1 text-xs text-ink-2">
              {ending ? (
                <>
                  <span>This closes the terminal and ends the agent.</span>
                  <div className="flex gap-2">
                    <Button disabled={busy} onClick={() => setEnding(false)}>
                      Cancel
                    </Button>
                    <Button disabled={busy} variant="danger" onClick={end}>
                      Confirm end
                    </Button>
                  </div>
                </>
              ) : (
                <>
                  <span className="any-touch:hidden max-sm:hidden">
                    Hosted by agent-hub · Click the terminal to type
                  </span>
                  <span className="hidden max-sm:contents any-touch:contents">
                    <Button size="sm" className="min-h-9" disabled={!ready} onClick={onType}>
                      <Keyboard size={14} /> Type in terminal
                    </Button>
                  </span>
                  <Button size="sm" variant="ghost" disabled={busy} onClick={() => setEnding(true)}>
                    End session
                  </Button>
                </>
              )}
            </div>
          )}
          {onType ? (
            <div className="contents" inert={ending || busy}>
              {children}
            </div>
          ) : (
            children
          )}
          <div className="bg-panel px-2 pt-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] sm:px-4 sm:py-3">
            {error && (
              <p role="alert" className="mb-2 max-h-20 overflow-y-auto text-sm wrap-anywhere text-danger">
                {error}
              </p>
            )}
            {onKey && (
              <div className="mb-2 grid max-w-md grid-cols-4 gap-1 @[424px]/session:grid-cols-[repeat(3,1fr)_1.4fr_1fr_1fr_1fr_1fr] @[480px]/session:gap-2">
                {quickKeys.map((key) => (
                  <button
                    type="button"
                    key={key}
                    disabled={!ready}
                    onClick={() => press(key)}
                    aria-label={key.charAt(0).toUpperCase() + key.slice(1)}
                    className="grid h-10 min-w-10 place-items-center rounded-md border border-line-strong bg-bg text-xs font-medium capitalize hover:bg-raised active:bg-accent-soft disabled:opacity-50"
                  >
                    {key === "up" ? <ArrowUp size={16} /> : key === "down" ? <ArrowDown size={16} /> : key}
                  </button>
                ))}
              </div>
            )}
            <div className="flex items-end gap-2">
              <textarea
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                aria-label="Message to agent"
                placeholder={headless ? `Message ${room?.member} in the room…` : "Message agent…"}
                rows={2}
                className="min-w-0 flex-1 resize-none rounded-lg border border-line-strong bg-bg px-3 py-2 text-base lg:text-sm"
              />
              <Button
                className="min-h-10"
                variant="primary"
                aria-label="Send"
                disabled={!ready || !draft.trim()}
                onClick={() => press("send")}
              >
                <Send size={14} />
                <span className="hidden sm:inline">Send</span>
              </Button>
            </div>
            {hint && <p className="mt-2 text-xs leading-relaxed wrap-anywhere text-ink-2">{hint}</p>}
          </div>
        </section>
        {room?.member && (
          <aside
            aria-label="Room messages"
            className={cn(
              "col-start-1 row-start-1 flex min-w-0 flex-col bg-panel @[960px]/session:col-start-2 @[960px]/session:border-l @[960px]/session:border-line",
              !showMessages && "invisible @[960px]/session:visible",
            )}
          >
            <SessionMessages key={headlessSessionPath(room.id, room.member)} id={room.id} name={room.member} />
          </aside>
        )}
      </div>
    </main>
  );
}

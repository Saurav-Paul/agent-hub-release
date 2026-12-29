import { usePinnedRooms } from "../lib/roomNavigation";
import { pageIntent } from "../lib/navigation";
import { NotificationBell } from "./Notifications";
import { NavLink, useLocation, useNavigate, useSearchParams } from "react-router";
import * as Dialog from "@radix-ui/react-dialog";
import { motion } from "motion/react";
import {
  Focus,
  Ellipsis,
  Menu,
  Monitor,
  Webhook,
  CalendarClock,
  SquareTerminal,
  Brain,
  PanelsTopLeft,
  BookOpen,
  BookText,
  Bot,
  History,
  KeyRound,
  Network,
  Lightbulb,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Search,
  Server,
  SlidersHorizontal,
  Sparkles,
  Sun,
  Sunrise,
  SunMoon,
  MessagesSquare,
  ChevronRight,
  Users,
} from "lucide-react";
import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import {
  useAreas,
  useCaptures,
  useLibrary,
  useMemories,
  useNotes,
  useProposals,
  useRooms,
  useProjects,
  useServers,
  useTags,
  useVault,
} from "../lib/queries";
import { NO_AREA, type Room } from "../lib/api";
import type { Theme } from "../lib/theme";
import { useFlag, useWorkFocus } from "../lib/flags";
import { cn, modKey } from "../lib/util";
import { Kbd } from "./ui";
import { KeepAwake } from "./KeepAwake";

/**
 * A sidebar section that follows the page (open while in Knowledge) until
 * opened or closed by hand; that choice is kept in localStorage.
 */
function useFold(key: string, auto: boolean): [boolean, () => void] {
  const [pinned, setPinned] = useState<boolean | null>(() => {
    const v = localStorage.getItem(key);
    return v === null ? null : v === "open";
  });
  const open = pinned ?? auto;
  const toggle = () => {
    const next = !open;
    // Back to following the page when the choice matches what it would do anyway.
    if (next === auto) {
      localStorage.removeItem(key);
      setPinned(null);
    } else {
      localStorage.setItem(key, next ? "open" : "closed");
      setPinned(next);
    }
  };
  return [open, toggle];
}

/** Open rooms listed under Rooms before the rest fold into "N more". */
const ROOM_LIMIT = 5;

/** Areas listed before the rest fold into "N more". */
const AREA_LIMIT = 6;

/** Set by the desktop app before the page loads. */
const isDesktop = typeof document !== "undefined" && document.documentElement.dataset.desktop === "1";

type Props = { onAsk: () => void; live: boolean; onSearch: () => void; theme: Theme; setTheme: (t: Theme) => void };

function NavItem({
  to,
  icon,
  label,
  count,
  badge,
  quiet,
  tone = "accent",
  expand,
  folded,
}: {
  to: string;
  icon: React.ReactNode;
  label: string;
  count?: number;
  badge?: number;
  quiet?: boolean;
  /** warn for a badge that needs you (questions waiting), accent otherwise. */
  tone?: "accent" | "warn";
  /** A chevron that opens or closes the item's sub-list. */
  expand?: { open: boolean; onToggle: () => void };
  /** The sidebar is folded to icons: the label becomes a tooltip. */
  folded?: boolean;
}) {
  return (
    <NavLink
      to={to}
      {...pageIntent(to)}
      className="relative block"
      title={folded ? label : undefined}
      aria-label={label}
    >
      {({ isActive }) => (
        <>
          {isActive && (
            <motion.span
              layoutId="nav-active"
              className="absolute inset-0 rounded-lg bg-panel shadow-soft ring-1 ring-line"
              transition={{ type: "spring", bounce: 0.15, duration: 0.35 }}
            />
          )}
          <span
            className={cn(
              "relative flex h-8.5 items-center gap-2.5 rounded-lg text-body font-medium transition-colors touch:h-10",
              folded ? "justify-center" : "px-2.5",
              isActive ? "text-ink" : "text-ink-2 hover:bg-hover hover:text-ink",
            )}
          >
            <span className={isActive ? "text-accent" : "text-ink-3"}>{icon}</span>
            {!quiet && folded && !!badge && (
              <span
                className={cn(
                  "absolute top-1 right-1.5 size-2 rounded-full ring-2 ring-bg",
                  tone === "warn" ? "bg-warn" : "bg-accent",
                )}
              />
            )}
            {!folded && <span className="flex-1">{label}</span>}
            {!folded && expand && (
              <button
                onClick={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  expand.onToggle();
                }}
                title={expand.open ? "Hide areas" : "Show areas"}
                className="-my-1 rounded p-0.5 text-ink-3 hover:bg-hover hover:text-ink"
              >
                <ChevronRight size={13} className={cn("transition-transform", expand.open && "rotate-90")} />
              </button>
            )}
            {!quiet && !folded && count !== undefined && (
              <span className="text-meta text-ink-3 tabular-nums">{count}</span>
            )}
            {!quiet && !folded && !!badge && (
              <motion.span
                initial={{ scale: 0.6, opacity: 0 }}
                animate={{ scale: 1, opacity: 1 }}
                className={cn(
                  "flex h-4.5 min-w-4.5 items-center justify-center rounded-full px-1 text-[10.5px] font-semibold tabular-nums",
                  tone === "warn" ? "bg-warn text-on-warn" : "bg-accent-fill text-on-accent",
                )}
              >
                {badge}
              </motion.span>
            )}
          </span>
        </>
      )}
    </NavLink>
  );
}

const workTabs = [
  ["Digest", "/digest", Sunrise],
  ["Rooms", "/rooms", Users],
  ["Agents", "/agents", SquareTerminal],
  ["Schedules", "/schedules", CalendarClock],
  ["Projects", "/projects", PanelsTopLeft],
] as const;

function WorkTabs({ waiting, unread }: { waiting: number; unread: number }) {
  // Focus alone can come from an attachment or hardware keyboard. Moving
  // the composer on blur would move Send out from under the pointer.
  const [keyboard, setKeyboard] = useState(false);
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!viewport) return;
    const measure = () => setKeyboard(viewport.scale === 1 && window.innerHeight - viewport.height > 100);
    measure();
    viewport.addEventListener("resize", measure);
    return () => viewport.removeEventListener("resize", measure);
  }, []);
  if (keyboard) return null;
  return (
    <nav
      aria-label="Work"
      className="order-last grid shrink-0 grid-cols-5 border-t border-line bg-panel px-1 pt-1 pb-[max(.25rem,env(safe-area-inset-bottom))]"
    >
      {workTabs.map(([label, to, Icon]) => (
        <NavLink
          key={to}
          to={to}
          {...pageIntent(to)}
          aria-label={label}
          className={({ isActive }) =>
            cn(
              "flex min-h-12 flex-col items-center justify-center gap-0.5 rounded-lg text-[11px] font-medium",
              isActive ? "bg-accent-soft text-accent-ink" : "text-ink-2 active:bg-hover",
            )
          }
        >
          <span className="relative">
            <Icon size={18} />
            {to === "/rooms" && unread > 0 ? (
              <span
                aria-label={`${unread} new in rooms`}
                className={cn(
                  "absolute -top-1.5 left-3 flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px] font-semibold tabular-nums ring-2 ring-panel",
                  waiting > 0 ? "bg-warn text-on-warn" : "bg-accent-fill text-on-accent",
                )}
              >
                {unread > 99 ? "99+" : unread}
              </span>
            ) : (
              (to === "/rooms" || to === "/digest") &&
              waiting > 0 && (
                <span
                  aria-hidden
                  className="absolute -top-0.5 -right-1.5 size-2 rounded-full bg-warn ring-2 ring-panel"
                />
              )
            )}
          </span>
          {label}
        </NavLink>
      ))}
    </nav>
  );
}

function GroupTitle({ label, folded }: { label: string; folded: boolean }) {
  return folded ? (
    <div className="mx-2 my-1.5 h-px shrink-0 bg-line first:hidden" />
  ) : (
    <h2 className="px-2.5 pt-3 pb-1 text-micro font-medium tracking-wider text-ink-3 uppercase first:pt-0">{label}</h2>
  );
}

export function Sidebar({ live, onAsk, onSearch, theme, setTheme }: Props) {
  const notes = useNotes();
  const servers = useServers();
  const skills = useLibrary("skill");
  const agents = useLibrary("agent");
  const proposals = useProposals();
  const vault = useVault();
  const memories = useMemories();
  const captures = useCaptures();
  const open = (proposals.data?.length ?? 0) + (captures.data?.length ?? 0);
  const projects = useProjects();
  const suggested = (projects.data ?? []).reduce((total, p) => total + (p.counts?.suggested ?? 0), 0);
  const [focus, setFocus] = useWorkFocus();
  const [more, setMore] = useFlag("agent-hub.focus.more");
  const showMore = !focus || more;
  const rooms = useRooms();
  const { pinned, rest } = usePinnedRooms(rooms.data ?? []);
  const openRooms = [...pinned, ...rest].filter((r) => r.status === "open");
  // The room's waiting count includes both questions and message approvals.
  // Pending headless turns are separate, as in Digest.
  const waiting = (room: Room) =>
    room.waiting + (focus ? room.members.filter((m) => m.headless && !m.left_at && m.pending_review).length : 0);
  const waitingRooms = openRooms.reduce((n, r) => n + waiting(r), 0);
  const unreadRooms = openRooms.reduce((n, r) => n + (r.unread ?? 0), 0);
  // Waiting questions show in the tab title, so a background tab still says it needs you.
  useEffect(() => {
    const base = document.title.replace(/^\(\d+\) /, "");
    document.title = waitingRooms ? `(${waitingRooms}) ${base}` : base;
  }, [waitingRooms]);
  const allTags = useTags();
  const areas = useAreas();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const activeTag = params.get("tag");
  const activeArea = params.get("area");
  const unsorted = notes.data?.filter((n) => !n.area).length ?? 0;

  // Areas fold away outside Knowledge unless opened by hand; the choice is kept.
  const { pathname, key } = useLocation();
  const onNotes = pathname.startsWith("/notes");
  const [areasOpen, toggleAreas] = useFold("sidebar.areas", onNotes);
  const [tagsOpen, toggleTags] = useFold("sidebar.tags", onNotes);
  const [allAreas, setAllAreas] = useState(false);
  const areaList = useMemo(() => {
    const all = [...(areas.data ?? []), ...(unsorted ? [{ area: NO_AREA, count: unsorted }] : [])];
    if (allAreas || all.length <= AREA_LIMIT) return { shown: all, hidden: 0 };
    const shown = all.slice(0, AREA_LIMIT);
    // The area being viewed stays in sight even when it is not among the largest.
    const current = all.find((a) => a.area.toLowerCase() === activeArea?.toLowerCase());
    if (current && !shown.includes(current)) shown.push(current);
    return { shown, hidden: all.length - shown.length };
  }, [areas.data, unsorted, allAreas, activeArea]);

  // Inside an area, the tags list narrows to the tags its notes use.
  const tags = useMemo(() => {
    if (!activeArea || !notes.data) return allTags;
    const inArea = notes.data.filter((n) =>
      activeArea === NO_AREA ? !n.area : n.area.toLowerCase() === activeArea.toLowerCase(),
    );
    const counts = new Map<string, number>();
    inArea.forEach((n) => n.tags.forEach((t) => counts.set(t, (counts.get(t) ?? 0) + 1)));
    const data = [...counts].map(([tag, count]) => ({ tag, count }));
    data.sort((a, b) => b.count - a.count || a.tag.localeCompare(b.tag));
    return { data };
  }, [activeArea, notes.data, allTags]);
  const notesUrl = (area: string | null, tag: string | null) => {
    const q = new URLSearchParams();
    if (area) q.set("area", area);
    if (tag) q.set("tag", tag);
    return `/notes${q.size ? `?${q}` : ""}`;
  };

  const [stored, setStored] = useFlag("sidebar.folded");
  // The phone drawer never changes the desktop sidebar preference.
  const phone = usePhone();
  const [drawerAt, setDrawerAt] = useState<string>();
  const phoneOpen = drawerAt === key;
  const setPhoneOpen = (open: boolean) => setDrawerAt(open ? key : undefined);
  const folded = !phone && stored;
  const setFolded = (v: boolean) => (phone ? setPhoneOpen(!v) : setStored(v));
  const nav = { folded };
  const secondary = { folded, quiet: focus };

  const nextTheme: Theme = theme === "dark" ? "light" : theme === "light" ? "system" : "dark";
  const ThemeIcon = theme === "dark" ? Moon : theme === "light" ? Sun : SunMoon;

  const sidebar = (
    <aside
      onClick={
        phone
          ? (e) => {
              if (e.target instanceof Element && e.target.closest("a")) setPhoneOpen(false);
            }
          : undefined
      }
      className={cn(
        "flex shrink-0 flex-col gap-5 border-r border-line bg-bg pt-4 pb-3 transition-[width] duration-150",
        phone && "h-full w-full max-h-full gap-3 overflow-y-auto",
        // The desktop app's window buttons need about 76px of the corner.
        folded ? (isDesktop ? "w-[78px] px-2" : "w-15 px-2.5") : phone ? "px-3" : "w-60 px-3",
      )}
    >
      {/* In the desktop app the window controls sit over this corner: leave
          them a strip, which also drags the window. */}
      {isDesktop && (
        <div data-tauri-drag-region className={cn("-mt-4 -mb-2 h-7 shrink-0", folded ? "-mx-2" : "-mx-3")} />
      )}
      <div className={cn("flex shrink-0 items-center gap-2", folded ? "flex-col justify-center" : "px-1")}>
        {!folded && (
          <>
            <img src="/icon.svg" alt="" className="size-7 rounded-lg" />
            <span className="flex-1 text-[15px] font-semibold tracking-tight">agent-hub</span>
          </>
        )}
        {!phone && <NotificationBell />}
        <button
          onClick={() => setFolded(!folded)}
          title={`${folded ? "Show" : "Hide"} the sidebar (${modKey}\\)`}
          aria-label={folded ? "Show the sidebar" : "Hide the sidebar"}
          className="grid size-7 shrink-0 place-items-center rounded-md text-ink-3 transition-colors hover:bg-hover hover:text-ink touch:size-10"
        >
          {folded ? <PanelLeftOpen size={16} /> : <PanelLeftClose size={16} />}
        </button>
      </div>

      <div className="flex shrink-0 flex-col gap-0.5">
        <button
          type="button"
          role="switch"
          aria-checked={focus}
          aria-label="Focus mode"
          title={`Focus mode (${modKey === "⌘" ? "⌘⇧F" : "Ctrl+Shift+F"})`}
          onClick={() => setFocus(!focus)}
          className={cn(
            "flex h-8 shrink-0 items-center gap-2.5 rounded-lg text-body transition-colors touch:h-10",
            folded ? "justify-center" : "px-2.5",
            focus ? "bg-accent-soft text-accent-ink hover:bg-accent/15" : "text-ink-2 hover:bg-hover hover:text-ink",
          )}
        >
          <Focus size={15} />
          {!folded && (
            <>
              <span className="flex-1 text-left">Focus mode</span>
              <span
                aria-hidden
                className={cn(
                  "flex h-4 w-7 rounded-full p-0.5 transition-colors",
                  focus ? "bg-accent-fill" : "bg-line-strong",
                )}
              >
                <span
                  className={cn(
                    "size-3 rounded-full bg-white shadow-sm transition-transform",
                    focus && "translate-x-3",
                  )}
                />
              </span>
            </>
          )}
        </button>
        <KeepAwake folded={folded} />
      </div>

      <button
        onClick={() => {
          setPhoneOpen(false);
          onSearch();
        }}
        title={folded ? `Search (${modKey}K)` : undefined}
        aria-label="Search"
        className={cn(
          "flex h-9 shrink-0 items-center gap-2.5 rounded-lg border border-line bg-panel text-body text-ink-3 shadow-soft transition-all hover:border-line-strong hover:text-ink-2 touch:h-10",
          folded ? "justify-center" : "px-2.5",
        )}
      >
        <Search size={15} />
        {!folded && (
          <>
            <span className="flex-1 text-left">Search…</span>
            <Kbd>{modKey}K</Kbd>
          </>
        )}
      </button>

      <button
        type="button"
        aria-label="Ask"
        title={`Ask (${modKey}J)`}
        onClick={() => {
          setPhoneOpen(false);
          onAsk();
        }}
        className={cn(
          "-mt-3 flex h-9 shrink-0 items-center gap-2.5 rounded-lg border border-accent/20 bg-accent-soft text-body font-medium text-accent-ink hover:border-accent/50 touch:h-10",
          folded ? "justify-center" : "px-2.5",
        )}
      >
        <MessagesSquare size={16} />
        {!folded && (
          <>
            <span className="flex-1 text-left">Ask</span>
            <Kbd>{modKey}J</Kbd>
          </>
        )}
      </button>

      <nav className="-mx-1 flex min-h-0 shrink flex-col gap-0.5 overflow-y-auto px-1">
        <GroupTitle label="Work" folded={folded} />
        <NavItem to="/digest" icon={<Sunrise size={16} />} label="Digest" {...nav} />
        <NavItem
          to="/rooms"
          icon={<Users size={16} />}
          label="Rooms"
          badge={waitingRooms || unreadRooms}
          tone={waitingRooms ? "warn" : undefined}
          count={focus || waitingRooms || unreadRooms ? undefined : openRooms.length || undefined}
          {...nav}
        />
        {!folded && openRooms.length > 0 && (
          <div className="mb-1 ml-[19px] flex flex-col gap-px border-l border-line pl-2">
            {openRooms.slice(0, ROOM_LIMIT).map((r) => {
              const active = pathname === `/rooms/${r.id}`;
              const needsYou = waiting(r);
              return (
                <NavLink
                  key={r.id}
                  to={`/rooms/${r.id}`}
                  {...pageIntent("/rooms")}
                  title={r.title}
                  className={cn(
                    "flex h-7 w-full items-center gap-2 rounded-md px-2 text-body transition-colors",
                    active ? "bg-accent-soft font-medium text-accent-ink" : "text-ink-2 hover:bg-hover hover:text-ink",
                  )}
                >
                  <span className="size-1.5 shrink-0 rounded-full bg-ok" />
                  <span className="flex-1 truncate">{r.title}</span>
                  {needsYou > 0 && (
                    <span
                      className="text-meta font-semibold text-warn tabular-nums"
                      title={focus ? "Questions and approvals waiting for you" : "Questions waiting for your answer"}
                    >
                      {needsYou}
                      {!focus && "?"}
                    </span>
                  )}
                  {!needsYou && !active && !!r.unread && (
                    <span
                      className="text-meta font-semibold text-accent-ink tabular-nums"
                      title="New messages since you last looked"
                    >
                      {r.unread > 99 ? "99+" : r.unread}
                    </span>
                  )}
                </NavLink>
              );
            })}
            {openRooms.length > ROOM_LIMIT && (
              <NavLink
                to="/rooms"
                className="flex h-7 items-center rounded-md px-2 text-meta text-ink-3 hover:bg-hover hover:text-ink-2 touch:h-10"
              >
                {focus ? "All rooms" : `${openRooms.length - ROOM_LIMIT} more`}
              </NavLink>
            )}
          </div>
        )}
        <NavItem to="/agents" icon={<SquareTerminal size={16} />} label="Agents" {...nav} />
        <NavItem to="/schedules" icon={<CalendarClock size={16} />} label="Schedules" {...nav} />
        {focus && (
          <button
            type="button"
            aria-label="More"
            aria-expanded={more}
            title={folded ? "More" : undefined}
            onClick={() => setMore(!more)}
            className={cn(
              "flex h-8.5 shrink-0 items-center gap-2.5 rounded-lg text-body font-medium text-ink-2 hover:bg-hover hover:text-ink touch:h-10",
              folded ? "justify-center" : "px-2.5",
            )}
          >
            <Ellipsis size={16} className="text-ink-3" />
            {!folded && (
              <>
                <span className="flex-1 text-left">More</span>
                <ChevronRight size={14} className={cn("transition-transform", more && "rotate-90")} />
              </>
            )}
          </button>
        )}
        {showMore && (
          <>
            <NavItem
              to="/projects"
              icon={<PanelsTopLeft size={16} />}
              label="Projects"
              badge={suggested}
              {...secondary}
            />
            <GroupTitle label="Knowledge" folded={folded} />
            <NavItem
              to="/notes"
              icon={<BookOpen size={16} />}
              label="Notes"
              count={notes.data?.length}
              expand={areas.data?.length ? { open: areasOpen, onToggle: toggleAreas } : undefined}
              {...secondary}
            />
            {!folded && !!areas.data?.length && areasOpen && (
              <div className="mb-1 ml-[19px] flex flex-col gap-px border-l border-line pl-2">
                {areaList.shown.map((a) => {
                  const active = activeArea?.toLowerCase() === a.area.toLowerCase();
                  return (
                    <button
                      key={a.area}
                      onClick={() => navigate(notesUrl(active ? null : a.area, activeTag === "case" ? "case" : null))}
                      className={cn(
                        "flex h-7 w-full items-center gap-2 rounded-md px-2 text-body transition-colors",
                        active
                          ? "bg-accent-soft font-medium text-accent-ink"
                          : "text-ink-2 hover:bg-hover hover:text-ink",
                      )}
                    >
                      <span className={cn("flex-1 truncate text-left", a.area === NO_AREA && !active && "text-ink-3")}>
                        {a.area === NO_AREA ? "No area" : a.area}
                      </span>
                      {!focus && <span className="text-meta text-ink-3 tabular-nums">{a.count}</span>}
                    </button>
                  );
                })}
                {(areaList.hidden > 0 || allAreas) && (areas.data?.length ?? 0) + (unsorted ? 1 : 0) > AREA_LIMIT && (
                  <button
                    onClick={() => setAllAreas(!allAreas)}
                    className="flex h-7 w-full items-center rounded-md px-2 text-meta text-ink-3 transition-colors hover:bg-hover hover:text-ink-2 touch:h-10"
                  >
                    {allAreas ? "Show fewer" : focus ? "Show all areas" : `${areaList.hidden} more`}
                  </button>
                )}
              </div>
            )}
            <NavItem
              to="/memory"
              icon={<Brain size={16} />}
              label="Memory"
              count={memories.data?.length}
              {...secondary}
            />
            <NavItem to="/graph" icon={<Network size={16} />} label="Graph" {...secondary} />
            <NavItem
              to="/skills"
              icon={<Sparkles size={16} />}
              label="Skills"
              count={skills.data?.length}
              {...secondary}
            />
            <NavItem
              to="/subagents"
              icon={<Bot size={16} />}
              label="Subagents"
              count={agents.data?.length}
              {...secondary}
            />
            <NavItem to="/suggestions" icon={<Lightbulb size={16} />} label="Suggestions" badge={open} {...secondary} />
            <GroupTitle label="Setup" folded={folded} />
            <NavItem to="/system" icon={<Monitor size={16} />} label="System" {...secondary} />
            <NavItem to="/hooks" icon={<Webhook size={16} />} label="Hooks & permissions" {...secondary} />
            <NavItem to="/docs" icon={<BookText size={16} />} label="Docs" {...secondary} />
            <NavItem to="/settings" icon={<SlidersHorizontal size={16} />} label="Settings" {...secondary} />
            <NavItem
              to="/servers"
              icon={<Server size={16} />}
              label="MCP servers"
              count={servers.data?.length}
              {...secondary}
            />
            <NavItem
              to="/vault"
              icon={<KeyRound size={16} />}
              label="Vault"
              count={vault.data?.entries.length}
              {...secondary}
            />
            <NavItem to="/activity" icon={<History size={16} />} label="Activity" {...secondary} />
          </>
        )}
      </nav>

      {showMore && !folded && !!tags.data?.length && (
        <div className={cn("flex min-h-0 flex-col", tagsOpen && "flex-1")}>
          <button
            onClick={toggleTags}
            title={tagsOpen ? "Hide tags" : "Show tags"}
            className="flex items-center gap-1 px-2.5 pb-1.5 text-left text-micro font-medium tracking-wide text-ink-3 uppercase hover:text-ink-2"
          >
            <span className="flex-1 truncate">
              {activeArea ? `Tags in ${activeArea === NO_AREA ? "no area" : activeArea}` : "Tags"}
            </span>
            <ChevronRight size={12} className={cn("transition-transform", tagsOpen && "rotate-90")} />
          </button>
          {tagsOpen && (
            <div className="-mx-1 min-h-0 flex-1 overflow-y-auto px-1">
              {tags.data.map((t) => {
                const active = activeTag === t.tag;
                return (
                  <button
                    key={t.tag}
                    onClick={() => navigate(notesUrl(activeArea, active ? null : t.tag))}
                    className={cn(
                      "flex h-7.5 w-full items-center gap-2 rounded-md px-2.5 text-body transition-colors",
                      active ? "bg-accent-soft text-accent-ink" : "text-ink-2 hover:bg-hover hover:text-ink",
                    )}
                  >
                    <span className={active ? "" : "text-ink-3"}>#</span>
                    <span className="flex-1 truncate text-left">{t.tag}</span>
                    {!focus && <span className="text-meta text-ink-3 tabular-nums">{t.count}</span>}
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}
      {(!showMore || folded || !tags.data?.length || !tagsOpen) && <div className="flex-1" />}

      <div className={cn("flex shrink-0 items-center justify-between", folded ? "flex-col gap-2" : "px-1.5")}>
        <span
          className="flex items-center gap-2 text-meta text-ink-3"
          title={live ? "Changes from your agents appear instantly" : "Reconnecting to agent-hub…"}
        >
          <span className="relative flex size-2">
            {live && <span className="absolute inset-0 animate-ping rounded-full bg-ok opacity-40" />}
            <span className={cn("relative size-2 rounded-full", live ? "bg-ok" : "bg-ink-3")} />
          </span>
          {!folded && (live ? "Live" : "Offline")}
        </span>
        <button
          onClick={() => setTheme(nextTheme)}
          title={`Theme: ${theme} (click for ${nextTheme})`}
          aria-label={`Theme: ${theme}, switch to ${nextTheme}`}
          className="grid size-7 place-items-center rounded-md text-ink-3 transition-colors hover:bg-hover hover:text-ink touch:size-10"
        >
          <ThemeIcon size={15} />
        </button>
      </div>
    </aside>
  );
  if (!phone) return sidebar;
  return (
    <>
      <WorkTabs waiting={waitingRooms} unread={unreadRooms} />
      <Dialog.Root open={phoneOpen} onOpenChange={setPhoneOpen}>
        <div className="flex h-11 shrink-0 items-center gap-1 border-b border-line bg-bg px-1.5">
          <Dialog.Trigger
            aria-label="Open navigation"
            className="relative grid size-10 place-items-center rounded-lg text-ink-2 hover:bg-hover"
          >
            <Menu size={19} />
            {(waitingRooms > 0 || open > 0 || suggested > 0) && (
              <span
                className={cn(
                  "absolute top-1.5 right-1.5 size-2 rounded-full ring-2 ring-bg",
                  waitingRooms ? "bg-warn" : "bg-accent",
                )}
              />
            )}
          </Dialog.Trigger>
          <span className="text-body font-semibold tracking-tight">agent-hub</span>
          <span
            title={live ? "Live" : "Offline"}
            className={cn("ml-1 size-1.5 rounded-full", live ? "bg-ok" : "bg-ink-3")}
          />
          <button
            type="button"
            aria-label="Search"
            onClick={onSearch}
            className="ml-auto grid size-10 place-items-center rounded-lg text-ink-2 hover:bg-hover"
          >
            <Search size={17} />
          </button>
          <NotificationBell />
          <button
            type="button"
            onClick={onAsk}
            className="flex h-10 items-center gap-1.5 rounded-lg px-2.5 text-body font-medium text-accent-ink hover:bg-accent-soft"
          >
            <MessagesSquare size={16} /> Ask
          </button>
        </div>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-40 bg-black/40" />
          <Dialog.Content
            aria-describedby={undefined}
            className="fixed inset-y-0 left-0 z-50 w-[min(19rem,88vw)] shadow-2xl"
          >
            <Dialog.Title className="sr-only">Navigation</Dialog.Title>
            {sidebar}
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </>
  );
}

const PHONE = "(width < 40rem)";

/** Whether the window is phone-narrow. */
function usePhone() {
  return useSyncExternalStore(
    (on) => {
      const m = window.matchMedia(PHONE);
      m.addEventListener("change", on);
      return () => m.removeEventListener("change", on);
    },
    () => window.matchMedia(PHONE).matches,
  );
}

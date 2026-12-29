import { useEffect, useRef, useState, type ReactNode } from "react";
import { useMatch } from "react-router";
import { usePinnedRooms, useRecentRooms } from "../lib/roomNavigation";
import { Command } from "cmdk";
import * as Dialog from "@radix-ui/react-dialog";
import { AnimatePresence, motion } from "motion/react";
import { usePageNavigate } from "../lib/navigation";
import {
  BookText,
  Monitor,
  Users,
  CalendarClock,
  SquareTerminal,
  Brain,
  Bot,
  Download,
  FileText,
  PanelsTopLeft,
  Pin,
  Archive,
  History,
  KeyRound,
  Lightbulb,
  Network,
  SlidersHorizontal,
  Moon,
  Plus,
  Search,
  Server,
  Sparkles,
  Sun,
  Sunrise,
  SunMoon,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import { useLibSearch, useNotes, useRooms, useSearch } from "../lib/queries";
import type { Theme } from "../lib/theme";
import { CaseBadge } from "./CaseBadge";
import { Kbd } from "./ui";

type Props = {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  theme: Theme;
  setTheme: (t: Theme) => void;
};

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return v;
}

/** Renders FTS snippets: the server wraps matches in \x02…\x03; Markdown marks are noise here. */
function Snippet({ text }: { text: string }) {
  return (
    <span className="line-clamp-1 text-meta text-ink-3">
      {text
        .replace(/\*\*|__|`/g, "")
        .split(/\x02(.*?)\x03/g)
        .map((part, i) =>
          i % 2 ? (
            <mark key={i} className="rounded-sm bg-accent-soft px-0.5 text-accent-ink">
              {part}
            </mark>
          ) : (
            part
          ),
        )}
    </span>
  );
}

function Item({
  onSelect,
  icon,
  children,
  hint,
  value,
}: {
  onSelect: () => void;
  icon: ReactNode;
  children: ReactNode;
  hint?: ReactNode;
  value: string;
}) {
  return (
    <Command.Item
      value={value}
      onSelect={onSelect}
      className="group flex touch:min-h-10 cursor-pointer items-center gap-3 rounded-lg px-3 py-2 text-body text-ink-2 transition-colors duration-75 data-[selected=true]:bg-hover data-[selected=true]:text-ink"
    >
      <span className="text-ink-3 group-data-[selected=true]:text-accent">{icon}</span>
      <span className="flex min-w-0 flex-1 flex-col">{children}</span>
      {hint}
    </Command.Item>
  );
}

const groupClass =
  "[&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:pt-3 [&_[cmdk-group-heading]]:pb-1.5 [&_[cmdk-group-heading]]:text-micro [&_[cmdk-group-heading]]:font-medium [&_[cmdk-group-heading]]:tracking-wide [&_[cmdk-group-heading]]:text-ink-3 [&_[cmdk-group-heading]]:uppercase";

export function CommandPalette({ open, onOpenChange, theme, setTheme }: Props) {
  const navigate = usePageNavigate();
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim(), 90);
  const search = useSearch(query);
  const recent = useNotes();
  const qc = useQueryClient();
  const current = useMatch("/rooms/:id")?.params.id;
  const rooms = useRooms().data ?? [];
  const visits = useRecentRooms(rooms);
  const { pinned } = usePinnedRooms(rooms);
  const previous = visits.find((r) => r.id !== current);

  // The palette opens from a shortcut, not a trigger, so Radix has nothing
  // to give focus back to: remember what had it.
  const opener = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (open) opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    else setQ("");
  }, [open]);

  const go = (fn: () => void) => {
    onOpenChange(false);
    fn();
  };

  const lower = q.trim().toLowerCase();
  // The room list is already ordered by activity. Lead with the rooms
  // actually visited here, and keep every room searchable by name or id.
  const ordered = [...visits, ...rooms.filter((r) => !visits.includes(r))];
  const matches = lower
    ? ordered.filter(
        (r) =>
          r.title.toLowerCase().includes(lower) ||
          (lower.startsWith("room-") && r.id.toLowerCase().includes(lower)) ||
          (r === previous && "previous room".startsWith(lower)),
      )
    : ordered.filter((r) => r.id !== current).slice(0, 5);
  const actions = [
    { id: "new", label: "New note", icon: <Plus size={16} />, hint: <Kbd>N</Kbd>, run: () => navigate("/notes/new") },
    { id: "rooms", label: "Go to rooms", icon: <Users size={16} />, run: () => navigate("/rooms") },
    { id: "schedules", label: "Go to schedules", icon: <CalendarClock size={16} />, run: () => navigate("/schedules") },
    { id: "system", label: "Open System", icon: <Monitor size={16} />, run: () => navigate("/system") },
    { id: "docs", label: "Open Docs", icon: <BookText size={16} />, run: () => navigate("/docs") },
    {
      id: "projects",
      label: "Go to projects",
      icon: <PanelsTopLeft size={16} />,
      hint: <Kbd>G P</Kbd>,
      run: () => navigate("/projects"),
    },
    {
      id: "notes",
      label: "Go to knowledge",
      icon: <FileText size={16} />,
      hint: <Kbd>G K</Kbd>,
      run: () => navigate("/notes"),
    },
    {
      id: "servers",
      label: "Go to MCP servers",
      icon: <Server size={16} />,
      hint: <Kbd>G M</Kbd>,
      run: () => navigate("/servers"),
    },
    {
      id: "skills",
      label: "Go to skills",
      icon: <Sparkles size={16} />,
      hint: <Kbd>G S</Kbd>,
      run: () => navigate("/skills"),
    },
    {
      id: "agents",
      label: "Go to live agents",
      icon: <SquareTerminal size={16} />,
      run: () => navigate("/agents"),
    },
    {
      id: "subagents",
      label: "Go to subagents",
      icon: <Bot size={16} />,
      hint: <Kbd>G A</Kbd>,
      run: () => navigate("/subagents"),
    },
    { id: "new-skill", label: "New skill", icon: <Plus size={16} />, run: () => navigate("/skills?new=1") },
    { id: "new-agent", label: "New subagent", icon: <Plus size={16} />, run: () => navigate("/subagents?new=1") },
    {
      id: "digest",
      label: "Open the digest",
      icon: <Sunrise size={16} />,
      hint: <Kbd>G D</Kbd>,
      run: () => navigate("/digest"),
    },
    {
      id: "tidy",
      label: "Tidy up: idle rooms, old drafts, memories",
      icon: <Sunrise size={16} />,
      run: () => navigate("/digest?view=tidy"),
    },
    {
      id: "activity",
      label: "Open the activity log",
      icon: <History size={16} />,
      hint: <Kbd>G L</Kbd>,
      run: () => navigate("/activity"),
    },
    {
      id: "memory",
      label: "Open memory",
      icon: <Brain size={16} />,
      hint: <Kbd>G Y</Kbd>,
      run: () => navigate("/memory"),
    },
    {
      id: "vault",
      label: "Open the vault",
      icon: <KeyRound size={16} />,
      hint: <Kbd>G V</Kbd>,
      run: () => navigate("/vault"),
    },
    {
      id: "graph",
      label: "Open the graph",
      icon: <Network size={16} />,
      hint: <Kbd>G R</Kbd>,
      run: () => navigate("/graph"),
    },
    {
      id: "suggestions",
      label: "Review suggestions",
      icon: <Lightbulb size={16} />,
      hint: <Kbd>G I</Kbd>,
      run: () => navigate("/suggestions"),
    },
    {
      id: "settings",
      label: "Settings · General, access, storage, alerts and Mac",
      icon: <SlidersHorizontal size={16} />,
      run: () => navigate("/settings"),
    },
    {
      id: "hooks",
      label: "Hooks & permissions",
      icon: <SlidersHorizontal size={16} />,
      hint: <Kbd>G H</Kbd>,
      run: () => navigate("/hooks"),
    },
    {
      id: "import",
      label: "Import skills and subagents from Claude Code and Codex",
      icon: <Download size={16} />,
      run: async () => {
        const r = await api.importLibrary();
        qc.invalidateQueries({ queryKey: ["library"] });
        toast(r.imported.length ? `Imported ${r.imported.length}` : "Nothing new to import");
      },
    },
    { id: "add-server", label: "Add MCP server", icon: <Plus size={16} />, run: () => navigate("/servers?add=1") },
    {
      id: "theme",
      label: `Theme: switch to ${theme === "dark" ? "light" : theme === "light" ? "system" : "dark"}`,
      icon: theme === "dark" ? <Sun size={16} /> : theme === "light" ? <SunMoon size={16} /> : <Moon size={16} />,
      run: () => setTheme(theme === "dark" ? "light" : theme === "light" ? "system" : "dark"),
    },
  ].filter((a) => !lower || a.label.toLowerCase().includes(lower));

  const notes = query ? (search.data ?? []) : (recent.data ?? []).slice(0, 6);
  const libSearch = useLibSearch(query);
  const library = query ? (libSearch.data ?? []) : [];

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <AnimatePresence>
        {open && (
          <Dialog.Portal forceMount>
            <Dialog.Overlay asChild>
              <motion.div
                className="fixed inset-0 z-40 bg-black/25 backdrop-blur-[2px] dark:bg-black/50"
                initial={{ opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={{ opacity: 0 }}
                transition={{ duration: 0.15 }}
              />
            </Dialog.Overlay>
            <Dialog.Content
              asChild
              aria-describedby={undefined}
              onCloseAutoFocus={(e) => {
                e.preventDefault();
                if (opener.current?.isConnected) opener.current.focus();
              }}
            >
              <motion.div
                className="fixed top-[14vh] left-1/2 z-50 w-[min(640px,calc(100vw-32px))] overflow-hidden rounded-2xl bg-panel shadow-float"
                initial={{ opacity: 0, scale: 0.97, x: "-50%", y: -8 }}
                animate={{ opacity: 1, scale: 1, x: "-50%", y: 0 }}
                exit={{ opacity: 0, scale: 0.98, x: "-50%", y: -4 }}
                transition={{ type: "spring", bounce: 0.15, duration: 0.3 }}
              >
                <Dialog.Title className="sr-only">Command palette</Dialog.Title>
                <Command shouldFilter={false} loop>
                  <div className="flex items-center gap-3 border-b border-line px-4">
                    <Search size={17} className="shrink-0 text-ink-3" />
                    <Command.Input
                      value={q}
                      onValueChange={setQ}
                      placeholder="Search or run a command…"
                      className="h-14 min-w-0 flex-1 bg-transparent text-[15px] text-ink outline-none placeholder:text-ink-3 focus-visible:outline-none"
                    />
                    <Kbd>esc</Kbd>
                    <Dialog.Close
                      aria-label="Close"
                      className="hidden size-10 shrink-0 place-items-center rounded-md text-ink-3 hover:bg-hover hover:text-ink touch:grid"
                    >
                      <X size={16} />
                    </Dialog.Close>
                  </div>
                  <Command.List className="max-h-[min(440px,60vh)] scroll-py-2 overflow-y-auto p-2 transition-[height] duration-150">
                    {query &&
                      !search.isFetching &&
                      matches.length === 0 &&
                      notes.length === 0 &&
                      library.length === 0 &&
                      actions.length === 0 && (
                        <div className="py-10 text-center text-body text-ink-3">No matches for “{q}”</div>
                      )}
                    {matches.length > 0 && (
                      <Command.Group heading="Rooms" className={groupClass}>
                        {matches.map((room) => (
                          <Item
                            key={room.id}
                            value={"room:" + room.id}
                            icon={
                              pinned.includes(room) ? (
                                <Pin size={15} />
                              ) : room.status === "archived" ? (
                                <Archive size={16} />
                              ) : (
                                <Users size={16} />
                              )
                            }
                            onSelect={() => go(() => room.id !== current && navigate("/rooms/" + room.id))}
                            hint={
                              <>
                                {room.status === "open" && !room.waiting && !!room.unread && (
                                  <span className="shrink-0 text-meta font-medium text-accent-ink">
                                    {room.unread} new
                                  </span>
                                )}
                                {room.status === "open" && room.waiting > 0 && (
                                  <span className="shrink-0 text-meta font-medium text-warn">
                                    {room.waiting} waiting
                                  </span>
                                )}
                                {current && room === previous && <Kbd>Ctrl+Tab</Kbd>}
                              </>
                            }
                          >
                            <span title={room.title} className="truncate font-medium text-ink">
                              {room.title}
                            </span>
                            {(room === previous || room.status === "archived") && (
                              <span className="text-meta text-ink-3">
                                {[room === previous && "Previous room", room.status === "archived" && "Archived"]
                                  .filter(Boolean)
                                  .join(" · ")}
                              </span>
                            )}
                          </Item>
                        ))}
                      </Command.Group>
                    )}
                    {notes.length > 0 && (
                      <Command.Group heading={query ? "Notes" : "Recent"} className={groupClass}>
                        {notes.map((n) => (
                          <Item
                            key={n.slug}
                            value={`note:${n.slug}`}
                            icon={<FileText size={16} />}
                            hint={n.tags.includes("case") && <CaseBadge />}
                            onSelect={() => go(() => navigate(`/notes/${n.slug}`))}
                          >
                            <span className="truncate font-medium text-ink">{n.title}</span>
                            {"snippet" in n ? (
                              <Snippet text={n.snippet} />
                            ) : (
                              <span className="line-clamp-1 text-meta text-ink-3">{n.excerpt}</span>
                            )}
                          </Item>
                        ))}
                      </Command.Group>
                    )}
                    {library.length > 0 && (
                      <Command.Group heading="Skills and subagents" className={groupClass}>
                        {library.map((x) => (
                          <Item
                            key={`${x.kind}/${x.name}`}
                            value={`${x.kind}:${x.name}`}
                            icon={x.kind === "skill" ? <Sparkles size={16} /> : <Bot size={16} />}
                            onSelect={() =>
                              go(() => navigate(`/${x.kind === "skill" ? "skills" : "subagents"}/${x.name}`))
                            }
                          >
                            <span className="truncate font-medium text-ink">
                              {x.kind === "skill" ? "/" : ""}
                              {x.name}
                            </span>
                            <Snippet text={x.snippet || x.description} />
                          </Item>
                        ))}
                      </Command.Group>
                    )}
                    {actions.length > 0 && (
                      <Command.Group heading="Actions" className={groupClass}>
                        {actions.map((a) => (
                          <Item
                            key={a.id}
                            value={`action:${a.id}`}
                            icon={a.icon}
                            hint={a.hint}
                            onSelect={() => go(a.run)}
                          >
                            {a.label}
                          </Item>
                        ))}
                      </Command.Group>
                    )}
                  </Command.List>
                </Command>
              </motion.div>
            </Dialog.Content>
          </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
}

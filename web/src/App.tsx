import { notificationTarget } from "./lib/notifications";
import { showedRoom } from "./lib/desktopNotify";
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { Navigate, Route, Routes, useLocation } from "react-router";
import { pages, useLinkPreparation, usePageNavigate } from "./lib/navigation";
import { CommandPalette } from "./components/CommandPalette";
import { Sidebar } from "./components/Sidebar";
import { useFlag, useWorkFocus } from "./lib/flags";
import { useLiveEvents } from "./lib/live";
import { startPage } from "./lib/preferences";
import { useTheme } from "./lib/theme";
import { isTyping } from "./lib/util";
import { NotesPage, NoteEmpty } from "./pages/NotesPage";
import { LinkIndexContext, useBuildLinkIndex } from "./lib/links";

const Assistant = lazy(() => import("./components/Assistant"));
const NoteView = lazy(() => import("./pages/NoteView").then((m) => ({ default: m.NoteView })));
const ServersPage = lazy(() => pages.servers().then((m) => ({ default: m.ServersPage })));
const LibraryHome = lazy(() => pages.skills().then((m) => ({ default: m.LibraryHome })));
const LibraryPage = lazy(() => pages.skills().then((m) => ({ default: m.LibraryPage })));
const ItemView = lazy(() => import("./pages/ItemView").then((m) => ({ default: m.ItemView })));
const SuggestionsPage = lazy(() => pages.suggestions().then((m) => ({ default: m.SuggestionsPage })));
const SystemPage = lazy(() => pages.system().then((m) => ({ default: m.SystemPage })));
const HooksPage = lazy(() => pages.hooks().then((m) => ({ default: m.HooksPage })));
const PreferencesPage = lazy(pages.settings);
const GraphPage = lazy(() => pages.graph().then((m) => ({ default: m.GraphPage })));
const VaultPage = lazy(() => pages.vault().then((m) => ({ default: m.VaultPage })));
const MemoryPage = lazy(() => pages.memory().then((m) => ({ default: m.MemoryPage })));
const ProjectsPage = lazy(() => pages.projects().then((m) => ({ default: m.ProjectsPage })));
const AgentsPage = lazy(() => pages.agents().then((m) => ({ default: m.AgentsPage })));
const SchedulesPage = lazy(() => pages.schedules().then((m) => ({ default: m.SchedulesPage })));
const RoomsPage = lazy(() => pages.rooms().then((m) => ({ default: m.RoomsPage })));
const DocsPage = lazy(pages.docs);
const DigestPage = lazy(() => pages.digest().then((m) => ({ default: m.DigestPage })));
const ActivityPage = lazy(() => pages.activity().then((m) => ({ default: m.ActivityPage })));

export default function App() {
  const navigate = usePageNavigate();
  const prepareLink = useLinkPreparation();
  const { pathname } = useLocation();
  const [askOpen, setAskOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [theme, setTheme] = useTheme();
  const openNote = useCallback((slug: string) => navigate(`/notes/${slug}`), [navigate]);
  const openSuggestions = useCallback(() => navigate("/suggestions"), [navigate]);
  const live = useLiveEvents(openNote, openSuggestions);
  // The desktop app calls this when one of its notifications is clicked.
  useEffect(() => {
    const w = window as unknown as { agentHubOpenRoom?: (id: string, message?: number) => void };
    w.agentHubOpenRoom = (id, message) => {
      if (showedRoom(id)) navigate(notificationTarget(id, message));
    };
    return () => {
      delete w.agentHubOpenRoom;
    };
  }, [navigate]);
  const pendingG = useRef(0);
  const linkIndex = useBuildLinkIndex();
  const [focus, setFocus] = useWorkFocus();
  const [folded, setFolded] = useFlag("sidebar.folded");

  // Global shortcuts: ⌘K palette, N new (note, skill or agent, by page), G
  // then K/S/A/M to switch pages.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.shiftKey && !e.altKey && e.key.toLowerCase() === "f") {
        e.preventDefault();
        if (!e.repeat) setFocus(!focus);
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "j") {
        e.preventDefault();
        if (!e.repeat) setAskOpen((o) => !o);
        return;
      }
      if (askOpen) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPaletteOpen((o) => !o);
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key === "\\") {
        e.preventDefault();
        setFolded(!folded);
        return;
      }
      if (isTyping(e) || e.metaKey || e.ctrlKey || e.altKey || paletteOpen) return;
      const k = e.key.toLowerCase();
      if (Date.now() - pendingG.current < 900) {
        pendingG.current = 0;
        const to = {
          r: "/graph",
          k: "/notes",
          s: "/skills",
          a: "/subagents",
          i: "/suggestions",
          h: "/hooks",
          m: "/servers",
          v: "/vault",
          y: "/memory",
          l: "/activity",
          d: "/digest",
          p: "/projects",
        }[k];
        if (to) navigate(to);
        return;
      }
      if (k === "g") pendingG.current = Date.now();
      else if (k === "n") {
        e.preventDefault();
        if (pathname.startsWith("/skills")) navigate("/skills?new=1");
        else if (pathname.startsWith("/subagents")) navigate("/subagents?new=1");
        else navigate("/notes/new");
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [navigate, paletteOpen, pathname, folded, setFolded, askOpen, focus, setFocus]);

  return (
    <LinkIndexContext value={linkIndex}>
      <div className="flex h-full max-sm:flex-col" onClickCapture={prepareLink}>
        <Sidebar
          live={live}
          onSearch={() => setPaletteOpen(true)}
          onAsk={() => setAskOpen(true)}
          theme={theme}
          setTheme={setTheme}
        />
        <div className="contents max-sm:flex max-sm:min-h-0 max-sm:flex-1">
          <Suspense fallback={null}>
            <Assistant open={askOpen} live={live} onClose={() => setAskOpen(false)} />
          </Suspense>
          <Suspense
            fallback={
              <div role="status" className="loading-placeholder m-auto text-sm text-ink-2">
                Loading…
              </div>
            }
          >
            <Routes>
              <Route path="/" element={<Navigate to={startPage()} replace />} />
              <Route path="/notes" element={<NotesPage />}>
                <Route index element={<NoteEmpty />} />
                <Route path=":slug" element={<NoteView />} />
              </Route>
              <Route path="/skills" element={<LibraryPage kind="skill" />}>
                <Route index element={<LibraryHome kind="skill" />} />
                <Route path=":name" element={<ItemView kind="skill" />} />
              </Route>
              <Route path="/agents/room/:roomId/:member" element={<AgentsPage />} />
              <Route path="/agents/term/:hostedId" element={<AgentsPage />} />
              <Route path="/agents/:terminal?" element={<AgentsPage />} />
              <Route path="/subagents" element={<LibraryPage kind="agent" />}>
                <Route index element={<LibraryHome kind="agent" />} />
                <Route path=":name" element={<ItemView kind="agent" />} />
              </Route>
              <Route path="/graph" element={<GraphPage />} />
              <Route path="/suggestions" element={<SuggestionsPage />} />
              <Route path="/system" element={<SystemPage />} />
              <Route path="/hooks" element={<HooksPage />} />
              <Route path="/settings/:tab?" element={<PreferencesPage theme={theme} setTheme={setTheme} />} />
              <Route path="/servers" element={<ServersPage />} />
              <Route path="/vault" element={<VaultPage />} />
              <Route path="/memory" element={<MemoryPage />} />
              <Route path="/activity" element={<ActivityPage />} />
              <Route path="/docs/:slug?" element={<DocsPage />} />
              <Route path="/digest" element={<DigestPage />} />
              <Route path="/projects/:slug?" element={<ProjectsPage />} />
              <Route path="/schedules" element={<SchedulesPage />} />
              <Route path="/rooms" element={<RoomsPage />} />
              <Route path="/rooms/:id" element={<RoomsPage />} />
              <Route path="/pairs/*" element={<Navigate to="/rooms" replace />} />
              <Route path="*" element={<Navigate to="/digest" replace />} />
            </Routes>
          </Suspense>
        </div>
        <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} theme={theme} setTheme={setTheme} />
      </div>
    </LinkIndexContext>
  );
}

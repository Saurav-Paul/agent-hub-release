import { useCallback, useEffect, type MouseEvent } from "react";
import { useNavigate } from "react-router";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api } from "./api";
import {
  digestQuery,
  docsQuery,
  docPageQuery,
  keys,
  lastDigestLook,
  scheduleQuery,
  projectQuery,
  projectTasksQuery,
  roomQuery,
  roomMessagesQuery,
} from "./queries";
import { startPage } from "./preferences";

// Use the very same imports as React.lazy. Focus or a pause on a link
// may warm its page code, never the data or a live terminal connection.
export const pages = {
  servers: () => import("../pages/ServersPage"),
  skills: () => import("../pages/LibraryPage"),
  suggestions: () => import("../pages/SuggestionsPage"),
  system: () => import("../pages/SystemPage"),
  hooks: () => import("../pages/SettingsPage"),
  settings: () => import("../pages/PreferencesPage"),
  graph: () => import("../pages/GraphPage"),
  vault: () => import("../pages/VaultPage"),
  memory: () => import("../pages/MemoryPage"),
  projects: () => import("../pages/ProjectsPage"),
  agents: () => import("../pages/AgentsPage"),
  schedules: () => import("../pages/RoomSchedules"),
  rooms: () => import("../pages/RoomsPage"),
  docs: () => import("../pages/DocsPage"),
  digest: () => import("../pages/DigestPage"),
  activity: () => import("../pages/ActivityPage"),
};

function warmPage(path: string) {
  const section = path.split("/")[1];
  const key = section === "subagents" ? "skills" : section;
  if (Object.hasOwn(pages, key)) void pages[key as keyof typeof pages]().catch(() => {});
}

// Crossing links on the way to another item should not load every page.
let hover: ReturnType<typeof setTimeout>;
export function pageIntent(path: string) {
  const cancel = () => clearTimeout(hover);
  const warm = () => {
    cancel();
    warmPage(path);
  };
  return {
    onPointerEnter: (e: React.PointerEvent) => {
      if (e.pointerType === "mouse") {
        cancel();
        hover = setTimeout(warm, 80);
      }
    },
    onPointerLeave: cancel,
    onPointerDown: warm,
    onFocus: warm,
  };
}

// Start the destination's ordinary reads alongside its JS on navigation.
// React Query shares in-flight requests, fresh data and invalidations.
// Avoid priming sensitive screens such as Vault, editors and terminals.
function prepare(qc: QueryClient, url: URL) {
  const [section, id, extra] = url.pathname.slice(1).split("/");
  if (extra) return;
  switch (section) {
    case "rooms":
      if (id && /^room-[a-zA-Z0-9-]+$/.test(id)) {
        void qc.prefetchQuery(roomQuery(id));
        void qc.prefetchQuery(roomMessagesQuery(id));
      } else if (!id) {
        void qc.prefetchQuery(scheduleQuery);
      }
      break;
    case "schedules":
      void qc.prefetchQuery(scheduleQuery);
      void qc.prefetchQuery({ queryKey: keys.roomDefaults, queryFn: api.roomDefaults });
      break;
    case "digest": {
      const since = lastDigestLook();
      if (since && url.searchParams.get("view") !== "tidy") void qc.prefetchQuery(digestQuery(since));
      break;
    }
    case "docs":
      void qc.prefetchQuery(docsQuery());
      if (id && /^[a-z0-9-]+$/.test(id)) void qc.prefetchQuery(docPageQuery(id));
      break;
    case "projects":
      if (id && /^[a-z0-9-]+$/.test(id)) {
        void qc.prefetchQuery(projectQuery(id));
        void qc.prefetchQuery(projectTasksQuery(id));
      }
      break;
    case "graph":
      void qc.prefetchQuery({ queryKey: ["graph"], queryFn: api.graph, staleTime: 5000 });
      break;
    case "hooks":
      void qc.prefetchQuery({ queryKey: keys.settings, queryFn: api.settings });
      break;
    case "system":
      void qc.prefetchQuery({ queryKey: ["system"], queryFn: api.system, staleTime: 5000 });
      break;
  }
}

// The desktop app can use tauri://localhost, where URL.origin may be "null".
function changesPage(url: URL | HTMLAnchorElement) {
  return url.protocol === location.protocol && url.host === location.host && url.pathname !== location.pathname;
}

// Capture React Router links, including those inside the phone's navigation drawer.
// The router still owns the URL, history and the actual navigation.
export function useLinkPreparation() {
  const qc = useQueryClient();
  useEffect(() => {
    prepare(qc, new URL(location.pathname === "/" ? startPage() : location.href, location.href));
  }, [qc]);
  return (e: MouseEvent) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey || !(e.target instanceof Element)) return;
    const link = e.target.closest("a[href]");
    if (!(link instanceof HTMLAnchorElement) || link.target || link.hasAttribute("download") || !changesPage(link))
      return;
    prepare(qc, new URL(link.href));
  };
}

// The command palette and keyboard shortcuts navigate without links.
export function usePageNavigate() {
  const navigate = useNavigate();
  const qc = useQueryClient();
  return useCallback(
    (path: string) => {
      const url = new URL(path, location.href);
      if (changesPage(url)) prepare(qc, url);
      return navigate(path);
    },
    [navigate, qc],
  );
}

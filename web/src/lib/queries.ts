import { core } from "./core";
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  api,
  type ActivityFilter,
  type Item,
  type ItemSummary,
  type Kind,
  type Note,
  type NoteSummary,
  type Server,
  type ServerInput,
  type Headless,
} from "./api";

export const keys = {
  notes: (tag?: string, area?: string) => ["notes", tag ?? "", area ?? ""] as const,
  areas: ["areas"] as const,
  note: (slug: string) => ["note", slug] as const,
  tags: ["tags"] as const,
  search: (q: string) => ["search", q] as const,
  servers: ["servers"] as const,
  library: (kind: Kind) => ["library", kind] as const,
  item: (kind: Kind, name: string) => ["library", kind, name] as const,
  file: (kind: Kind, name: string, path: string) => ["library-file", kind, name, path] as const,
  proposals: ["proposals"] as const,
  captures: ["captures"] as const,
  memoryReview: ["memories", "review"] as const,
  usage: ["usage"] as const,
  projects: ["projects"] as const,
  project: (slug: string) => ["projects", slug] as const,
  terminals: ["terminals"] as const,
  rooms: ["rooms"] as const,
  room: (id: string) => ["rooms", id] as const,
  roomMessages: (id: string) => ["rooms", id, "messages"] as const,
  history: (kind: Kind, name: string) => ["history", kind, name] as const,
  settings: ["settings"] as const,
  roomDefaults: ["settings", "defaults"] as const,
};

export const useNotes = (tag?: string, area?: string) =>
  useQuery({ queryKey: keys.notes(tag, area), queryFn: () => api.notes(tag, area), placeholderData: keepPreviousData });

export const useAreas = () => useQuery({ queryKey: keys.areas, queryFn: api.areas });

export const useNote = (slug: string | undefined) =>
  useQuery({ queryKey: keys.note(slug ?? ""), queryFn: () => api.note(slug!), enabled: !!slug });

export const useTags = () => useQuery({ queryKey: keys.tags, queryFn: api.tags });

export const useSearch = (q: string) =>
  useQuery({
    queryKey: keys.search(q),
    queryFn: () => api.search(q),
    enabled: q.trim().length > 0,
    placeholderData: keepPreviousData,
    staleTime: 10_000,
  });

export const useCaptures = () => useQuery({ queryKey: keys.captures, queryFn: api.captures });
export const useMemoryReview = () => useQuery({ queryKey: keys.memoryReview, queryFn: api.memoryReview });
export const useUsage = () => useQuery({ queryKey: keys.usage, queryFn: api.usage });
export const useProjects = () => useQuery({ queryKey: keys.projects, queryFn: api.projects, retry: false });

// Shared by page navigation and the pages that consume these results.
export const projectTasksQuery = (slug: string) => ({
  queryKey: [...keys.project(slug), "tasks"],
  queryFn: () => api.projectTasks(slug),
  retry: false,
});
export const projectQuery = (slug: string) => ({
  queryKey: keys.project(slug),
  queryFn: () => api.project(slug),
  retry: false,
});
export const roomQuery = (id: string) => ({ queryKey: keys.room(id), queryFn: () => api.room(id) });
export const roomMessagesQuery = (id: string) => ({
  queryKey: keys.roomMessages(id),
  queryFn: () => api.roomMessages(id),
});
export const docPageQuery = (slug: string | undefined) => ({
  queryKey: ["docs", "page", slug],
  queryFn: () => api.doc(slug!),
  enabled: !!slug,
  retry: false,
});
export const scheduleQuery = { queryKey: ["room-schedules"], queryFn: api.roomSchedules };
export const docsQuery = (q = "") => ({ queryKey: ["docs", "list", q], queryFn: () => api.docs(q) });
export const digestSeenKey = "agent-hub.digest.seen" + core.address;
export function lastDigestLook() {
  const seen = Number(localStorage.getItem(digestSeenKey));
  const now = Date.now();
  return seen > now - 7 * 86_400_000 && seen <= now ? new Date(seen).toISOString() : undefined;
}
export const digestQuery = (since: string) => ({ queryKey: ["digest", since], queryFn: () => api.digest(since) });

export const useProjectTasks = (slug: string) => useQuery(projectTasksQuery(slug));
export const useProject = (slug: string) => useQuery(projectQuery(slug));
export const useRooms = () => useQuery({ queryKey: keys.rooms, queryFn: api.rooms });
export const useRoom = (id: string) => useQuery(roomQuery(id));
export const useRoomMessages = (id: string) => useQuery(roomMessagesQuery(id));

export const useLiveAgents = (enabled: boolean) =>
  useQuery({
    queryKey: ["live-agents"],
    queryFn: api.liveAgents,
    enabled,
    refetchInterval: 5000,
    staleTime: 0,
    retry: false,
  });

export const useHostedTerminals = (enabled: boolean) =>
  useQuery({
    queryKey: keys.terminals,
    queryFn: api.terminals,
    enabled,
    refetchInterval: 15000,
    staleTime: 0,
    retry: false,
  });

export const useServers = () => useQuery({ queryKey: keys.servers, queryFn: api.servers });

/** Puts a saved note into every cached list at once, so the UI updates before any refetch. */
export function useApplyNote() {
  const qc = useQueryClient();
  return (n: Note) => {
    qc.setQueryData(keys.note(n.slug), n);
    const summary: NoteSummary = {
      slug: n.slug,
      title: n.title,
      tags: n.tags,
      area: n.area,
      excerpt: n.body
        .replace(/[#*`>_-]/g, " ")
        .replace(/\s+/g, " ")
        .trim()
        .slice(0, 180),
      updated_by: n.updated_by,
      updated_at: n.updated_at,
    };
    qc.setQueriesData<NoteSummary[]>({ queryKey: ["notes"] }, (list) =>
      list ? [summary, ...list.filter((x) => x.slug !== n.slug)] : list,
    );
    qc.invalidateQueries({ queryKey: keys.tags });
    qc.invalidateQueries({ queryKey: keys.areas });
    qc.invalidateQueries({ queryKey: ["notes"] });
  };
}

export function useDeleteNote() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ slug, version }: { slug: string; version: number }) => api.deleteNote(slug, version),
    onMutate: ({ slug }) => {
      qc.setQueriesData<NoteSummary[]>({ queryKey: ["notes"] }, (list) => list?.filter((x) => x.slug !== slug));
    },
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ["notes"] });
      qc.invalidateQueries({ queryKey: keys.tags });
      qc.invalidateQueries({ queryKey: keys.areas });
    },
  });
}

export function usePutServer() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ name, input }: { name: string; input: ServerInput }) => api.putServer(name, input),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.servers }),
  });
}

export function useSetServerHeadless() {
  const qc = useQueryClient();
  return useMutation({
    // A permission: shown changed only once the server confirms it.
    mutationFn: ({ name, headless }: { name: string; headless: Headless }) => api.setServerHeadless(name, headless),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.servers }),
  });
}

export function useRemoveServer() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => api.removeServer(name),
    onMutate: (name) => qc.setQueryData<Server[]>(keys.servers, (l) => l?.filter((s) => s.name !== name)),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.servers }),
  });
}

// The live stream refreshes all active queries once on return, including
// install status and settings that can change outside agent-hub.

export const useLibrary = (kind: Kind) => useQuery({ queryKey: keys.library(kind), queryFn: () => api.library(kind) });

export const useItem = (kind: Kind, name: string | undefined) =>
  useQuery({
    queryKey: keys.item(kind, name ?? ""),
    queryFn: () => api.item(kind, name!),
    enabled: !!name,
    retry: false,
  });

export const useLibFile = (kind: Kind, name: string, path: string | null) =>
  useQuery({
    queryKey: keys.file(kind, name, path ?? ""),
    queryFn: () => api.file(kind, name, path!),
    enabled: !!path,
  });

/** Puts a saved item into the caches, so lists and badges update at once. */
export function useApplyItem() {
  const qc = useQueryClient();
  return (it: Item) => {
    qc.setQueryData(keys.item(it.kind, it.name), it);
    qc.setQueryData<ItemSummary[]>(keys.library(it.kind), (list) =>
      list?.map((x) =>
        x.name === it.name
          ? {
              ...x,
              description: it.description,
              version: it.version,
              updated_by: it.updated_by,
              updated_at: it.updated_at,
              targets: it.targets,
              files: it.files.length,
            }
          : x,
      ),
    );
    qc.invalidateQueries({ queryKey: keys.library(it.kind) });
  };
}

export const useProposals = () => useQuery({ queryKey: keys.proposals, queryFn: api.proposals });

export const useHistory = (kind: Kind, name: string, enabled: boolean) =>
  useQuery({ queryKey: keys.history(kind, name), queryFn: () => api.history(kind, name), enabled });

export const useRoomDefaults = () => useQuery({ queryKey: keys.roomDefaults, queryFn: api.roomDefaults });
export const useTeamPresets = () =>
  useQuery({ queryKey: ["team-presets"], queryFn: api.teamPresets, staleTime: Infinity });

export const useSettings = () => useQuery({ queryKey: keys.settings, queryFn: api.settings });

export const useLibSearch = (q: string) =>
  useQuery({
    queryKey: ["library-search", q],
    queryFn: () => api.searchLibrary(q),
    enabled: q.trim().length > 0,
    placeholderData: keepPreviousData,
    staleTime: 10_000,
  });

export const useNoteLinks = (slug: string | undefined) =>
  useQuery({ queryKey: ["note-links", slug], queryFn: () => api.noteLinks(slug!), enabled: !!slug });

export const useGraph = () => useQuery({ queryKey: ["graph"], queryFn: api.graph, staleTime: 5_000 });

export const useVault = () => useQuery({ queryKey: ["vault"], queryFn: api.vault });

export const useMemories = () => useQuery({ queryKey: ["memories"], queryFn: api.memories });

export const useActivity = (f: ActivityFilter) =>
  useInfiniteQuery({
    queryKey: ["activity", "list", f],
    queryFn: ({ pageParam }) => api.activity(f, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.length < 100 ? undefined : last[last.length - 1].id),
  });
export const useActivityFacets = () => useQuery({ queryKey: ["activity", "facets"], queryFn: api.activityFacets });
export const useActivityEntry = (id: number | null) =>
  useQuery({
    queryKey: ["activity", "entry", id],
    queryFn: () => api.activityEntry(id!),
    enabled: id !== null,
    staleTime: Infinity,
  });
export const useScopes = () => useQuery({ queryKey: ["scopes"], queryFn: api.scopes });

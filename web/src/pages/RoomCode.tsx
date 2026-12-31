// The room's Code tab: what the agents changed and the files they work in,
// read-only, for review. A room's folders are its own, its repository's
// worktrees, and any the manager or an agent added.
import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import hljs from "highlight.js/lib/common";
import {
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  FileCode,
  FolderPlus,
  GitBranch,
  Plus,
  RefreshCw,
  X,
} from "lucide-react";
import { api, type CodeChange, type Room, type RoomFolder } from "../lib/api";
import { cn, relTime } from "../lib/util";
import { Diff } from "../components/Diff";
import { Loading } from "../components/states";
import { LoadError } from "../components/ListPane";
import { Button, Segmented } from "../components/ui";

/** Where a file:line link asks the Code tab to open. */
export type CodeTarget = { path: string; line?: number; at: number };

/** The event a file:line link in a message sends. */
export const openCodeEvent = "agent-hub:open-code";

/** Splits a link's path into one of the room's folders and a path inside it. */
export function locate(
  folders: RoomFolder[],
  current: string | undefined,
  path: string,
): { folder: string; path: string } | null {
  if (path.startsWith("/")) {
    const owner = [...folders]
      .filter((f) => path === f.path || path.startsWith(f.path + "/"))
      .sort((a, b) => b.path.length - a.path.length)[0];
    return owner ? { folder: owner.path, path: path.slice(owner.path.length + 1) } : null;
  }
  const folder = current ?? folders[0]?.path;
  return folder ? { folder, path: path.replace(/^\.\//, "") } : null;
}

function short(path: string) {
  const parts = path.split("/").filter(Boolean);
  return parts.slice(-2).join("/");
}

function folderLabel(f: RoomFolder) {
  const kind = f.kind === "room" ? "room folder" : f.kind === "worktree" ? "worktree" : `added by ${f.added_by}`;
  return `${short(f.path)}${f.branch ? ` · ${f.branch}` : ""} · ${kind}`;
}

export function CodeView({ room, target }: { room: Room; target?: CodeTarget }) {
  const qc = useQueryClient();
  const folders = useQuery({ queryKey: ["room-folders", room.id], queryFn: () => api.roomFolders(room.id) });
  const [folder, setFolder] = useState<string>();
  const [view, setView] = useState<"changes" | "files">("changes");
  const [file, setFile] = useState<{ path: string; line?: number }>();
  const [adding, setAdding] = useState(false);
  const list = useMemo(() => folders.data?.folders ?? [], [folders.data]);
  const current = folder && list.some((f) => f.path === folder) ? folder : list[0]?.path;

  // A file:line link opens the file, in the folder it belongs to.
  const handled = useRef(0);
  useEffect(() => {
    if (!target || target.at === handled.current || !list.length) return;
    handled.current = target.at;
    const at = locate(list, current, target.path);
    if (!at) {
      toast.error("That file is not in one of this room's folders", { description: target.path });
      return;
    }
    setFolder(at.folder);
    setView("files");
    setFile({ path: at.path, line: target.line });
  }, [target, list, current]);

  const refresh = () => qc.invalidateQueries({ queryKey: ["room-code", room.id] });
  const add = useMutation({
    mutationFn: (path: string) => api.addRoomFolder(room.id, path),
    onSuccess: (f) => {
      setAdding(false);
      setFolder(f.path);
      qc.invalidateQueries({ queryKey: ["room-folders", room.id] });
    },
    onError: (e) => toast.error("Couldn’t add the folder", { description: e.message }),
  });
  const remove = useMutation({
    mutationFn: (path: string) => api.removeRoomFolder(room.id, path),
    onSuccess: () => {
      setFolder(undefined);
      qc.invalidateQueries({ queryKey: ["room-folders", room.id] });
    },
    onError: (e) => toast.error("Couldn’t remove the folder", { description: e.message }),
  });

  if (folders.isError && !folders.data)
    return (
      <div className="flex-1 overflow-y-auto">
        <LoadError what="folders" retry={() => folders.refetch()} />
      </div>
    );
  if (folders.isLoading) return <Loading what="folders" className="flex-1 px-5" />;
  const chosen = list.find((f) => f.path === current);
  const open = room.status === "open";

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2 @lg:px-5">
        {list.length > 0 ? (
          <select
            aria-label="Folder"
            value={current}
            onChange={(e) => {
              setFolder(e.target.value);
              setFile(undefined);
            }}
            className="h-8 max-w-full min-w-0 flex-1 truncate rounded-lg border border-line bg-panel px-2 text-meta touch:h-10 @lg:max-w-md"
          >
            {list.map((f) => (
              <option key={f.path} value={f.path} title={f.path}>
                {folderLabel(f)}
                {f.missing ? " · missing" : ""}
              </option>
            ))}
          </select>
        ) : (
          <span className="flex-1 text-meta text-ink-3">No folders yet.</span>
        )}
        <Segmented
          value={view}
          onChange={setView}
          options={[
            { value: "changes", label: "Changes" },
            { value: "files", label: "Files" },
          ]}
        />
        <Button size="sm" variant="ghost" title="Refresh" aria-label="Refresh" onClick={refresh}>
          <RefreshCw size={14} />
        </Button>
        {open && (
          <Button
            size="sm"
            variant="ghost"
            title="Add a folder"
            aria-label="Add a folder"
            onClick={() => setAdding(!adding)}
          >
            <FolderPlus size={14} />
          </Button>
        )}
        {chosen?.kind === "added" && (
          <Button
            size="sm"
            variant="ghost"
            title="Remove this folder from the room"
            aria-label="Remove this folder from the room"
            onClick={() => remove.mutate(chosen.path)}
          >
            <X size={14} />
          </Button>
        )}
      </div>
      {chosen && (
        <p
          className="truncate border-b border-line px-3 py-1 font-mono text-meta text-ink-3 @lg:px-5"
          title={chosen.path}
        >
          {chosen.path}
        </p>
      )}
      {adding && <AddFolder busy={add.isPending} onAdd={(p) => add.mutate(p)} onCancel={() => setAdding(false)} />}
      {open &&
        (folders.data?.suggested ?? []).map((s) => (
          <div
            key={s.path}
            className="flex items-center gap-2 border-b border-line bg-accent-soft/40 px-3 py-1.5 text-meta @lg:px-5"
          >
            <span className="min-w-0 flex-1 truncate">
              {s.member} is working in <span className="font-mono">{s.path}</span>
            </span>
            <Button size="sm" variant="subtle" disabled={add.isPending} onClick={() => add.mutate(s.path)}>
              <Plus size={13} /> Add
            </Button>
          </div>
        ))}
      {!current ? (
        <p className="flex-1 px-5 py-10 text-center text-body text-ink-2">
          This room has no folder to show. Add one, or an agent can with room_folder.
        </p>
      ) : chosen?.missing ? (
        <p className="flex-1 px-5 py-10 text-center text-body text-ink-2">This folder is no longer there.</p>
      ) : view === "changes" ? (
        <Changes
          key={current}
          room={room.id}
          folder={current}
          onOpen={(path) => (setView("files"), setFile({ path }))}
        />
      ) : file ? (
        <FileView
          key={current + file.path}
          room={room.id}
          folder={current}
          {...file}
          onBack={() => setFile(undefined)}
        />
      ) : (
        <Files key={current} room={room.id} folder={current} onOpen={(path) => setFile({ path })} />
      )}
    </div>
  );
}

function AddFolder({ busy, onAdd, onCancel }: { busy: boolean; onAdd: (p: string) => void; onCancel: () => void }) {
  const [path, setPath] = useState("");
  return (
    <form
      className="flex items-center gap-2 border-b border-line px-3 py-2 @lg:px-5"
      onSubmit={(e) => {
        e.preventDefault();
        if (path.trim()) onAdd(path.trim());
      }}
    >
      <input
        autoFocus
        value={path}
        onChange={(e) => setPath(e.target.value)}
        placeholder="Absolute path to a folder inside your home folder"
        aria-label="Folder path"
        className="h-8 min-w-0 flex-1 rounded-lg border border-line bg-panel px-2 font-mono text-meta touch:h-10"
      />
      <Button size="sm" variant="primary" type="submit" disabled={busy || !path.trim()}>
        Add
      </Button>
      <Button size="sm" variant="ghost" type="button" onClick={onCancel}>
        Cancel
      </Button>
    </form>
  );
}

const statusLook: Record<CodeChange["status"], { letter: string; className: string; label: string }> = {
  added: { letter: "A", className: "text-ok", label: "Added" },
  modified: { letter: "M", className: "text-warn", label: "Modified" },
  deleted: { letter: "D", className: "text-danger", label: "Deleted" },
};

function Changes({ room, folder, onOpen }: { room: string; folder: string; onOpen: (path: string) => void }) {
  const q = useQuery({
    queryKey: ["room-code", room, "changes", folder],
    queryFn: () => api.codeChanges(room, folder),
  });
  const [commitsOpen, setCommitsOpen] = useState(false);
  if (q.isError && !q.data)
    return (
      <div className="flex-1 overflow-y-auto">
        <LoadError what="changes" retry={() => q.refetch()} />
      </div>
    );
  if (q.isLoading || !q.data) return <Loading what="changes" className="flex-1 px-5" />;
  const c = q.data;
  if (!c.git)
    return (
      <p className="flex-1 px-5 py-10 text-center text-body text-ink-2">
        This folder is not a git repository, so there are no changes to show. Its files are under Files.
      </p>
    );
  const uncommitted = c.files.filter((f) => f.uncommitted).length;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-3 py-3 @lg:px-5">
      <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-meta text-ink-2">
        <span className="flex items-center gap-1 font-medium text-ink">
          <GitBranch size={13} />
          {c.branch || "detached"}
        </span>
        {c.base ? (
          <span>
            compared with <span className="font-mono">{c.base}</span>
            {c.merge_base && <span className="text-ink-3"> at {c.merge_base.slice(0, 8)}</span>}
          </span>
        ) : (
          <span>no base branch found: only uncommitted work</span>
        )}
        <span>
          {c.files.length + (c.more ?? 0)} files · {uncommitted} with uncommitted work
        </span>
      </div>
      {c.commits.length > 0 && (
        <div className="mb-3 rounded-xl border border-line">
          <button
            onClick={() => setCommitsOpen(!commitsOpen)}
            className="flex w-full items-center gap-1.5 px-3 py-2 text-left text-meta font-medium touch:min-h-10"
          >
            {commitsOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
            {c.commits.length === 50
              ? "50+ commits"
              : c.commits.length === 1
                ? "1 commit"
                : `${c.commits.length} commits`}{" "}
            on this branch
          </button>
          {commitsOpen && (
            <ul className="border-t border-line px-3 py-1.5 text-meta">
              {c.commits.map((k) => (
                <li key={k.hash} className="flex gap-2 py-0.5">
                  <span className="shrink-0 font-mono text-ink-3">{k.hash}</span>
                  <span className="min-w-0 flex-1 truncate">{k.subject}</span>
                  <span className="shrink-0 text-ink-3" title={new Date(k.at).toLocaleString()}>
                    {k.author} · {relTime(k.at)}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {c.files.length === 0 ? (
        <p className="py-8 text-center text-body text-ink-2">No changes against {c.base || "the last commit"}.</p>
      ) : (
        <div className="flex flex-col gap-2">
          {c.files.map((f) => (
            <ChangedFile key={f.path} room={room} folder={folder} change={f} onOpen={onOpen} />
          ))}
          {!!c.more && <p className="text-meta text-ink-3">And {c.more} more files not listed.</p>}
        </div>
      )}
    </div>
  );
}

function ChangedFile({
  room,
  folder,
  change,
  onOpen,
}: {
  room: string;
  folder: string;
  change: CodeChange;
  onOpen: (path: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const look = statusLook[change.status];
  return (
    <div className="rounded-xl border border-line">
      <div className="flex items-center gap-2 px-3 py-1.5 touch:min-h-10">
        <button
          onClick={() => setOpen(!open)}
          aria-expanded={open}
          className="flex min-w-0 flex-1 items-center gap-2 text-left text-meta"
        >
          {open ? <ChevronDown size={14} className="shrink-0" /> : <ChevronRight size={14} className="shrink-0" />}
          <span className={cn("w-3 shrink-0 font-mono font-semibold", look.className)} title={look.label}>
            {look.letter}
          </span>
          <span className="min-w-0 flex-1 truncate font-mono" title={change.path}>
            {change.path}
          </span>
        </button>
        {change.uncommitted && (
          <span
            className="shrink-0 rounded-md bg-warn-soft px-1.5 text-meta text-warn"
            title="Has changes not in a commit yet"
          >
            uncommitted
          </span>
        )}
        {change.status !== "deleted" && (
          <Button
            size="sm"
            variant="ghost"
            title="Open the file"
            aria-label="Open the file"
            onClick={() => onOpen(change.path)}
          >
            <FileCode size={13} />
          </Button>
        )}
      </div>
      {open && <FileDiff room={room} folder={folder} path={change.path} />}
    </div>
  );
}

function FileDiff({ room, folder, path }: { room: string; folder: string; path: string }) {
  const q = useQuery({
    queryKey: ["room-code", room, "diff", folder, path],
    queryFn: () => api.codeDiff(room, folder, path),
  });
  if (q.isError) return <p className="border-t border-line px-3 py-2 text-meta text-danger">{q.error.message}</p>;
  if (!q.data) return <Loading what="the diff" rows={2} className="px-3" />;
  const d = q.data;
  if (d.binary) return <p className="border-t border-line px-3 py-2 text-meta text-ink-3">A binary file: not shown.</p>;
  if (d.large) return <p className="border-t border-line px-3 py-2 text-meta text-ink-3">Over 1 MB: not shown.</p>;
  return (
    <div className="border-t border-line p-1.5">
      <Diff sideBySide before={d.before} after={d.after} />
    </div>
  );
}

function Files({ room, folder, onOpen }: { room: string; folder: string; onOpen: (path: string) => void }) {
  const q = useQuery({ queryKey: ["room-code", room, "tree", folder], queryFn: () => api.codeTree(room, folder) });
  const [filter, setFilter] = useState("");
  const [dir, setDir] = useState("");
  const shown = useMemo(() => {
    const files = q.data?.files ?? [];
    const f = filter.trim().toLowerCase();
    if (f) return { dirs: [], files: files.filter((p) => p.toLowerCase().includes(f)).slice(0, 300) };
    // Browse one folder at a time: its subfolders, then its files.
    const prefix = dir ? dir + "/" : "";
    const dirs = new Set<string>();
    const here: string[] = [];
    for (const p of files) {
      if (!p.startsWith(prefix)) continue;
      const rest = p.slice(prefix.length);
      const slash = rest.indexOf("/");
      if (slash >= 0) dirs.add(rest.slice(0, slash));
      else here.push(p);
    }
    return { dirs: [...dirs].sort(), files: here };
  }, [q.data, filter, dir]);
  if (q.isError && !q.data)
    return (
      <div className="flex-1 overflow-y-auto">
        <LoadError what="files" retry={() => q.refetch()} />
      </div>
    );
  if (q.isLoading || !q.data) return <Loading what="files" className="flex-1 px-5" />;
  const row =
    "flex w-full items-center gap-2 rounded-md px-2 py-1 text-left font-mono text-meta hover:bg-hover touch:min-h-10";
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-2 px-3 pt-2 @lg:px-5">
        <input
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder={`Find among ${q.data.files.length}${q.data.truncated ? "+" : ""} files`}
          aria-label="Find a file"
          className="h-8 min-w-0 flex-1 rounded-lg border border-line bg-panel px-2 text-meta touch:h-10"
        />
      </div>
      {!filter && dir && <p className="truncate px-3 pt-2 font-mono text-meta text-ink-3 @lg:px-5">{dir}/</p>}
      <div className="min-h-0 flex-1 overflow-y-auto px-2 py-2 @lg:px-4">
        {!filter && dir && (
          <button className={row} onClick={() => setDir(dir.includes("/") ? dir.slice(0, dir.lastIndexOf("/")) : "")}>
            <ArrowLeft size={13} /> ..
          </button>
        )}
        {shown.dirs.map((d) => (
          <button key={d} className={cn(row, "font-medium")} onClick={() => setDir(dir ? `${dir}/${d}` : d)}>
            <ChevronRight size={13} className="text-ink-3" />
            {d}/
          </button>
        ))}
        {shown.files.map((p) => (
          <button key={p} className={row} onClick={() => onOpen(p)} title={p}>
            <FileCode size={13} className="shrink-0 text-ink-3" />
            <span className="truncate">{filter ? p : p.slice(p.lastIndexOf("/") + 1)}</span>
          </button>
        ))}
        {!shown.dirs.length && !shown.files.length && (
          <p className="py-8 text-center text-body text-ink-2">{filter ? "No file matches." : "No files."}</p>
        )}
      </div>
    </div>
  );
}

const languages: Record<string, string> = {
  ts: "typescript",
  tsx: "typescript",
  js: "javascript",
  jsx: "javascript",
  mjs: "javascript",
  py: "python",
  go: "go",
  rs: "rust",
  sh: "bash",
  md: "markdown",
  yml: "yaml",
  yaml: "yaml",
  json: "json",
  css: "css",
  html: "xml",
  sql: "sql",
  toml: "ini",
};

/** Lines of a file, highlighted when its language is known. */
function highlighted(path: string, content: string): string[] | null {
  const lang = languages[path.slice(path.lastIndexOf(".") + 1).toLowerCase()];
  if (!lang || !hljs.getLanguage(lang) || content.length > 300_000) return null;
  // Highlight the whole file, then split it into lines, closing and
  // reopening spans that cross a line end.
  const html = hljs.highlight(content, { language: lang, ignoreIllegals: true }).value;
  const out: string[] = [];
  let open: string[] = [];
  for (const line of html.split("\n")) {
    const start = open.join("");
    for (const m of line.matchAll(/<span[^>]*>|<\/span>/g)) {
      if (m[0] === "</span>") open.pop();
      else open.push(m[0]);
    }
    out.push(start + line + "</span>".repeat(open.length));
  }
  return out;
}

function FileView({
  room,
  folder,
  path,
  line,
  onBack,
}: {
  room: string;
  folder: string;
  path: string;
  line?: number;
  onBack: () => void;
}) {
  const q = useQuery({
    queryKey: ["room-code", room, "file", folder, path],
    queryFn: () => api.codeFile(room, folder, path),
  });
  const content = q.data?.content;
  const lines = useMemo(() => (content === undefined ? [] : content.replace(/\n$/, "").split("\n")), [content]);
  const html = useMemo(() => (content === undefined ? null : highlighted(path, content)), [path, content]);
  const target = useRef<HTMLDivElement>(null);
  useEffect(() => {
    target.current?.scrollIntoView({ block: "center" });
  }, [lines, line]);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-2 border-b border-line px-3 py-1.5 @lg:px-5">
        <Button size="sm" variant="ghost" onClick={onBack} aria-label="Back to the files">
          <ArrowLeft size={14} />
        </Button>
        <span className="min-w-0 flex-1 truncate font-mono text-meta" title={path}>
          {path}
          {line ? `:${line}` : ""}
        </span>
      </div>
      {q.isError ? (
        <p className="px-5 py-6 text-body text-danger">{q.error.message}</p>
      ) : !q.data ? (
        <Loading what="the file" className="px-5" />
      ) : q.data.binary ? (
        <p className="px-5 py-6 text-body text-ink-2">A binary file: not shown.</p>
      ) : q.data.large ? (
        <p className="px-5 py-6 text-body text-ink-2">Over 1 MB ({Math.round(q.data.size / 1024)} KB): not shown.</p>
      ) : (
        <div className="hljs min-h-0 flex-1 overflow-auto bg-transparent py-2 font-mono text-meta leading-[1.6]">
          {lines.map((text, i) => (
            <div
              key={i}
              ref={line === i + 1 ? target : undefined}
              className={cn("flex min-w-fit", line === i + 1 && "bg-accent-soft")}
            >
              <span className="w-12 shrink-0 pr-3 text-right text-ink-3/70 select-none">{i + 1}</span>
              {html ? (
                <span className="pr-4 whitespace-pre" dangerouslySetInnerHTML={{ __html: html[i] || " " }} />
              ) : (
                <span className="pr-4 whitespace-pre">{text || " "}</span>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

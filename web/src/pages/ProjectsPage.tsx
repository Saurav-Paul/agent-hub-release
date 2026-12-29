import { toast } from "sonner";
import { useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowUpRight,
  ChevronRight,
  CircleCheck,
  CircleDashed,
  CircleDot,
  Circle,
  Folder,
  Lightbulb,
  Pencil,
  Plus,
  Search,
  Terminal,
  Ticket,
  RefreshCw,
} from "lucide-react";
import { api, type Project, type ProjectStatus } from "../lib/api";
import { keys, useProjects, useProject, useProjectTasks } from "../lib/queries";
import { cn } from "../lib/util";
import { LoadError } from "../components/ListPane";
import { EmptyState, StateGate } from "../components/states";
import { Button, Segmented, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { Sheet } from "../components/Sheet";
import { Markdown } from "../components/Markdown";
import { Field, field } from "./RoomAgents";
import { statuses, taskPath } from "../lib/projects";
import { TaskCard, TaskSheet } from "./ProjectTask";

const lanes = [
  { status: "suggested", icon: Lightbulb, color: "text-warn", empty: "Suggestions from agents appear here." },
  { status: "todo", icon: Circle, color: "text-ink-3", empty: "No tasks waiting" },
  { status: "doing", icon: CircleDot, color: "text-accent-ink", empty: "No work in progress" },
  { status: "review", icon: CircleDashed, color: "text-warn", empty: "Nothing to review" },
  { status: "done", icon: CircleCheck, color: "text-ok", empty: "No completed tasks" },
] as const;

export function ProjectsPage() {
  const { slug } = useParams();
  return (
    <main className="@container min-w-0 flex-1 overflow-y-auto bg-bg">
      {slug ? <Board key={slug} slug={slug} /> : <ProjectList />}
    </main>
  );
}

function ProjectList() {
  const q = useProjects();
  const [add, setAdd] = useState(false);
  const nav = useNavigate();
  const qc = useQueryClient();
  const pull = useMutation({
    mutationFn: api.importTickets,
    onSuccess: ({ added }) =>
      toast.success(
        added === 0
          ? "No new Taskdock suggestions"
          : added === 1
            ? "Added 1 Taskdock suggestion"
            : "Added " + added + " Taskdock suggestions",
        { position: "top-center" },
      ),
    onSettled: () =>
      Promise.all([qc.invalidateQueries({ queryKey: keys.projects }), qc.invalidateQueries({ queryKey: ["digest"] })]),
  });
  return (
    <div className={cn(pageSpacing.body, pageWidth.wide)}>
      <PageHeader
        title="Projects"
        description="Open a board to plan work, review suggestions and track progress."
        className="mb-6"
        actions={
          <div className="flex max-w-[calc(100cqw-2rem)] flex-wrap gap-2">
            {q.data?.some((p) => p.tickets) && (
              <Button
                disabled={pull.isPending}
                onClick={() => pull.mutate()}
                title="Check all configured projects for new suggestions"
              >
                <RefreshCw size={14} className={pull.isPending ? "animate-spin" : ""} />
                {pull.isPending ? "Importing…" : "Import Taskdock tickets"}
              </Button>
            )}
            <Button variant="primary" onClick={() => setAdd(true)}>
              <Plus size={14} />
              New project
            </Button>
          </div>
        }
      />
      {pull.error && (
        <p role="alert" className="mb-4 text-sm wrap-anywhere text-danger">
          {pull.error.message}
        </p>
      )}
      <StateGate query={q} what="projects">
        {q.data?.length === 0 && (
          <EmptyState title="No projects yet" hint="Create a project to collect tasks from your conversations." />
        )}
        <div className="grid gap-3 @min-[680px]:grid-cols-2">
          {q.data?.map((p) => (
            <ProjectCard key={p.slug} project={p} />
          ))}
        </div>
      </StateGate>
      {add && (
        <ProjectEditor close={() => setAdd(false)} saved={(p) => nav("/projects/" + encodeURIComponent(p.slug))} />
      )}
    </div>
  );
}

function ProjectCard({ project: p }: { project: Project }) {
  const count = (s: ProjectStatus) => p.counts?.[s] ?? 0;
  const active = count("todo") + count("doing") + count("review");
  const summary = p.summary
    .replace(/^#+\s*/gm, "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replaceAll("**", "");
  return (
    <Link
      to={"/projects/" + encodeURIComponent(p.slug)}
      className="group flex min-w-0 flex-col rounded-xl border border-line bg-panel p-4 transition-colors hover:border-accent/40"
    >
      <div className="flex items-center gap-2.5">
        <Folder size={18} className="shrink-0 text-accent-ink" />
        <h2 className="min-w-0 flex-1 truncate text-base font-semibold">{p.name}</h2>
        {p.overdue > 0 && <span className="text-xs font-medium text-danger">{p.overdue} overdue</span>}
        <ArrowUpRight size={16} className="text-ink-3 group-hover:text-accent-ink" />
      </div>
      <p className="mt-2 mb-4 line-clamp-3 text-body leading-5 wrap-anywhere text-ink-2">
        {summary || "Add a summary to give your agents context."}
      </p>
      <div className="mt-auto flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-line pt-3 text-xs text-ink-2 tabular-nums">
        <span>{active} open</span>
        {count("review") > 0 && <span className="text-warn">{count("review")} for review</span>}
        <span>{count("done")} done</span>
        {count("suggested") > 0 && (
          <span className="ml-auto inline-flex items-center gap-1 font-medium text-accent-ink">
            <Lightbulb size={13} />
            {count("suggested")} suggested
          </span>
        )}
      </div>
    </Link>
  );
}

function Board({ slug }: { slug: string }) {
  const q = useProject(slug);
  const tasks = useProjectTasks(slug);
  const [params, setParams] = useSearchParams();
  const [edit, setEdit] = useState(false);
  const [tickets, setTickets] = useState(false);
  const [workspace, setWorkspace] = useState(false);
  const [view, setView] = useState<"board" | "dismissed">("board");
  const [filter, setFilter] = useState("");
  const selected = params.get("task");
  const close = () => setParams({}, { replace: true });
  const project = q.data;
  const all = tasks.data ?? [];
  const task = all.find((t) => String(t.id) === selected);
  const needle = filter.trim().toLowerCase();
  const found = needle
    ? all.filter((t) =>
        [t.title, t.details, t.note, t.source, t.ticket, "#" + t.id].join(" ").toLowerCase().includes(needle),
      )
    : all;
  const dismissed = found.filter((t) => t.status === "dismissed");
  return (
    <div className={cn(pageSpacing.body, pageWidth.wide)}>
      <PageHeader
        className="mb-4"
        title={
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Link to="/projects" className="text-body text-ink-2 hover:text-accent-ink">
              Projects
            </Link>
            <ChevronRight className="text-ink-3" size={14} />
            <span className="wrap-anywhere">{project?.name || slug}</span>
          </span>
        }
        actions={
          project && (
            <Button variant="primary" onClick={() => setParams({ task: "new" })}>
              <Plus size={14} />
              Add task
            </Button>
          )
        }
      />
      <StateGate query={q} what="this project">
        {project && (
          <section className="mb-4 rounded-xl border border-line bg-panel px-4 py-3">
            <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1">
              <h2 className="mr-auto text-body font-semibold">Summary</h2>
              <div className="grid w-full gap-1 [&>button]:justify-start @xl:flex @xl:w-auto @xl:flex-wrap @xl:items-center">
                <Button size="sm" variant="ghost" onClick={() => setTickets(true)}>
                  <Ticket size={14} />
                  Taskdock imports
                  {project.tickets && (
                    <span className="rounded bg-accent-soft px-1 text-micro text-accent-ink">On</span>
                  )}
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setWorkspace(true)}>
                  <Terminal size={14} />
                  Workspace setup
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setEdit(true)}>
                  <Pencil size={14} />
                  Edit project
                </Button>
              </div>
            </div>
            {project.summary ? (
              <Markdown
                source={project.summary}
                className="max-h-48 overflow-auto text-body wrap-anywhere text-ink-2"
              />
            ) : (
              <p className="text-body text-ink-3">Add a summary to give your agents context.</p>
            )}
            {!!project.folders?.length && (
              <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1">
                {project.folders.map((f) => (
                  <span
                    key={f}
                    title={f}
                    className="inline-flex min-w-0 items-center gap-1.5 font-mono text-micro text-ink-3"
                  >
                    <Folder size={12} className="shrink-0" />
                    <span className="truncate">{f}</span>
                  </span>
                ))}
              </div>
            )}
            <WeeklySummary slug={slug} expanded={params.get("week") === "open"} />
          </section>
        )}
        <StateGate query={tasks} what="the board">
          {project && tasks.data && (
            <>
              <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
                <Segmented
                  value={view}
                  onChange={setView}
                  options={[
                    { value: "board", label: "Board" },
                    { value: "dismissed", label: "Dismissed" },
                  ]}
                />
                <label className="relative w-full min-w-0 @md:w-52">
                  <Search size={14} className="absolute top-1/2 -translate-y-1/2 left-2.5 text-ink-3" />
                  <input
                    type="search"
                    aria-label="Filter tasks"
                    placeholder="Filter tasks"
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                    className="h-8.5 touch:h-10 w-full rounded-lg border border-line bg-panel pr-2 pl-8 text-body outline-none focus:border-accent"
                  />
                </label>
              </div>
              {needle &&
              !found.some((t) => (view === "dismissed" ? t.status === "dismissed" : t.status !== "dismissed")) ? (
                <p
                  role="status"
                  className="rounded-xl border border-dashed border-line-strong px-4 py-8 text-center text-body text-ink-2"
                >
                  No matching tasks. Try a different filter.
                </p>
              ) : view === "dismissed" ? (
                <div className="grid gap-3 @xl:grid-cols-2 @4xl:grid-cols-3">
                  {!dismissed.length && <p className="text-body text-ink-3">No dismissed tasks</p>}
                  {dismissed.map((t) => (
                    <TaskCard key={t.id} task={t} />
                  ))}
                </div>
              ) : (
                <div className="grid gap-x-3 gap-y-5 @min-[480px]:grid-cols-2 @min-[710px]:grid-cols-3 @min-[990px]:grid-cols-5">
                  {lanes.map(({ status, icon: Icon, color, empty }) => {
                    const list = found.filter((t) => t.status === status);
                    return (
                      <section className="min-w-0" key={status}>
                        <h3 className="mb-2.5 flex items-center gap-2 px-1 text-body font-semibold">
                          <Icon size={15} className={color} />
                          {statuses[status]}
                          <span className="rounded-md bg-raised px-1.5 text-xs font-medium text-ink-2 tabular-nums">
                            {list.length}
                          </span>
                        </h3>
                        <div className="space-y-2.5">
                          {list.map((t) => (
                            <TaskCard key={t.id} task={t} />
                          ))}
                          {!list.length && (
                            <p className="rounded-xl border border-dashed border-line-strong px-3 py-4 text-center text-xs leading-5 text-ink-3">
                              {needle ? "No matches" : empty}
                            </p>
                          )}
                        </div>
                      </section>
                    );
                  })}
                </div>
              )}
              {selected &&
                (task || selected === "new" ? (
                  <TaskSheet key={selected} project={project} tasks={all} task={task} close={close} />
                ) : (
                  <Sheet open onClose={close} title="Task unavailable">
                    <p className="p-6">This task is missing from this board.</p>
                  </Sheet>
                ))}
            </>
          )}
        </StateGate>
      </StateGate>
      {tickets && project && <TicketFeedEditor project={project} close={() => setTickets(false)} />}
      {workspace && project && <WorkspaceEditor project={project} close={() => setWorkspace(false)} />}
      {edit && project && <ProjectEditor project={project} close={() => setEdit(false)} saved={() => setEdit(false)} />}
    </div>
  );
}

function ProjectEditor({
  project,
  close,
  saved,
}: {
  project?: Project;
  close: () => void;
  saved: (p: Project) => void;
}) {
  const [initial] = useState(project);
  const [name, setName] = useState(initial?.name ?? "");
  const [summary, setSummary] = useState(initial?.summary ?? "");
  const [paths, setPaths] = useState(initial?.folders?.join("\n") ?? "");
  const stale = initial?.updated_at !== project?.updated_at;
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: () => {
      const body = {
        name: name.trim(),
        summary,
        folders: paths
          .split("\n")
          .map((p) => p.trim())
          .filter(Boolean),
      };
      return initial
        ? api.updateProject(initial.slug, { ...body, updated_at: initial.updated_at })
        : api.createProject(body);
    },
    onSuccess: saved,
    onSettled: () => qc.invalidateQueries({ queryKey: keys.projects }),
  });
  const ready = !!name.trim() && !save.isPending && !stale;
  return (
    <Sheet
      open
      onClose={() => {
        if (!save.isPending) close();
      }}
      title={initial ? "Edit project" : "New project"}
      subtitle={initial?.slug}
      footer={
        <>
          <Button variant="ghost" disabled={save.isPending} onClick={close}>
            Cancel
          </Button>
          <Button form="project-edit" type="submit" variant="primary" disabled={!ready}>
            {initial ? "Save changes" : "Create project"}
          </Button>
        </>
      }
    >
      <form
        id="project-edit"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) save.mutate();
        }}
      >
        <fieldset disabled={save.isPending} className="space-y-4 px-6 py-5">
          <Field label="Name">
            <input maxLength={80} className={field} required value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Summary" hint="Markdown supported. Agents can read and update this summary.">
            <textarea className={field} rows={10} value={summary} onChange={(e) => setSummary(e.target.value)} />
          </Field>
          <Field
            label="Folders"
            hint="One absolute path per line. Agents use the closest matching folder to identify this project. Leave blank for manual selection."
          >
            <textarea
              className={cn(field, "font-mono")}
              rows={3}
              value={paths}
              onChange={(e) => setPaths(e.target.value)}
            />
          </Field>
          {(stale || save.error) && (
            <p role="alert" className="text-body text-danger">
              {stale
                ? "This project changed while you were editing. Copy your changes, then reopen the editor."
                : save.error?.message}
            </p>
          )}
        </fieldset>
      </form>
    </Sheet>
  );
}

function WeeklySummary({ slug, expanded }: { slug: string; expanded: boolean }) {
  const q = useQuery({ queryKey: [...keys.project(slug), "week"], queryFn: () => api.projectWeek(slug) });
  const w = q.data;
  if (q.isError && !w) return <LoadError what="this week's summary" retry={q.refetch} />;
  if (!w) return null;
  const groups = [
    ["Moved to review", w.review],
    ["Completed", w.done],
    ["Stale", w.stale],
    ["Due this week", w.due],
  ] as const;
  return (
    <details open={expanded} className="mt-3 border-t border-line pt-3 text-body">
      <summary className="cursor-pointer font-semibold">
        Week of {new Date(w.start + "T00:00:00").toLocaleDateString(undefined, { day: "numeric", month: "short" })}
        <span className="mt-1 block text-xs font-normal text-ink-2 @xl:mt-0 @xl:ml-3 @xl:inline">
          {w.review.length} moved to review · {w.done.length} done · {w.stale.length} stale · {w.due.length} due
        </span>
      </summary>
      <p className="mt-2 text-xs text-ink-3">
        Snapshot taken {new Date(w.as_of).toLocaleString()}. Stale tasks had no update for at least three days.
      </p>
      <div className="mt-3 grid gap-3 @xl:grid-cols-2 @4xl:grid-cols-4">
        {groups.map(([label, items]) => (
          <section key={label} className="min-w-0">
            <h3 className="mb-1 font-medium">{label}</h3>
            {!items.length && <p className="text-xs text-ink-3">None</p>}
            <ul className="max-h-44 space-y-1 overflow-y-auto">
              {items.map((t) => (
                <li key={t.id}>
                  <Link
                    to={taskPath({ project: slug, id: t.id })}
                    className="block wrap-anywhere text-accent-ink hover:underline"
                  >
                    #{t.id} {t.title}
                    {items === w.due && <span className="ml-2 text-xs text-ink-2">{t.due}</span>}
                  </Link>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </details>
  );
}

function WorkspaceEditor({ project, close }: { project: Project; close: () => void }) {
  const [initial] = useState(project);
  const [dir, setDir] = useState(initial.workspace?.dir ?? "");
  const [command, setCommand] = useState(initial.workspace?.command ?? "");
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: () =>
      api.setWorkspace(initial.slug, command.trim() ? { dir: dir.trim(), command: command.trim() } : null),
    onSuccess: () => {
      toast.success(command.trim() ? "Workspace setup saved" : "Workspace setup removed", {
        position: "top-center",
        duration: 1500,
      });
      close();
    },
    onSettled: () => qc.invalidateQueries({ queryKey: keys.projects }),
  });
  const stale = initial.updated_at !== project.updated_at;
  const ready = !stale && !save.isPending && (!!command.trim() || !!initial.workspace);
  return (
    <Sheet
      open
      title="Workspace setup"
      subtitle={initial.name}
      onClose={() => {
        if (!save.isPending) close();
      }}
      footer={
        <>
          <Button variant="ghost" disabled={save.isPending} onClick={close}>
            Cancel
          </Button>
          <Button variant="primary" form="workspace-edit" type="submit" disabled={!ready}>
            {initial.workspace && !command.trim() ? "Remove setup" : "Save setup"}
          </Button>
        </>
      }
    >
      <form
        id="workspace-edit"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) save.mutate();
        }}
      >
        <fieldset disabled={save.isPending} className="space-y-4 px-6 py-5">
          <p className="text-body text-ink-2">
            Choose a trusted command to prepare a checkout. You’ll preview it on a task before running it.
          </p>
          <Field
            label="Working directory"
            hint={
              initial.folders[0]
                ? "Relative to " + initial.folders[0] + ". Leave empty to run there."
                : "Add a project folder before running this command."
            }
          >
            <input
              className={cn(field, "font-mono")}
              value={dir}
              placeholder="."
              onChange={(e) => setDir(e.target.value)}
            />
          </Field>
          <Field
            label="Setup command"
            hint="Separate arguments with spaces. No shell expansion or quoting. Clear this field to remove setup."
          >
            <input
              className={cn(field, "font-mono")}
              value={command}
              maxLength={500}
              placeholder="./scripts/setup-worktree.sh {branch}"
              onChange={(e) => setCommand(e.target.value)}
            />
          </Field>
          <p className="text-xs text-ink-2">
            {"Use {ticket} or {branch} from Taskdock, {slug} for the project, and {id} for the board task."}
          </p>
          {(stale || save.error) && (
            <p role="alert" className="text-sm text-danger">
              {stale ? "This project changed. Reopen workspace setup to see the latest settings." : save.error?.message}
            </p>
          )}
        </fieldset>
      </form>
    </Sheet>
  );
}

function TicketFeedEditor({ project, close }: { project: Project; close: () => void }) {
  const [initial] = useState(project);
  const [enabled, setEnabled] = useState(!!initial.tickets);
  const [assignee, setAssignee] = useState(initial.tickets?.assignee ?? "");
  const [projectKey, setProjectKey] = useState(initial.tickets?.project ?? "");
  const [labels, setLabels] = useState(initial.tickets?.labels?.join(", ") ?? "");
  const [repo, setRepo] = useState(initial.tickets?.repo ?? "");
  const key = projectKey.trim().toUpperCase();
  const selectedLabels = labels
    .split(",")
    .map((label) => label.trim())
    .filter(Boolean);
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: () =>
      api.setTicketFeed(
        initial.slug,
        enabled
          ? {
              assignee: assignee.trim(),
              project: key || undefined,
              repo: repo.trim(),
              labels: selectedLabels,
            }
          : null,
      ),
    onSuccess: () => {
      toast.success(enabled ? "Taskdock imports saved" : "Taskdock imports disabled", {
        position: "top-center",
        duration: 1500,
      });
      close();
    },
    onSettled: () => qc.invalidateQueries({ queryKey: keys.projects }),
  });
  const stale = initial.updated_at !== project.updated_at;
  const ready = !stale && !save.isPending && (enabled ? !!assignee.trim() : !!initial.tickets);
  return (
    <Sheet
      open
      title="Taskdock imports"
      subtitle={initial.name}
      onClose={() => {
        if (!save.isPending) close();
      }}
      footer={
        <>
          <Button variant="ghost" disabled={save.isPending} onClick={close}>
            Cancel
          </Button>
          <Button form="ticket-feed" type="submit" variant="primary" disabled={!ready}>
            {enabled || !initial.tickets ? "Save settings" : "Disable imports"}
          </Button>
        </>
      }
    >
      <form
        id="ticket-feed"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) save.mutate();
        }}
      >
        <fieldset disabled={save.isPending} className="space-y-4 px-6 py-5 text-body">
          <label className="flex items-center gap-2 font-medium">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            Import open tickets hourly
          </label>
          <p className="text-ink-2">
            New tickets appear as suggestions for you to accept or dismiss. Tickets already on a board, including
            dismissed ones, are skipped.
          </p>
          {enabled && (
            <>
              <Field label="Taskdock assignee">
                <input
                  className={field}
                  required
                  autoComplete="off"
                  maxLength={100}
                  value={assignee}
                  onChange={(e) => setAssignee(e.target.value)}
                />
              </Field>
              <Field
                label="Taskdock project"
                hint="Optional project key. Leave blank to include all Taskdock projects."
              >
                <input
                  className={cn(field, "font-mono")}
                  placeholder="AH or PRO"
                  autoComplete="off"
                  spellCheck={false}
                  maxLength={20}
                  value={projectKey}
                  onChange={(e) => setProjectKey(e.target.value)}
                />
              </Field>
              <Field label="Repository" hint="Optional. Matches the Repo line in the ticket description.">
                <input
                  className={field}
                  placeholder="owner/repository"
                  maxLength={200}
                  value={repo}
                  onChange={(e) => setRepo(e.target.value)}
                />
              </Field>
              <Field
                label="Labels"
                hint="Separate up to 20 labels with commas. Each can match a ticket label or a whole word in the title."
              >
                <input className={field} value={labels} onChange={(e) => setLabels(e.target.value)} />
              </Field>
              <p className="rounded-lg bg-raised p-3 text-xs leading-relaxed text-ink-2">
                {repo.trim() || selectedLabels.length
                  ? "Tickets go to one board. A repository match takes precedence over a label match."
                  : `This board receives the assignee’s tickets${key ? " in " + key : ""} when no other board matches by repository or label.`}
              </p>
              <p className="text-xs text-ink-2">
                To check all projects immediately, use Import Taskdock tickets on the Projects page after saving.
              </p>
            </>
          )}
          {!enabled && initial.tickets && (
            <p className="text-ink-2">Existing tasks and suggestions will stay on this board.</p>
          )}
          {(stale || save.error) && (
            <p role="alert" className="wrap-anywhere text-danger">
              {stale
                ? "This project changed. Reopen Taskdock imports to see the latest settings."
                : save.error?.message}
            </p>
          )}
        </fieldset>
      </form>
    </Sheet>
  );
}

import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ArrowUpRight, CalendarDays, Check, Flag, Pencil, Users, Terminal, LockKeyhole } from "lucide-react";
import { api, type Project, type ProjectStatus, type ProjectTask } from "../lib/api";
import { statuses, dueLabel, taskPath } from "../lib/projects";
import { keys, useRooms, useCaptures, useProjects } from "../lib/queries";
import { cn, relTime } from "../lib/util";
import { Sheet } from "../components/Sheet";
import { Button } from "../components/ui";
import { Markdown } from "../components/Markdown";
import { Field, field } from "./RoomAgents";
import { TemplateSheet } from "./RoomTemplates";

function useTaskSave<T>(save: (input: T) => Promise<ProjectTask>, success?: (task: ProjectTask) => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: save,
    onSuccess: success,
    onSettled: () => {
      qc.invalidateQueries({ queryKey: keys.projects });
      qc.invalidateQueries({ queryKey: ["digest"] });
    },
  });
}

function Decisions({ task, close }: { task: ProjectTask; close?: () => void }) {
  const save = useTaskSave(
    (status: ProjectStatus) => api.updateProjectTask(task.id, { status, updated_at: task.updated_at }),
    (next) => {
      toast.success("Moved to " + statuses[next.status], { position: "top-center", duration: 1500 });
      close?.();
    },
  );
  const suggested = task.status === "suggested";
  const review = task.status === "review";
  return (
    <div className="flex flex-wrap gap-1">
      {review && (
        <Button size="sm" aria-label="Confirm done" disabled={save.isPending} onClick={() => save.mutate("done")}>
          <Check size={13} />
          Done
        </Button>
      )}
      <Button
        size="sm"
        variant={review ? "ghost" : "subtle"}
        disabled={save.isPending}
        onClick={() => save.mutate("todo")}
      >
        {suggested ? (
          <>
            <Check size={13} />
            Accept
          </>
        ) : review ? (
          "Send back"
        ) : (
          "Reopen"
        )}
      </Button>
      {suggested && (
        <Button size="sm" variant="ghost" disabled={save.isPending} onClick={() => save.mutate("dismissed")}>
          Dismiss
        </Button>
      )}
      {save.error && (
        <p role="alert" className="basis-full text-xs text-danger">
          {save.error.message}
        </p>
      )}
    </div>
  );
}

function TaskInfo({ task, card }: { task: ProjectTask; card?: boolean }) {
  const dated = task.due && task.status !== "done" && task.status !== "dismissed" && dueLabel(task.due);
  return (
    <span className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-meta text-ink-2">
      <span className="font-mono text-ink-3">#{task.id}</span>
      {task.blocked && task.status !== "done" && task.status !== "dismissed" && (
        <span className="inline-flex items-center gap-1 text-warn">
          <LockKeyhole size={11} />
          Blocked
        </span>
      )}
      {card && task.ticket && <span className="truncate font-mono text-accent-ink">{task.ticket}</span>}
      {task.priority && (
        <span className={cn("inline-flex items-center gap-1", task.priority === "high" && "text-warn")}>
          <Flag size={11} />
          {task.priority === "high" ? "High" : "Low"}
        </span>
      )}
      {task.due && (
        <time
          dateTime={task.due}
          title={task.due}
          className={cn("inline-flex items-center gap-1", dated && dated.overdue && "text-danger")}
        >
          <CalendarDays size={12} />
          {dated ? dated.label : task.due}
        </time>
      )}
      {task.room && <Users size={13} aria-label="Linked room" />}
    </span>
  );
}

export function TaskCard({ task }: { task: ProjectTask }) {
  return (
    <article className="min-w-0 rounded-xl border border-line bg-panel shadow-soft transition-colors focus-within:border-accent/50 hover:border-accent/40">
      <Link to={taskPath(task)} className="block rounded-xl p-3">
        <h4 className="mb-2 text-body leading-5 font-semibold wrap-anywhere">{task.title}</h4>
        {task.note && <p className="mb-2 line-clamp-2 text-xs wrap-anywhere text-ink-2">{task.note}</p>}
        <TaskInfo task={task} card />
        {task.status === "suggested" && task.source && (
          <p className="mt-1 truncate text-xs text-ink-3">From {task.source}</p>
        )}
      </Link>
      {(task.status === "suggested" || task.status === "review" || task.status === "dismissed") && (
        <div className="mx-2.5 border-t border-line pt-2 pb-2.5">
          <Decisions task={task} />
        </div>
      )}
    </article>
  );
}

type Props = { tasks: ProjectTask[]; project: Project; task?: ProjectTask; close: () => void };

// Only the open task needs a gateway lookup. A relink must not show the old ticket's status.
function Ticket({ id, ticket }: { id: number; ticket: string }) {
  const q = useQuery({
    queryKey: ["project-ticket", id, ticket],
    queryFn: () => api.projectTicket(id),
    staleTime: 2 * 60_000,
    retry: false,
  });
  const issue = q.data?.key.toUpperCase() === ticket ? q.data : undefined;
  return (
    <section className="rounded-xl border border-line p-3">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-xs font-medium text-ink-2">Taskdock</h3>
        <span className="font-mono text-xs">{ticket}</span>
        {issue?.status && (
          <span className="ml-auto rounded-md bg-accent-soft px-2 py-1 text-xs font-medium text-accent-ink">
            {issue.status}
          </span>
        )}
      </div>
      {issue?.title && <p className="mt-2">{issue.title}</p>}
      {(issue?.assignee || issue?.priority) && (
        <p className="mt-1 text-xs text-ink-2">
          {[issue.assignee, issue.priority && issue.priority + " priority"].filter(Boolean).join(" · ")}
        </p>
      )}
      {q.isPending && <p className="mt-2 text-xs text-ink-3">Checking status…</p>}
      {!q.isPending && !issue && (
        <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
          <p className="text-xs text-ink-2">{q.error?.message || "Ticket information unavailable"}</p>
          <Button size="sm" disabled={q.isFetching} onClick={() => q.refetch()}>
            Retry
          </Button>
        </div>
      )}
    </section>
  );
}

function MoveTask({ task, tasks, disabled }: { task: ProjectTask; tasks: ProjectTask[]; disabled: boolean }) {
  const boards = useProjects();
  const nav = useNavigate();
  const qc = useQueryClient();
  const [choice, setChoice] = useState<{ project: string; version: string }>();
  const move = useTaskSave(
    (to: { project: string; version: string }) => api.moveProjectTask(task.id, to.project, to.version),
    (next) => {
      // A previously visited board may still be cached without the moved task.
      qc.setQueryData<ProjectTask[]>(
        [...keys.project(next.project), "tasks"],
        (old) => old && [next, ...old.filter((t) => t.id !== next.id)],
      );
      nav(taskPath(next), { replace: true });
      toast.success(
        "Moved #" + task.id + " to " + (boards.data?.find((p) => p.slug === next.project)?.name ?? next.project),
        { position: "top-center", duration: 1500 },
      );
    },
  );
  const destinations = boards.data?.filter((p) => p.slug !== task.project) ?? [];
  if (boards.error)
    return (
      <p className="text-xs text-danger">
        Could not load boards.{" "}
        <Button variant="ghost" size="sm" onClick={() => boards.refetch()}>
          Retry
        </Button>
      </p>
    );
  if (!destinations.length) return null;
  const waiting = tasks.filter((t) => t.waits_on?.includes(task.id));
  const stale = choice && choice.version !== task.updated_at;
  const target = destinations.find((p) => p.slug === choice?.project);
  return (
    <div className="mt-3 space-y-2 border-t border-line pt-3 text-xs">
      <div className="flex items-center gap-2">
        <label className="flex min-w-0 items-center gap-2 text-ink-2">
          <span className="shrink-0">Move to</span>
          <select
            className="h-8 min-w-0 max-w-56 rounded-lg border border-line bg-panel px-2 text-ink outline-none focus:border-accent"
            value={target?.slug ?? ""}
            disabled={disabled || move.isPending}
            onChange={(e) => {
              move.reset();
              setChoice(e.target.value ? { project: e.target.value, version: task.updated_at } : undefined);
            }}
          >
            <option value="">Choose board</option>
            {destinations.map((p) => (
              <option key={p.slug} value={p.slug}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        {choice && target && (
          <Button
            size="sm"
            disabled={disabled || move.isPending || !!stale || !!waiting.length}
            onClick={() => move.mutate(choice)}
          >
            {move.isPending ? "Moving…" : "Move"}
          </Button>
        )}
      </div>
      {choice &&
        target &&
        (waiting.length ? (
          <p className="text-warn">
            Before moving, remove this task from the dependencies of{" "}
            {waiting.map((t, i) => (
              <span key={t.id}>
                {i > 0 && ", "}
                <Link to={taskPath(t)} className="underline">
                  #{t.id} {t.title}
                </Link>
              </span>
            ))}
            .
          </p>
        ) : (
          !!task.waits_on?.length && (
            <p className="text-warn">
              After moving to {target.name}, this task will no longer wait on{" "}
              {task.waits_on.map((id) => "#" + id).join(", ")}.
            </p>
          )
        ))}
      {(stale || move.error) && (
        <p role="alert" className="text-danger">
          {stale ? "This task changed. Check its dependencies and select the board again." : move.error?.message}
        </p>
      )}
    </div>
  );
}

export function TaskSheet({ project, tasks, task, close }: Props) {
  const [edit, setEdit] = useState(false);
  const [start, setStart] = useState<ProjectTask>();
  const [working, setWorking] = useState(false);
  const [folder, setFolder] = useState<string>();
  const openRoom = (path?: string) => {
    setFolder(path);
    setStart(task);
  };
  const rooms = useRooms();
  if (!task || edit)
    return (
      <TaskEditor
        tasks={tasks}
        project={project}
        task={task}
        close={close}
        cancel={() => (task ? setEdit(false) : close())}
      />
    );
  if (start)
    return (
      <TemplateSheet
        initial={{
          title: start.title,
          purpose: [
            start.title,
            start.details,
            start.ticket && "Taskdock " + start.ticket,
            "Project task " + project.slug + " #" + start.id,
          ]
            .filter(Boolean)
            .join("\n\n"),
          agents: [],
        }}
        projectTask={{
          id: start.id,
          folders: project.folders ?? [],
          stale: !!task.blocked || task.updated_at !== start.updated_at,
        }}
        initialFolder={folder ?? project.folders?.[0] ?? ""}
        close={() => setStart(undefined)}
      />
    );
  const linked = rooms.data?.find((r) => r.id === task.room);
  const canStart =
    !task.blocked &&
    (task.status === "todo" || task.status === "doing" || task.status === "review") &&
    (!task.room || linked?.status === "archived" || (rooms.isSuccess && !linked));
  return (
    <Sheet
      open
      onClose={close}
      title={project.name + " #" + task.id}
      subtitle={statuses[task.status] + " · Updated " + relTime(task.updated_at)}
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <Button variant="ghost" disabled={working} onClick={() => setEdit(true)}>
            <Pencil size={14} />
            Edit task
          </Button>
          {task.status !== "todo" && task.status !== "doing" && <Decisions task={task} close={close} />}
          {canStart && (
            <Button variant="primary" disabled={working} onClick={() => openRoom()}>
              <Users size={14} />
              Start room
            </Button>
          )}
        </div>
      }
    >
      <div className="space-y-4 px-4 py-5 text-body sm:px-6 wrap-anywhere">
        <div>
          <h2 className="mb-2 text-[18px] leading-snug font-semibold tracking-tight">{task.title}</h2>
          <TaskInfo task={task} />
          <MoveTask task={task} tasks={tasks} disabled={working} />
        </div>
        {task.ticket && <Ticket id={task.id} ticket={task.ticket} />}
        {!!task.waits_on?.length && (
          <section>
            <h3 className="mb-1 font-semibold">Waits on</h3>
            {task.waits_on.map((id) => {
              const other = tasks.find((t) => t.id === id);
              return (
                other && (
                  <Link
                    className="flex items-center justify-between gap-3 border-b border-line py-1.5 text-accent-ink hover:underline"
                    key={id}
                    to={taskPath(other)}
                  >
                    <span>
                      #{id} {other.title}
                    </span>
                    <span className="shrink-0 text-xs text-ink-2">{statuses[other.status]}</span>
                  </Link>
                )
              );
            })}
          </section>
        )}
        {canStart && (project.workspace || task.status !== "review") && (
          <WorkspaceRun
            key={task.ticket}
            task={task}
            setup={!!project.workspace}
            openRoom={openRoom}
            setWorking={setWorking}
          />
        )}
        {task.status === "done" && <TaskDraft task={task} />}
        {task.details && <Markdown source={task.details} />}
        {task.note && (
          <section className="rounded-lg bg-raised p-3">
            <h3 className="mb-2 font-semibold">Progress note</h3>
            <Markdown source={task.note} />
          </section>
        )}
        {task.room && (
          <Link
            className="flex items-center gap-2 rounded-lg border border-line p-3 hover:bg-hover"
            to={"/rooms/" + encodeURIComponent(task.room)}
          >
            <Users size={15} />
            <span className="min-w-0 flex-1 truncate">{linked?.title || task.room}</span>
            {linked?.status === "archived" ? "Archived" : "Open room"}
            <ArrowUpRight size={14} />
          </Link>
        )}
        <p className="text-xs text-ink-3">
          Added {relTime(task.created_at)}
          {task.source && " by " + task.source}
          {task.source_ref && (
            <>
              {" "}
              ·{" "}
              {task.source_ref.startsWith("room-") ? (
                <Link className="text-accent-ink hover:underline" to={"/rooms/" + encodeURIComponent(task.source_ref)}>
                  {task.source_ref}
                </Link>
              ) : (
                task.source_ref
              )}
            </>
          )}
        </p>
      </div>
    </Sheet>
  );
}

function TaskEditor({ project, tasks, task, cancel, close }: Props & { cancel: () => void }) {
  // Hold the version being edited across live refreshes so a save cannot clobber another writer.
  const [initial] = useState(task);
  const [title, setTitle] = useState(initial?.title ?? "");
  const [details, setDetails] = useState(initial?.details ?? "");
  const [due, setDue] = useState(initial?.due ?? "");
  const [ticket, setTicket] = useState(initial?.ticket ?? "");
  const [priority, setPriority] = useState(initial?.priority ?? "");
  const [status, setStatus] = useState<ProjectStatus>(initial?.status ?? "todo");
  const [waits, setWaits] = useState(initial?.waits_on ?? []);
  const [note, setNote] = useState(initial?.note ?? "");
  const stale = initial?.updated_at !== task?.updated_at;
  const save = useTaskSave(
    async () => {
      const body = { title: title.trim(), details, due, priority, status, ticket: ticket.trim(), waits_on: waits };
      return initial
        ? api.updateProjectTask(initial.id, {
            ...body,
            status: status === initial.status ? undefined : status,
            note,
            updated_at: initial.updated_at,
          })
        : api.addProjectTask(project.slug, body);
    },
    () => {
      toast.success(initial ? "Task saved" : "Task added", { position: "top-center", duration: 1500 });
      close();
    },
  );
  const allowed: ProjectStatus[] =
    initial?.status === "suggested"
      ? ["suggested", "todo", "dismissed"]
      : initial?.status === "dismissed"
        ? ["dismissed", "todo"]
        : initial
          ? ["todo", "doing", "review", "done", "dismissed"]
          : ["todo", "doing"];
  return (
    <Sheet
      open
      onClose={() => {
        if (!save.isPending) cancel();
      }}
      title={initial ? "Edit task #" + initial.id : "New task"}
      subtitle={project.name}
      footer={
        <>
          <Button variant="ghost" disabled={save.isPending} onClick={cancel}>
            Cancel
          </Button>
          <Button type="submit" form="task-edit" variant="primary" disabled={!title.trim() || save.isPending || stale}>
            {initial ? "Save changes" : "Add task"}
          </Button>
        </>
      }
    >
      <form
        id="task-edit"
        onSubmit={(e) => {
          e.preventDefault();
          if (title.trim() && !save.isPending && !stale) save.mutate(undefined);
        }}
      >
        <fieldset className="space-y-4 px-4 py-5 sm:px-6" disabled={save.isPending}>
          <Field label="Title">
            <input
              maxLength={200}
              className={field}
              required
              value={title}
              onChange={(e) => {
                setTitle(e.target.value);
                if (save.error) save.reset();
              }}
            />
          </Field>
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label="Status">
              <select className={field} value={status} onChange={(e) => setStatus(e.target.value as ProjectStatus)}>
                {allowed.map((s) => (
                  <option key={s} value={s}>
                    {statuses[s]}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Priority">
              <select
                className={field}
                value={priority}
                onChange={(e) => setPriority(e.target.value as typeof priority)}
              >
                <option value="">Normal</option>
                <option value="high">High</option>
                <option value="low">Low</option>
              </select>
            </Field>
            <Field label="Due date">
              <input
                className={cn(field, "min-w-0")}
                type="date"
                value={due}
                onChange={(e) => setDue(e.target.value)}
              />
            </Field>
          </div>
          <Field label="Taskdock ticket">
            <input
              className={cn(field, "font-mono")}
              placeholder="PRO-1234"
              autoComplete="off"
              pattern="[A-Z][A-Z0-9]+-[0-9]+"
              title="Use a ticket key such as PRO-1234"
              value={ticket}
              onChange={(e) => setTicket(e.target.value.trim().toUpperCase())}
            />
          </Field>
          {tasks.some((t) => t.id !== initial?.id) && (
            <details className="rounded-lg border border-line p-3 text-body">
              <summary className="cursor-pointer font-medium">
                Waits on {waits.length ? waits.map((id) => "#" + id).join(", ") : "other tasks"}
              </summary>
              <p className="my-2 text-xs text-ink-2">
                Select up to 20 tasks. This task stays blocked until each is done or dismissed.
              </p>
              <div className="max-h-44 overflow-y-auto">
                {tasks
                  .filter((t) => t.id !== initial?.id)
                  .map((t) => (
                    <label key={t.id} className="flex items-center gap-2 rounded-md p-1.5 hover:bg-hover">
                      <input
                        type="checkbox"
                        checked={waits.includes(t.id)}
                        disabled={waits.length >= 20 && !waits.includes(t.id)}
                        onChange={(e) =>
                          setWaits(e.target.checked ? [...waits, t.id] : waits.filter((id) => id !== t.id))
                        }
                      />
                      <span className="min-w-0 flex-1 wrap-anywhere">
                        #{t.id} {t.title}
                      </span>
                      <span className="text-xs text-ink-2">{statuses[t.status]}</span>
                    </label>
                  ))}
              </div>
            </details>
          )}
          <Field label="Details" hint="Markdown supported">
            <textarea rows={9} className={field} value={details} onChange={(e) => setDetails(e.target.value)} />
          </Field>
          {initial && (
            <Field label="Progress note">
              <textarea rows={3} className={field} value={note} onChange={(e) => setNote(e.target.value)} />
            </Field>
          )}
          {(stale || save.error) && (
            <p role="alert" className="text-body text-danger">
              {stale
                ? "This task changed while you were editing. Copy your changes, then cancel to see the latest version."
                : save.error?.message}
            </p>
          )}
        </fieldset>
      </form>
    </Sheet>
  );
}

function TaskDraft({ task }: { task: ProjectTask }) {
  const captures = useCaptures();
  const draft = captures.data?.find(
    (c) => c.session === "task-" + task.project + "-" + task.id && c.status === "open" && c.kind === "note",
  );
  return draft ? (
    <Link
      to={"/suggestions?capture=" + draft.id}
      className="block rounded-lg bg-accent-soft p-3 text-accent-ink hover:underline"
    >
      Review note draft · {draft.title}
    </Link>
  ) : null;
}

function WorkspaceRun({
  task,
  setup,
  openRoom,
  setWorking,
}: {
  task: ProjectTask;
  setup: boolean;
  openRoom: (path: string) => void;
  setWorking: (busy: boolean) => void;
}) {
  const qc = useQueryClient();
  const canWork = task.status === "todo" || task.status === "doing";
  const [selected, setSelected] = useState<string>();
  const work = useQuery({
    queryKey: [...keys.project(task.project), "start", task.id, task.updated_at],
    queryFn: () => api.previewWork(task.id),
    enabled: canWork,
    retry: false,
  });
  const preview = useMutation({ mutationFn: () => api.previewWorkspace(task.id) });
  const plan = preview.data;
  const run = useMutation({
    mutationFn: api.runWorkspace.bind(null, task.id),
    onSuccess: () => setSelected(undefined),
  });
  const result = run.data;
  const folders = work.data?.folders ?? [];
  const checkout = result?.verified ? result.folder : undefined;
  const folder = selected ?? checkout ?? (setup ? "" : (folders[0] ?? ""));
  const create = setup && !folder && result?.exit !== 0;
  const ready = !!plan?.args?.length && !plan.problem && !run.error && !result;
  const canLaunch =
    canWork &&
    work.data?.updated_at === task.updated_at &&
    !work.error &&
    (create ? ready : !!folder && folders.includes(folder));
  const action = useMutation({
    mutationFn: async (start: boolean) => {
      let target = folder;
      let version = task.updated_at;
      if (create && plan) {
        const made = await run.mutateAsync({ ...plan, updated_at: start ? version : undefined });
        if (made.exit !== 0 || !made.folder || !made.verified || !start) return null;
        if (!made.updated_at) throw new Error("Check the updated task before opening Claude Code.");
        version = made.updated_at;
        target = made.folder;
      }
      if (!start || !target) return null;
      return api.startWork(task.id, target, version);
    },
    onMutate: () => setWorking(true),
    onSuccess: (started) => {
      if (started) toast.success("Claude Code opened in Herdr", { position: "top-center" });
    },
    onSettled: () => {
      setWorking(false);
      qc.invalidateQueries({ queryKey: keys.projects });
      qc.invalidateQueries({ queryKey: ["digest"] });
    },
  });
  const busy = action.isPending || preview.isPending;
  const started = action.data;
  return (
    <section className="space-y-3 rounded-xl border border-line p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="inline-flex items-center gap-1.5 font-medium">
          <Terminal size={14} />
          Workspace
        </h3>
        {create && (
          <Button
            size="sm"
            disabled={busy}
            onClick={() => {
              action.reset();
              run.reset();
              preview.mutate();
            }}
          >
            {preview.isPending ? "Checking…" : plan ? "Refresh preview" : "Preview setup"}
          </Button>
        )}
      </div>
      {canWork && !started && (
        <>
          {work.error && (
            <p role="alert" className="text-danger">
              {work.error.message}{" "}
              <Button size="sm" disabled={busy} onClick={() => work.refetch()}>
                Retry
              </Button>
            </p>
          )}
          {work.data && (
            <>
              {folders.length > 0 ? (
                <Field label="Work folder">
                  <select
                    className={cn(field, "font-mono")}
                    value={folder}
                    disabled={busy}
                    onChange={(e) => {
                      setSelected(e.target.value);
                      action.reset();
                    }}
                  >
                    {setup && result?.exit !== 0 && <option value="">Create a new checkout</option>}
                    {setup && result?.exit === 0 && !checkout && <option value="">Choose an existing folder</option>}
                    {folder && !folders.includes(folder) && (
                      <option value={folder} disabled>
                        {folder} (unavailable)
                      </option>
                    )}
                    {folders.map((f) => (
                      <option key={f} value={f}>
                        {f}
                      </option>
                    ))}
                  </select>
                </Field>
              ) : (
                !setup && <p className="text-xs text-ink-2">Add an existing project folder to start work.</p>
              )}
              {work.data.updated_at !== task.updated_at && (
                <p className="text-xs text-warn">Waiting for the latest task details…</p>
              )}
              <details className="text-xs text-ink-2">
                <summary className="cursor-pointer">First prompt for Claude Code</summary>
                <pre className="mt-2 max-h-44 overflow-auto rounded-lg bg-raised p-2 whitespace-pre-wrap">
                  {work.data.prompt}
                </pre>
              </details>
            </>
          )}
        </>
      )}
      {plan && (create || result) && (
        <>
          <p className="text-xs text-ink-2">
            Run in <code>{plan.dir}</code>
          </p>
          {!!plan.args?.length && (
            <pre className="rounded-lg bg-raised p-2 text-xs whitespace-pre-wrap">{plan.args.join(" ")}</pre>
          )}
          {plan.problem && (
            <p role="alert" className="text-danger">
              {plan.problem}
            </p>
          )}
        </>
      )}
      {action.isPending && (
        <p role="status" className="text-ink-2">
          {run.isPending
            ? "Preparing workspace… Setup continues if you close this panel."
            : "Opening Claude Code in Herdr…"}
        </p>
      )}
      {((preview.error && create) || action.error) && (
        <p role="alert" className="text-danger">
          {action.error?.message || preview.error?.message}
        </p>
      )}
      {result && (
        <>
          <p role="status" className={result.exit === 0 ? "text-ok" : "text-danger"}>
            {result.exit === 0 ? "Setup complete" : "Setup failed with exit code " + result.exit}
          </p>
          {!!result.output && (
            <details open={result.exit !== 0}>
              <summary className="cursor-pointer text-xs text-ink-2">Command output</summary>
              <pre className="mt-1 max-h-48 overflow-auto rounded-lg bg-raised p-2 text-xs whitespace-pre-wrap">
                {result.output}
              </pre>
            </details>
          )}
          {result.exit === 0 &&
            (result.folder ? (
              <>
                {!result.verified && (
                  <p className="text-xs text-warn">
                    Setup mentioned this folder without confirming a checkout. Check it before starting a room.
                  </p>
                )}
                <code className="block text-xs">{result.folder}</code>
                {!started && (
                  <Button size="sm" disabled={busy} onClick={() => openRoom(result.folder!)}>
                    Start room here
                  </Button>
                )}
              </>
            ) : (
              <p className="text-xs text-ink-2">
                No checkout folder detected. Enter the folder when starting the room.
              </p>
            ))}
        </>
      )}
      {started ? (
        <p role="status" className="text-ok">
          Claude Code opened in Herdr · {started.folder}
        </p>
      ) : (
        !action.isPending && (
          <>
            {canLaunch && (
              <p className="text-xs text-ink-2">
                {create
                  ? "Start work runs setup, then opens Claude Code in the new checkout in Herdr."
                  : "Start work opens Claude Code in this folder in Herdr."}
              </p>
            )}
            <div className="flex flex-wrap gap-2">
              {create && ready && (
                <Button size="sm" disabled={busy} onClick={() => action.mutate(false)}>
                  Run setup
                </Button>
              )}
              {canLaunch && (
                <Button variant="primary" size="sm" disabled={busy} onClick={() => action.mutate(true)}>
                  Start work
                </Button>
              )}
            </div>
          </>
        )
      )}
    </section>
  );
}

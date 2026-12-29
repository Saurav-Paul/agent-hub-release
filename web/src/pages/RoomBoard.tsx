import { Fragment, useMemo } from "react";
import { Lock, Unlock } from "lucide-react";
import type { Room, RoomTask } from "../lib/api";
import { cn, relTime } from "../lib/util";
import { colorOf, labelOf } from "./roomLook";

const columns: { status: RoomTask["status"]; label: string; dot: string }[] = [
  { status: "todo", label: "To do", dot: "bg-ink-3" },
  { status: "doing", label: "Doing", dot: "bg-accent" },
  { status: "review", label: "In review", dot: "bg-warn" },
  { status: "done", label: "Done", dot: "bg-ok" },
];

export function Board({ room, tasks }: { room: Room; tasks: RoomTask[] }) {
  const byId = useMemo(() => new Map(tasks.map((t) => [t.id, t])), [tasks]);
  const by = useMemo(() => {
    const out: Partial<Record<RoomTask["status"], RoomTask[]>> = {};
    for (const t of tasks) (out[t.status] ??= []).push(t);
    return out;
  }, [tasks]);
  if (!tasks.length)
    return (
      <p className="flex-1 px-5 py-10 text-center text-body text-ink-2">
        No tasks yet. Tasks your agents add to this room will appear here.
      </p>
    );
  return (
    <div className="grid min-h-0 flex-1 auto-rows-min grid-cols-1 gap-3 overflow-y-auto px-3 py-4 @lg:grid-cols-2 @lg:px-5 @[940px]:grid-cols-4">
      {columns.map((c) => (
        <section key={c.status} className="flex min-w-0 flex-col gap-2 rounded-xl bg-bg/60 p-2">
          <h3 className="flex items-center gap-1.5 px-1 pt-1 text-meta font-medium tracking-wide text-ink-3 uppercase">
            <span className={cn("size-1.5 rounded-full", c.dot)} />
            {c.label} · {by[c.status]?.length ?? 0}
          </h3>
          {(by[c.status] ?? []).map((t) => (
            <div key={t.id} className="min-w-0 rounded-lg border border-line bg-panel p-3 shadow-soft">
              <div className="flex flex-wrap items-center gap-2 text-meta">
                {t.owner ? (
                  <span className="font-semibold" style={{ color: colorOf(room, t.owner) }}>
                    {labelOf(room, t.owner)}
                  </span>
                ) : (
                  <span className="text-ink-3">Unowned</span>
                )}
                <span className="ml-auto text-ink-3" title={new Date(t.updated_at).toLocaleString()}>
                  #{t.id} · {relTime(t.updated_at)}
                </span>
              </div>
              <p className={cn("mt-1 text-body font-semibold wrap-anywhere", t.status === "done" && "text-ink-2")}>
                {t.title}
              </p>
              {!!t.after?.length && t.status !== "done" && (
                <p
                  className={cn(
                    "mt-1.5 flex flex-wrap items-center gap-1 text-meta",
                    t.blocked ? "text-warn" : "text-ink-3",
                  )}
                >
                  {t.blocked ? <Lock className="size-3" /> : <Unlock className="size-3" />}
                  {t.blocked ? "Waits on" : "Was waiting on"}
                  {t.after.map((a) => {
                    const dep = byId.get(a);
                    return (
                      <span
                        key={a}
                        title={dep?.title}
                        className={cn(
                          "rounded bg-raised px-1 tabular-nums",
                          dep?.status === "done" && "text-ink-3 line-through",
                        )}
                      >
                        #{a}
                      </span>
                    );
                  })}
                </p>
              )}
              {t.files.length > 0 && (
                <div className="mt-2 flex flex-wrap gap-1">
                  {t.files.map((f) => (
                    <code
                      key={f}
                      title={f}
                      className="max-w-full rounded bg-raised px-1.5 py-px text-micro [overflow-wrap:anywhere] text-ink-2"
                    >
                      {f.split("/").map((part, k) => (
                        <Fragment key={k}>
                          {k > 0 && (
                            <>
                              /<wbr />
                            </>
                          )}
                          {part}
                        </Fragment>
                      ))}
                    </code>
                  ))}
                </div>
              )}
              {t.note && <p className="mt-2 text-meta break-words text-ink-3">{t.note}</p>}
            </div>
          ))}
          {!by[c.status]?.length && (
            <p className="rounded-lg border border-dashed border-line px-3 py-4 text-center text-meta text-ink-3">
              No tasks
            </p>
          )}
        </section>
      ))}
    </div>
  );
}

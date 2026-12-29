import { useState } from "react";
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Archive, LoaderCircle, RotateCcw } from "lucide-react";
import { toast } from "sonner";
import { Button } from "../components/ui";
import { api, type ReopenMember, type Room } from "../lib/api";
import { keys } from "../lib/queries";
import { kindInfo } from "./roomLook";

const describe = (members: ReopenMember[]) =>
  new Intl.ListFormat("en").format(members.map((m) => (m.kind ? `${m.name} (${kindInfo[m.kind].label})` : m.name)));

/** An archived room offers its previous team. If it is already open,
 * Members can still bring back an individual who hasn't rejoined. */
export function ReopenRoom({ room, member, onMembers }: { room: Room; member?: string; onMembers?: () => void }) {
  const qc = useQueryClient();
  const [includeFresh, setIncludeFresh] = useState(false);
  const plan = useQuery({
    queryKey: ["room-reopen", room.id, room.updated_at],
    queryFn: () => api.reopenPlan(room.id),
    retry: false,
    gcTime: 0,
  });
  const members = (plan.data?.members ?? []).filter((m) => !member || m.name === member);
  const returning = members.filter((m) => m.how === "resume" || m.how === "rejoin");
  const fresh = members.filter((m) => m.how === "fresh");
  const mixed = returning.length > 0 && fresh.length > 0;
  const startFresh = fresh.length > 0 && (!mixed || includeFresh);
  const selected = startFresh ? [...returning, ...fresh] : returning;
  const mutationKey = ["reopen", room.id];
  const pending = useIsMutating({ mutationKey }) > 0;
  const refresh = () => qc.invalidateQueries({ queryKey: keys.rooms });
  const reopen = useMutation({
    mutationKey,
    mutationFn: () =>
      api.reopenRoom(
        room.id,
        selected.map((m) => m.name),
        startFresh,
      ),
    retry: false,
    onSuccess: (result) => {
      const failed = result.members?.filter((m) => m.error) ?? [];
      if (failed.length) {
        toast.warning("Some agents couldn’t start", {
          description: failed.map((m) => m.name + ": " + m.error).join(" · ") + ". Retry from Members.",
          duration: 15000,
        });
      } else toast.success(member ? `Starting ${member}…` : "Reopening room. Agents will appear as they join.");
    },
    onSettled: () => refresh(),
  });
  const changed = plan.data?.status === (member ? "archived" : "open") || reopen.isSuccess;
  const title = member ? "Bring back " + member : "Archived room";
  function summary() {
    if (plan.isPending) return "Checking saved sessions…";
    if (plan.isError) return "Couldn’t load the previous team.";
    if (changed)
      return reopen.isSuccess ? "Waiting for agents to join…" : "The room changed. Refresh to see who joined.";
    if (returning.length)
      return (returning.some((m) => m.how === "rejoin") ? "Bring back " : "Resume ") + describe(returning) + ".";
    if (fresh.length) return "No saved sessions for " + describe(fresh) + ".";
    if (member) return members[0]?.reason ?? "No longer available.";
    return "Open Members to add an agent.";
  }
  const loading = plan.isFetching || pending;
  const available = !plan.isError && !changed && selected.length > 0;
  return (
    <section
      aria-label={title}
      className="shrink-0 max-h-[35dvh] overflow-y-auto border-t border-line bg-bg px-3 py-3 @lg:px-5"
    >
      <div className="mx-auto flex max-w-[820px] flex-wrap items-center gap-3">
        <div className="min-w-[155px] flex-1 wrap-anywhere">
          <h3 className="flex items-center gap-1.5 text-body font-semibold">
            {!member && <Archive aria-hidden size={15} className="text-ink-3" />}
            {title}
          </h3>
          <p className="mt-1 text-meta leading-relaxed text-ink-2">{summary()}</p>
          {available && mixed && (
            <label className="flex min-h-10 items-center gap-2 text-meta text-ink-2">
              <input
                type="checkbox"
                className="size-4 shrink-0 accent-accent"
                checked={includeFresh}
                onChange={(e) => setIncludeFresh(e.target.checked)}
                disabled={loading}
              />
              Start fresh for {describe(fresh)}.
            </label>
          )}
          {available && startFresh && (
            <p className="text-meta text-ink-2">
              {plan.data?.handoff
                ? "New sessions start from handoff #" + plan.data.handoff + "."
                : "New sessions can read the room history."}
            </p>
          )}
          {reopen.isError && (
            <p role="alert" className="mt-1 text-meta text-danger">
              {reopen.error.message}
            </p>
          )}
        </div>
        {available ? (
          <Button variant="primary" disabled={loading} onClick={() => reopen.mutate()}>
            {loading ? (
              <LoaderCircle aria-hidden size={15} className="animate-spin" />
            ) : (
              <RotateCcw aria-hidden size={15} />
            )}
            {pending
              ? "Starting…"
              : member
                ? startFresh
                  ? "Start fresh"
                  : "Resume"
                : !returning.length
                  ? "Start fresh agents"
                  : "Reopen"}
          </Button>
        ) : (
          !plan.isPending && (
            <div className="flex flex-wrap gap-2">
              {!changed && onMembers && <Button onClick={onMembers}>Members</Button>}
              {plan.isError && (
                <Button disabled={loading} onClick={() => plan.refetch()}>
                  Retry
                </Button>
              )}
              {changed && (
                <Button disabled={loading} onClick={() => refresh()}>
                  Refresh
                </Button>
              )}
            </div>
          )
        )}
      </div>
    </section>
  );
}

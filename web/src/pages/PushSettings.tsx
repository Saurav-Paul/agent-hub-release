import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BellRing, Smartphone } from "lucide-react";
import { api } from "../lib/api";
import { activeDevice, pushRequirement, removeDevice, subscribe } from "../lib/push";
import { useVisible } from "../lib/visibility";
import { relTime } from "../lib/util";
import { Button } from "../components/ui";

export function PushSettings() {
  const visible = useVisible();
  const qc = useQueryClient();
  const need = pushRequirement();
  const devices = useQuery({
    queryKey: ["push", "devices"],
    queryFn: api.pushDevices,
    enabled: visible,
    staleTime: 0,
    refetchOnWindowFocus: true,
  });
  const local = useQuery({
    queryKey: ["push", "local"],
    queryFn: activeDevice,
    enabled: visible && !need,
    staleTime: 0,
    refetchOnWindowFocus: true,
  });
  const update = useMutation({
    mutationFn: async (id: number) => {
      if (id) await removeDevice(id);
      else await subscribe();
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ["push"] }),
  });
  const current = devices.data?.find((d) => d.id === local.data);
  const denied = !need && Notification.permission === "denied";
  const busy = devices.isPending || local.isFetching || update.isPending;
  return (
    <section className="mt-4 rounded-xl border border-line p-4" aria-label="Notifications on this device">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-body font-semibold">Notifications on this device</h3>
        {!need && (
          <span className={`text-meta font-medium ${current ? "text-ok" : "text-ink-3"}`}>
            {denied ? "Blocked" : busy ? "Checking…" : current ? "On" : "Off"}
          </span>
        )}
      </div>
      <p className="mt-1 text-body text-ink-2">
        {need ||
          (denied
            ? "Allow notifications for agent-hub in device settings, then return here."
            : "Get alerts on the Lock Screen even when the app is closed. Your browser’s push service carries encrypted notifications.")}
      </p>
      {!need && !denied && !current && (
        <Button className="mt-3" variant="primary" disabled={busy || devices.isError} onClick={() => update.mutate(0)}>
          <BellRing size={15} />
          Turn on
        </Button>
      )}
      {devices.isError && (
        <button className="mt-2 text-body text-accent-ink" onClick={() => void devices.refetch()}>
          Couldn’t load devices. Retry
        </button>
      )}
      {(update.error || local.error) && (
        <p role="alert" className="mt-2 text-body text-danger">
          {(update.error || local.error)?.message}
        </p>
      )}
      {!!devices.data?.length && (
        <div className="mt-4 border-t border-line pt-3">
          <h4 className="text-meta font-medium text-ink-3">Subscribed devices</h4>
          <ul className="divide-y divide-line">
            {devices.data.map((d) => (
              <li key={d.id} className="flex items-center gap-2 py-2">
                <Smartphone size={16} className="shrink-0 text-ink-3" />
                <div className="min-w-0 flex-1 text-body [overflow-wrap:anywhere]">
                  {d.label}
                  {current?.id === d.id && <span className="text-ink-3"> · This device</span>}
                  <div className="text-meta text-ink-3">
                    {d.last_ok ? "Last sent " + relTime(d.last_ok) : "Added " + relTime(d.created_at)}
                  </div>
                </div>
                <Button size="sm" disabled={update.isPending} onClick={() => update.mutate(d.id)}>
                  Remove
                </Button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

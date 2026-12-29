import { useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Bell, Database } from "lucide-react";
import { toast } from "sonner";
import { api, type AlertKind, type AlertSettings, type CleanupRoom } from "../lib/api";
import { keys } from "../lib/queries";
import { useVisible } from "../lib/visibility";
import { size } from "../lib/preferences";
import { relTime } from "../lib/util";
import { Button, Switch } from "../components/ui";
import { PushSettings } from "./PushSettings";
import { AlertDeliverySettings } from "./AlertDelivery";
import { Sheet } from "../components/Sheet";
import { ConfirmButton, StateGate } from "../components/states";

const alertsQuery = { queryKey: ["settings", "alerts"], queryFn: api.alerts };
const labels: Record<AlertKind, string> = {
  disk: "Low disk space",
  lid: "On battery with the lid closed",
  battery: "Below 20% battery and not charging",
  vpn: "VPN disconnected",
  thermal: "CPU throttled",
  approval: "Tool approval waiting over 10 minutes",
  question: "Manager question waiting over 10 minutes",
};

export function AlertsCard() {
  const q = useQuery({ ...alertsQuery, refetchInterval: useVisible() ? 30000 : false });
  if (!q.data?.active?.length) return null;
  return (
    <section className="mb-6 rounded-xl border border-warn/40 bg-warn-soft p-4">
      <h2 className="flex items-center gap-2 font-semibold">
        <AlertTriangle size={16} /> Active alerts
      </h2>
      {q.data.active.map((a) => (
        <Link
          key={a.kind + ":" + a.room}
          to={a.room ? "/rooms/" + encodeURIComponent(a.room) : "/system"}
          className="mt-3 flex flex-wrap items-center justify-between gap-2 text-body hover:underline"
        >
          <span className="min-w-0 flex-1 wrap-anywhere">{a.text}</span>
          <span className="text-meta text-accent-ink">{a.room ? "Open room" : "View System"} →</span>
        </Link>
      ))}
    </section>
  );
}

function AlertForm({ initial }: { initial: AlertSettings }) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState<AlertSettings>();
  const [busy, setBusy] = useState(false);
  const d = draft ?? initial;
  const save = async () => {
    if (!draft || busy) return;
    setBusy(true);
    try {
      await api.saveAlerts(draft);
      await qc.invalidateQueries({ queryKey: alertsQuery.queryKey });
      setDraft(undefined);
      toast.success("Alert settings saved");
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      className="mt-4"
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <fieldset disabled={busy} className="divide-y divide-line rounded-xl border border-line bg-bg px-4">
        {(Object.keys(labels) as AlertKind[]).map((kind) => (
          <div key={kind} className="flex flex-wrap items-center gap-3 py-2.5 text-body">
            <span className="min-w-32 flex-1">{labels[kind]}</span>
            {kind === "disk" && (
              <label className="flex items-center gap-1 text-meta text-ink-2">
                Below
                <input
                  aria-label="Disk free threshold"
                  type="number"
                  min={1}
                  max={99}
                  required
                  className="w-16 rounded border border-line bg-panel p-1.5"
                  value={d.disk_percent || ""}
                  onChange={(e) => setDraft({ ...d, disk_percent: Number(e.target.value) })}
                />
                % free
              </label>
            )}
            {kind === "vpn" && (
              <input
                aria-label="VPN to watch"
                placeholder="Name in Network settings"
                maxLength={64}
                className="w-48 rounded border border-line bg-panel p-1.5 text-meta"
                value={d.vpn_name ?? ""}
                onChange={(e) => setDraft({ ...d, vpn_name: e.target.value })}
              />
            )}
            <Switch
              title={labels[kind]}
              checked={d.enabled[kind]}
              onChange={(v) => setDraft({ ...d, enabled: { ...d.enabled, [kind]: v } })}
            />
          </div>
        ))}
      </fieldset>
      <div className="mt-3 flex justify-end gap-2">
        {draft && (
          <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => setDraft(undefined)}>
            Cancel
          </Button>
        )}
        <Button size="sm" type="submit" variant="primary" disabled={!draft || busy}>
          Save alerts
        </Button>
      </div>
    </form>
  );
}

export function AlertSettingsPanel() {
  const alerts = useQuery(alertsQuery);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  async function test() {
    setSent(false);
    setBusy(true);
    try {
      await api.testNotification();
      setSent(true);
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="mt-7">
      <h2 className="flex items-center gap-2 text-[16px] font-semibold">
        <Bell size={16} className="text-accent" /> Notifications
      </h2>
      <PushSettings />
      <AlertDeliverySettings />
      <h3 className="mt-6 font-semibold text-body">System alerts</h3>
      <p className="mt-1 text-body text-ink-2">
        The core checks every minute. Active alerts appear in Digest and notify you once per incident on the Mac and in
        open app windows. VPN changes need two consecutive checks.
      </p>
      <StateGate query={alerts} what="alerts">
        {alerts.data?.settings && <AlertForm initial={alerts.data.settings} />}
      </StateGate>
      <Button className="mt-4" disabled={busy} onClick={test}>
        Send test notification
      </Button>
      {sent && (
        <span role="status" className="ml-3 text-meta text-ink-2">
          Test notification sent
        </span>
      )}
    </section>
  );
}

const parts = [
  ["activity", "Activity", "bg-accent"],
  ["rooms", "Rooms & messages", "bg-teal-500"],
  ["notes", "Notes & images", "bg-amber-500"],
  ["other", "Other & free space", "bg-ink-3"],
] as const;

export function MaintenanceSettings() {
  const qc = useQueryClient();
  const db = useQuery({ queryKey: ["database"], queryFn: api.database });
  const [busy, setBusy] = useState(false);
  const [backup, setBackup] = useState("");
  const usage = db.data;
  const compact = async () => {
    if (busy) return;
    setBusy(true);
    setBackup("");
    try {
      const result = await api.compact();
      setBackup(result.backup);
      await db.refetch();
      await qc.invalidateQueries({ queryKey: ["backups"] });
      toast.success("Database compacted");
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <section className="mt-7">
        <h2 className="flex items-center gap-2 text-[16px] font-semibold">
          <Database size={16} className="text-accent" />
          Database
        </h2>
        <StateGate query={db} what="database usage">
          {usage && (
            <div className="mt-3 rounded-xl border border-line bg-bg p-4 text-body">
              <p className="text-2xl font-semibold tabular-nums">
                {size(usage.total)} <span className="text-meta font-normal text-ink-2">total</span>
              </p>
              <div aria-hidden className="my-4 flex h-2.5 overflow-hidden rounded-full bg-line">
                {parts.map(([key, , color]) => (
                  <span
                    key={key}
                    className={color}
                    style={{ width: (100 * usage[key]) / Math.max(1, usage.total) + "%" }}
                  />
                ))}
              </div>
              <dl className="mb-4 grid gap-2 sm:grid-cols-2 sm:gap-x-8">
                {parts.map(([key, label, color]) => (
                  <div key={key} className="flex items-center justify-between gap-2">
                    <dt className="flex items-center gap-2">
                      <span className={"size-2 rounded-full " + color} />
                      {label}
                    </dt>
                    <dd className="font-medium tabular-nums">{size(usage[key])}</dd>
                  </div>
                ))}
              </dl>
              <p className="text-meta leading-relaxed text-ink-2">
                {usage.estimated && "Estimated breakdown. Other includes indexes and free space. "}New tool outputs are
                capped at 16 KiB. Compaction saves a full copy in backups/ beside the database, then reclaims unused
                space. It keeps existing entries and can briefly pause the core.
              </p>
              <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
                <span role="status" className="min-w-0 text-meta text-ink-2 wrap-anywhere">
                  {busy ? "Backing up and compacting…" : backup && "Saved " + backup}
                </span>
                <ConfirmButton
                  label="Compact database"
                  confirmLabel="Back up and compact?"
                  onConfirm={compact}
                  disabled={busy}
                />
              </div>
            </div>
          )}
        </StateGate>
      </section>
    </>
  );
}

export function CleanRoomsButton() {
  const [params, setParams] = useSearchParams();
  const toggle = (open: boolean) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (open) next.set("cleanup", "1");
        else next.delete("cleanup");
        return next;
      },
      { replace: true },
    );
  return (
    <>
      <Button size="sm" variant="ghost" onClick={() => toggle(true)}>
        Clean up
      </Button>
      {params.get("cleanup") === "1" && <CleanRooms close={() => toggle(false)} />}
    </>
  );
}

function CleanRooms({ close }: { close: () => void }) {
  const { id } = useParams();
  const nav = useNavigate();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["room-cleanup"], queryFn: api.cleanupRooms, staleTime: 0 });
  const [selected, setSelected] = useState<CleanupRoom[]>([]);
  const [busy, setBusy] = useState(false);
  const list = q.data ?? [];
  const stale = selected.some(
    (r) => !list.some((v) => v.id === r.id && v.status === r.status && v.updated_at === r.updated_at),
  );
  const remove = async () => {
    if (!selected.length || busy || stale) return;
    setBusy(true);
    try {
      const { backup } = await api.cleanRooms(selected);
      toast.success("Rooms deleted", { description: "Backup saved in " + backup });
      for (const key of [keys.rooms, ["room-cleanup"], ["cleanup"], ["digest"], ["database"], ["backups"]])
        void qc.invalidateQueries({ queryKey: key });
      if (selected.some((r) => r.id === id)) nav("/rooms", { replace: true });
      else close();
    } catch (e) {
      toast.error((e as Error).message);
      setSelected([]);
      await q.refetch();
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet
      open
      title="Clean up rooms"
      onClose={() => !busy && close()}
      subtitle="Only rooms inactive for more than 60 days are eligible. Protected and linked rooms are excluded."
      footer={
        <div className="flex w-full flex-wrap items-center justify-end gap-2">
          {stale && (
            <span role="alert" className="basis-full text-meta text-danger">
              The selection changed. Close and reopen the list.
            </span>
          )}
          <Button size="sm" variant="ghost" disabled={busy} onClick={close}>
            Cancel
          </Button>
          <ConfirmButton
            key={selected.map((r) => r.id).join()}
            label={busy ? "Backing up…" : "Delete selected (" + selected.length + ")"}
            confirmLabel={"Back up and delete " + selected.length + "?"}
            disabled={!selected.length || busy || stale || q.isFetching}
            onConfirm={remove}
          />
        </div>
      }
    >
      <div className="px-5 py-4">
        <StateGate query={q} what="old rooms">
          {!list.length ? (
            <p className="text-body text-ink-2">No rooms are eligible for cleanup.</p>
          ) : (
            <>
              <p className="text-meta leading-relaxed text-ink-2">
                A full database backup is saved in backups/ before deletion. Selected open rooms will end. Their
                messages, members, boards and logs will be removed. Costs show reported charges only.
              </p>
              {(["archived", "open"] as const).map((status) => {
                const group = list.filter((r) => r.status === status);
                if (!group.length) return null;
                return (
                  <section key={status} className="mt-5">
                    <h3 className="mb-2 text-body font-semibold">
                      {status === "open" ? "Open and idle" : "Ended"} · {group.length}
                    </h3>
                    {group.map((r) => (
                      <label key={r.id} className="flex cursor-pointer items-start gap-3 border-t border-line py-3">
                        <input
                          type="checkbox"
                          className="mt-1 size-4 shrink-0"
                          disabled={busy}
                          checked={selected.some((v) => v.id === r.id)}
                          onChange={(e) =>
                            setSelected(e.target.checked ? [...selected, r] : selected.filter((v) => v.id !== r.id))
                          }
                        />
                        <span className="min-w-0 text-body wrap-anywhere">
                          {r.title}
                          <span className="mt-1 block text-meta text-ink-2">
                            {r.id} · Last active {relTime(r.updated_at)} · {r.messages} messages · ${r.cost.toFixed(2)}
                          </span>
                        </span>
                      </label>
                    ))}
                  </section>
                );
              })}
            </>
          )}
        </StateGate>
      </div>
    </Sheet>
  );
}

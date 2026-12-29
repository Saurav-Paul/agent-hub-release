import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, type AlertDelivery } from "../lib/api";
import { Button, Switch } from "../components/ui";
import { StateGate } from "../components/states";

const query = { queryKey: ["alert-delivery"], queryFn: api.alertDelivery };
const field = "rounded border border-line bg-panel p-1.5 text-body";

/** Which alerts reach the lock screen, and quiet hours that hold info alerts in the bell. */
export function AlertDeliverySettings() {
  const delivery = useQuery(query);
  return (
    <section className="mt-4 rounded-xl border border-line p-4" aria-label="Alert levels">
      <h3 className="text-body font-semibold">Alert levels</h3>
      <p className="mt-1 text-body text-ink-2">
        Agents mark an alert <strong>urgent</strong> when you need to act now, such as a question, an approval or a
        failure, and <strong>info</strong> for a result. Urgent alerts always come through.
      </p>
      <StateGate query={delivery} what="alert levels">
        {delivery.data && <DeliveryForm initial={delivery.data} />}
      </StateGate>
    </section>
  );
}

function DeliveryForm({ initial }: { initial: AlertDelivery }) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState<AlertDelivery>();
  const [busy, setBusy] = useState(false);
  const d = draft ?? initial;
  const same = d.quiet.on && d.quiet.from === d.quiet.to;
  const save = async () => {
    if (!draft || busy || same) return;
    setBusy(true);
    try {
      await api.saveAlertDelivery(draft);
      await qc.invalidateQueries({ queryKey: query.queryKey });
      setDraft(undefined);
      toast.success("Alert levels saved");
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const quiet = (patch: Partial<AlertDelivery["quiet"]>) => setDraft({ ...d, quiet: { ...d.quiet, ...patch } });
  return (
    <form
      className="mt-3"
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <fieldset disabled={busy} className="divide-y divide-line rounded-xl border border-line bg-bg px-4">
        <label className="flex flex-wrap items-center gap-3 py-2.5 text-body">
          <span className="min-w-32 flex-1">On the lock screen</span>
          <select
            className={field}
            value={d.lock_screen}
            onChange={(e) => setDraft({ ...d, lock_screen: e.target.value as AlertDelivery["lock_screen"] })}
          >
            <option value="all">All alerts</option>
            <option value="urgent">Urgent only</option>
          </select>
        </label>
        <div className="py-2.5 text-body">
          <div className="flex flex-wrap items-center gap-3">
            <span className="min-w-32 flex-1">Quiet hours</span>
            <Switch title="Quiet hours" checked={d.quiet.on} onChange={(on) => quiet({ on })} />
          </div>
          {d.quiet.on && (
            <div className="mt-2 flex flex-wrap items-center gap-2 text-meta text-ink-2">
              <label className="flex items-center gap-1">
                From
                <input
                  aria-label="Quiet hours start"
                  type="time"
                  required
                  className={field}
                  value={d.quiet.from}
                  onChange={(e) => quiet({ from: e.target.value })}
                />
              </label>
              <label className="flex items-center gap-1">
                to
                <input
                  aria-label="Quiet hours end"
                  type="time"
                  required
                  className={field}
                  value={d.quiet.to}
                  onChange={(e) => quiet({ to: e.target.value })}
                />
              </label>
              <span className="basis-full">
                In the Mac’s time. Info alerts wait in the bell, with no banner, sound or push.
              </span>
              {same && (
                <span role="alert" className="basis-full text-danger">
                  Choose two different times.
                </span>
              )}
            </div>
          )}
        </div>
      </fieldset>
      <div className="mt-3 flex justify-end gap-2">
        {draft && (
          <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => setDraft(undefined)}>
            Cancel
          </Button>
        )}
        <Button size="sm" type="submit" variant="primary" disabled={!draft || busy || same}>
          Save alert levels
        </Button>
      </div>
    </form>
  );
}

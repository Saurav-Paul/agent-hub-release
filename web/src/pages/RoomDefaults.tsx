import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Pencil } from "lucide-react";
import { api, type AgentKind, type DefaultsView, type RoomDefaults, type TeamPreset } from "../lib/api";
import { keys, useLibrary, useRoomDefaults, useTeamPresets } from "../lib/queries";
import { Sheet } from "../components/Sheet";
import { StateGate } from "../components/states";
import { Button } from "../components/ui";
import { Field, field } from "./RoomAgents";
import { AgentFields } from "./RoomTemplates";

export function RoomDefaultsButton() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        <Pencil size={14} /> Edit defaults
      </Button>
      {open && <DefaultsSheet close={() => setOpen(false)} />}
    </>
  );
}

function DefaultsSheet({ close }: { close: () => void }) {
  const view = useRoomDefaults();
  const teams = useTeamPresets();
  const [busy, setBusy] = useState(false);
  return (
    <Sheet
      open
      onClose={() => !busy && close()}
      title="Defaults"
      subtitle="These values prefill new forms. Existing rooms, templates and schedules keep their settings."
      footer={
        <>
          <Button variant="ghost" onClick={close} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="room-defaults" disabled={busy || !view.data || !teams.data}>
            Save defaults
          </Button>
        </>
      }
    >
      <div className="px-4 py-5 sm:px-6">
        <StateGate query={[view, teams]} what="defaults">
          {view.data && teams.data && (
            <DefaultsForm view={view.data} teams={teams.data} busy={busy} setBusy={setBusy} close={close} />
          )}
        </StateGate>
      </div>
    </Sheet>
  );
}

function DefaultsForm({
  view,
  teams,
  busy,
  setBusy,
  close,
}: {
  view: DefaultsView;
  teams: TeamPreset[];
  busy: boolean;
  setBusy: (next: boolean) => void;
  close: () => void;
}) {
  const qc = useQueryClient();
  const [d, set] = useState(view.defaults);
  const edit = (patch: Partial<RoomDefaults>) => set((prev) => ({ ...prev, ...patch }));
  const roles = (useLibrary("agent").data ?? []).map((r) => r.name);
  const models = useQuery({ queryKey: ["agent-models"], queryFn: api.agentModels, staleTime: 3600000 });
  const templates = useQuery({ queryKey: ["room-templates"], queryFn: api.roomTemplates });
  const recurring = templates.data?.filter((t) => t.id && !t.agents.some((a) => a.pane)) ?? [];
  const save = async () => {
    if (busy) return;
    setBusy(true);
    try {
      const updated = await api.saveRoomDefaults(d);
      qc.setQueryData(keys.roomDefaults, updated);
      toast.success("Defaults saved");
      close();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      id="room-defaults"
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4">
        <h3 className="text-body font-semibold">Rooms and templates</h3>
        <Field label="Team" hint={teams.find((t) => t.id === d.team)?.description}>
          <select className={field} value={d.team} onChange={(e) => edit({ team: e.target.value })}>
            <option value="">Blank room</option>
            {teams.map((t) => (
              <option key={t.id} value={t.id}>
                {t.title}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Folder"
          hint="Leave empty to use the last room folder, then the Developments folder. Templates never store a folder."
        >
          <input
            className={field}
            value={d.folder}
            placeholder={view.developments}
            onChange={(e) => edit({ folder: e.target.value })}
          />
        </Field>
        <Field label="Purpose">
          <textarea className={field} rows={3} value={d.purpose} onChange={(e) => edit({ purpose: e.target.value })} />
        </Field>
        <h3 className="border-t border-line pt-4 text-body font-semibold">Individual agents</h3>
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label="Agent">
            <select className={field} value={d.kind} onChange={(e) => edit({ kind: e.target.value as AgentKind })}>
              <option value="claude">Claude</option>
              <option value="codex">Codex</option>
            </select>
          </Field>
          <Field label="Role">
            <select className={field} value={d.role} onChange={(e) => edit({ role: e.target.value })}>
              <option value="">No role</option>
              {d.role && !roles.includes(d.role) && <option value={d.role}>{d.role}</option>}
              {roles.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Access">
            <select
              className={field}
              value={d.access}
              onChange={(e) => edit({ access: e.target.value as RoomDefaults["access"] })}
            >
              <option value="read">Read only</option>
              <option value="write">Write</option>
            </select>
          </Field>
        </div>
        <Field label="First task">
          <textarea className={field} value={d.task} rows={2} onChange={(e) => edit({ task: e.target.value })} />
        </Field>
        <div>
          <h3 className="border-t border-line pt-4 text-body font-semibold">Models and limits</h3>
          <p className="mt-1 text-meta text-ink-3">
            Applies to individual agents and built-in teams in new rooms and templates. Clear a cap for unlimited use.
          </p>
        </div>
        {(["claude", "codex"] as const).map((kind) => {
          const key = kind === "claude" ? "claude_model" : "codex_model";
          const choices = models.data?.[kind] ?? [];
          return (
            <div key={kind} className="grid grid-cols-2 gap-3">
              <Field label={kind === "claude" ? "Claude model" : "Codex model"}>
                <select className={field} value={d[key]} onChange={(e) => edit({ [key]: e.target.value })}>
                  <option value="">Default model</option>
                  {d[key] && !choices.includes(d[key]) && <option value={d[key]}>{d[key]}</option>}
                  {choices.map((m) => (
                    <option key={m} value={m}>
                      {m}
                    </option>
                  ))}
                </select>
              </Field>
              {kind === "claude" ? (
                <Field label="Cost cap ($)">
                  <input
                    className={field}
                    type="number"
                    step="any"
                    min={0}
                    placeholder="Unlimited"
                    value={d.cost_cap || ""}
                    onChange={(e) => edit({ cost_cap: Number(e.target.value) })}
                  />
                </Field>
              ) : (
                <Field label="Token cap">
                  <input
                    className={field}
                    type="number"
                    min={0}
                    max={Number.MAX_SAFE_INTEGER}
                    placeholder="Unlimited"
                    value={d.token_cap || ""}
                    onChange={(e) => edit({ token_cap: Number(e.target.value) })}
                  />
                </Field>
              )}
            </div>
          );
        })}
        <h3 className="border-t border-line pt-4 text-body font-semibold">One-off schedules</h3>
        <Field label="Task">
          <textarea
            className={field}
            value={d.once_task}
            rows={2}
            onChange={(e) => edit({ once_task: e.target.value })}
          />
        </Field>
        <AgentFields
          agent={d.once}
          roles={roles}
          models={models.data?.[d.once.kind] ?? []}
          change={(once) => edit({ once })}
        />
        <Field label="Recurring schedule template" hint="Recurring runs use a saved template without pane agents.">
          <select className={field} value={d.recurring} onChange={(e) => edit({ recurring: e.target.value })}>
            <option value="">First available template</option>
            {d.recurring && !recurring.some((t) => t.id === d.recurring) && (
              <option value={d.recurring}>Unavailable template</option>
            )}
            {recurring.map((t) => (
              <option key={t.id} value={t.id}>
                {t.title}
              </option>
            ))}
          </select>
        </Field>
      </fieldset>
    </form>
  );
}

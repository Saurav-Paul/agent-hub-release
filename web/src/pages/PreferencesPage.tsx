import { useState, type ReactNode } from "react";
import { Link, Navigate, NavLink, useLocation, useNavigate, useParams } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, Coffee, HardDrive, History, Monitor, Smartphone } from "lucide-react";
import { toast } from "sonner";
import { api, type AppPreferences, type Backup } from "../lib/api";
import { useWorkFocus } from "../lib/flags";
import { startPage, startPages, durations, size } from "../lib/preferences";
import type { Theme } from "../lib/theme";
import { cn, relTime } from "../lib/util";
import { AgentPreferences } from "../components/Assistant";
import { CoreSettings } from "../components/CoreConnection";
import { Button, PageHeader, Segmented, Switch } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { ConfirmButton, StateGate } from "../components/states";
import { RoomDefaultsButton } from "./RoomDefaults";
import { AlertSettingsPanel, CleanRoomsButton, MaintenanceSettings } from "./Maintenance";

const tabs = [
  ["general", "General"],
  ["access", "Access & devices"],
  ["storage", "Data & storage"],
  ["alerts", "Alerts"],
  ["mac", "Mac"],
  ["about", "About"],
] as const;
const field = "h-9 max-w-full rounded-lg border border-line bg-panel px-2 text-body text-ink touch:h-10";
const prefsQuery = { queryKey: ["app-defaults"], queryFn: api.preferences };
const report = (e: Error) => toast.error(e.message);
type ThemeProps = { theme: Theme; setTheme: (t: Theme) => void };

export default function PreferencesPage(props: ThemeProps) {
  const { tab = "general" } = useParams();
  const nav = useNavigate();
  const { hash, search } = useLocation();
  const legacy = ["hooks", "permissions", "rules", "command-permissions"];
  if (
    legacy.includes(tab) ||
    legacy.includes(hash.slice(1)) ||
    legacy.includes(new URLSearchParams(search).get("tab") ?? "")
  )
    return <Navigate to="/hooks" replace />;
  if (!tabs.some(([path]) => path === tab)) return <Navigate to="/settings" replace />;
  return (
    <main className="min-w-0 flex-1 overflow-y-auto bg-panel" key={tab}>
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader title="Settings" />
        <nav
          aria-label="Settings sections"
          className="mt-5 hidden flex-wrap gap-x-5 gap-y-1 border-b border-line md:flex"
        >
          {tabs.map(([path, label]) => (
            <NavLink
              key={path}
              to={"/settings/" + path}
              className={cn(
                "-mb-px border-b-2 py-2.5 text-body font-medium",
                tab === path ? "border-accent text-accent" : "border-transparent text-ink-2 hover:text-ink",
              )}
            >
              {label}
            </NavLink>
          ))}
        </nav>
        <select
          aria-label="Settings section"
          className={cn(field, "mt-3 w-full sm:mt-4 md:hidden")}
          value={tab}
          onChange={(e) => nav("/settings/" + e.target.value)}
        >
          {tabs.map(([path, label]) => (
            <option key={path} value={path}>
              {label}
            </option>
          ))}
        </select>
        {tab === "general" && <General {...props} />}
        {tab === "access" && (
          <>
            <CoreSettings />
            <ConnectApps />
            <Devices />
          </>
        )}
        {tab === "storage" && (
          <>
            <MaintenanceSettings />
            <Row title="Old rooms" hint="Review rooms that have been inactive for over 60 days.">
              <CleanRoomsButton />
            </Row>
            <Backups />
          </>
        )}
        {tab === "alerts" && <AlertSettingsPanel />}
        {tab === "mac" && <Mac />}
        {tab === "about" && <About />}
      </div>
    </main>
  );
}

function Row({ title, hint, children }: { title: string; hint: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line py-5 text-body">
      <div className="min-w-0 flex-auto sm:basis-1/2">
        <h3 className="font-medium">{title}</h3>
        <p className="mt-1 text-meta text-ink-2">{hint}</p>
      </div>
      {children}
    </div>
  );
}

function General({ theme, setTheme }: ThemeProps) {
  const [focus, setFocus] = useWorkFocus();
  const [first, setFirst] = useState<string>(startPage);
  const ask = useQuery({ queryKey: ["assistant", "defaults"], queryFn: api.askOptions, staleTime: 0 });
  return (
    <>
      <h2 className="mt-7 flex items-center gap-2 text-[16px] font-semibold">
        <Monitor className="text-accent" size={16} />
        On this device
      </h2>
      <Row title="Appearance" hint="Use the system theme or choose your own.">
        <Segmented
          value={theme}
          options={[
            { value: "system", label: "System" },
            { value: "light", label: "Light" },
            { value: "dark", label: "Dark" },
          ]}
          onChange={setTheme}
        />
      </Row>
      <Row
        title="Focus mode"
        hint="Keep everyday work in the sidebar and show only what needs your attention in Digest. Find other pages under More."
      >
        <Switch title="Focus mode" checked={focus} onChange={setFocus} />
      </Row>
      <Row title="Start page" hint="Opens when you launch agent-hub without a link.">
        <select
          aria-label="Start page"
          value={first}
          className={field}
          onChange={(e) => {
            localStorage.setItem("agent-hub.start", e.target.value);
            setFirst(e.target.value);
          }}
        >
          {startPages.map(([path, label]) => (
            <option key={path} value={path}>
              {label}
            </option>
          ))}
        </select>
      </Row>
      <h2 className="mt-7 mb-3 text-[16px] font-semibold">Ask defaults</h2>
      <StateGate query={ask} what="Ask defaults">
        {ask.data && <AgentPreferences view={ask.data} settings />}
      </StateGate>
      <Row title="Form defaults" hint="Choose the team, folder and agent for new rooms and schedules.">
        <RoomDefaultsButton />
      </Row>
      <Link
        to="/hooks"
        className="mt-5 inline-flex items-center gap-1 text-body font-medium text-accent hover:underline"
      >
        Hooks &amp; permissions <ArrowUpRight size={15} />
      </Link>
    </>
  );
}

function ConnectApps() {
  const access = useQuery({ queryKey: ["core-access"], queryFn: api.access, retry: false, gcTime: 0 });
  const labels = { "claude-desktop": "Claude Desktop", claude: "Claude Code", codex: "Codex" };
  const connect = useMutation({ mutationFn: api.connectClient, onError: report });
  if (!access.data?.local) return null;
  return (
    <section className="mt-7">
      <h2 className="flex items-center gap-2 text-[16px] font-semibold">
        <Monitor className="text-accent" size={16} />
        Connect apps on this Mac
      </h2>
      <p className="mt-2 text-body text-ink-2">
        Apps you connect can use agent-hub tools. Tool results may be sent to the model provider and may be subject to
        your organization’s policies.
      </p>
      {(["claude-desktop", "claude", "codex"] as const).map((target) => (
        <Row
          key={target}
          title={labels[target]}
          hint={
            target === "claude-desktop"
              ? "Adds a local MCP server and backs up the existing config first. Quit and restart Claude Desktop after connecting."
              : "Adds the local MCP server if missing. Start a new session after connecting."
          }
        >
          {connect.isSuccess && connect.variables === target ? (
            <p role="status" className="max-w-xs text-meta text-ink-2">
              {connect.data.detail ||
                (connect.data.result === "present" ? "Already configured." : "Configured. Start a new session.")}
            </p>
          ) : (
            <ConfirmButton
              label="Connect"
              aria-label={"Connect " + labels[target]}
              confirmLabel="Confirm connection"
              disabled={connect.isPending}
              onConfirm={() => connect.mutate(target)}
            />
          )}
        </Row>
      ))}
    </section>
  );
}

function Devices() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["recent-devices"], queryFn: api.devices, refetchInterval: 60000 });
  const forget = useMutation({
    mutationFn: api.forgetDevice,
    onError: report,
    onSuccess: () => qc.invalidateQueries({ queryKey: ["recent-devices"] }),
  });
  return (
    <section className="mt-7">
      <h2 className="flex items-center gap-2 text-[16px] font-semibold">
        <Smartphone className="text-accent" size={16} />
        Recently seen devices
      </h2>
      <p className="mt-1 text-body text-ink-2">
        Forget removes a record. A device can return until you rotate the key. Browsers sharing a network address may
        appear together.
      </p>
      <StateGate query={q} what="devices">
        {q.data?.devices.length === 0 && <p className="mt-4 text-body text-ink-3">No remote devices seen yet.</p>}
        {q.data?.devices.map((d) => (
          <Row
            key={d.id}
            title={d.label}
            hint={
              (d.ip || "Address unavailable") + " · Last seen " + relTime(new Date(d.last_seen * 1000).toISOString())
            }
          >
            <Button size="sm" variant="ghost" disabled={forget.isPending} onClick={() => forget.mutate(d.id)}>
              Forget
            </Button>
          </Row>
        ))}
      </StateGate>
    </section>
  );
}

function useSaveDefaults() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: api.savePreferences,
    onError: report,
    onSuccess: (p) => {
      qc.setQueryData(prefsQuery.queryKey, p);
      toast.success("Defaults saved");
    },
  });
}

function Backups() {
  const prefs = useQuery(prefsQuery);
  const q = useQuery({ queryKey: ["backups"], queryFn: api.backups, staleTime: 0 });
  return (
    <section className="mt-7">
      <h2 className="flex items-center gap-2 text-[16px] font-semibold">
        <History className="text-accent" size={16} />
        Database backups
      </h2>
      <p className="mt-1 text-body text-ink-2">
        Keep all by default. Saving a number never deletes files. Review and confirm each cleanup below.
      </p>
      <StateGate query={prefs} what="backup settings">
        <StateGate query={q} what="backups">
          {prefs.data && q.data && <BackupList key={prefs.data.keep} keep={prefs.data.keep} list={q.data.backups} />}
        </StateGate>
      </StateGate>
    </section>
  );
}

function BackupList({ keep, list }: { keep: number; list: Backup[] }) {
  const [value, setValue] = useState(String(keep));
  const save = useSaveDefaults();
  const qc = useQueryClient();
  const remove = useMutation({
    mutationFn: (files: Backup[]) => api.pruneBackups(keep, files),
    onError: report,
    onSuccess: () => toast.success("Confirmed backups removed"),
    onSettled: () => qc.invalidateQueries({ queryKey: ["backups"] }),
  });
  const files = keep > 0 ? list.slice(keep) : [];
  const pending = save.isPending || remove.isPending;
  const total = list.reduce((sum, b) => sum + b.size + b.sidecars.reduce((s, f) => s + f.size, 0), 0);
  return (
    <div className="mt-4 text-body">
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (!pending) save.mutate({ keep: Number(value) });
        }}
      >
        <label className="flex items-center gap-2">
          Keep newest
          <input
            required
            type="number"
            min={0}
            step={1}
            className={cn(field, "w-24")}
            value={value}
            onChange={(e) => setValue(e.target.value)}
            disabled={pending}
          />
        </label>
        <Button type="submit" size="sm" disabled={pending || value === String(keep)}>
          Save
        </Button>
        <span className="text-meta text-ink-2">0 keeps all</span>
      </form>
      <p className="mt-5 font-medium">
        {list.length} {list.length === 1 ? "backup" : "backups"} · {size(total)}
      </p>
      {list.length > 0 && (
        <ul className="mt-2 max-h-80 divide-y divide-line overflow-y-auto rounded-xl border border-line bg-bg">
          {list.map((b, i) => (
            <li className="p-3" key={b.name}>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <code className="min-w-0 text-meta wrap-anywhere">{b.name}</code>
                <span className="text-meta tabular-nums">{size(b.size)}</span>
              </div>
              <p className="mt-1 text-meta text-ink-2">
                {new Date(b.modified).toLocaleString()} ·{" "}
                {keep && i >= keep ? <span className="text-danger">Marked for removal</span> : "Keep"}
              </p>
              {b.sidecars.map((s) => (
                <p className="mt-1 text-micro text-ink-3 wrap-anywhere" key={s.name}>
                  {s.name} · {size(s.size)}
                </p>
              ))}
            </li>
          ))}
        </ul>
      )}
      {files.length > 0 && value === String(keep) && (
        <div className="mt-4 rounded-lg border border-line p-3">
          <p className="mb-2 font-medium">Files to remove</p>
          <ul className="mb-3 max-h-48 overflow-auto text-meta text-ink-2">
            {files
              .flatMap((b) => [b, ...b.sidecars])
              .map((f) => (
                <li key={f.name} className="font-mono wrap-anywhere">
                  {f.name}
                </li>
              ))}
          </ul>
          <ConfirmButton
            key={JSON.stringify(files)}
            label={"Remove " + files.length + " old " + (files.length === 1 ? "backup" : "backups")}
            confirmLabel="Delete these files?"
            disabled={pending}
            onConfirm={() => remove.mutate(files)}
          />
        </div>
      )}
    </div>
  );
}

function Mac() {
  const q = useQuery(prefsQuery);
  return (
    <section className="mt-7">
      <h2 className="flex items-center gap-2 text-[16px] font-semibold">
        <Coffee className="text-accent" size={16} />
        Keep running
      </h2>
      <p className="mt-2 text-body text-ink-2">
        These choices prefill the next Keep running dialog. They don’t start or change a session.
      </p>
      <StateGate query={q} what="Mac defaults">
        {q.data && <MacForm key={JSON.stringify(q.data.awake)} initial={q.data.awake} />}
      </StateGate>
      <Link
        to="/system"
        className="mt-6 inline-flex items-center gap-1 text-body font-medium text-accent hover:underline"
      >
        View System
        <ArrowUpRight size={15} />
      </Link>
    </section>
  );
}

function MacForm({ initial }: { initial: AppPreferences["awake"] }) {
  const [awake, set] = useState(initial);
  const save = useSaveDefaults();
  return (
    <>
      <Row title="Duration" hint="How long the Mac should stay awake.">
        <Segmented
          wrap
          value={String(awake.minutes)}
          options={[...durations]}
          onChange={(minutes) => set({ ...awake, minutes: Number(minutes) })}
        />
      </Row>
      <Row title="Only while charging" hint="Let the Mac sleep when it switches to battery.">
        <Switch
          title="Only while charging"
          checked={awake.charging}
          onChange={(charging) => set({ ...awake, charging })}
        />
      </Row>
      <Button
        className="mt-4"
        disabled={save.isPending || (awake.minutes === initial.minutes && awake.charging === initial.charging)}
        onClick={() => save.mutate({ awake })}
      >
        Save defaults
      </Button>
    </>
  );
}

function About() {
  const paths = useQuery({ queryKey: ["settings-paths"], queryFn: api.settingsPaths });
  const info = useQuery({ queryKey: ["system"], queryFn: api.system, refetchInterval: 30000 });
  const hub = info.data?.hub;
  const seconds = hub?.uptime ?? 0;
  return (
    <section className="mt-7">
      <h2 className="flex items-center gap-2 text-[16px] font-semibold">
        <HardDrive className="text-accent" size={16} />
        Agent-hub core
      </h2>
      <StateGate query={info} what="core status">
        {hub && (
          <p className="mt-3 text-body">
            Version <code>{hub.version}</code> · Running for {Math.floor(seconds / 86400)}d{" "}
            {Math.floor(seconds / 3600) % 24}h {Math.floor(seconds / 60) % 60}m
          </p>
        )}
      </StateGate>
      <StateGate query={paths} what="paths">
        {paths.data && (
          <dl className="mt-5 divide-y divide-line rounded-xl border border-line bg-bg px-4">
            {Object.entries(paths.data).map(([label, path]) => (
              <div key={label} className="py-3">
                <dt className="mb-1 text-body font-medium capitalize">{label}</dt>
                <dd className="select-all font-mono text-meta text-ink-2 wrap-anywhere">{path}</dd>
              </div>
            ))}
          </dl>
        )}
      </StateGate>
    </section>
  );
}

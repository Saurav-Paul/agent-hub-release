import { type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Battery,
  BatteryCharging,
  Clock3,
  Cpu,
  HardDrive,
  MemoryStick,
  Monitor,
  Network,
  RefreshCw,
  Server,
  ShieldCheck,
  ShieldAlert,
  TriangleAlert,
  type LucideIcon,
} from "lucide-react";
import { api, type SystemInfo } from "../lib/api";
import { cn } from "../lib/util";
import { useVisible } from "../lib/visibility";
import { StateGate } from "../components/states";
import { Button, PageHeader } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";

const gb = (n: number) => (n / 1024 ** 3).toLocaleString(undefined, { maximumFractionDigits: 1 }) + " GiB";
function size(n: number) {
  if (n >= 1024 ** 3) return gb(n);
  return (n / 1024 ** 2).toLocaleString(undefined, { maximumFractionDigits: 1 }) + " MiB";
}

function duration(seconds: number) {
  const min = Math.floor(seconds / 60),
    h = Math.floor(min / 60),
    days = Math.floor(h / 24);
  if (days) return days + "d " + (h % 24) + "h";
  if (h) return h + "h " + (min % 60) + "m";
  if (min) return min + "m";
  return seconds + "s";
}

function Card({
  title,
  icon: Icon,
  warning,
  error,
  children,
}: {
  title: string;
  icon: LucideIcon;
  warning?: string;
  error?: string;
  children: ReactNode;
}) {
  return (
    <section
      aria-label={title}
      className={cn(
        "min-w-0 rounded-xl border p-4 wrap-anywhere",
        warning ? "border-warn/40 bg-warn-soft" : "border-line bg-bg",
      )}
    >
      <h2 className={cn("mb-2 flex items-center gap-2 text-meta font-medium", warning ? "text-warn" : "text-ink-2")}>
        <Icon size={16} />
        {title}
        {warning && <TriangleAlert className="ml-auto" size={16} aria-hidden />}
      </h2>
      {children}
      {warning && <p className="mt-2 text-meta font-medium text-warn">{warning}</p>}
      {error && <p className="text-meta text-ink-3">{error}</p>}
    </section>
  );
}

function Gauge({
  label,
  value,
  detail,
  percent,
  warn = false,
  good = false,
}: {
  label: string;
  value: string;
  detail: string;
  percent: number;
  warn?: boolean;
  good?: boolean;
}) {
  return (
    <>
      <p className="flex flex-wrap items-baseline gap-x-2">
        <strong className="text-xl font-semibold tracking-tight">{value}</strong>
        <span className="text-meta text-ink-2">{detail}</span>
      </p>
      <div
        role="meter"
        aria-label={label}
        aria-valuenow={Math.round(percent)}
        aria-valuemin={0}
        aria-valuemax={100}
        className="my-3 h-1.5 overflow-hidden rounded-full bg-raised"
      >
        <div
          className={cn("h-full rounded-full transition-[width]", warn ? "bg-warn" : good ? "bg-ok" : "bg-accent")}
          style={{ width: Math.min(100, Math.max(0, percent)) + "%" }}
        />
      </div>
    </>
  );
}
function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="mt-1.5 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 text-meta">
      <span className="text-ink-3">{label}</span>
      <span className="font-medium">{children}</span>
    </div>
  );
}

function Connection({ reading: n }: { reading: SystemInfo["vpn"] }) {
  return (
    !n.error && (
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className={cn("size-2 rounded-full", n.up ? "bg-ok" : "bg-warn")} />
        <span className="font-semibold">{n.state}</span>
        {n.up && n.ip && <span className="ml-auto font-mono text-meta text-ink-2">{n.ip}</span>}
      </div>
    )
  );
}

function Cards({ s }: { s: SystemInfo }) {
  const { vpn, tailscale, battery: b, cpu, memory, storage, mac, idle, hub } = s;
  const lowBattery = !b.error && b.percent < 20 && !b.charging;
  const alerts = useQuery({ queryKey: ["settings", "alerts"], queryFn: api.alerts });
  const threshold = alerts.data?.settings?.disk_percent ?? 10;
  const lowStorage = storage.total > 0 && storage.free / storage.total < threshold / 100;
  const hot = cpu.thermal === "throttled" || cpu.thermal === "warning";
  const awake = hub.awake;
  return (
    <div className="grid grid-cols-1 gap-3 tabular-nums @[640px]:grid-cols-2 @[640px]:gap-4">
      {vpn.name && (
        <Card
          title={`VPN · ${vpn.name}`}
          icon={vpn.up ? ShieldCheck : ShieldAlert}
          error={vpn.error}
          warning={!vpn.error && !vpn.up ? "Servers behind this VPN may be unreachable." : undefined}
        >
          <Connection reading={vpn} />
        </Card>
      )}
      <Card title="Tailscale" icon={Network} error={tailscale.error}>
        <Connection reading={tailscale} />
      </Card>
      <Card
        title="Battery"
        icon={b.charging ? BatteryCharging : Battery}
        error={b.error}
        warning={lowBattery ? "Battery below 20%. Check the charger." : undefined}
      >
        {!b.error && (
          <>
            <Gauge
              label="Battery level"
              value={b.percent + "%"}
              detail={b.charging ? "Charging" : b.plugged_in ? "On charger" : "On battery"}
              percent={b.percent}
              warn={lowBattery}
              good
            />
            {b.minutes != null && (
              <Detail label={b.charging ? "Until full" : "Remaining"}>{duration(b.minutes * 60)}</Detail>
            )}
            {b.cycles != null && <Detail label="Charge cycles">{b.cycles}</Detail>}
          </>
        )}
      </Card>
      <Card
        title="CPU"
        icon={Cpu}
        error={cpu.error}
        warning={
          hot ? (cpu.thermal === "throttled" ? "CPU performance is limited." : "Thermal warning reported.") : undefined
        }
      >
        {cpu.usage != null ? (
          <Gauge
            label="CPU usage"
            value={cpu.usage + "%"}
            detail={cpu.cores + " cores"}
            percent={cpu.usage}
            warn={hot}
          />
        ) : (
          !cpu.error && <p className="text-body text-ink-2">Sampling CPU usage…</p>
        )}
        {cpu.load && <Detail label="Load · 1 / 5 / 15 min">{cpu.load.map((n) => n.toFixed(2)).join(" / ")}</Detail>}
        {cpu.thermal === "normal" && <Detail label="Thermal state">Normal</Detail>}
      </Card>
      <Card title="Memory" icon={MemoryStick} error={memory.error}>
        {memory.total > 0 && (
          <>
            <Gauge
              label="Memory used"
              value={gb(memory.used)}
              detail={"used of " + gb(memory.total)}
              percent={(memory.used / memory.total) * 100}
            />
            {memory.swap_used != null && <Detail label="Swap used">{size(memory.swap_used)}</Detail>}
            {memory.pressure && (
              <Detail label="Pressure">
                <span className={cn("capitalize", memory.pressure !== "normal" && "text-warn")}>{memory.pressure}</span>
              </Detail>
            )}
          </>
        )}
      </Card>
      <Card
        title="Storage"
        icon={HardDrive}
        error={storage.error}
        warning={lowStorage ? "Less than " + threshold + "% free." : undefined}
      >
        {storage.total > 0 && (
          <>
            <Gauge
              label="Storage used"
              value={gb(storage.free)}
              detail={"free of " + gb(storage.total)}
              percent={100 * (1 - storage.free / storage.total)}
              warn={lowStorage}
            />
            <Detail label="Data volume">{Math.round(100 * (1 - storage.free / storage.total))}% used</Detail>
          </>
        )}
      </Card>
      <Card title="Mac" icon={Monitor} error={mac.error}>
        {mac.host && <p className="font-semibold">{mac.host}</p>}
        {mac.model && <Detail label="Model">{mac.model}</Detail>}
        {mac.version && <Detail label="macOS">{mac.version}</Detail>}
        {mac.lid_closed != null && <Detail label="Lid">{mac.lid_closed ? "Closed" : "Open"}</Detail>}
        {mac.uptime != null && <Detail label="Uptime">{duration(mac.uptime)}</Detail>}
        <Detail label="Input idle">
          <span className="inline-flex items-center gap-1">
            {!idle.error && <Clock3 size={12} />}
            {idle.error || duration(idle.seconds)}
          </span>
        </Detail>
      </Card>
      <Card
        title="agent-hub"
        icon={Server}
        error={hub.error}
        warning={awake?.stranded ? "Sleep is disabled outside a keep-awake session." : undefined}
      >
        <Detail label="Keep running">
          {!awake
            ? "Unavailable"
            : awake.stranded
              ? "Sleep disabled"
              : awake.pending
                ? "Pending"
                : awake.sleep_disabled
                  ? "On"
                  : "Off"}
        </Detail>
        {awake?.sleep_disabled && awake.charging_only && <Detail label="Power">Only on charger</Detail>}
        {awake?.until && <Detail label="Until">{new Date(awake.until).toLocaleString()}</Detail>}
        <Detail label="Version">
          <span className="font-mono">{hub.version}</span>
        </Detail>
        <Detail label="Uptime">{duration(hub.uptime)}</Detail>
        {hub.database != null && <Detail label="Database">{size(hub.database)}</Detail>}
        {hub.terminals != null && <Detail label="Live terminals">{hub.terminals}</Detail>}
        {hub.rooms != null && <Detail label="Open rooms">{hub.rooms}</Detail>}
      </Card>
    </div>
  );
}

export function SystemPage() {
  const visible = useVisible();
  const query = useQuery({
    queryKey: ["system"],
    queryFn: api.system,
    enabled: visible,
    staleTime: 5000,
    refetchInterval: visible ? 10000 : false,
  });
  return (
    <main className="@container min-w-0 flex-1 overflow-y-auto bg-panel">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="System"
          actions={
            <Button
              variant="ghost"
              size="sm"
              onClick={() => query.refetch()}
              disabled={query.isFetching}
              aria-label="Refresh system status"
            >
              <RefreshCw size={15} className={cn(query.isFetching && "animate-spin")} />
              Refresh
            </Button>
          }
        />
        <p className="mt-1 mb-5 text-meta text-ink-3">
          {query.data && (
            <>
              Updated <time dateTime={query.data.at}>{new Date(query.data.at).toLocaleTimeString()}</time> ·{" "}
            </>
          )}
          Every 10 seconds
        </p>
        <StateGate query={query} what="system status" rows={6}>
          {query.isRefetchError && (
            <p role="alert" className="mb-4 text-body text-warn">
              Refresh failed. Showing the previous reading.
            </p>
          )}
          {query.data && <Cards s={query.data} />}
        </StateGate>
      </div>
    </main>
  );
}

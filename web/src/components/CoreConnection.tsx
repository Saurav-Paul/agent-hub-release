import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ConfirmButton } from "./states";
import { copyText } from "../lib/clipboard";
import { AlertTriangle, Loader2, Server } from "lucide-react";
import { api } from "../lib/api";
import {
  apiVersion,
  checkCore,
  CoreUnreachable,
  core,
  defaultAddress,
  desktop,
  homeScreen,
  parseCore,
  preparePhone,
  redeemPhone,
  secureBrowser,
  rememberPhoneKey,
  switchCore,
  type CoreVersion,
} from "../lib/core";
import { Button } from "./ui";
import { Sheet } from "./Sheet";

function ConnectionForm({ initialError = "", onCancel }: { initialError?: string; onCancel?: () => void }) {
  const [address, setAddress] = useState(core.address);
  const [key, setKey] = useState(core.key);
  const [error, setError] = useState(initialError);
  const [busy, setBusy] = useState(false);
  const attempt = useRef<AbortController | null>(null);
  useEffect(() => () => attempt.current?.abort(), []);
  const change = (next: string) => {
    setAddress(next);
    setKey("");
    setError("");
  };
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError("");
    const current = new AbortController();
    attempt.current = current;
    try {
      // In a browser the page came from the core: only the key is asked for.
      const next = desktop ? parseCore(address, key) : { address: "", key: key.trim() };
      await checkCore(next, current);
      if (!current.signal.aborted) switchCore(next);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn’t save this connection.");
      setBusy(false);
    }
  };

  const field =
    "mt-1.5 h-10 w-full rounded-lg border border-line-strong bg-panel px-3 font-mono text-body text-ink focus:border-accent focus:outline-none focus:ring-2 focus:ring-accent-soft";
  return (
    <form onSubmit={submit} className="space-y-5 text-body">
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        <div hidden={!desktop}>
          <div className="flex items-center justify-between">
            <label htmlFor="core-address" className="font-medium">
              Core address
            </label>
            {address !== defaultAddress && (
              <button type="button" className="text-accent-ink hover:underline" onClick={() => change(defaultAddress)}>
                Use this Mac
              </button>
            )}
          </div>
          <input
            id="core-address"
            type="url"
            required={desktop}
            autoCapitalize="none"
            spellCheck={false}
            value={address}
            onChange={(e) => change(e.target.value)}
            placeholder={defaultAddress}
            className={field}
          />
        </div>
        <div>
          <label htmlFor="core-key" className="font-medium">
            Access key
          </label>
          <input
            id="core-key"
            type="password"
            autoComplete="off"
            spellCheck={false}
            value={key}
            onChange={(e) => {
              setKey(e.target.value);
              setError("");
            }}
            placeholder={desktop ? "Optional on this Mac" : "Paste the key"}
            required={!desktop}
            className={field}
          />
          <p className="mt-2 text-meta leading-relaxed text-ink-2">
            {desktop ? (
              <>
                For a remote core, run <code className="font-mono">agent-hub key</code> on its host. The app saves the
                address and key on this Mac.
              </>
            ) : (
              <>
                Find it on the Mac under Settings → Access &amp; devices, or run{" "}
                <code className="font-mono">agent-hub key</code> there. It is kept in this browser only.
              </>
            )}
          </p>
        </div>
      </fieldset>
      {desktop &&
        /^http:/i.test(address.trim()) &&
        !/^http:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?\/?$/i.test(address.trim()) && (
          <p className="rounded-lg bg-warn-soft p-3 text-ink">
            HTTP sends the key and data unencrypted. Use HTTPS or a trusted encrypted network.
          </p>
        )}
      {error && (
        <p role="alert" className="flex items-start gap-2 text-danger">
          <AlertTriangle size={15} className="mt-0.5 shrink-0" />
          {error}
        </p>
      )}
      <div className="flex items-center justify-end gap-2">
        {onCancel && (
          <Button type="button" variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        )}
        <Button type="submit" variant="primary" disabled={busy}>
          {busy ? (
            <>
              <Loader2 size={14} className="animate-spin" /> Connecting…
            </>
          ) : error ? (
            "Try again"
          ) : (
            "Connect"
          )}
        </Button>
      </div>
    </form>
  );
}

export function CoreConnection({ children }: { children: ReactNode }) {
  const [version, setVersion] = useState<CoreVersion>();
  const [error, setError] = useState("");
  useEffect(() => {
    // At login the app may open before launchd has started the core.
    const deadline = Date.now() + 30_000;
    let retry: ReturnType<typeof setTimeout>;
    let request: AbortController;
    let stopped = false;
    const connect = async () => {
      request = new AbortController();
      try {
        await redeemPhone();
        if (stopped) return;
        const info = await checkCore(core, request, Math.min(7000, deadline - Date.now()));
        if (!stopped) {
          rememberPhoneKey();
          setVersion(info);
        }
      } catch (e) {
        if (stopped) return;
        const remaining = deadline - Date.now();
        if (e instanceof CoreUnreachable && remaining > 0) {
          retry = setTimeout(connect, Math.min(2000, remaining));
        } else {
          setError(e instanceof Error ? e.message : "Couldn’t connect to agent-hub.");
        }
      }
    };
    void connect();
    return () => {
      stopped = true;
      clearTimeout(retry);
      request.abort();
    };
  }, []);

  if (!version)
    return (
      <main className="flex h-full flex-col overflow-y-auto bg-bg">
        <div data-tauri-drag-region className="h-8 shrink-0" />
        <div className="m-auto w-full max-w-[460px] px-7 pt-3 pb-10">
          <div className="mb-6 flex items-center gap-3">
            <img src="/icon.svg" alt="" className="size-10 rounded-xl" />
            <h1 className="text-[22px] font-semibold tracking-tight">
              {error ? "Connect to agent-hub" : "Connecting to agent-hub…"}
            </h1>
          </div>
          {/* A browser that has never had the key just asks for it. */}
          {error && <ConnectionForm initialError={!desktop && !core.key ? "" : error} />}
        </div>
      </main>
    );
  if (version.api === apiVersion) return children;
  return (
    <div className="flex h-full flex-col">
      <div role="status" data-tauri-drag-region className="shrink-0 bg-warn-soft py-2 pr-5 pl-24 text-body">
        Core {version.version} uses API {version.api}. This app expects API {apiVersion}. Update{" "}
        {version.api > apiVersion ? "the desktop app" : "the core"} to avoid compatibility issues.
      </div>
      <div className="min-h-0 flex-1">{children}</div>
    </div>
  );
}

function PhoneSetup() {
  const [state, setState] = useState<"idle" | "busy" | "ready" | "failed">("idle");
  async function prepare() {
    setState("busy");
    try {
      await preparePhone();
      setState("ready");
    } catch {
      setState("failed");
    }
  }
  return (
    <div className="mt-4 rounded-lg border border-line p-3">
      <Button size="sm" onClick={prepare} disabled={state === "busy"}>
        {state === "ready" ? "Restart phone setup" : "Set up this phone"}
      </Button>
      <p className="mt-2 text-body text-ink-2" role="status">
        {state === "ready"
          ? "Within 10 minutes, tap Share → Add to Home Screen, then open the new icon. If it asks for a key, return here and tap Copy key. To get alerts, open Settings → Alerts in the new app and tap Turn on."
          : state === "failed"
            ? "Couldn’t prepare sign-in. Try again, or tap Copy key and paste it into the new Home Screen app."
            : "Prepare a one-time sign-in before adding agent-hub to your Home Screen."}
      </p>
    </div>
  );
}

export function CoreSettings() {
  const [editing, setEditing] = useState(false);
  const [secret, setSecret] = useState("");
  const [qr, setQR] = useState("");
  const [loading, setLoading] = useState(false);
  const hide = () => {
    setSecret("");
    setQR("");
  };
  const {
    data: access,
    isPending,
    isError,
  } = useQuery({ queryKey: ["core-access"], queryFn: api.access, retry: false, gcTime: 0, staleTime: 0 });
  const system = useQuery({ queryKey: ["system"], queryFn: api.system, enabled: !!access?.local, staleTime: 0 });
  const tail = system.data?.tailscale;
  const port = access?.addr?.match(/:(\d+)$/)?.[1];
  const ip = tail?.up && tail.ip && /^[a-fA-F0-9:.]+$/.test(tail.ip) ? tail.ip : "";
  const https =
    tail?.up && tail.https && /^https:\/\/[a-z0-9-]+(?:\.[a-z0-9-]+)+\.ts\.net\/$/.test(tail.https) ? tail.https : "";
  const address = https || (ip && port ? "http://" + (ip.includes(":") ? "[" + ip + "]" : ip) + ":" + port + "/" : "");
  async function reveal(mode: "show" | "copy" | "qr") {
    if (!access?.local || busy || loading) return;
    setLoading(true);
    try {
      const { key } = await api.revealKey();
      if (mode === "copy") {
        await copyText(key, "Access key copied");
        return;
      }
      hide();
      if (mode === "show") setSecret(key);
      if (mode === "qr" && address) {
        const { default: qrcode } = await import("qrcode-generator");
        const code = qrcode(0, "M");
        code.addData(address + "#key=" + encodeURIComponent(key));
        code.make();
        setQR(code.createDataURL(6));
      }
    } catch {
      toast.error("Couldn’t load the access key. Try again on the Mac.");
    } finally {
      setLoading(false);
    }
  }
  const [busy, setBusy] = useState(false);
  const qc = useQueryClient();
  async function rotate() {
    if (busy) return;
    setBusy(true);
    hide();
    try {
      const result = await api.rotateKey();
      setSecret(result.key);
      toast.success("Key changed. Reconnect your remote devices.");
      await qc.invalidateQueries({ queryKey: ["core-access"] });
    } catch {
      toast.error("Couldn’t confirm key rotation. Check the key on this Mac before retrying.");
    } finally {
      setBusy(false);
    }
  }
  if (isPending) return <p role="status">Checking access…</p>;
  if (isError) return <p role="alert">Couldn’t check access on this core.</p>;
  return (
    <section className="mt-6 border-y border-line py-4">
      <div className="flex flex-wrap items-center gap-3">
        <Server size={16} className="shrink-0 text-ink-2" />
        <div className="min-w-0 flex-1">
          <h2 className="text-[14px] font-semibold">Core connection</h2>
          <p className="truncate font-mono text-meta text-ink-2">{core.address || location.origin}</p>
        </div>
        {desktop && (
          <Button size="sm" onClick={() => setEditing(true)}>
            Change core
          </Button>
        )}
        {!desktop && core.key && (
          <Button
            size="sm"
            title="Remove the access key from this browser; the page will ask for it again"
            onClick={() => switchCore({ address: "", key: "" })}
          >
            Forget key here
          </Button>
        )}
      </div>
      <h2 className="mt-5 text-[16px] font-semibold">Access key</h2>
      {access?.local ? (
        <>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            <code className="min-w-0 flex-auto select-all rounded-lg bg-raised px-3 py-2 text-body break-all">
              {secret || "•••• •••• •••• ••••"}
            </code>
            <Button size="sm" disabled={busy || loading} onClick={() => (secret ? hide() : reveal("show"))}>
              {secret ? "Hide key" : "Reveal"}
            </Button>
            <Button size="sm" disabled={busy || loading} onClick={() => reveal("copy")}>
              Copy key
            </Button>
          </div>
          <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
            <p className="max-w-lg text-meta text-ink-2">
              Rotating the key immediately disconnects every remote device. Reconnect them with the new key.
            </p>
            <ConfirmButton
              label="Rotate access key"
              confirmLabel="Rotate and disconnect?"
              disabled={busy || loading}
              onConfirm={rotate}
            />
          </div>
          <h2 className="mt-6 font-semibold">Connect a phone or tablet</h2>
          <p className="mt-1 text-body text-ink-2">
            Connect both devices to Tailscale. Scan the code on your phone, or open the address and paste your access
            key. Keep the QR code private.{" "}
            {https && "In Safari, tap Set up this phone before adding the app to the Home Screen."}
          </p>
          {address ? (
            <div className="mt-3 flex flex-wrap items-center gap-3">
              <code className="text-meta break-all">{address}</code>
              <Button size="sm" onClick={() => (qr ? hide() : reveal("qr"))} disabled={busy || loading}>
                {qr ? "Hide QR code" : "Show QR code"}
              </Button>
            </div>
          ) : (
            <p className="mt-2 text-meta text-ink-2">
              {system.isPending ? "Checking Tailscale…" : "Tailscale address unavailable. Check Tailscale on the Mac."}
            </p>
          )}
          {qr && <img className="mt-3 size-56 max-w-full rounded-lg" src={qr} alt="Scan to connect to agent-hub" />}
        </>
      ) : core.key ? (
        <>
          {secureBrowser && !homeScreen && <PhoneSetup />}
          <div className="mt-2 flex flex-wrap items-center gap-3">
            <p className="min-w-0 flex-1 text-body text-ink-2">
              This device has the key saved. Copy it to set up another app on this device, then clear the clipboard.
            </p>
            <Button size="sm" onClick={() => copyText(core.key, "Access key copied")}>
              Copy key
            </Button>
          </div>
        </>
      ) : (
        <p className="mt-2 text-body text-ink-2">The access key and phone setup QR code are available on the Mac.</p>
      )}
      <Sheet
        open={editing}
        onClose={() => setEditing(false)}
        title="Change core"
        width={440}
        subtitle="The app switches only after the new connection succeeds."
      >
        {editing && (
          <div className="p-6">
            <ConnectionForm onCancel={() => setEditing(false)} />
          </div>
        )}
      </Sheet>
    </section>
  );
}

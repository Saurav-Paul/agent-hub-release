// Keep running: the Mac stays awake with the lid closed, so agent-hub stays
// reachable from the phone. Turning sleep off needs the Mac password, which
// the user types in a terminal running sudo; agent-hub never sees it.
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Coffee, X } from "lucide-react";
import { toast } from "sonner";
import { api, type AwakeState } from "../lib/api";
import { cn } from "../lib/util";
import { durations } from "../lib/preferences";
import { Button, Segmented, Switch } from "./ui";

const TerminalView = lazy(() => import("../pages/HostedTerminal"));

type Duration = (typeof durations)[number]["value"];

function left(until: string | undefined, now: number) {
  if (!until) return "always";
  const m = Math.max(0, Math.round((Date.parse(until) - now) / 60000));
  return m >= 60 ? `${Math.floor(m / 60)}h ${m % 60}m left` : `${m}m left`;
}

export function KeepAwake({ folded }: { folded: boolean }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<"choose" | "password" | "status">("choose");
  const [duration, setDuration] = useState<Duration>("240");
  const [charging, setCharging] = useState(true);
  const [now, setNow] = useState(() => Date.now());
  const waiting = open && step === "password";
  const awake = useQuery({
    queryKey: ["awake"],
    queryFn: api.awake,
    // Fast while the password is being typed, so the dialog closes as soon as it worked.
    refetchInterval: waiting ? 1500 : 30000,
  });
  const st: AwakeState | undefined = awake.data;
  const set = (s: AwakeState | undefined) => qc.invalidateQueries({ queryKey: ["awake"] }).then(() => s);

  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30000);
    return () => clearInterval(t);
  }, []);

  // The password worked (or the session ended): leave the terminal step.
  // This follows pmset's state on the server, an outside system.
  /* oxlint-disable react/set-state-in-effect */
  const wasWaiting = useRef(false);
  useEffect(() => {
    if (!waiting || !st) return;
    if (st.terminal) wasWaiting.current = true;
    if (st.off) return;
    if (st.sleep_disabled && st.terminal) {
      toast.success("The Mac stays awake with the lid closed");
      setOpen(false);
    } else if (!st.terminal && wasWaiting.current) {
      wasWaiting.current = false;
      if (!st.sleep_disabled) toast("Sleep is back to normal");
      setOpen(false);
    }
  }, [waiting, st]);
  /* oxlint-enable react/set-state-in-effect */

  const start = useMutation({
    mutationFn: () => api.startAwake(Number(duration), charging),
    onSuccess: () => {
      wasWaiting.current = false;
      setStep("password");
      return set(undefined);
    },
    onError: (e: Error) => toast.error(e.message),
  });
  const stop = useMutation({
    mutationFn: api.stopAwake,
    onSuccess: (t) => {
      if (t) {
        // Nothing held sleep off: the password is needed once to turn it back on.
        wasWaiting.current = false;
        setStep("password");
      } else {
        toast("Sleep is back to normal");
        setOpen(false);
      }
      return set(undefined);
    },
    onError: (e: Error) => toast.error(e.message),
  });

  const prefs = useQuery({
    queryKey: ["app-defaults"],
    queryFn: api.preferences,
    enabled: !!st?.supported,
    retry: false,
  });
  if (!st?.supported) return null;

  const holding = st.sleep_disabled && !!st.terminal && !st.off;
  const pending = !!st.terminal && !st.sleep_disabled;
  const label = st.stranded
    ? "Still awake"
    : holding
      ? `Awake · ${left(st.until, now)}`
      : pending
        ? "Waiting for password"
        : "Keep running";

  const openDialog = () => {
    const defaults = prefs.data?.awake;
    setDuration(durations.find((d) => Number(d.value) === defaults?.minutes)?.value ?? "240");
    setCharging(defaults?.charging ?? true);
    setStep(pending || st.off ? "password" : holding || st.stranded ? "status" : "choose");
    setOpen(true);
  };
  const onOff = holding || st.stranded;

  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <button
        type="button"
        onClick={openDialog}
        title={folded ? label : "Keep the Mac awake with the lid closed"}
        aria-label={label}
        className={cn(
          "flex h-8 shrink-0 items-center gap-2.5 rounded-lg text-body transition-colors touch:h-10",
          folded ? "justify-center" : "px-2.5",
          st.stranded
            ? "bg-warn/15 text-warn hover:bg-warn/25"
            : onOff
              ? "bg-accent/12 text-accent hover:bg-accent/20"
              : "text-ink-2 hover:bg-hover hover:text-ink",
        )}
      >
        {st.stranded ? <AlertTriangle size={15} /> : <Coffee size={15} />}
        {!folded && <span className="flex-1 truncate text-left">{label}</span>}
        {!folded && (
          <span
            aria-hidden
            className={cn("size-1.5 rounded-full", onOff ? "bg-accent" : pending ? "bg-warn" : "bg-line-strong")}
          />
        )}
      </button>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/25" />
        <Dialog.Content
          aria-describedby={undefined}
          className="fixed top-[8vh] left-1/2 z-50 max-h-[84dvh] w-[min(560px,calc(100vw-24px))] -translate-x-1/2 overflow-y-auto rounded-2xl bg-panel shadow-float"
        >
          <div className="flex items-center justify-between px-6 pt-5">
            <Dialog.Title className="text-[16px] font-semibold">
              {step === "password" ? "Type your Mac password" : "Keep running with the lid closed"}
            </Dialog.Title>
            <Dialog.Close
              aria-label="Close"
              className="grid size-7 place-items-center rounded-md text-ink-3 hover:bg-hover hover:text-ink touch:size-10"
            >
              <X size={16} />
            </Dialog.Close>
          </div>

          {step === "choose" && (
            <div className="flex flex-col gap-5 px-6 pt-3 pb-6">
              <p className="text-body text-ink-2">
                The Mac stays awake with the lid closed, so agent-hub stays reachable from your phone. Sleep comes back
                on by itself when the time is up.
              </p>
              <div className="flex flex-col gap-2">
                <span className="text-meta font-medium text-ink-2">How long</span>
                <Segmented value={duration} options={[...durations]} onChange={setDuration} wrap />
              </div>
              <label className="flex items-center justify-between gap-4">
                <span className="flex flex-col">
                  <span className="text-body">Only while charging</span>
                  <span className="text-meta text-ink-3">
                    Unplugging turns sleep back on, so a Mac in a bag sleeps.
                  </span>
                </span>
                <Switch checked={charging} onChange={setCharging} />
              </label>
              <div className="flex justify-end gap-2">
                <Dialog.Close asChild>
                  <Button variant="ghost">Cancel</Button>
                </Dialog.Close>
                <Button variant="primary" disabled={start.isPending} onClick={() => start.mutate()}>
                  Next
                </Button>
              </div>
            </div>
          )}

          {step === "password" && st.terminal && (
            <div className="flex flex-col gap-3 px-6 pt-3 pb-6">
              <p className="text-body text-ink-2">
                {st.off
                  ? "Type the password and press Return to turn sleep back on."
                  : "macOS asks for your password to change the sleep setting. Type it and press Return; it is not shown. This closes once it worked."}
              </p>
              <AwakeTerminal id={st.terminal.id} />
              <div className="flex justify-end">
                <Button variant="ghost" disabled={stop.isPending} onClick={() => stop.mutate()}>
                  Cancel
                </Button>
              </div>
            </div>
          )}

          {step === "status" && (
            <div className="flex flex-col gap-4 px-6 pt-3 pb-6">
              {st.stranded ? (
                <p className="text-body text-ink-2">
                  Sleep is still turned off, but nothing of agent-hub is holding it, for example after a restart. Turn
                  it back on? It asks for your password once.
                </p>
              ) : (
                <p className="text-body text-ink-2">
                  The Mac stays awake with the lid closed: {left(st.until, now)}
                  {st.charging_only ? ", while it is on the charger" : ""}. Stopping turns sleep back on without a
                  password.
                </p>
              )}
              <div className="flex justify-end gap-2">
                <Dialog.Close asChild>
                  <Button variant="ghost">Keep it</Button>
                </Dialog.Close>
                <Button variant="primary" disabled={stop.isPending} onClick={() => stop.mutate()}>
                  {st.stranded ? "Turn sleep back on" : "Stop"}
                </Button>
              </div>
            </div>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function AwakeTerminal({ id }: { id: string }) {
  const [, setReady] = useState(false);
  const focus = useRef<(() => void) | null>(null);
  useEffect(() => {
    const t = setTimeout(() => focus.current?.(), 300);
    return () => clearTimeout(t);
  }, [id]);
  return (
    <div className="h-48 overflow-hidden rounded-lg" onClick={() => focus.current?.()}>
      <Suspense fallback={<div className="h-full rounded-lg bg-[#15151b]" />}>
        <TerminalView id={id} onReady={setReady} focusRef={focus} />
      </Suspense>
    </div>
  );
}

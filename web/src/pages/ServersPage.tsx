import { ConfirmButton, EmptyState, StateGate } from "../components/states";
import { WhereChip } from "../components/WherePanel";
import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { ChevronDown, Globe, KeyRound, Loader2, Pencil, Plus, Terminal, Trash2, Zap } from "lucide-react";
import { api, type Headless, type Server, type TestResult } from "../lib/api";
import { useRemoveServer, useServers, useScopes, useSetServerHeadless } from "../lib/queries";
import { cn, joinCommand } from "../lib/util";
import { Button, PageHeader, Segmented } from "../components/ui";
import { pageSpacing, pageWidth } from "../lib/pageLayout";
import { ServerSheet } from "./ServerSheet";

export function ServersPage() {
  const servers = useServers();
  const [params, setParams] = useSearchParams();
  const [editing, setEditing] = useState<Server | "new" | null>(null);

  // ⌘K "Add MCP server" lands here with ?add=1.
  useEffect(() => {
    if (params.get("add")) {
      setEditing("new");
      setParams({}, { replace: true });
    }
  }, [params, setParams]);

  return (
    <main className="min-w-0 flex-1 overflow-y-auto bg-panel">
      <div className={cn(pageSpacing.body, pageWidth.narrow)}>
        <PageHeader
          title="MCP servers"
          description="Register a server once and every agent can use it through agent-hub. Servers start on first use and stop after five idle minutes. Each one also says what headless room agents may do with it."
          actions={
            <Button variant="primary" disabled={!servers.data} onClick={() => setEditing("new")}>
              <Plus size={14} /> Add server
            </Button>
          }
        />

        <StateGate query={servers} what="MCP servers">
          <NewServerDefault />

          <div
            className={cn(
              "mt-4 flex flex-col",
              !!servers.data?.length && "overflow-hidden rounded-2xl border border-line bg-bg",
            )}
          >
            {servers.data?.length === 0 && (
              <EmptyState
                title="No servers yet"
                hint="Add an HTTP server by URL or a local server by command."
                action={
                  <Button variant="primary" onClick={() => setEditing("new")}>
                    <Plus size={14} /> Add your first server
                  </Button>
                }
              />
            )}
            <AnimatePresence initial={false}>
              {servers.data?.map((s) => (
                <ServerCard key={s.name} server={s} onEdit={() => setEditing(s)} />
              ))}
            </AnimatePresence>
          </div>
        </StateGate>
      </div>

      <ServerSheet
        open={editing !== null}
        server={editing === "new" ? null : editing}
        onClose={() => setEditing(null)}
      />
    </main>
  );
}

function ServerCard({ server: s, onEdit }: { server: Server; onEdit: () => void }) {
  const scopes = useScopes();
  const remove = useRemoveServer();
  const setHeadless = useSetServerHeadless();
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<TestResult | null>(null);
  const [open, setOpen] = useState(false);

  const target = s.transport === "http" ? s.url : joinCommand([s.command, ...s.args]);
  const secrets = [...s.env_keys, ...s.header_keys];

  const test = async () => {
    setTesting(true);
    setOpen(true);
    try {
      setResult(await api.testServer(s.name));
    } catch (e) {
      setResult({ ok: false, error: e instanceof Error ? e.message : String(e) });
    } finally {
      setTesting(false);
    }
  };

  const onRemove = () => {
    remove.mutate(s.name, {
      onSuccess: () => toast(`Removed ${s.name}`),
      onError: (e) => toast.error("Couldn’t remove", { description: e.message }),
    });
  };

  return (
    <motion.div
      layout
      initial={{ opacity: 0, y: 8 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, scale: 0.98 }}
      transition={{ type: "spring", bounce: 0, duration: 0.35 }}
      className={cn(
        "group overflow-hidden border-b border-line transition-colors last:border-b-0 hover:bg-hover/40",
        !s.enabled && "opacity-60",
      )}
    >
      <div className="flex flex-wrap items-start gap-3 px-4 py-3.5">
        <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-line bg-panel text-ink-2">
          {s.transport === "http" ? <Globe size={15} /> : <Terminal size={15} />}
        </div>
        <div className="min-w-0 flex-1 basis-[220px]">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            <span className="text-[14px] font-semibold">{s.name}</span>
            <span className="rounded-md bg-raised px-1.5 py-0.5 font-mono text-[10.5px] font-medium text-ink-3 uppercase">
              {s.transport === "http" ? "http" : "command"}
            </span>
            <Status server={s} />
            <WhereChip folders={scopes.data?.scopes[`server/${s.name}`]} />
          </div>
          {s.description && <p className="mt-0.5 text-body text-ink-2">{s.description}</p>}
          <p className="mt-1.5 truncate font-mono text-meta text-ink-3" title={target}>
            {target}
          </p>
          {secrets.length > 0 && (
            <div className="mt-1.5 flex flex-wrap gap-1.5">
              {secrets.map((k) => (
                <span
                  key={k}
                  className="flex items-center gap-1 rounded-md bg-raised px-1.5 py-0.5 font-mono text-micro text-ink-2"
                >
                  <KeyRound size={10} className="text-ink-3" /> {k}
                </span>
              ))}
            </div>
          )}
          <div className="mt-2.5 flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
            <span className="text-meta text-ink-3">Headless room agents</span>
            <fieldset disabled={setHeadless.isPending} className="min-w-0 disabled:opacity-60">
              <Segmented<Headless>
                value={s.headless}
                options={headlessOptions}
                onChange={(headless) =>
                  setHeadless.mutate(
                    { name: s.name, headless },
                    { onError: (e) => toast.error("Couldn’t change it", { description: e.message }) },
                  )
                }
              />
            </fieldset>
          </div>
        </div>
        <div className="ml-auto flex shrink-0 items-center gap-1">
          <Button size="sm" onClick={test} disabled={testing || !s.enabled}>
            {testing ? <Loader2 size={14} className="animate-spin" /> : <Zap size={14} />} Test
          </Button>
          <Button size="sm" variant="ghost" onClick={onEdit} title="Edit">
            <Pencil size={14} />
          </Button>
          <ConfirmButton
            onConfirm={onRemove}
            disabled={remove.isPending}
            label=""
            aria-label={`Remove ${s.name}`}
            confirmLabel="Remove?"
            icon={<Trash2 size={14} />}
          />
        </div>
      </div>

      <AnimatePresence initial={false}>
        {open && (result || testing) && (
          <motion.div
            initial={{ height: 0 }}
            animate={{ height: "auto" }}
            exit={{ height: 0 }}
            transition={{ type: "spring", bounce: 0, duration: 0.35 }}
            className="overflow-hidden"
          >
            <div className="border-t border-line bg-panel/60 px-4 py-3.5">
              {testing && !result && (
                <p className="flex items-center gap-2 text-body text-ink-3">
                  <Loader2 size={13} className="animate-spin" /> Connecting… a command server may take a moment on first
                  start.
                </p>
              )}
              {result && !result.ok && (
                <p className="font-mono text-meta leading-relaxed whitespace-pre-wrap text-danger">{result.error}</p>
              )}
              {result?.ok && (
                <>
                  <button
                    onClick={() => setOpen(false)}
                    className="mb-3 flex items-center gap-1.5 text-meta font-medium text-ok"
                  >
                    Connected in {result.ms} ms · {result.tools.length} tools
                    <ChevronDown size={13} className="rotate-180 text-ink-3" />
                  </button>
                  <div className="grid gap-x-6 gap-y-2.5 sm:grid-cols-2">
                    {result.tools.map((t) => (
                      <div key={t.name} className="min-w-0">
                        <p className="truncate font-mono text-meta font-medium text-ink">{t.name}</p>
                        <p className="line-clamp-2 text-meta leading-snug text-ink-3">{t.description}</p>
                      </div>
                    ))}
                  </div>
                </>
              )}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </motion.div>
  );
}

/** What a server added from now on lets headless room agents do; each server's own setting is below it. */
function NewServerDefault() {
  const qc = useQueryClient();
  const defaults = useQuery({ queryKey: ["server-defaults"], queryFn: api.serverDefaults });
  const save = useMutation({
    mutationFn: (headless: Headless) => api.setServerDefaults(headless),
    onSuccess: (d) => qc.setQueryData(["server-defaults"], d),
    onError: (e) => toast.error("Couldn’t change it", { description: e.message }),
  });
  return (
    <StateGate query={defaults} what="server defaults" rows={1}>
      {defaults.data && (
        <div className="mt-8 flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
          <span className="text-meta text-ink-2">New servers let headless agents</span>
          <fieldset disabled={save.isPending} className="min-w-0 disabled:opacity-60">
            <Segmented<Headless>
              value={defaults.data.headless}
              options={headlessOptions}
              onChange={(h) => save.mutate(h)}
            />
          </fieldset>
        </div>
      )}
    </StateGate>
  );
}

const headlessOptions: { value: Headless; label: string; title: string }[] = [
  { value: "off", label: "Off", title: "Headless agents can't see or call this server" },
  { value: "ask", label: "Ask me", title: "Each call waits in its room until you approve it" },
  { value: "allow", label: "Allow", title: "Headless agents call it without asking" },
];

function Status({ server }: { server: Server }) {
  if (!server.enabled) return <span className="text-meta text-ink-3">Disabled</span>;
  return (
    <span
      className="flex items-center gap-1.5 text-meta text-ink-3"
      title={server.connected ? "Running now" : "Starts on first use"}
    >
      <span className={cn("size-1.5 rounded-full", server.connected ? "bg-ok" : "bg-ink-3/50")} />
      {server.connected ? "Running" : "Idle"}
    </span>
  );
}

import { WherePanel } from "../components/WherePanel";
import { useEffect, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { AnimatePresence, motion } from "motion/react";
import { toast } from "sonner";
import { Globe, KeyRound, Plus, Terminal, X } from "lucide-react";
import type { Server, ServerInput } from "../lib/api";
import { usePutServer, useScopes } from "../lib/queries";
import { cn, joinCommand, parseCommand } from "../lib/util";
import { Button, Segmented, Switch } from "../components/ui";

/** One secret row. `stored` means the server keeps a value the UI never saw. */
type SecretRow = { key: string; value: string; stored: boolean };

type Form = {
  name: string;
  description: string;
  transport: "http" | "stdio";
  url: string;
  commandLine: string;
  secrets: SecretRow[];
  enabled: boolean;
};

function formFor(s: Server | null): Form {
  if (!s) return { name: "", description: "", transport: "http", url: "", commandLine: "", secrets: [], enabled: true };
  const keys = s.transport === "http" ? s.header_keys : s.env_keys;
  return {
    name: s.name,
    description: s.description,
    transport: s.transport,
    url: s.url,
    commandLine: s.command ? joinCommand([s.command, ...s.args]) : "",
    secrets: keys.map((key) => ({ key, value: "", stored: true })),
    enabled: s.enabled,
  };
}

const field =
  "h-9.5 w-full rounded-lg border border-line bg-bg px-3 text-body text-ink shadow-soft outline-none transition-colors placeholder:text-ink-3 focus:border-accent/70 focus:ring-3 focus:ring-accent-soft";

function Label({ children, hint }: { children: React.ReactNode; hint?: string }) {
  return (
    <div className="mb-1.5 flex items-baseline justify-between">
      <span className="text-meta font-medium text-ink">{children}</span>
      {hint && <span className="text-meta text-ink-3">{hint}</span>}
    </div>
  );
}

export function ServerSheet({ open, server, onClose }: { open: boolean; server: Server | null; onClose: () => void }) {
  const scopes = useScopes();
  const [form, setForm] = useState<Form>(() => formFor(server));
  const put = usePutServer();
  const isNew = !server;

  useEffect(() => {
    if (open) setForm(formFor(server));
  }, [open, server]);

  const set = (patch: Partial<Form>) => setForm((f) => ({ ...f, ...patch }));
  const setSecret = (i: number, patch: Partial<SecretRow>) =>
    set({ secrets: form.secrets.map((r, j) => (j === i ? { ...r, ...patch } : r)) });

  const words = parseCommand(form.commandLine);
  const nameOk = /^[a-z][a-z0-9_-]{0,39}$/.test(form.name);
  const targetOk = form.transport === "http" ? /^https?:\/\/\S+$/.test(form.url.trim()) : words.length > 0;
  const canSave = nameOk && targetOk && !put.isPending;

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!canSave) return;
    const secrets: Record<string, string | null> = {};
    for (const r of form.secrets) {
      if (r.key.trim()) secrets[r.key.trim()] = r.stored && r.value === "" ? null : r.value;
    }
    const input: ServerInput = {
      description: form.description.trim(),
      transport: form.transport,
      url: form.transport === "http" ? form.url.trim() : "",
      command: form.transport === "stdio" ? words[0] : "",
      args: form.transport === "stdio" ? words.slice(1) : [],
      env: form.transport === "stdio" ? secrets : {},
      headers: form.transport === "http" ? secrets : {},
      enabled: form.enabled,
    };
    put.mutate(
      { name: form.name, input },
      {
        onSuccess: () => {
          toast.success(isNew ? `Added ${form.name}` : `Saved ${form.name}`, {
            description: isNew ? "Agents can reach it now. Use Test to check the connection." : undefined,
          });
          onClose();
        },
        onError: (err) => toast.error("Couldn’t save", { description: err.message }),
      },
    );
  };

  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && onClose()}>
      <AnimatePresence>
        {open && (
          <Dialog.Portal forceMount>
            <Dialog.Overlay asChild>
              <motion.div
                className="fixed inset-0 z-40 bg-black/20 dark:bg-black/50"
                initial={{ opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={{ opacity: 0 }}
              />
            </Dialog.Overlay>
            <Dialog.Content asChild aria-describedby={undefined}>
              <motion.form
                onSubmit={submit}
                initial={{ x: "100%" }}
                animate={{ x: 0 }}
                exit={{ x: "100%" }}
                transition={{ type: "spring", bounce: 0, duration: 0.4 }}
                className="fixed inset-y-2 right-2 z-50 flex w-[min(480px,calc(100vw-16px))] flex-col overflow-hidden rounded-2xl bg-panel shadow-float"
              >
                <div className="flex items-center justify-between border-b border-line px-6 py-4">
                  <Dialog.Title className="text-[16px] font-semibold">
                    {isNew ? "Add MCP server" : `Edit ${server.name}`}
                  </Dialog.Title>
                  <Dialog.Close className="rounded-md p-1.5 text-ink-3 hover:bg-hover hover:text-ink">
                    <X size={16} />
                  </Dialog.Close>
                </div>

                <div className="flex flex-1 flex-col gap-5 overflow-y-auto px-6 py-5">
                  <div>
                    <Label hint="lowercase, digits, - and _">Name</Label>
                    <input
                      value={form.name}
                      onChange={(e) => set({ name: e.target.value.toLowerCase() })}
                      disabled={!isNew}
                      autoFocus={isNew}
                      placeholder="e.g. github"
                      className={cn(field, "font-mono", !isNew && "opacity-60")}
                    />
                    {form.name && !nameOk && (
                      <p className="mt-1 text-meta text-danger">Start with a letter; use a–z, 0–9, - and _.</p>
                    )}
                  </div>

                  <div>
                    <Label hint="agents see this">Description</Label>
                    <input
                      value={form.description}
                      onChange={(e) => set({ description: e.target.value })}
                      placeholder="What it’s for, so agents know when to use it"
                      className={field}
                    />
                  </div>

                  <div>
                    <Label>Connection</Label>
                    <Segmented<"http" | "stdio">
                      value={form.transport}
                      onChange={(transport) => set({ transport })}
                      options={[
                        {
                          value: "http",
                          label: (
                            <>
                              <Globe size={13} /> HTTP URL
                            </>
                          ),
                        },
                        {
                          value: "stdio",
                          label: (
                            <>
                              <Terminal size={13} /> Command
                            </>
                          ),
                        },
                      ]}
                    />
                    <div className="mt-3">
                      {form.transport === "http" ? (
                        <input
                          value={form.url}
                          onChange={(e) => set({ url: e.target.value })}
                          placeholder="http://localhost:8860/mcp"
                          className={cn(field, "font-mono text-body")}
                        />
                      ) : (
                        <>
                          <input
                            value={form.commandLine}
                            onChange={(e) => set({ commandLine: e.target.value })}
                            placeholder="npx -y @modelcontextprotocol/server-everything"
                            className={cn(field, "font-mono text-body")}
                          />
                          {words.length > 0 && (
                            <div className="mt-2 flex flex-wrap gap-1">
                              {words.map((w, i) => (
                                <span
                                  key={i}
                                  className={cn(
                                    "rounded-md px-1.5 py-0.5 font-mono text-micro",
                                    i === 0 ? "bg-accent-soft text-accent-ink" : "bg-raised text-ink-2",
                                  )}
                                >
                                  {w}
                                </span>
                              ))}
                            </div>
                          )}
                        </>
                      )}
                    </div>
                  </div>

                  <div>
                    <Label hint="for a secret, use {{vault:NAME}} from the Vault">
                      {form.transport === "http" ? "Headers" : "Environment variables"}
                    </Label>
                    <div className="flex flex-col gap-2">
                      <AnimatePresence initial={false}>
                        {form.secrets.map((r, i) => (
                          <motion.div
                            key={i}
                            initial={{ opacity: 0, height: 0 }}
                            animate={{ opacity: 1, height: "auto" }}
                            exit={{ opacity: 0, height: 0 }}
                            className="flex items-center gap-2"
                          >
                            <input
                              value={r.key}
                              onChange={(e) => setSecret(i, { key: e.target.value })}
                              placeholder={form.transport === "http" ? "Authorization" : "API_KEY"}
                              disabled={r.stored}
                              className={cn(field, "w-[42%] font-mono text-meta", r.stored && "opacity-70")}
                            />
                            <input
                              type={r.value.trimStart().startsWith("{{") ? "text" : "password"}
                              value={r.value}
                              onChange={(e) => setSecret(i, { value: e.target.value })}
                              placeholder={r.stored ? "•••••• unchanged" : "value"}
                              className={cn(field, "flex-1 font-mono text-meta")}
                            />
                            <button
                              type="button"
                              onClick={() => set({ secrets: form.secrets.filter((_, j) => j !== i) })}
                              className="rounded-md p-1.5 text-ink-3 hover:bg-hover hover:text-danger"
                              title="Remove"
                            >
                              <X size={14} />
                            </button>
                          </motion.div>
                        ))}
                      </AnimatePresence>
                      <button
                        type="button"
                        onClick={() => set({ secrets: [...form.secrets, { key: "", value: "", stored: false }] })}
                        className="flex h-8.5 items-center gap-1.5 self-start rounded-lg px-2 text-meta font-medium text-ink-2 hover:bg-hover hover:text-ink"
                      >
                        <Plus size={13} /> Add {form.transport === "http" ? "header" : "variable"}
                      </button>
                    </div>
                    <p className="mt-2 flex items-start gap-1.5 text-meta leading-relaxed text-ink-3">
                      <KeyRound size={11} className="mt-0.5 shrink-0" />
                      Never sent to agents. Put secrets in the Vault and refer to them as {"{{vault:NAME}}"}.
                    </p>
                  </div>

                  <label className="flex cursor-pointer items-center justify-between rounded-xl border border-line px-4 py-3">
                    <span>
                      <span className="block text-body font-medium">Enabled</span>
                      <span className="block text-meta text-ink-3">Disabled servers are hidden from agents.</span>
                    </span>
                    <Switch checked={form.enabled} onChange={(v) => set({ enabled: v })} />
                  </label>

                  {!isNew && (
                    <div>
                      <Label>Where it works</Label>
                      <WherePanel
                        kind="server"
                        name={server.name}
                        folders={scopes.data?.scopes[`server/${server.name}`] ?? []}
                      />
                    </div>
                  )}
                </div>

                <div className="flex justify-end gap-2 border-t border-line px-6 py-4">
                  <Button type="button" variant="ghost" onClick={onClose}>
                    Cancel
                  </Button>
                  <Button type="submit" variant="primary" disabled={!canSave}>
                    {put.isPending ? "Saving…" : isNew ? "Add server" : "Save"}
                  </Button>
                </div>
              </motion.form>
            </Dialog.Content>
          </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
}

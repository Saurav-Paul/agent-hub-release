import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router";
import { Check, Plus } from "lucide-react";
import { Sheet } from "../components/Sheet";
import { Button } from "../components/ui";
import { api, type AgentKind, type HostedTerminal } from "../lib/api";
import { keys, useProjects } from "../lib/queries";
import { cn, tilde } from "../lib/util";
import { Field, field } from "./RoomAgents";
import { kindInfo } from "./roomLook";

export function NewSession({ folders }: { folders: string[] }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="primary" className="min-h-10" onClick={() => setOpen(true)}>
        <Plus size={16} /> New session
      </Button>
      {open && <SessionForm folders={folders} onClose={() => setOpen(false)} />}
    </>
  );
}

function SessionForm({ folders, onClose }: { folders: string[]; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const projects = useProjects();
  const [kind, setKind] = useState<AgentKind>("claude");
  const [cwd, setCwd] = useState("");
  const [title, setTitle] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const paths = [...new Set([...(projects.data ?? []).flatMap((p) => p.folders ?? []), ...folders])].filter(
    (p) =>
      p.startsWith("/") &&
      p !== cwd &&
      (p.toLowerCase().includes(cwd.toLowerCase()) || tilde(p).toLowerCase().includes(cwd.toLowerCase())),
  );
  async function start() {
    if (pending || !cwd.trim()) return;
    setPending(true);
    setError("");
    try {
      const session = await api.openTerminal({ kind, cwd: cwd.trim(), title: title.trim() || undefined });
      qc.setQueryData<HostedTerminal[]>(keys.terminals, (list = []) => [
        session,
        ...list.filter((t) => t.id !== session.id),
      ]);
      void qc.invalidateQueries({ queryKey: keys.terminals });
      onClose();
      navigate(`/agents/term/${encodeURIComponent(session.id)}`);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn’t start a session.");
      setPending(false);
    }
  }
  return (
    <Sheet
      open
      title="New session"
      subtitle="Start an agent on the host computer."
      width={460}
      onClose={() => {
        if (!pending) onClose();
      }}
      footer={
        <>
          <Button variant="ghost" disabled={pending} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" className="min-h-10" disabled={pending || !cwd.trim()} onClick={start}>
            {pending ? "Starting…" : "Start session"}
          </Button>
        </>
      }
    >
      <fieldset disabled={pending} className="flex min-w-0 flex-col gap-5 p-5">
        <legend className="sr-only">Session settings</legend>
        <div className="grid grid-cols-2 gap-2">
          {(["claude", "codex"] as const).map((k) => (
            <button
              type="button"
              key={k}
              aria-pressed={kind === k}
              onClick={() => setKind(k)}
              className={cn(
                "flex min-h-11 items-center justify-center gap-1 rounded-lg border px-1 text-body font-medium",
                kind === k ? "border-accent bg-accent-soft text-accent-ink" : "border-line-strong hover:bg-hover",
              )}
            >
              {kind === k && <Check size={14} />} {kindInfo[k].label}
            </button>
          ))}
        </div>
        <div>
          <Field label="Folder" hint="Use the full path of a folder inside your home directory.">
            <input
              className={cn(field, "min-h-11 text-base!")}
              value={cwd}
              onChange={(e) => setCwd(e.target.value)}
              spellCheck={false}
              autoCapitalize="none"
              autoCorrect="off"
              autoComplete="off"
              placeholder="/path/to/project"
            />
          </Field>
          {!!paths.length && (
            <div className="mt-2 max-h-36 overflow-y-auto rounded-lg border border-line">
              {paths.map((path) => (
                <button
                  type="button"
                  key={path}
                  onClick={() => setCwd(path)}
                  className="block min-h-10 w-full px-3 py-1 text-left font-mono text-xs wrap-anywhere text-ink-2 hover:bg-hover"
                >
                  {tilde(path)}
                </button>
              ))}
            </div>
          )}
        </div>
        <Field label="Title (optional)">
          <input
            className={cn(field, "min-h-11 text-base!")}
            maxLength={120}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="Defaults to the folder name"
          />
        </Field>
        {error && (
          <p role="alert" className="text-sm wrap-anywhere text-danger">
            {error}
          </p>
        )}
      </fieldset>
    </Sheet>
  );
}

import { useEffect, useReducer, useRef, useState } from "react";
import { api, type AgentLogEntry } from "./api";
import { useVisible } from "./visibility";

/** Fetched in pieces with after, and followed while a turn runs. */
export function useAgentLog(roomId: string, name: string) {
  const [entries, setEntries] = useState<AgentLogEntry[]>([]);
  const [running, setRunning] = useState<boolean>();
  const [error, setError] = useState("");
  const [revision, refresh] = useReducer((n: number) => n + 1, 0);
  // The last n we hold, kept while the window is hidden so polling resumes where it stopped.
  // Each consumer is mounted per member.
  const after = useRef(0);
  const visible = useVisible();

  useEffect(() => {
    if (!visible) return; // hidden: no polling; one pull on return catches up
    let stop = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const pull = async () => {
      try {
        const log = await api.agentLog(roomId, name, after.current);
        if (stop) return;
        // after is the last n we hold, as the contract says.
        if (log.entries.length) {
          after.current = log.entries[log.entries.length - 1].n;
          setEntries((e) => [...e, ...log.entries]);
        }
        setRunning(log.running);
        setError("");
        // While a turn runs, follow it; when idle, look again now and then for a new turn.
        timer = setTimeout(pull, log.entries.length === 500 ? 0 : log.running ? 1500 : 5000);
      } catch (e) {
        if (stop) return;
        setError((e as Error).message);
        timer = setTimeout(pull, 5000);
      }
    };
    pull();
    return () => {
      stop = true;
      clearTimeout(timer);
    };
  }, [roomId, name, visible, revision]);

  return { entries, running, error, refresh };
}

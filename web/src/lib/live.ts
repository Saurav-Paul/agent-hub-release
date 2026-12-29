import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { useVisible } from "./visibility";
import { core, coreFetch, streamURL } from "./core";
import type { HubEvent } from "./api";
import { markNotificationsRead, notificationTarget, prepareSound, signalNotification } from "./notifications";
import { acknowledgeBanner, usePushClicks } from "./push";
import { keys } from "./queries";
import { sourceInfo } from "./util";
import { showNotification, showsNotifications } from "./desktopNotify";

// The core sends one JSON data line per event. EventSource cannot attach
// a bearer header, so keyed clients read the stream with fetch instead.
function authenticatedEvents(path: string) {
  const controller = new AbortController();
  const { signal } = controller;
  let retry: ReturnType<typeof setTimeout> | undefined;
  const stream = {
    onopen: null as (() => void) | null,
    onmessage: null as ((e: MessageEvent) => void) | null,
    onerror: null as (() => void) | null,
    close: () => {
      controller.abort();
      clearTimeout(retry);
    },
  };
  const connect = async () => {
    try {
      const res = await coreFetch(path, { signal, redirect: "error", cache: "no-store" });
      if (res.status === 401) {
        stream.onerror?.();
        toast.error("Access key expired. Reload to enter the new key.", { duration: Infinity });
        return;
      }
      if (!res.ok || !res.body) throw new Error("Event stream unavailable");
      stream.onopen?.();
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
      let pending = "";
      while (!signal.aborted) {
        const { value, done } = await reader.read();
        if (done) break;
        const lines = (pending + value).split("\n");
        pending = lines.pop()!;
        for (const line of lines)
          if (line.startsWith("data: ")) stream.onmessage?.(new MessageEvent("message", { data: line.slice(6) }));
      }
    } catch {
      /* Network loss and a restarting core both need a reconnect. */
    }
    if (!signal.aborted) {
      stream.onerror?.();
      retry = setTimeout(connect, 3000);
    }
  };
  void connect();
  return stream;
}

type Listener = (e: HubEvent) => void;
const listeners = new Set<Listener>();

/** Other components (the open note) can react to changes as they arrive. */
export function onHubEvent(fn: Listener): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

/**
 * Keeps every cached query in step with changes made anywhere — this window,
 * Claude, Codex — over the server's event stream. Returns whether the stream
 * is connected. EventSource reconnects by itself after a drop.
 */
export function useLiveEvents(openNote: (slug: string) => void, openSuggestions: () => void): boolean {
  const qc = useQueryClient();
  const navigate = useNavigate();
  usePushClicks();
  const shown = useVisible();
  // The desktop app keeps listening while hidden, for the notifications only:
  // other changes wait for one refresh when the window shows again.
  const visible = shown || showsNotifications;
  const [live, setLive] = useState(false);
  const hidden = useRef(!shown);
  const missed = useRef(false);
  useEffect(() => {
    hidden.current = !shown;
    if (shown && missed.current) {
      missed.current = false;
      qc.invalidateQueries({}, { cancelRefetch: false });
    }
  }, [shown, qc]);

  useEffect(() => {
    if (!visible) return;
    const path = showsNotifications ? "/api/events?notifier=desktop" : "/api/events";
    const es = core.key ? authenticatedEvents(path) : new EventSource(streamURL(path));
    window.addEventListener("pointerdown", prepareSound, { once: true });
    window.addEventListener("keydown", prepareSound, { once: true });
    // A scheduled result arrives just before its notification. Update its toast
    // in place, keeping the deep link and supporting cores with only room.result.
    const results = new Map<string, { id: string | number; target: string; label: string }>();
    const resultKey = (e: HubEvent) => JSON.stringify([e.key, e.title, e.subtitle]);
    let activityTimer: ReturnType<typeof setTimeout> | undefined;
    es.onopen = () => {
      setLive(true);
      // Catch up on anything missed while disconnected.
      qc.invalidateQueries({}, { cancelRefetch: false });
    };
    es.onerror = () => setLive(false);
    es.onmessage = (msg: MessageEvent) => {
      const e = JSON.parse(msg.data) as HubEvent;
      if (e.type === "notify" || e.type === "notifications.read") {
        void qc.invalidateQueries({ queryKey: ["notifications"] });
        // Held during quiet hours: it waits in the bell, with no banner or sound.
        if (e.type === "notify" && !e.quiet) {
          const result = results.get(resultKey(e));
          results.delete(resultKey(e));
          void showNotification(e).then((claimed) => {
            if (claimed) return;
            const target = result?.target ?? (e.key ? notificationTarget(e.key, e.message) : undefined);
            toast(e.title || "agent-hub", {
              id: result?.id,
              className: "[overflow-wrap:anywhere]",
              description: [e.subtitle, e.body].filter(Boolean).join(" · "),
              duration: 12000,
              action: target
                ? {
                    label: result?.label ?? "View",
                    onClick: () => {
                      if (e.notification_id) void markNotificationsRead(qc, [e.notification_id]);
                      navigate(target);
                    },
                  }
                : undefined,
            });
            if (e.notification_id) acknowledgeBanner(e.notification_id);
            signalNotification();
          });
        }
        return;
      }
      if (hidden.current) {
        missed.current = true;
        return;
      }
      listeners.forEach((fn) => fn(e));
      if (e.type.startsWith("note.")) {
        qc.invalidateQueries({ queryKey: ["cleanup"] });
        qc.invalidateQueries({ queryKey: ["notes"] });
        qc.invalidateQueries({ queryKey: keys.tags });
        qc.invalidateQueries({ queryKey: keys.areas });
        if (e.key) qc.invalidateQueries({ queryKey: ["note", e.key] });
        qc.invalidateQueries({ queryKey: ["search"] });
        qc.invalidateQueries({ queryKey: ["graph"] });
        qc.invalidateQueries({ queryKey: ["note-links"] });
        if (e.source && e.source !== "web" && e.type === "note.saved") {
          const who = sourceInfo(e.source).label;
          toast(`${who} saved a note`, {
            description: e.title,
            action: { label: "Open", onClick: () => openNote(e.key) },
          });
        }
      } else if (e.type.startsWith("library.")) {
        qc.invalidateQueries({ queryKey: ["library"] });
        qc.invalidateQueries({ queryKey: ["library-file"] });
        qc.invalidateQueries({ queryKey: ["history"] });
        qc.invalidateQueries({ queryKey: keys.proposals });
      } else if (e.type.startsWith("proposal.")) {
        qc.invalidateQueries({ queryKey: keys.proposals });
        qc.invalidateQueries({ queryKey: ["library"] });
        if (e.type === "proposal.created") {
          const [kind, name] = e.key.split("/");
          toast(`${sourceInfo(e.source).label} suggested an improvement`, {
            description: `${kind === "skill" ? "/" : ""}${name}: ${e.title ?? ""}`,
            action: { label: "Review", onClick: openSuggestions },
          });
        }
      } else if (e.type.startsWith("vault.")) {
        qc.invalidateQueries({ queryKey: ["vault"] });
        qc.invalidateQueries({ queryKey: ["servers"] });
        if (e.type === "vault.saved" && e.source && e.source !== "web") {
          toast(`${sourceInfo(e.source).label} ${e.title === "value" ? "stored a secret" : "added a vault entry"}`, {
            description: e.key,
          });
        }
      } else if (e.type.startsWith("capture.")) {
        qc.invalidateQueries({ queryKey: keys.captures });
        if (e.type === "capture.created") {
          toast(`${sourceInfo(e.source).label} suggests keeping something`, {
            description: e.title,
            action: { label: "Review", onClick: openSuggestions },
          });
        }
      } else if (e.type.startsWith("project.")) {
        if (!e.key) qc.invalidateQueries({ queryKey: ["cleanup"] });
        qc.invalidateQueries({ queryKey: keys.projects });
        qc.invalidateQueries({ queryKey: ["digest"] });
        // Refresh the task link in the room header without fetching the message history.
        qc.invalidateQueries({ queryKey: keys.rooms, predicate: (q) => q.queryKey.length === 2 });
      } else if (e.type.startsWith("terminal.")) {
        qc.invalidateQueries({ queryKey: keys.terminals });
      } else if (e.type === "assistant.updated") {
        qc.invalidateQueries({ queryKey: ["assistant"] });
      } else if (e.type === "room.result") {
        qc.invalidateQueries({ queryKey: ["digest"] });
        qc.invalidateQueries({ queryKey: ["inbox"] });
        qc.invalidateQueries({ queryKey: ["room-schedules"] });
        qc.invalidateQueries({ queryKey: keys.rooms });
        // Keep the link to the exact message for the paired notification.
        if (!showsNotifications) {
          const message = Number(e.id);
          const target = e.key ? `/rooms/${encodeURIComponent(e.key)}${message > 0 ? `#m-${message}` : ""}` : "/digest";
          const label = message > 0 ? "Open result" : e.key ? "Open room" : "Digest";
          const key = resultKey(e);
          const forget = () => {
            if (results.get(key)?.id === id) results.delete(key);
          };
          const id = toast(e.subtitle || "Scheduled room failed to start", {
            description: e.title,
            duration: 12000,
            action: { label, onClick: () => navigate(target) },
            onDismiss: forget,
            onAutoClose: forget,
          });
          results.set(key, { id, target, label });
        }
      } else if (e.type.startsWith("room.")) {
        qc.invalidateQueries({ queryKey: keys.rooms });
        qc.invalidateQueries({ queryKey: ["inbox"] });
      } else if (e.type === "usage.updated") {
        qc.invalidateQueries({ queryKey: keys.usage });
      } else if (e.type.startsWith("memory.")) {
        qc.invalidateQueries({ queryKey: ["memories"] });
        qc.invalidateQueries({ queryKey: keys.usage });
        if (e.type === "memory.saved" && e.title && e.source && e.source !== "web" && e.source !== "agent-hub") {
          toast(`${sourceInfo(e.source).label} remembered something`, { description: e.title });
        }
      } else if (e.type === "scope.saved") {
        qc.invalidateQueries({ queryKey: ["memories"] });
        qc.invalidateQueries({ queryKey: ["scopes"] });
        qc.invalidateQueries({ queryKey: ["library"] });
        qc.invalidateQueries({ queryKey: keys.servers });
        if (e.source && e.source !== "web") {
          toast(`${sourceInfo(e.source).label} changed where ${e.key.split("/")[1]} works`, {
            description: e.title || "Everywhere",
          });
        }
      } else if (e.type.startsWith("activity.")) {
        // Agents can make many calls a second: refresh the log at most once a second.
        if (!activityTimer) {
          activityTimer = setTimeout(() => {
            activityTimer = undefined;
            qc.invalidateQueries({ queryKey: ["activity"] });
          }, 1000);
        }
      } else if (e.type === "settings.saved") {
        qc.invalidateQueries({ queryKey: keys.settings });
      } else {
        qc.invalidateQueries({ queryKey: keys.servers });
      }
    };
    return () => {
      window.removeEventListener("pointerdown", prepareSound);
      window.removeEventListener("keydown", prepareSound);
      clearTimeout(activityTimer);
      es.onopen = es.onmessage = es.onerror = null;
      es.close();
    };
  }, [visible, qc, openNote, openSuggestions, navigate]);

  return shown && live;
}

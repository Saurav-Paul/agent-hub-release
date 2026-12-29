import { useEffect, useRef, useState, type RefObject } from "react";
import { toast } from "sonner";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { Button } from "../components/ui";
import { core, streamURL } from "../lib/core";
import { useVisible } from "../lib/visibility";

// xterm emits automatic replies through onData too. Match a whole reply,
// never a substring of a paste. Keep in sync with termhost.IsReply.
/* oxlint-disable no-control-regex */
const replies = [
  /^\x1b\[[?>=]?[\d;]*[cnR]$/, // device attributes, status and cursor position
  /^\x1b\[\??[\d;]*\$y$/, // mode
  /^\x1b\[[\d;]*t$/, // window size
  /^\x1b\[[IO]$/, // focus
  /^\x1b\]\d+;[^\x07\x1b]*(?:\x07|\x1b\\)$/, // colours
  /^\x1bP[^\x1b]*\x1b\\$/, // DCS
];
/* oxlint-enable no-control-regex */
const encoder = new TextEncoder();

export default function TerminalView({
  id,
  onReady,
  focusRef,
}: {
  id: string;
  onReady: (ready: boolean) => void;
  focusRef: RefObject<(() => void) | null>;
}) {
  const box = useRef<HTMLDivElement>(null);
  const visible = useVisible();
  const [state, setState] = useState<"connecting" | "live" | "offline">("connecting");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!visible) return;
    const container = box.current!;
    const term = new Terminal({
      disableStdin: true,
      linkHandler: { activate: () => {} },
      fontFamily: '"JetBrains Mono Variable", monospace',
      fontSize: 12,
      lineHeight: 1.15,
      scrollback: 3000,
      theme: { background: "#15151b", foreground: "#ededf0" },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(container);
    const textarea = term.textarea!;
    textarea.setAttribute("aria-label", "Terminal input");
    let active = true;
    let socket: WebSocket | undefined;
    let frame = 0;
    let pending = 0;
    let lastSize = "";
    let ready = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // On touchscreens a tap to read or scroll should not open the keyboard.
    // A mouse or trackpad can still focus the terminal directly.
    const touch = window.matchMedia("(any-pointer: coarse)");
    function pointerDown(e: PointerEvent) {
      if (ready && e.pointerType === "mouse") term.options.disableStdin = false;
    }
    function blur() {
      if (touch.matches) term.options.disableStdin = true;
    }
    container.addEventListener("pointerdown", pointerDown, true);
    textarea.addEventListener("blur", blur);
    focusRef.current = () => {
      if (!ready) return;
      term.options.disableStdin = false;
      term.focus();
    };
    term.onData((data) => {
      if (!active || !ready || socket?.readyState !== WebSocket.OPEN || document.activeElement !== textarea) return;
      if (!data || (data.startsWith("\x1b") && replies.some((reply) => reply.test(data)))) return;
      // Check the raw input and the JSON frame before sending any of it.
      const message = JSON.stringify({ type: "input", data });
      if (encoder.encode(data).length > 64 * 1024 || encoder.encode(message).length > 80 * 1024) {
        toast.error("Paste too large. Try a smaller selection.", { id: "terminal-paste", position: "top-center" });
        return;
      }
      socket.send(message);
    });
    function resize() {
      const size = fit.proposeDimensions();
      if (!size) return;
      const cols = Math.max(10, Math.min(500, size.cols));
      const rows = Math.max(3, Math.min(300, size.rows));
      const changed = cols !== term.cols || rows !== term.rows;
      if (changed) term.resize(cols, rows);
      const sizeFrame = JSON.stringify({ type: "resize", cols, rows });
      if (socket?.readyState === WebSocket.OPEN && sizeFrame !== lastSize) {
        lastSize = sizeFrame;
        socket.send(sizeFrame);
      }
    }
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(resize);
    });
    observer.observe(container);
    const offline = () => {
      if (!active) return;
      ready = false;
      // Keep focus so keys still in flight cannot trigger app shortcuts.
      term.options.disableStdin = true;
      clearTimeout(timer);
      onReady(false);
      setState("offline");
    };
    function connect() {
      if (!active) return;
      setState("connecting");
      try {
        const url = new URL(streamURL(`/api/terminals/${encodeURIComponent(id)}/view`), location.origin);
        url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
        const ws = new WebSocket(url, core.key ? ["agent-hub", "agent-hub." + core.key] : []);
        socket = ws;
        timer = setTimeout(() => {
          offline();
          ws.close();
        }, 15000);
        ws.binaryType = "arraybuffer";
        ws.onopen = resize;
        ws.onmessage = (e) => {
          if (!active || ws.readyState !== WebSocket.OPEN) return;
          // Disconnect a slow viewer rather than silently dropping bytes from a partial escape sequence.
          if (!(e.data instanceof ArrayBuffer) || pending + e.data.byteLength > 2 * 1024 * 1024) {
            offline();
            ws.close();
            return;
          }
          const data = new Uint8Array(e.data);
          pending += data.length;
          term.write(data, () => {
            pending -= data.length;
            if (active && !ready && ws.readyState === WebSocket.OPEN) {
              clearTimeout(timer);
              ready = true;
              term.options.disableStdin = touch.matches;
              setState("live");
              onReady(true);
            }
          });
        };
        ws.onerror = offline;
        ws.onclose = offline;
      } catch {
        offline();
      }
    }
    void document.fonts.ready.then(connect);
    return () => {
      active = false;
      focusRef.current = null;
      container.removeEventListener("pointerdown", pointerDown, true);
      textarea.removeEventListener("blur", blur);
      clearTimeout(timer);
      observer.disconnect();
      cancelAnimationFrame(frame);
      socket?.close();
      term.dispose();
      onReady(false);
    };
  }, [visible, id, attempt, onReady, focusRef]);
  return (
    <div className="relative min-h-0 flex-1 overflow-hidden bg-[#15151b] p-1.5 has-[textarea:focus:read-write]:inset-ring-2 has-[textarea:focus:read-write]:inset-ring-accent sm:p-3">
      <div ref={box} aria-label="Terminal output" className="h-full w-full" onKeyDown={(e) => e.stopPropagation()} />
      {state !== "live" && (
        <div
          role="status"
          className="absolute inset-0 flex flex-col items-center justify-center gap-2 bg-[#15151b]/85 text-sm text-on-accent"
        >
          {state === "offline" ? (
            <>
              View disconnected
              <Button
                onClick={() => {
                  setState("connecting");
                  setAttempt((n) => n + 1);
                }}
              >
                Reconnect
              </Button>
            </>
          ) : (
            "Connecting…"
          )}
        </div>
      )}
    </div>
  );
}

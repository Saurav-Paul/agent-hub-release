import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router";
import { ArrowRight, Copy, Loader2, MessagesSquare, Send, X } from "lucide-react";
import { toast } from "sonner";
import { api, type AgentKind, type AskDecision, type AskMessage, type AskOptions, type AskView } from "../lib/api";
import { cn, relTime } from "../lib/util";
import { copyText } from "../lib/clipboard";
import { sendKey, useGrow } from "../pages/useRoomReplies";
import { OpenInTerminalButton } from "../pages/RoomAgents";
import { Markdown } from "./Markdown";
import { Button } from "./ui";

const key = ["assistant"];
const fields = "h-8 min-w-0 rounded-lg border border-line bg-panel px-2 text-body touch:h-10";
const errorToast = (e: Error) => toast.error(e.message);

export function AgentPreferences({
  view,
  settings = false,
}: {
  view: AskOptions & Partial<AskView>;
  settings?: boolean;
}) {
  const qc = useQueryClient();
  const save = useMutation({
    mutationKey: key,
    mutationFn: api.askDefaults,
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
    onError: errorToast,
  });
  const member = view.room?.members[0];
  const kind = view.kind;
  if (!kind)
    return (
      <p role="status" className="border-b border-line px-4 py-3 text-body">
        {view.notice}
      </p>
    );
  return (
    <div className={settings ? "" : "shrink-0 border-b border-line px-4 py-3"}>
      <div className="flex flex-wrap items-end gap-3">
        <label className="flex flex-col gap-1 text-meta text-ink-2">
          Agent
          <select
            className={cn(fields, "text-ink")}
            value={kind}
            disabled={save.isPending}
            onChange={(e) => {
              const next = e.target.value as AgentKind;
              save.mutate({ kind: next, model: next === "claude" ? "sonnet" : "" });
            }}
          >
            {view.models.claude && <option value="claude">Claude</option>}
            {view.models.codex && <option value="codex">Codex</option>}
          </select>
        </label>
        <label className="flex min-w-0 flex-1 flex-col gap-1 text-meta text-ink-2">
          Model
          <select
            className={cn(fields, "text-ink")}
            value={view.model}
            disabled={save.isPending}
            onChange={(e) => save.mutate({ kind, model: e.target.value })}
          >
            {kind === "codex" && <option value="">Codex default</option>}
            {view.models[kind]?.map((m) => (
              <option key={m} value={m}>
                {kind === "claude" ? m[0].toUpperCase() + m.slice(1) : m}
              </option>
            ))}
          </select>
        </label>
        {view.room && member?.session && !member.running && !view.compacting && (
          <OpenInTerminalButton room={view.room} m={member} className="mb-1.5" />
        )}
      </div>
      <p className="mt-2 text-micro text-ink-3">{view.notice || "Saved for future turns."}</p>
    </div>
  );
}

const actionTitles: Record<string, string> = {
  create_room: "Create an empty room",
  add_task: "Add a to-do",
  one_off: "Schedule a one-off check",
  post_message: "Post as you",
};

// Display the server's frozen proposal as plain text, including its target.
// A decision sends only the id and choice, never reconstructed arguments.
function Proposal({ body }: { body: string }) {
  const { action, ...params } = JSON.parse(body);
  return (
    <>
      <h3 className="mb-2 font-semibold">{actionTitles[action]}</h3>
      <dl className="grid gap-2">
        {Object.entries(params).map(([field, value]) => (
          <div key={field}>
            <dt className="text-meta text-ink-3 capitalize">{field.replace("_", " ")}</dt>
            <dd className="whitespace-pre-wrap wrap-anywhere">{String(value)}</dd>
          </div>
        ))}
      </dl>
      {action === "one_off" && <p className="mt-2 text-meta">One read-only agent</p>}
      {action === "post_message" && (
        <p className="mt-2 text-meta">
          {params.reply_to ? "Goes to thread participants." : "Goes to everyone in the room."}
        </p>
      )}
    </>
  );
}

function Entry({ msg, follow }: { msg: AskMessage; follow: (path: string) => void }) {
  const qc = useQueryClient();
  const decision = useMutation({
    mutationFn: (d: AskDecision) => api.askDecide(msg.id, d),
    onError: errorToast,
    onSettled: () => qc.invalidateQueries({ queryKey: key }),
  });
  if (msg.kind === "summary") {
    return (
      <details className="border-y border-line py-2 text-meta text-ink-2">
        <summary className="cursor-pointer">Summarized · {relTime(msg.created_at)}</summary>
        <p className="mt-2 whitespace-pre-wrap wrap-anywhere">{msg.body}</p>
      </details>
    );
  }
  if (msg.kind === "navigate") {
    return (
      <button
        onClick={() => follow(msg.body)}
        className="flex items-center gap-2 text-left text-meta text-accent-ink wrap-anywhere"
      >
        <ArrowRight size={14} /> Open {msg.body}
      </button>
    );
  }
  const proposal = msg.kind === "proposal";
  const pending = proposal ? !msg.state : msg.state === "needs approval";
  const mine = msg.author === "manager";
  return (
    <article
      className={cn(
        "min-w-0 rounded-xl border px-3.5 py-3 text-body wrap-anywhere",
        pending ? "border-warn/60 bg-warn-soft" : mine ? "border-accent/25 bg-accent-soft" : "border-line bg-bg",
      )}
    >
      <div className="mb-2 flex flex-wrap items-center gap-2 text-meta text-ink-3">
        <span className="font-semibold text-ink">{mine ? "You" : proposal ? "Proposed action" : msg.author}</span>
        <span>{relTime(msg.created_at)}</span>
        {!pending && msg.state && <span className="font-medium text-ink-2 capitalize">{msg.state}</span>}
        <button
          className="ml-auto rounded p-1 hover:bg-hover touch:p-2"
          aria-label="Copy message"
          onClick={() => void copyText(msg.body, "Message copied")}
        >
          <Copy size={14} />
        </button>
      </div>
      {proposal ? <Proposal body={msg.body} /> : <Markdown source={msg.body} className="text-body leading-relaxed" />}
      {pending && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button
            size="sm"
            variant="primary"
            disabled={decision.isPending}
            onClick={() => decision.mutate(proposal ? "confirm" : "approve")}
          >
            {proposal ? "Confirm" : "Approve once"}
          </Button>
          <Button
            size="sm"
            disabled={decision.isPending}
            onClick={() => decision.mutate(proposal ? "cancel" : "decline")}
          >
            {proposal ? "Cancel" : "Decline"}
          </Button>
        </div>
      )}
    </article>
  );
}

export default function Assistant({ open, live, onClose }: { open: boolean; live: boolean; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [text, setText] = useState("");
  const input = useGrow(text);
  const scroll = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const request = useRef(0);
  const query = useQuery({
    queryKey: key,
    queryFn: api.assistant,
    staleTime: 0,
    enabled: open,
    retry: false,
    // Live events deliver replies. Keep a fallback when disconnected and detect CLI changes.
    refetchInterval: open ? (live ? 60_000 : 5000) : false,
  });
  const view = query.data;
  const member = view?.room?.members[0];
  const saving = useIsMutating({ mutationKey: key }) > 0;
  const sending = useMutation({
    mutationFn: api.ask,
    onSuccess: (msg, draft) => {
      request.current = msg.id;
      pinned.current = true;
      setText((s) => (s.trim() === draft ? "" : s));
      input.current?.focus();
    },
    onSettled: () => qc.invalidateQueries({ queryKey: key }),
    onError: errorToast,
  });
  function send() {
    if (view?.kind && text.trim() && !sending.isPending && !saving) sending.mutate(text.trim());
  }
  const follow = useCallback(
    (path: string) => {
      if (!/^\/[a-z][a-z0-9_/#?=\p{L}-]*$/iu.test(path) || path.startsWith("/api/")) return;
      onClose();
      navigate(path);
    },
    [onClose, navigate],
  );
  // An old navigation in history or a request on another device must
  // never redirect this tab. The drawer must still be open.
  useEffect(() => {
    if (!open) {
      request.current = 0;
      pinned.current = true;
      return;
    }
    if (!request.current) return;
    const target = view?.messages.find((m) => m.kind === "navigate" && m.reply_to === request.current);
    if (target) {
      request.current = 0;
      follow(target.body);
    }
  }, [open, view, sending.data, follow]);
  useLayoutEffect(() => {
    const box = scroll.current;
    if (box && pinned.current) box.scrollTop = box.scrollHeight;
  }, [open, view?.messages.length, member?.state]);

  return (
    <Dialog.Root open={open} onOpenChange={(v) => !v && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/25" />
        <Dialog.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => {
            if (input.current) {
              e.preventDefault();
              input.current.focus();
            }
          }}
          className="fixed inset-y-0 right-0 z-50 flex w-full flex-col overflow-hidden bg-panel shadow-float min-[521px]:w-[min(640px,95vw)] min-[521px]:border-l min-[521px]:border-line"
        >
          <header className="flex shrink-0 items-center gap-2 border-b border-line px-4 py-3">
            <MessagesSquare size={18} className="text-accent" />
            <Dialog.Title className="text-[16px] font-semibold">Ask</Dialog.Title>
            <Dialog.Close aria-label="Close Ask" className="ml-auto rounded-md p-1.5 hover:bg-hover touch:p-2">
              <X size={17} />
            </Dialog.Close>
          </header>
          {view && <AgentPreferences view={view} />}
          {query.isError && (
            <p role="alert" className="p-4 text-body">
              {query.error.message}{" "}
              <button className="underline" onClick={() => query.refetch()}>
                Retry
              </button>
            </p>
          )}
          <div
            ref={scroll}
            onScroll={(e) => {
              const box = e.currentTarget;
              pinned.current = box.scrollHeight - box.clientHeight - box.scrollTop < 80;
            }}
            onClick={(e) => {
              if (e.target instanceof Element && e.target.closest('a[href^="/"]')) onClose();
            }}
            className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain p-4"
          >
            {query.isPending && <p role="status">Loading chat…</p>}
            {view && !view.messages.length && (
              <div className="mx-auto mt-8 max-w-sm">
                <h2 className="mb-2 font-semibold">What would you like to do?</h2>
                <p className="mb-4 text-body text-ink-2">
                  Search across agent-hub, open a page or prepare an action for your approval.
                </p>
                {["What’s waiting for me?", "Find the room about…", "Create a task on…"].map((item) => (
                  <button
                    key={item}
                    className="mb-2 flex w-full items-center justify-between gap-2 rounded-lg border border-line px-3 py-2 text-left text-body hover:bg-hover"
                    onClick={() => {
                      setText(item.replace("…", " "));
                      input.current?.focus();
                    }}
                  >
                    {item} <ArrowRight size={14} />
                  </button>
                ))}
              </div>
            )}
            {view?.messages.map((msg) => (
              <Entry key={msg.id} msg={msg} follow={follow} />
            ))}
            {(member?.running || (view?.kind && member?.state === "queued") || view?.compacting) && (
              <p className="flex items-center gap-2 text-meta text-ink-2" role="status">
                <Loader2 className="animate-spin" size={14} />
                {view?.compacting ? "Summarizing…" : member?.running ? "Working…" : "Waiting for a free turn…"}
              </p>
            )}
            {member?.last_error && (
              <p role="alert" className="text-body text-warn">
                {member.last_error}
              </p>
            )}
          </div>
          <div className="shrink-0 border-t border-line p-4">
            <div className="flex items-end gap-2">
              <textarea
                ref={input}
                value={text}
                onChange={(e) => setText(e.target.value)}
                onKeyDown={(e) => sendKey(e, send)}
                rows={1}
                placeholder="Ask anything…"
                aria-label="Message Ask"
                className="min-h-10 min-w-0 flex-1 resize-none rounded-lg border border-line bg-panel px-3 py-2 text-body focus:border-accent"
              />
              <Button
                variant="primary"
                onClick={send}
                disabled={!view?.kind || !text.trim() || sending.isPending || saving}
              >
                <Send size={14} /> Send
              </Button>
            </div>
            <p className="mt-2 text-micro text-ink-3">
              After 30 minutes idle, Ask starts fresh with a summary and recent messages. Your history stays here.
            </p>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

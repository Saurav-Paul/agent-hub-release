import { useState } from "react";
import { sendKey, useGrow, useRoomDraft, useRoomPostError } from "./useRoomReplies";
import { useQueryClient } from "@tanstack/react-query";
import { Send } from "lucide-react";
import { toast } from "sonner";
import { api, type Room, type RoomMessage, type RoomReaction } from "../lib/api";
import { ImagePicker } from "../components/ImagePicker";
import { useImagePaste } from "../lib/images";
import { keys } from "../lib/queries";
import { cn } from "../lib/util";
import { Button } from "../components/ui";
import { labelOf } from "./roomLook";

/** A message waiting for the manager's approval: approve it, or ask for
 * changes and say which in its thread. */
export function ApprovalBox({
  room,
  m,
  onThread,
  onAnswered,
}: {
  room: Room;
  m: RoomMessage;
  onThread?: (root: number) => void;
  onAnswered: () => void;
}) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const limit = m.kind === "limit";
  const mark = (r: RoomReaction | "pause") => {
    setBusy(true);
    api
      .markMessage(room.id, m.id, r)
      .then(() => {
        void qc.invalidateQueries({ queryKey: keys.roomMessages(room.id) });
        onAnswered();
        if (!limit && r === "disagree") onThread?.(m.reply_to || m.id);
      })
      .catch((e: Error) => toast.error(e.message))
      .finally(() => setBusy(false));
  };
  return (
    <div className="mt-3 flex flex-wrap items-center gap-2 border-t border-warn/30 pt-2 text-meta">
      <span className="text-ink-3">
        {limit
          ? "Pause stops wake-ups until you write again."
          : labelOf(room, m.state_by || m.author) + " waits for your approval."}
      </span>
      <span className="ml-auto flex flex-wrap justify-end gap-1.5">
        {limit && (
          <Button onClick={() => mark("pause")} disabled={busy}>
            Pause
          </Button>
        )}
        <Button
          onClick={() => mark("disagree")}
          disabled={busy}
          title={limit ? "Ask for a final summary and stop" : "Ask for changes, and say which in its thread"}
        >
          {limit ? "Wrap up" : "Request changes"}
        </Button>
        <Button variant="primary" onClick={() => mark("approve")} disabled={busy}>
          {limit ? "Continue" : "Approve"}
        </Button>
      </span>
    </div>
  );
}

export function KindTag({ kind }: { kind: RoomMessage["kind"] }) {
  const style: Partial<Record<RoomMessage["kind"], string>> = {
    question: "bg-warn/15 text-warn",
    answer: "bg-accent-soft text-accent",
    done: "bg-ok/15 text-ok",
    review: "bg-codex/15 text-codex",
    plan: "bg-claude/15 text-claude",
  };
  return (
    <span
      className={cn(
        "rounded px-1.5 py-px text-[10.5px] font-medium tracking-wide uppercase",
        style[kind] ?? "bg-raised text-ink-2",
      )}
    >
      {kind}
    </span>
  );
}

/** Draft suggestions only. Sending still needs a separate tap. */
export function ReplySuggestions({ choose }: { choose: (text: string) => void }) {
  return (
    <div
      role="group"
      aria-label="Quick replies"
      className="hidden w-full items-center gap-1.5 max-sm:group-focus-within/reply:flex"
    >
      {["Do it", "Go", "Not now"].map((text) => (
        <button
          key={text}
          type="button"
          className="min-h-9 rounded-full border border-line bg-panel px-3 text-meta font-medium text-accent-ink active:bg-accent-soft"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => choose(text)}
        >
          {text}
        </button>
      ))}
    </div>
  );
}

/** A one-line box that writes to one member: an answer to its questions, or a message. */
export function QuickReply({
  room,
  to,
  kind,
  placeholder,
  label,
  onSent,
  autoFocus,
  replyTo,
  blocked,
}: {
  /** Keeps the draft but holds sending, until whoever renders it allows it. */
  blocked?: boolean;
  room: Room;
  /** "" with replyTo: the people in the thread. */
  to: string;
  replyTo?: number;
  kind: "message" | "answer";
  placeholder: string;
  label: string;
  onSent: () => void;
  autoFocus?: boolean;
}) {
  const postError = useRoomPostError(room.id);
  const [text, setText] = useRoomDraft<string>(room.id, JSON.stringify([kind, replyTo, to]), "");
  const [busy, setBusy] = useState(false);
  const ref = useGrow(text);
  const { pending, add, ...paste } = useImagePaste(ref, setText);
  const send = async () => {
    if (!text.trim() || busy || blocked || pending) return;
    const sent = text;
    setBusy(true);
    try {
      await api.postToRoom(room.id, sent, to ? [to] : [], kind, replyTo);
      // Anything typed while it was sending stays.
      setText((now) => (now === sent ? "" : now));
      onSent();
    } catch (e) {
      postError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="group/reply flex flex-wrap items-end gap-2">
      {!text && !busy && !pending && !blocked && (
        <ReplySuggestions
          choose={(value) => {
            setText(value);
            ref.current?.focus({ preventScroll: true });
          }}
        />
      )}
      <ImagePicker add={add} pending={pending} disabled={busy} />
      <textarea
        ref={ref}
        value={text}
        autoFocus={autoFocus && !window.matchMedia("(width < 40rem)").matches}
        onChange={(e) => setText(e.target.value)}
        {...paste}
        onKeyDown={(e) => sendKey(e, send)}
        rows={1}
        placeholder={placeholder}
        className="min-h-9 min-w-0 max-sm:max-h-[18dvh] flex-1 resize-none rounded-lg border border-line bg-panel px-3 py-2 text-body outline-none focus:border-accent"
      />
      <Button variant="primary" onClick={send} disabled={busy || blocked || pending || !text.trim()}>
        <Send size={13} /> {label}
      </Button>
    </div>
  );
}

/** Answers a waiting question in place: it goes to the asker as an answer. */
export function AnswerBox({
  room,
  q,
  clears,
  onSent,
}: {
  room: Room;
  q: RoomMessage;
  clears: number;
  onSent: () => void;
}) {
  return (
    <div className="mt-3 border-t border-warn/30 pt-3">
      {clears > 1 && (
        <p className="mb-1.5 text-meta text-warn">
          This answers {q.author}'s {clears} open questions.
        </p>
      )}
      <QuickReply
        room={room}
        to={q.author}
        replyTo={q.reply_to}
        kind="answer"
        placeholder={`Answer ${q.author}…`}
        label="Answer"
        onSent={onSent}
      />
    </div>
  );
}

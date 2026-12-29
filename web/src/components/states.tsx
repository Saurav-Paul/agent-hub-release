// Loading, empty and failed states, the same on every page. A failed load
// never falls through to an empty state: "No secrets yet" must mean there
// are none, not that the request failed.
import { useEffect, useRef, useState, type ReactNode } from "react";
import { cn } from "../lib/util";
import { LoadError } from "./ListPane";
import { Button } from "./ui";

/** A skeleton of a few rows, announced to screen readers. */
export function Loading({ what, rows = 3, className }: { what: string; rows?: number; className?: string }) {
  return (
    <div role="status" className={cn("loading-placeholder flex self-stretch flex-col gap-2.5 py-4", className)}>
      <span className="sr-only">Loading {what}…</span>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="h-9 animate-pulse rounded-lg bg-raised" style={{ opacity: 1 - i * 0.22 }} />
      ))}
    </div>
  );
}

/**
 * Nothing here yet. page: a centred block with a title, a hint and an action;
 * inline: one quiet line inside a section.
 */
export function EmptyState({
  title,
  hint,
  action,
  inline,
  className,
}: {
  title: ReactNode;
  hint?: ReactNode;
  action?: ReactNode;
  inline?: boolean;
  className?: string;
}) {
  if (inline) {
    return (
      <p className={cn("py-3 text-body text-ink-3", className)}>
        {title}
        {hint && <> {hint}</>}
      </p>
    );
  }
  return (
    <div
      className={cn(
        "flex min-w-0 flex-col items-center gap-1.5 px-4 py-8 text-center wrap-anywhere sm:py-12",
        className,
      )}
    >
      <p className="text-[15px] font-semibold text-ink">{title}</p>
      {hint && <p className="max-w-sm text-body leading-relaxed text-ink-2">{hint}</p>}
      {action && <div className="mt-3">{action}</div>}
    </div>
  );
}

type QueryLike = { isPending: boolean; isError: boolean; data?: unknown; refetch: () => unknown };

/**
 * Renders children once every query has data. While any is loading it shows
 * Loading; if one failed and has nothing to show, LoadError with a retry, so
 * a failure is never shown as an empty list. A query that failed a refresh
 * but still holds data keeps showing it.
 */
export function StateGate({
  query,
  what,
  rows,
  children,
}: {
  query: QueryLike | QueryLike[];
  what: string;
  rows?: number;
  children: ReactNode;
}) {
  const qs = Array.isArray(query) ? query : [query];
  const failed = qs.filter((q) => q.isError && q.data === undefined);
  if (failed.length > 0) return <LoadError what={what} retry={() => failed.forEach((q) => q.refetch())} />;
  if (qs.some((q) => q.isPending)) return <Loading what={what} rows={rows} />;
  return <>{children}</>;
}

/**
 * A destructive action that needs two presses: the first arms it, the second
 * runs it. It disarms after a few seconds or when focus leaves. Use "Delete"
 * for user data and "Remove" for unlinking something that stays elsewhere.
 */
export function ConfirmButton({
  onConfirm,
  label = "Delete",
  confirmLabel,
  icon,
  size = "sm",
  disabled,
  className,
  "aria-label": ariaLabel,
}: {
  onConfirm: () => void;
  label?: string;
  confirmLabel?: string;
  icon?: ReactNode;
  size?: "sm" | "md";
  disabled?: boolean;
  className?: string;
  "aria-label"?: string;
}) {
  const [armed, setArmed] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const disarm = () => {
    clearTimeout(timer.current);
    setArmed(false);
  };
  return (
    <Button
      type="button"
      size={size}
      variant={armed ? "danger" : "ghost"}
      disabled={disabled}
      aria-label={armed ? `Confirm: ${ariaLabel ?? label}` : ariaLabel}
      onBlur={disarm}
      onClick={() => {
        if (armed) {
          disarm();
          onConfirm();
          return;
        }
        setArmed(true);
        timer.current = setTimeout(() => setArmed(false), 4000);
      }}
      className={cn(armed && "bg-danger/10", className)}
    >
      {icon}
      {(!icon || armed || label) && <span>{armed ? (confirmLabel ?? `${label}?`) : label}</span>}
    </Button>
  );
}

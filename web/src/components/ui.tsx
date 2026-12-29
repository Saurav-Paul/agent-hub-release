// Small shared building blocks: buttons, keyboard hints, segmented control,
// source avatar, tag chips.
import { forwardRef, useId, useState, type ButtonHTMLAttributes, type ReactNode } from "react";
import { motion } from "motion/react";
import { X } from "lucide-react";
import { cn, sourceInfo } from "../lib/util";

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: "primary" | "ghost" | "subtle" | "danger";
  size?: "sm" | "md";
};

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { variant = "subtle", size = "md", className, ...rest },
  ref,
) {
  return (
    <button
      ref={ref}
      className={cn(
        "inline-flex shrink-0 items-center justify-center gap-1.5 rounded-lg font-medium whitespace-nowrap transition-all duration-150 select-none active:scale-[0.97] disabled:pointer-events-none disabled:opacity-50 touch:min-w-10",
        // On touch screens every button is at least 40px, the smallest reliable tap.
        size === "sm" ? "h-7 px-2.5 text-meta touch:h-10 touch:px-3" : "h-8.5 px-3.5 text-body touch:h-10",
        variant === "primary" &&
          "bg-accent-fill text-on-accent shadow-[0_1px_0_rgb(255_255_255/0.2)_inset,0_2px_8px_-2px_var(--accent)] hover:brightness-110",
        variant === "subtle" &&
          "border border-line bg-panel text-ink shadow-soft hover:border-line-strong hover:bg-raised",
        variant === "ghost" && "text-ink-2 hover:bg-hover hover:text-ink",
        variant === "danger" && "text-danger hover:bg-danger/10",
        className,
      )}
      {...rest}
    />
  );
});

export function Kbd({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <kbd
      className={cn(
        // Keyboard hints mean nothing without a keyboard.
        "inline-flex h-5 min-w-5 items-center justify-center rounded-[5px] border border-line bg-raised px-1 font-sans text-micro font-medium text-ink-3 touch:hidden",
        className,
      )}
    >
      {children}
    </kbd>
  );
}

export function Segmented<T extends string>({
  value,
  options,
  onChange,
  wrap = false,
}: {
  value: T;
  options: { value: T; label: ReactNode; title?: string }[];
  onChange: (v: T) => void;
  wrap?: boolean;
}) {
  const id = useId();
  return (
    <div
      className={cn(
        "flex max-w-full rounded-lg border border-line bg-raised p-0.5",
        wrap ? "flex-wrap" : "overflow-x-auto [scrollbar-width:none]",
      )}
    >
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={value === o.value}
          title={o.title}
          onClick={() => onChange(o.value)}
          className={cn(
            "relative flex h-7 shrink-0 items-center justify-center gap-1.5 rounded-md px-2.5 text-meta font-medium whitespace-nowrap transition-colors duration-150 focus-visible:-outline-offset-2 touch:h-10 touch:min-w-10 touch:px-3",
            value === o.value ? "text-ink" : "text-ink-3 hover:text-ink-2",
          )}
        >
          {value === o.value && (
            <motion.span
              layoutId={id}
              className="absolute inset-0 rounded-md bg-panel shadow-soft ring-1 ring-line"
              transition={{ type: "spring", bounce: 0.18, duration: 0.4 }}
            />
          )}
          <span className="relative flex items-center gap-1.5">{o.label}</span>
        </button>
      ))}
    </div>
  );
}

export function SourceAvatar({ source, size = 18 }: { source?: string; size?: number }) {
  const s = sourceInfo(source);
  return (
    <span
      title={s.label}
      className="inline-flex shrink-0 items-center justify-center rounded-full font-semibold text-white"
      style={{ width: size, height: size, fontSize: size * 0.5, background: s.color }}
    >
      {s.label.charAt(0)}
    </span>
  );
}

export function Tag({
  children,
  onRemove,
  active,
  onClick,
}: {
  children: ReactNode;
  onRemove?: () => void;
  active?: boolean;
  onClick?: () => void;
}) {
  return (
    <span
      onClick={onClick}
      className={cn(
        "inline-flex h-5.5 items-center gap-1 rounded-md px-1.5 text-meta font-medium transition-colors",
        active ? "bg-accent-soft text-accent-ink" : "bg-raised text-ink-2",
        onClick && "cursor-pointer hover:text-ink",
      )}
    >
      <span className="opacity-50">#</span>
      {children}
      {onRemove && (
        <button
          onClick={(e) => {
            e.stopPropagation();
            onRemove();
          }}
          className="-mr-0.5 rounded p-0.5 opacity-50 hover:bg-hover hover:opacity-100"
        >
          <X size={10} />
        </button>
      )}
    </span>
  );
}

/** Tag chips plus an inline input: Enter or comma adds, Backspace on empty removes the last. */
export function TagInput({ tags, onChange }: { tags: string[]; onChange: (t: string[]) => void }) {
  const [draft, setDraft] = useState("");
  const add = () => {
    const t = draft.trim().toLowerCase().replace(/,/g, "");
    if (t && !tags.includes(t)) onChange([...tags, t]);
    setDraft("");
  };
  return (
    <div className="flex flex-wrap items-center gap-1">
      {tags.map((t) => (
        <Tag key={t} onRemove={() => onChange(tags.filter((x) => x !== t))}>
          {t}
        </Tag>
      ))}
      <input
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === ",") {
            e.preventDefault();
            add();
          } else if (e.key === "Backspace" && !draft && tags.length) {
            onChange(tags.slice(0, -1));
          }
        }}
        onBlur={add}
        placeholder={tags.length ? "" : "Add tags…"}
        className="h-5.5 w-24 bg-transparent text-meta text-ink outline-none placeholder:text-ink-3"
      />
    </div>
  );
}

export function Switch({
  checked,
  onChange,
  disabled,
  title,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
  title?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      title={title}
      disabled={disabled}
      onClick={(e) => {
        e.preventDefault();
        onChange(!checked);
      }}
      className="grid shrink-0 place-items-center rounded-full disabled:opacity-50 touch:size-10"
    >
      <span
        className={cn(
          "relative h-5.5 w-9.5 rounded-full transition-colors duration-200",
          checked ? "bg-accent" : "bg-line-strong",
        )}
      >
        <motion.span
          layout
          transition={{ type: "spring", bounce: 0.3, duration: 0.3 }}
          className={cn("absolute top-0.5 size-4.5 rounded-full bg-white shadow", checked ? "right-0.5" : "left-0.5")}
        />
      </span>
    </button>
  );
}

export function PageHeader({
  title,
  description,
  actions,
  pane,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  pane?: boolean;
  className?: string;
}) {
  return (
    <div className={cn("flex flex-wrap items-center justify-between gap-2 sm:gap-x-4", className)}>
      <h1
        className={cn(
          "min-w-0 text-[22px] font-bold tracking-tight",
          pane ? "flex-1 truncate sm:text-[18px] sm:font-semibold" : "sm:text-[24px]",
        )}
      >
        {title}
      </h1>
      {actions && <div className="flex max-w-full flex-wrap items-center gap-2">{actions}</div>}
      {description && (
        <p className="basis-full text-body leading-relaxed text-ink-2">
          <span className="block max-w-xl">{description}</span>
        </p>
      )}
    </div>
  );
}

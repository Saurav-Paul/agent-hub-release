import { docAnchor, docHref } from "../lib/docs";
import { copyText } from "../lib/clipboard";
import { isValidElement, lazy, Suspense, memo, useRef, useState, type ComponentProps } from "react";
import { createPortal } from "react-dom";
import ReactMarkdown, { type ExtraProps } from "react-markdown";
import type { Root } from "hast";
import remarkGfm from "remark-gfm";
import { useNavigate } from "react-router";
import { Check, Copy, Unlink } from "lucide-react";
import { core, desktop } from "../lib/core";
import { imageID, useImageURL, type NoteImage } from "../lib/images";
import { cn } from "../lib/util";
import { useLinkIndex, type LinkIndex } from "../lib/links";
import { roomCodeLinks } from "../lib/roomCodeLinks";
import { Diagram } from "./Diagram";

/** Turns [[target]] and [[target|label]] into links, leaving code untouched.
 * A target names a note by slug or title; one that matches no note links to
 * a new note with that title. */
function wikiLinks(md: string, resolve: LinkIndex["resolve"]) {
  // Image positions refer to the expanded Markdown. Track the length changes
  // so removing a chosen occurrence edits exactly its original source range.
  const shifts: { end: number; delta: number }[] = [];
  let delta = 0;
  const text = md.replace(
    /`{3}[\s\S]*?`{3}|`[^`\n]*`|\[\[([^\]|\n]+)(?:\|([^\]\n]+))?\]\]/g,
    (match, target: string | undefined, label: string | undefined, offset: number) => {
      if (!target) return match;
      const hit = resolve(target);
      const title = (label ?? (hit && hit.slug === target.trim() ? hit.title : target)).trim();
      const href = hit ? `/notes/${hit.slug}` : `/notes/new?title=${encodeURIComponent(target.trim())}`;
      const link = `[${title.replace(/[[\]]/g, "")}](${href})`;
      delta += link.length - match.length;
      shifts.push({ end: offset + match.length + delta, delta });
      return link;
    },
  );
  const original = (at: number) => at - (shifts.findLast((s) => s.end <= at)?.delta ?? 0);
  return { text, original };
}

/** The source of a ```mermaid block, which rehype-highlight leaves as plain text. */
function mermaidSource(children: unknown): string | null {
  if (!isValidElement<{ className?: string; children?: unknown }>(children)) return null;
  const { className, children: text } = children.props;
  if (!className?.split(" ").includes("language-mermaid")) return null;
  return String(Array.isArray(text) ? text.join("") : (text ?? "")).trim();
}

function CodeBlock(props: ComponentProps<"pre">) {
  const diagram = mermaidSource(props.children);
  if (diagram !== null) return <Diagram source={diagram} />;
  return <Code {...props} />;
}

function Code(props: ComponentProps<"pre">) {
  const ref = useRef<HTMLPreElement>(null);
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    if (!(await copyText(ref.current?.innerText ?? "", "Code copied"))) return;
    setCopied(true);
    setTimeout(() => setCopied(false), 1400);
  };
  return (
    <div className="group/code relative my-5">
      <pre ref={ref} {...props} />
      <button
        onClick={copy}
        className="absolute top-2.5 right-2.5 flex items-center gap-1 rounded-md border border-line bg-panel/90 px-2 py-1 text-micro text-ink-2 pointer-fine:opacity-0 touch:min-h-10 focus-visible:opacity-100 backdrop-blur transition-all duration-150 group-hover/code:opacity-100 hover:text-ink"
      >
        {copied ? <Check size={12} className="text-ok" /> : <Copy size={12} />}
        {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

function Link({ href = "", children, ...rest }: ComponentProps<"a">) {
  const navigate = useNavigate();
  if (href.startsWith("/")) {
    const missing = href.startsWith("/notes/new?");
    return (
      <a
        href={href}
        className={missing ? "wiki-link wiki-missing" : href.startsWith("/notes/") ? "wiki-link" : undefined}
        title={missing ? "No note yet: click to write it" : undefined}
        onClick={(e) => {
          e.preventDefault();
          navigate(href);
        }}
        {...rest}
      >
        {children}
      </a>
    );
  }
  return (
    <a href={href} target="_blank" rel="noreferrer" {...rest}>
      {children}
    </a>
  );
}

/** Images show at a readable size; a click opens the full one. */
function Img({ src, alt, node: _node, ...rest }: ComponentProps<"img"> & ExtraProps) {
  const preview = useRef<HTMLDialogElement>(null);
  const url = useImageURL(src);
  if ((desktop || core.key) && typeof src === "string" && imageID(src)) {
    return (
      <>
        <button
          type="button"
          className="inline-block"
          title="Open the full image"
          onClick={() => preview.current?.showModal()}
        >
          <img
            src={url}
            alt={alt}
            loading="lazy"
            className="my-2 max-h-[420px] max-w-full rounded-lg border border-line object-contain"
          />
        </button>
        {createPortal(
          <dialog
            ref={preview}
            aria-label={alt || "Image"}
            className="m-auto max-h-[95vh] max-w-[95vw] rounded-lg bg-panel backdrop:bg-black/60"
          >
            <button type="button" aria-label="Close image" onClick={() => preview.current?.close()}>
              <img src={url} alt={alt} loading="lazy" className="max-h-[95vh] object-contain" />
            </button>
          </dialog>,
          document.body,
        )}
      </>
    );
  }
  return (
    <a href={src} target="_blank" rel="noreferrer" className="inline-block" title="Open the full image">
      <img
        src={src}
        alt={alt}
        loading="lazy"
        className="my-2 max-h-[420px] max-w-full rounded-lg border border-line object-contain"
        {...rest}
      />
    </a>
  );
}

// Only documents with fenced or indented code need the syntax grammars.
const Highlighted = lazy(async () => {
  const { default: highlight } = await import("rehype-highlight");
  return {
    default: (props: ComponentProps<typeof ReactMarkdown>) => (
      <ReactMarkdown
        {...props}
        rehypePlugins={[
          ...(props.rehypePlugins ?? []),
          [highlight, { detect: true, ignoreMissing: true, plainText: ["mermaid"] }],
        ]}
      />
    ),
  };
});

// The case skill records one dated bullet per occurrence. Count only the
// list under Seen, so examples in code blocks and other sections do not count.
function countSeen() {
  return (tree: Root) => {
    const blocks = tree.children.filter((node) => node.type === "element");
    const i = blocks.findIndex(
      (node) =>
        node.tagName === "h2" &&
        node.children.length === 1 &&
        node.children[0].type === "text" &&
        node.children[0].value.trim() === "Seen",
    );
    const list = blocks[i + 1];
    if (i < 0 || list?.tagName !== "ul") return;
    const count = list.children.filter((node) => {
      if (node.type !== "element" || node.tagName !== "li") return false;
      const first = node.children.find((child) => child.type !== "text" || child.value.trim());
      const text = first?.type === "element" && first.tagName === "p" ? first.children[0] : first;
      return text?.type === "text" && /^\d{4}-\d{2}-\d{2}:/.test(text.value);
    }).length;
    if (count) blocks[i].children.push({ type: "text", value: count === 1 ? " once" : ` ${count} times` });
  };
}

function RoomCodeButton({ node, children }: ComponentProps<"button"> & ExtraProps) {
  const path = node?.properties.dataPath;
  const line = node?.properties.dataLine;
  if (typeof path !== "string" || typeof line !== "number") return <>{children}</>;
  return (
    <button
      type="button"
      title="Open in Code"
      className="inline max-w-full cursor-pointer text-left text-accent-ink underline decoration-current/40 underline-offset-2 [overflow-wrap:anywhere] hover:decoration-current"
      onClick={() => window.dispatchEvent(new CustomEvent("agent-hub:open-code", { detail: { path, line } }))}
    >
      {children}
    </button>
  );
}

type MarkdownProps = {
  roomCode?: boolean;
  caseNote?: boolean;
  docSlug?: string;
  source: string;
  className?: string;
  onRemoveImage?: (image: NoteImage) => void;
};

export const Markdown = memo(function Markdown({
  source,
  className,
  caseNote,
  docSlug,
  onRemoveImage,
  roomCode,
}: MarkdownProps) {
  const { resolve } = useLinkIndex();
  // The manual uses repository-relative Markdown links. Never resolve a
  // manual example against the user's personal note index.
  const { text, original } = docSlug
    ? {
        text: source,
        original: (at: number) => at,
      }
    : wikiLinks(source, resolve);
  function NoteImg(props: ComponentProps<"img"> & ExtraProps) {
    const id = imageID(props.src);
    const pos = props.node?.position;
    if (!id || pos?.start.offset == null || pos.end.offset == null) return <Img {...props} />;
    const start = original(pos.start.offset),
      end = original(pos.end.offset);
    if (!source.startsWith("![", start) || source.slice(start, end) !== text.slice(pos.start.offset, pos.end.offset))
      return <Img {...props} />;
    return (
      <span className="inline-flex max-w-full flex-col items-start align-top">
        <Img {...props} />
        <button
          type="button"
          className="inline-flex touch:min-h-10 items-center gap-1 rounded-md px-1.5 py-0.5 text-meta leading-5 font-medium text-ink-3 hover:bg-hover hover:text-ink"
          onClick={(event) => {
            event.preventDefault();
            event.stopPropagation();
            onRemoveImage?.({ id, start, end, alt: props.alt || "image" });
          }}
        >
          <Unlink size={13} />
          Remove from note
        </button>
      </span>
    );
  }
  const props = {
    remarkPlugins: [remarkGfm],
    rehypePlugins: [...(caseNote ? [countSeen] : []), ...(roomCode ? [roomCodeLinks] : [])],
    components: {
      pre: CodeBlock,
      ...(roomCode && { button: RoomCodeButton }),
      a: docSlug ? ({ href, ...rest }: ComponentProps<"a">) => <Link {...rest} href={docHref(docSlug, href)} /> : Link,
      img: onRemoveImage ? NoteImg : Img,
      ...(docSlug && {
        h2: ({ children }: ComponentProps<"h2">) => (
          <h2 className="scroll-mt-6" id={docAnchor(String(children))}>
            {children}
          </h2>
        ),
        h3: ({ children }: ComponentProps<"h3">) => (
          <h3 className="scroll-mt-6" id={docAnchor(String(children))}>
            {children}
          </h3>
        ),
      }),
    },
    children: text,
  };
  const plain = <ReactMarkdown {...props} />;
  return (
    <div className={cn("prose prose-hub max-w-none", className)}>
      {/^(?:[ >]*[`~]{3}| {4}|\t)/m.test(source) ? (
        <Suspense fallback={plain}>
          <Highlighted {...props} />
        </Suspense>
      ) : (
        plain
      )}
    </div>
  );
});

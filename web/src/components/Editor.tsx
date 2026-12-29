import { useEffect, useMemo, useState } from "react";
import CodeMirror, { EditorView, keymap, type ReactCodeMirrorRef } from "@uiw/react-codemirror";
import { markdown, markdownLanguage } from "@codemirror/lang-markdown";
import { languages } from "@codemirror/language-data";
import { HighlightStyle, LanguageDescription, syntaxHighlighting, type LanguageSupport } from "@codemirror/language";
import { tags as t } from "@lezer/highlight";
import { Prec } from "@codemirror/state";
import { vim } from "@replit/codemirror-vim";
import { autocompletion, type CompletionContext, type CompletionResult } from "@codemirror/autocomplete";
import { useLinkIndex, type LinkTarget } from "../lib/links";
import { imageFiles, insertAt, uploadImages } from "../lib/images";

/** After [[, offers notes by title and inserts their slug, closing the link. */
function linkCompletions(targets: LinkTarget[]) {
  return (ctx: CompletionContext): CompletionResult | null => {
    const m = ctx.matchBefore(/\[\[[^\]|\n]*/);
    if (!m) return null;
    const from = m.from + 2;
    return {
      from,
      validFor: /^[^\]|\n]*$/,
      options: targets.map((t) => ({
        label: t.title,
        detail: t.slug,
        apply: (view, _c, f, to) => {
          const closed = view.state.sliceDoc(to, to + 2) === "]]";
          const insert = closed ? t.slug : `${t.slug}]]`;
          view.dispatch({
            changes: { from: f, to, insert },
            selection: { anchor: f + t.slug.length + 2 },
          });
        },
      })),
    };
  };
}

// Markdown that reads like the rendered note: headings larger, emphasis
// visible, syntax marks quiet.
const mdStyle = HighlightStyle.define([
  { tag: t.heading1, fontSize: "1.45em", fontWeight: "700", color: "var(--ink)" },
  { tag: t.heading2, fontSize: "1.25em", fontWeight: "650", color: "var(--ink)" },
  { tag: t.heading3, fontSize: "1.1em", fontWeight: "650", color: "var(--ink)" },
  { tag: [t.heading4, t.heading5, t.heading6], fontWeight: "650", color: "var(--ink)" },
  { tag: t.strong, fontWeight: "700", color: "var(--ink)" },
  { tag: t.emphasis, fontStyle: "italic" },
  { tag: t.strikethrough, textDecoration: "line-through" },
  { tag: t.link, color: "var(--accent-ink)" },
  { tag: t.url, color: "var(--ink-3)" },
  { tag: t.monospace, color: "var(--accent-ink)" },
  { tag: [t.processingInstruction, t.meta, t.contentSeparator], color: "var(--ink-3)" },
  { tag: t.quote, color: "var(--ink-2)", fontStyle: "italic" },
  { tag: t.list, color: "var(--accent)" },
  { tag: t.keyword, color: "#c4527a" },
  { tag: t.string, color: "#2f8a5e" },
  { tag: [t.number, t.bool], color: "#b5651d" },
  { tag: t.comment, color: "var(--ink-3)", fontStyle: "italic" },
  { tag: [t.function(t.variableName), t.typeName], color: "#1f6fb2" },
]);

const theme = EditorView.theme({
  "&": { fontSize: "14px", color: "var(--ink)" },
  ".cm-content": { padding: "28px 0 40vh", caretColor: "var(--accent)", lineHeight: "1.75" },
  ".cm-line": { padding: "0 clamp(20px, 5vw, 48px)" },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--accent)", borderLeftWidth: "2px" },
  "&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection": {
    backgroundColor: "var(--accent-soft) !important",
  },
  ".cm-activeLine": { backgroundColor: "transparent" },
  ".cm-placeholder": { color: "var(--ink-3)" },
  ".cm-fat-cursor": { background: "var(--accent) !important", color: "var(--panel) !important" },
  ".cm-panels": { background: "var(--raised)", color: "var(--ink-2)", borderTop: "1px solid var(--line)" },
  ".cm-panels input": { color: "var(--ink)" },
});

// Code reads better tighter and in the mono face.
const codeTheme = EditorView.theme({
  ".cm-content": { fontFamily: "var(--font-mono)", fontSize: "13px", lineHeight: "1.65" },
});

type Props = {
  value: string;
  onChange: (v: string) => void;
  onSave: () => void;
  onEscape: () => void;
  vimMode: boolean;
  autoFocus?: boolean;
  editorRef?: React.Ref<ReactCodeMirrorRef>;
  onScroll?: (ratio: number) => void;
  /** Highlight as this file's language instead of Markdown. */
  filename?: string;
  placeholder?: string;
  /** Paste or drop images in as Markdown. Only notes keep the images they
   * link (unused ones are pruned), so other editors leave it off. */
  pasteImages?: boolean;
};

/** Loads the language for a file name; Markdown when there is none. */
function useLanguage(filename: string | undefined): LanguageSupport | null {
  const [loaded, setLoaded] = useState<{ filename: string; language: LanguageSupport } | null>(null);
  useEffect(() => {
    let live = true;
    const desc = filename && !/\.md$/i.test(filename) ? LanguageDescription.matchFilename(languages, filename) : null;
    if (desc && filename) desc.load().then((language) => live && setLoaded({ filename, language }));
    return () => {
      live = false;
    };
  }, [filename]);
  return loaded && loaded.filename === filename ? loaded.language : null;
}

export function Editor({
  value,
  onChange,
  onSave,
  onEscape,
  vimMode,
  autoFocus,
  editorRef,
  onScroll,
  filename,
  placeholder,
  pasteImages,
}: Props) {
  const code = !!filename && !/\.md$/i.test(filename);
  const lang = useLanguage(filename);
  const links = useLinkIndex();
  const extensions = useMemo(
    () => [
      ...(code ? [] : [autocompletion({ override: [linkCompletions(links.all)], icons: false })]),
      ...(vimMode ? [vim()] : []),
      code ? (lang ?? []) : markdown({ base: markdownLanguage, codeLanguages: languages }),
      ...(code ? [codeTheme] : []),
      syntaxHighlighting(mdStyle),
      EditorView.lineWrapping,
      theme,
      Prec.highest(
        keymap.of([
          { key: "Mod-s", preventDefault: true, run: () => (onSave(), true) },
          // In vim mode Escape belongs to vim; leave the editor with Mod-Enter instead.
          ...(vimMode ? [] : [{ key: "Escape", run: () => (onEscape(), true) }]),
          { key: "Mod-Enter", run: () => (onEscape(), true) },
        ]),
      ),
      EditorView.domEventHandlers({
        // Pasted or dropped images are kept by agent-hub and go in as Markdown.
        paste: (e, view) => {
          const files = code || !pasteImages ? [] : imageFiles(e.clipboardData);
          if (!files.length) return false;
          e.preventDefault();
          const at = view.state.selection.main;
          void uploadImages(files).then((md) => md && insertAt(view, at.from, at.to, md));
          return true;
        },
        drop: (e, view) => {
          const files = code || !pasteImages ? [] : imageFiles(e.dataTransfer);
          if (!files.length) return false;
          e.preventDefault();
          const pos = view.posAtCoords({ x: e.clientX, y: e.clientY }) ?? view.state.selection.main.head;
          void uploadImages(files).then((md) => md && insertAt(view, pos, pos, md));
          return true;
        },
        scroll: (_, view) => {
          const el = view.scrollDOM;
          const max = el.scrollHeight - el.clientHeight;
          onScroll?.(max > 0 ? el.scrollTop / max : 0);
        },
      }),
    ],
    [vimMode, onSave, onEscape, onScroll, code, lang, pasteImages, links.all],
  );

  return (
    <CodeMirror
      ref={editorRef}
      value={value}
      onChange={onChange}
      extensions={extensions}
      theme="none"
      height="100%"
      className="h-full"
      autoFocus={autoFocus}
      placeholder={placeholder ?? "Start writing… Markdown works, [[links]] connect notes."}
      basicSetup={{
        lineNumbers: false,
        foldGutter: false,
        highlightActiveLine: false,
        highlightActiveLineGutter: false,
        autocompletion: false,
        searchKeymap: true,
      }}
    />
  );
}

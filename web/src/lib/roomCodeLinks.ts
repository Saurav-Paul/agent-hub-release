import type { ElementContent, Parent, Root, RootContent } from "hast";

// Match complete file:line or file:first-last references. Requiring a
// filename extension starting with a letter keeps clocks and versions out.
const reference =
  /(?<![^\s([{'"“‘])([\p{L}\p{M}\p{N}_@+./-]+\.[a-zA-Z][\w-]*):([1-9]\d*)(?:-([1-9]\d*))?(?=$|[\s)\]}'"”’,;!?]|[.:](?!\S))/gu;

// A single path in backticks has unambiguous boundaries even when the
// worktree name has spaces. Prefer the whole path to a partial match.
const quoted = /^((?:[\p{L}\p{M}\p{N}_@+.-]*\/)[\p{L}\p{M}\p{N}_@+./ -]+\.[a-zA-Z][\w-]*):([1-9]\d*)(?:-([1-9]\d*))?$/u;

function split(value: string, inlineCode: boolean): ElementContent[] {
  const out: ElementContent[] = [];
  let from = 0;
  const whole = inlineCode && quoted.exec(value);
  for (const match of whole ? [whole] : value.matchAll(reference)) {
    const [label, raw, start, end = start] = match;
    const path = raw.replace(/^\.\//, "");
    if (path.includes("//") || path.split("/").includes("..")) continue;
    if (!path.includes("/") && /^www\.|@|\.(com|org|net|io|dev|local)$/i.test(path)) continue;
    if (!Number.isSafeInteger(+end) || +end < +start) continue;
    if (match.index > from) out.push({ type: "text", value: value.slice(from, match.index) });
    out.push({
      type: "element",
      tagName: "button",
      properties: { dataPath: path, dataLine: +start },
      children: [{ type: "text", value: label }],
    });
    from = match.index + label.length;
  }
  if (from < value.length) out.push({ type: "text", value: value.slice(from) });
  return out;
}

// Process rendered Markdown so existing links, images and fenced examples
// stay intact, while references inside inline code are still clickable.
export function roomCodeLinks() {
  function visit(parent: Parent, inlineCode = false) {
    parent.children = parent.children.flatMap<RootContent>((child) => {
      if (child.type === "text") return split(child.value, inlineCode);
      if (child.type === "element" && !["a", "pre", "button"].includes(child.tagName))
        visit(child, child.tagName === "code");
      return [child];
    });
  }
  return (tree: Root) => visit(tree);
}

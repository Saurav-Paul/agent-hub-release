// How [[links]] find notes: by slug, or by title, normalised the same way
// the server does (internal/kb.LinkKey).
import { createContext, useContext, useMemo } from "react";
import { useNotes } from "./queries";

export type LinkTarget = { slug: string; title: string };

export const linkKey = (s: string) =>
  s
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

export type LinkIndex = { resolve: (target: string) => LinkTarget | null; all: LinkTarget[] };

const empty: LinkIndex = { resolve: () => null, all: [] };
export const LinkIndexContext = createContext<LinkIndex>(empty);
export const useLinkIndex = () => useContext(LinkIndexContext);

/** Builds the index from the note list; provide it once near the root. */
export function useBuildLinkIndex(): LinkIndex {
  const notes = useNotes();
  return useMemo(() => {
    const all = (notes.data ?? []).map((n) => ({ slug: n.slug, title: n.title }));
    const by = new Map<string, LinkTarget>();
    for (const n of all) by.set(n.slug, n);
    for (const n of all) if (!by.has(linkKey(n.title))) by.set(linkKey(n.title), n);
    return { all, resolve: (t) => by.get(linkKey(t)) ?? null };
  }, [notes.data]);
}

/** Shows [[links]] in a line of plain text as the titles they point at. */
export function plainLinks(text: string, resolve: LinkIndex["resolve"]) {
  return text.replace(/\[\[([^\]|\n]+)(?:\|([^\]\n]+))?\]\]/g, (_, t: string, label?: string) =>
    (label ?? resolve(t)?.title ?? t).trim(),
  );
}

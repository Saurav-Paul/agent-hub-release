// The manual uses plain text headings. Keep this in sync with docs.anchor.
export const docAnchor = (title: string) =>
  title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

export function docHref(current: string, href = "") {
  const match = /^(?:([a-z0-9-]+)\.md)?(#[a-z0-9-]+)?$/.exec(href);
  return href && match ? "/docs/" + (match[1] || current) + (match[2] || "") : href;
}

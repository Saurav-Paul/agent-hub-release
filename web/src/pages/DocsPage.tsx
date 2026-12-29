import { useLayoutEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ArrowRight, Search, X } from "lucide-react";
import { ApiError, type DocSummary } from "../lib/api";
import { cn } from "../lib/util";
import { Markdown } from "../components/Markdown";
import { docPageQuery, docsQuery } from "../lib/queries";
import { docAnchor } from "../lib/docs";
import { useListKeys } from "../components/ListPane";
import { EmptyState, StateGate } from "../components/states";
import { Kbd, PageHeader } from "../components/ui";
import { pageSpacing } from "../lib/pageLayout";

const path = (p: DocSummary) => "/docs/" + p.slug + (p.heading ? "#" + p.heading : "");

export default function DocsPage() {
  const { slug } = useParams();
  const { hash, key } = useLocation();
  const navigate = useNavigate();
  const input = useRef<HTMLInputElement>(null);
  const reader = useRef<HTMLDivElement>(null);
  const [filter, setFilter] = useState("");
  const q = filter.trim();
  const contents = useQuery(docsQuery());
  const matches = useQuery({ ...docsQuery(q), enabled: !!q });
  const list = q ? matches : contents;
  const pages = contents.data ?? [];
  const selected = slug ?? pages[0]?.slug;
  const index = pages.findIndex((p) => p.slug === selected);
  const page = useQuery(docPageQuery(selected));
  const doc = page.data;
  const missing = page.error instanceof ApiError && page.error.status === 404;
  const headings = doc ? Array.from(doc.body.matchAll(/^## (.+)$/gm), (m) => m[1]) : [];

  useListKeys(
    (list.data ?? []).map((p) => p.slug),
    selected,
    (id) => {
      const hit = list.data?.find((p) => p.slug === id);
      if (hit) navigate(path(hit));
    },
    input,
    (id) => "doc-link-" + id,
  );

  useLayoutEffect(() => {
    if (!reader.current) return;
    const section = hash && document.getElementById(hash.slice(1));
    if (section && reader.current.contains(section)) section.scrollIntoView({ block: "start" });
    else reader.current.scrollTop = 0;
  }, [doc, hash, key]);

  return (
    <main className="@container/browser flex min-w-0 flex-1 bg-panel">
      <nav
        aria-label="Docs contents"
        className={cn(
          "w-full shrink-0 flex-col overflow-hidden border-line bg-bg @[740px]/browser:w-[272px] @[740px]/browser:border-r",
          slug ? "hidden @[740px]/browser:flex" : "flex",
        )}
      >
        <div className={pageSpacing.pane}>
          <PageHeader title="Docs" pane />
          <div className="flex h-9 items-center gap-2 rounded-lg border border-line bg-panel px-2.5 text-ink-3 focus-within:border-accent touch:h-10">
            <Search size={15} />
            <input
              ref={input}
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  setFilter("");
                  input.current?.blur();
                }
                if (e.key === "Enter" && list.data?.length) navigate(path(list.data[0]));
              }}
              aria-label="Search Docs"
              placeholder="Search Docs"
              className="min-w-0 flex-1 bg-transparent text-body text-ink outline-none"
            />
            {filter ? (
              <button
                aria-label="Clear search"
                onClick={() => {
                  setFilter("");
                  input.current?.focus();
                }}
                className="grid size-8 place-items-center"
              >
                <X size={15} />
              </button>
            ) : (
              <Kbd>/</Kbd>
            )}
          </div>
        </div>
        <div className="flex-1 overflow-y-auto p-2" key={q}>
          <StateGate query={list} what="Docs">
            {list.data?.length === 0 && (
              <div role="status">
                <EmptyState title="No pages found." hint="Try fewer words." />
              </div>
            )}
            {list.data?.map((p) => (
              <Link
                key={p.slug}
                id={"doc-link-" + p.slug}
                to={path(p)}
                aria-current={p.slug === selected ? "page" : undefined}
                className={cn(
                  "mb-0.5 flex items-start gap-3 rounded-lg px-3 py-3 text-body hover:bg-hover",
                  p.slug === selected && "@[740px]/browser:bg-accent-soft @[740px]/browser:text-accent-ink",
                )}
              >
                <span className="mt-0.5 text-meta text-ink-3 tabular-nums">{String(p.order).padStart(2, "0")}</span>
                <span className="min-w-0 flex-1 font-medium">
                  {p.title}
                  <span
                    className={cn(
                      "mt-1 block text-meta leading-relaxed font-normal text-ink-2 wrap-anywhere",
                      q ? "line-clamp-3" : "@[740px]/browser:hidden",
                    )}
                  >
                    {p.excerpt?.replace(/[*`]/g, "") || p.summary}
                  </span>
                </span>
              </Link>
            ))}
          </StateGate>
        </div>
      </nav>
      <div className={cn("min-w-0 flex-1 flex-col", slug ? "flex" : "hidden @[740px]/browser:flex")}>
        <Link
          to="/docs"
          className="flex h-11 shrink-0 items-center gap-2 border-b border-line px-4 text-body text-accent-ink @[740px]/browser:hidden"
        >
          <ArrowLeft size={16} /> Docs
        </Link>
        <div ref={reader} className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-[760px] px-5 pt-5 pb-24 sm:px-9 sm:pt-10">
            {missing ? (
              <div role="alert">
                <h2 className="text-lg font-semibold">Page not found</h2>
                <Link to="/docs" className="text-accent-ink">
                  Back to Docs
                </Link>
              </div>
            ) : (
              <StateGate query={selected ? page : contents} what="this page">
                {doc && (
                  <article className="min-w-0 wrap-anywhere">
                    <header className="mb-6">
                      <h1 className="text-[28px] leading-tight font-bold tracking-tight sm:text-[32px]">{doc.title}</h1>
                      <p className="mt-2 text-[15px] leading-relaxed text-ink-2">{doc.summary}</p>
                    </header>
                    {headings.length > 1 && (
                      <details className="mb-6 rounded-lg border border-line bg-bg px-4 text-body">
                        <summary className="cursor-pointer py-3 font-medium">On this page</summary>
                        <div className="mb-3 grid">
                          {headings.map((h) => (
                            <Link
                              key={h}
                              to={"/docs/" + doc.slug + "#" + docAnchor(h)}
                              className="py-1.5 text-accent-ink hover:underline touch:py-2.5"
                            >
                              {h}
                            </Link>
                          ))}
                        </div>
                      </details>
                    )}
                    <Markdown
                      source={doc.body}
                      docSlug={doc.slug}
                      className="text-[15px] leading-relaxed [&_table]:block [&_table]:overflow-x-auto"
                    />
                    <footer className="mt-10 flex items-start justify-between gap-6 border-t border-line pt-5 text-body font-medium text-accent-ink">
                      {index > 0 && (
                        <Link className="flex items-center gap-2 hover:underline" to={path(pages[index - 1])}>
                          <ArrowLeft size={16} className="shrink-0" />
                          {pages[index - 1].title}
                        </Link>
                      )}
                      {index >= 0 && pages[index + 1] && (
                        <Link
                          className="ml-auto flex items-center gap-2 text-right hover:underline"
                          to={path(pages[index + 1])}
                        >
                          {pages[index + 1].title}
                          <ArrowRight size={16} className="shrink-0" />
                        </Link>
                      )}
                    </footer>
                  </article>
                )}
              </StateGate>
            )}
          </div>
        </div>
      </div>
    </main>
  );
}

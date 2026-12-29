import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useQuery } from "@tanstack/react-query";
import { Search, X } from "lucide-react";
import { api } from "../lib/api";
import { keys } from "../lib/queries";
import { relTime } from "../lib/util";

/** Keep the query and hits in view while moving between conversations. */
export function RoomSearch({ children }: { children: ReactNode }) {
  const [text, setText] = useState("");
  const [query, setQuery] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setQuery(text.trim()), 150);
    return () => clearTimeout(timer);
  }, [text]);
  const results = useQuery({
    queryKey: [...keys.rooms, "search", query],
    queryFn: () => api.roomSearch(query),
    enabled: !!query,
  });
  const hits = results.data ?? [];
  return (
    <>
      <div className="relative mx-4 mb-3">
        <Search size={14} className="pointer-events-none absolute top-1/2 -translate-y-1/2 left-2.5 text-ink-3" />
        <input
          className="h-[34px] touch:h-10 w-full rounded-lg border border-line bg-panel px-8 shadow-soft text-body outline-none focus:border-accent"
          aria-label="Search all room messages"
          placeholder="Search all messages"
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") setText("");
          }}
        />
        {text && (
          <button
            aria-label="Clear search"
            onClick={() => setText("")}
            className="absolute top-1.5 right-1.5 touch:top-0 touch:right-0 touch:size-10 grid place-items-center rounded p-1 text-ink-3 hover:bg-raised"
          >
            <X size={14} />
          </button>
        )}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto border-t border-line px-2 pb-4">
        {!text.trim() ? (
          children
        ) : (
          <>
            <p role="status" className="px-3 py-3 text-meta wrap-anywhere text-ink-2">
              {query !== text.trim() || results.isLoading
                ? "Searching…"
                : results.isError
                  ? results.error.message
                  : hits.length
                    ? `${hits.length} ${hits.length === 1 ? "match" : "matches"} in room history`
                    : "No matching messages. Try another search."}
            </p>
            {query === text.trim() &&
              hits.map((hit) => (
                <Link
                  key={hit.id}
                  to={`/rooms/${hit.room}#m-${hit.id}`}
                  className="mb-1 block rounded-lg px-3 py-2.5 hover:bg-hover focus-visible:bg-raised"
                >
                  <div className="line-clamp-2 text-body font-medium wrap-anywhere">{hit.title}</div>
                  <div className="mb-1 truncate text-meta text-ink-3">
                    {hit.author} · {relTime(hit.created_at)}
                  </div>
                  <span className="line-clamp-3 text-meta wrap-anywhere text-ink-2">
                    {/* FTS5 marks matches with the same control characters as note search. */}
                    {/* oxlint-disable-next-line no-control-regex */}
                    {hit.snippet.split(/\x02(.*?)\x03/gs).map((part, i) =>
                      i % 2 ? (
                        <mark key={i} className="rounded-sm bg-accent-soft text-accent-ink">
                          {part}
                        </mark>
                      ) : (
                        part
                      ),
                    )}
                  </span>
                </Link>
              ))}
          </>
        )}
      </div>
    </>
  );
}

import { useEffect, useId, useState } from "react";

/** Whether the page is in dark mode, following theme changes. */
function useDark() {
  const root = document.documentElement;
  const [dark, setDark] = useState(() => root.classList.contains("dark"));
  useEffect(() => {
    const watch = new MutationObserver(() => setDark(root.classList.contains("dark")));
    watch.observe(root, { attributes: true, attributeFilter: ["class"] });
    return () => watch.disconnect();
  }, [root]);
  return dark;
}

/** Draws a Mermaid diagram. Mermaid is loaded only when a page has one; a
 * diagram that does not parse shows its source and the error instead. */
export function Diagram({ source }: { source: string }) {
  const id = "d" + useId().replace(/[^a-zA-Z0-9]/g, "");
  const dark = useDark();
  const [svg, setSvg] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    import("mermaid")
      .then(async ({ default: mermaid }) => {
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: "strict",
          theme: dark ? "dark" : "default",
          fontFamily: "inherit",
        });
        const out = await mermaid.render(id, source);
        if (live) {
          setSvg(out.svg);
          setError("");
        }
      })
      .catch((e: Error) => {
        document.getElementById("d" + id)?.remove(); // mermaid leaves its error drawing behind
        if (live) setError(e.message);
      });
    return () => {
      live = false;
    };
  }, [id, source, dark]);

  if (error) {
    return (
      <div className="my-4 rounded-lg border border-warn/40 bg-warn/5 p-3">
        <p className="mb-2 text-meta text-warn">This diagram could not be drawn: {error.split("\n")[0]}</p>
        <pre className="m-0 text-meta">{source}</pre>
      </div>
    );
  }
  return (
    <div
      className="my-4 flex justify-center overflow-x-auto rounded-lg border border-line bg-bg p-4 [&_svg]:h-auto [&_svg]:max-w-full"
      // mermaid's strict mode sanitises the SVG it returns.
      dangerouslySetInnerHTML={{ __html: svg }}
    />
  );
}

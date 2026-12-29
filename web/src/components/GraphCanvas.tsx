// A force-directed map of notes and their [[links]], drawn on a canvas so it
// stays smooth with hundreds of notes. Drag the background to pan, scroll to
// zoom, drag a note to move it, click to select, double-click to open.
import { useEffect, useImperativeHandle, useMemo, useRef, type Ref } from "react";
import {
  forceCollide,
  forceLink,
  forceManyBody,
  forceSimulation,
  forceX,
  forceY,
  type Simulation,
  type SimulationLinkDatum,
  type SimulationNodeDatum,
} from "d3-force";
import type { GraphData } from "../lib/api";

export type GNode = SimulationNodeDatum & {
  id: string;
  title: string;
  tags: string[];
  /** The tag that colours it: its most specific one that other notes share. */
  group?: string;
  degree: number;
  missing?: boolean;
  /** Steps from the focused note, in a local graph. */
  hop?: number;
};
type GLink = SimulationLinkDatum<GNode> & { missing?: boolean };

export type GraphHandle = { centerOn: (id: string) => void; fit: () => void };

// Distinct hues that read on both themes; a tag keeps its colour everywhere.
const palette = [
  "#7c6cf0",
  "#e0805f",
  "#3fb68b",
  "#e0b34a",
  "#4aa3e0",
  "#d9669e",
  "#8fb83f",
  "#b07ce0",
  "#44c1c1",
  "#e06a6a",
];
export function tagColor(tag: string | undefined) {
  if (!tag) return "#8a8a99";
  let h = 0;
  for (const c of tag) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return palette[h % palette.length];
}

/** Each note's colour tag: the least common of its tags that at least two
 * notes have, so broad tags (macos) don't paint everything one colour. */
export function colourTags(nodes: { slug: string; tags: string[] }[]) {
  const count = new Map<string, number>();
  for (const n of nodes) for (const t of n.tags) count.set(t, (count.get(t) ?? 0) + 1);
  const out = new Map<string, string | undefined>();
  for (const n of nodes) {
    const shared = n.tags.filter((t) => (count.get(t) ?? 0) >= 2);
    const pool = shared.length ? shared : n.tags;
    out.set(n.slug, [...pool].sort((a, b) => (count.get(a) ?? 0) - (count.get(b) ?? 0))[0]);
  }
  return out;
}

const radius = (n: GNode) => (n.missing ? 4 : 5 + Math.sqrt(n.degree) * 2.4);

/** Notes within depth links of focus, or everything without a focus. */
export function buildGraph(data: GraphData, opts: { missing: boolean; focus?: string; depth?: number }) {
  const nodes = new Map<string, GNode>();
  const groups = colourTags(data.nodes);
  for (const n of data.nodes)
    nodes.set(n.slug, { id: n.slug, title: n.title, tags: n.tags, group: groups.get(n.slug), degree: 0 });
  const links: GLink[] = data.edges.map((e) => ({ source: e.source, target: e.target }));
  if (opts.missing) {
    for (const e of data.missing) {
      const id = `missing:${e.target}`;
      if (!nodes.has(id)) nodes.set(id, { id, title: e.target, tags: [], degree: 0, missing: true });
      links.push({ source: e.source, target: id, missing: true });
    }
  }
  for (const l of links) {
    nodes.get(l.source as string)!.degree++;
    nodes.get(l.target as string)!.degree++;
  }
  if (!opts.focus || !nodes.has(opts.focus)) return { nodes: [...nodes.values()], links };
  // Breadth-first out to depth, both directions.
  const adj = new Map<string, string[]>();
  for (const l of links) {
    const s = l.source as string,
      t = l.target as string;
    adj.set(s, [...(adj.get(s) ?? []), t]);
    adj.set(t, [...(adj.get(t) ?? []), s]);
  }
  const hop = new Map([[opts.focus, 0]]);
  let frontier = [opts.focus];
  for (let d = 1; d <= (opts.depth ?? 1); d++) {
    const next: string[] = [];
    for (const id of frontier) for (const nb of adj.get(id) ?? []) if (!hop.has(nb)) (hop.set(nb, d), next.push(nb));
    frontier = next;
  }
  return {
    nodes: [...hop.entries()].map(([id, h]) => ({ ...nodes.get(id)!, hop: h })),
    links: links.filter((l) => hop.has(l.source as string) && hop.has(l.target as string)),
  };
}

type Props = {
  data: GraphData;
  focus?: string;
  depth?: number;
  showMissing?: boolean;
  /** Notes to bring forward (search matches, a tag); others fade. */
  highlight?: Set<string> | null;
  selected?: string | null;
  onSelect?: (id: string | null) => void;
  onOpen?: (id: string) => void;
  compact?: boolean;
  handle?: Ref<GraphHandle>;
};

export function GraphCanvas({
  data,
  focus,
  depth = 1,
  showMissing = false,
  highlight,
  selected,
  onSelect,
  onOpen,
  compact,
  handle,
}: Props) {
  const wrap = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const graph = useMemo(
    () => buildGraph(data, { missing: showMissing, focus, depth }),
    [data, showMissing, focus, depth],
  );

  // Everything the draw loop reads lives in one ref, so redraws need no React render.
  const st = useRef({
    nodes: [] as GNode[],
    links: [] as GLink[],
    adj: new Map<string, Set<string>>(),
    view: { k: 1, x: 0, y: 0 },
    size: { w: 0, h: 0 },
    hover: null as string | null,
    selected: null as string | null,
    highlight: null as Set<string> | null,
    fitted: false,
    userMoved: false,
    frame: 0,
    anim: 0,
    sim: null as Simulation<GNode, GLink> | null,
  });
  const s = st.current;
  s.selected = selected ?? null;
  s.highlight = highlight ?? null;

  const draw = () => {
    cancelAnimationFrame(s.frame);
    s.frame = requestAnimationFrame(paint);
  };

  function paint() {
    const c = canvas.current;
    if (!c) return;
    const ctx = c.getContext("2d")!;
    const dpr = window.devicePixelRatio || 1;
    const css = getComputedStyle(document.documentElement);
    const ink = css.getPropertyValue("--ink").trim() || "#ddd";
    const ink3 = css.getPropertyValue("--ink-3").trim() || "#888";
    const accent = css.getPropertyValue("--accent").trim() || "#7c6cf0";
    const panel = css.getPropertyValue("--panel").trim() || "#111";
    const { k, x, y } = s.view;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, s.size.w, s.size.h);
    ctx.translate(x, y);
    ctx.scale(k, k);

    const active = s.hover ?? s.selected;
    const near = active ? (s.adj.get(active) ?? new Set()) : null;
    const lit = (id: string) => {
      if (active) return id === active || near!.has(id);
      if (s.highlight) return s.highlight.has(id);
      return true;
    };

    for (const l of s.links) {
      const a = l.source as GNode,
        b = l.target as GNode;
      if (a.x == null || b.x == null) continue;
      const on = active ? a.id === active || b.id === active : lit(a.id) && lit(b.id);
      ctx.globalAlpha = on ? (active ? 0.9 : 0.4) : 0.06;
      ctx.strokeStyle = active && on ? accent : ink3;
      ctx.lineWidth = (active && on ? 1.6 : 1) / Math.sqrt(k);
      ctx.setLineDash(l.missing ? [3 / k, 3 / k] : []);
      ctx.beginPath();
      ctx.moveTo(a.x, a.y!);
      ctx.lineTo(b.x, b.y!);
      ctx.stroke();
    }
    ctx.setLineDash([]);

    for (const n of s.nodes) {
      if (n.x == null) continue;
      const r = radius(n);
      const on = lit(n.id);
      ctx.globalAlpha = on ? (n.hop && n.hop > 1 ? 0.55 : 1) : 0.12;
      ctx.beginPath();
      ctx.arc(n.x, n.y!, r, 0, Math.PI * 2);
      if (n.missing) {
        ctx.fillStyle = panel;
        ctx.fill();
        ctx.setLineDash([2 / k, 2 / k]);
        ctx.strokeStyle = ink3;
        ctx.lineWidth = 1 / k;
        ctx.stroke();
        ctx.setLineDash([]);
      } else {
        ctx.fillStyle = tagColor(n.group);
        ctx.fill();
      }
      if (n.id === s.selected || n.id === focus || n.id === s.hover) {
        ctx.beginPath();
        ctx.arc(n.x, n.y!, r + 3.5 / k, 0, Math.PI * 2);
        ctx.strokeStyle = accent;
        ctx.lineWidth = 2 / k;
        ctx.stroke();
      }
    }

    // Labels: all when zoomed in or the graph is small, else only what matters now.
    const many = s.nodes.length > 40 && !compact;
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    for (const n of s.nodes) {
      if (n.x == null) continue;
      const important =
        n.id === active ||
        n.id === s.selected ||
        n.id === focus ||
        (near?.has(n.id) ?? false) ||
        (s.highlight?.has(n.id) ?? false);
      // A local graph is small: only the note itself and whatever the pointer is on.
      const show = compact ? n.id === focus || n.id === active : important || !many || k > 1.4;
      if (!show) continue;
      const on = lit(n.id);
      ctx.globalAlpha = on ? (important || !active ? 0.95 : 0.6) : 0.1;
      const size = (compact ? 11 : 12) / Math.min(k, 1.6);
      ctx.font = `${important ? 600 : 500} ${size}px "Inter Variable", system-ui, sans-serif`;
      ctx.fillStyle = n.missing ? ink3 : ink;
      // Keep labels within the canvas without pinning off-screen nodes to its edges.
      const screenX = n.x * k + x;
      if (screenX < 0 || screenX > s.size.w) continue;
      const limit = Math.min(42, Math.max(6, Math.floor((s.size.w - 16) / (size * k * 0.7))));
      const label = n.title.length > limit ? n.title.slice(0, limit - 1) + "…" : n.title;
      const width = Math.max(1, (s.size.w - 16) / k);
      const inset = (Math.min(width, ctx.measureText(label).width) * k) / 2 + 8;
      const labelX = Math.max(inset, Math.min(screenX, s.size.w - inset));
      ctx.fillText(label, (labelX - x) / k, n.y! + radius(n) + 4 / k, width);
    }
    ctx.globalAlpha = 1;
  }

  const fit = (animate = true) => {
    const ns = s.nodes.filter((n) => n.x != null);
    if (!ns.length || !s.size.w) return;
    let x0 = Infinity,
      y0 = Infinity,
      x1 = -Infinity,
      y1 = -Infinity;
    for (const n of ns) {
      x0 = Math.min(x0, n.x!);
      y0 = Math.min(y0, n.y!);
      x1 = Math.max(x1, n.x!);
      y1 = Math.max(y1, n.y!);
    }
    const pad = compact ? 36 : 90;
    const k = Math.min(
      compact ? 1.3 : 2,
      Math.max(0.2, Math.min((s.size.w - pad * 2) / (x1 - x0 || 1), (s.size.h - pad * 2) / (y1 - y0 || 1))),
    );
    moveTo({ k, x: s.size.w / 2 - ((x0 + x1) / 2) * k, y: s.size.h / 2 - ((y0 + y1) / 2) * k }, animate);
  };

  const moveTo = (to: { k: number; x: number; y: number }, animate = true) => {
    cancelAnimationFrame(s.anim);
    if (!animate) {
      s.view = to;
      draw();
      return;
    }
    const from = { ...s.view };
    const t0 = performance.now();
    const step = (t: number) => {
      const p = Math.min(1, (t - t0) / 450);
      const e = 1 - Math.pow(1 - p, 3);
      s.view = { k: from.k + (to.k - from.k) * e, x: from.x + (to.x - from.x) * e, y: from.y + (to.y - from.y) * e };
      paint();
      if (p < 1) s.anim = requestAnimationFrame(step);
    };
    s.anim = requestAnimationFrame(step);
  };

  useImperativeHandle(handle, () => ({
    fit: () => fit(),
    centerOn: (id) => {
      const n = s.nodes.find((x) => x.id === id);
      if (n?.x == null) return;
      const k = Math.max(s.view.k, 1.3);
      moveTo({ k, x: s.size.w / 2 - n.x * k, y: s.size.h / 2 - n.y! * k });
    },
  }));

  // (Re)start the layout when the graph changes, keeping known positions.
  useEffect(() => {
    const old = new Map(s.nodes.map((n) => [n.id, n]));
    const nodes = graph.nodes.map((n) => {
      const o = old.get(n.id);
      return o ? { ...n, x: o.x, y: o.y, vx: o.vx, vy: o.vy } : { ...n };
    });
    if (focus) {
      const f = nodes.find((n) => n.id === focus);
      if (f) ((f.fx = 0), (f.fy = 0));
    }
    const links = graph.links.map((l) => ({ ...l }));
    const adj = new Map<string, Set<string>>();
    for (const l of links) {
      const a = l.source as string,
        b = l.target as string;
      if (!adj.has(a)) adj.set(a, new Set());
      if (!adj.has(b)) adj.set(b, new Set());
      adj.get(a)!.add(b);
      adj.get(b)!.add(a);
    }
    s.nodes = nodes;
    s.links = links;
    s.adj = adj;
    const fresh = nodes.some((n) => !old.has(n.id));
    s.sim?.stop();
    const sim = forceSimulation<GNode, GLink>(nodes)
      .force(
        "link",
        forceLink<GNode, GLink>(links)
          .id((d) => d.id)
          .distance(compact ? 55 : 80)
          .strength(0.5),
      )
      .force(
        "charge",
        forceManyBody<GNode>()
          .strength(compact ? -160 : -260)
          .distanceMax(500),
      )
      .force("x", forceX<GNode>(0).strength(0.045))
      .force("y", forceY<GNode>(0).strength(0.045))
      .force(
        "collide",
        forceCollide<GNode>((n) => radius(n) + (compact ? 10 : 16)),
      )
      .alpha(fresh || !s.fitted ? 1 : 0.3)
      .on("tick", () => {
        if (!s.fitted && sim.alpha() < 0.25) {
          s.fitted = true;
          fit(false);
        }
        draw();
      })
      .on("end", () => {
        if (!s.userMoved) fit();
      });
    s.sim = sim;
    return () => {
      sim.stop();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [graph, focus, compact]);

  useEffect(() => {
    if (focus) ((s.fitted = false), (s.userMoved = false)); // a local graph refits when the note changes
  }, [focus, s]);

  useEffect(draw); // selection, highlight and theme changes

  // Canvas size follows its box.
  useEffect(() => {
    const el = wrap.current!;
    const ro = new ResizeObserver(() => {
      const { width, height } = el.getBoundingClientRect();
      const c = canvas.current!;
      const dpr = window.devicePixelRatio || 1;
      c.width = Math.round(width * dpr);
      c.height = Math.round(height * dpr);
      c.style.width = `${width}px`;
      c.style.height = `${height}px`;
      s.size = { w: width, h: height };
      // Centre the first frame and refit on resize until the reader pans or zooms.
      if (!s.userMoved && width && height) fit(false);
      draw();
    });
    ro.observe(el);
    const mo = new MutationObserver(draw); // theme switch
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme"] });
    return () => (ro.disconnect(), mo.disconnect());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Pointer: drag nodes, pan, zoom, hover, select, open.
  useEffect(() => {
    const c = canvas.current!;
    const world = (e: { clientX: number; clientY: number }) => {
      const r = c.getBoundingClientRect();
      return { x: (e.clientX - r.left - s.view.x) / s.view.k, y: (e.clientY - r.top - s.view.y) / s.view.k };
    };
    const hit = (p: { x: number; y: number }) => {
      let best: GNode | null = null;
      let bestD = Infinity;
      for (const n of s.nodes) {
        if (n.x == null) continue;
        const d = Math.hypot(n.x - p.x, n.y! - p.y);
        if (d < radius(n) + 6 / s.view.k && d < bestD) ((best = n), (bestD = d));
      }
      return best;
    };
    let drag: { node: GNode | null; sx: number; sy: number; vx: number; vy: number; moved: boolean } | null = null;

    const down = (e: PointerEvent) => {
      c.setPointerCapture(e.pointerId);
      const node = hit(world(e));
      drag = { node, sx: e.clientX, sy: e.clientY, vx: s.view.x, vy: s.view.y, moved: false };
      if (node) {
        node.fx = node.x;
        node.fy = node.y;
      }
    };
    const move = (e: PointerEvent) => {
      if (!drag) {
        const n = hit(world(e));
        const id = n?.id ?? null;
        if (id !== s.hover) {
          s.hover = id;
          c.style.cursor = id ? "pointer" : "grab";
          draw();
        }
        return;
      }
      const dx = e.clientX - drag.sx,
        dy = e.clientY - drag.sy;
      if (Math.hypot(dx, dy) > 3) drag.moved = true;
      if (!drag.moved) return;
      if (drag.node) {
        const p = world(e);
        drag.node.fx = p.x;
        drag.node.fy = p.y;
        s.sim?.alphaTarget(0.25).restart();
      } else {
        c.style.cursor = "grabbing";
        s.userMoved = true;
        s.view = { ...s.view, x: drag.vx + dx, y: drag.vy + dy };
        draw();
      }
    };
    const up = () => {
      if (!drag) return;
      const { node, moved } = drag;
      if (node && node.id !== focus) ((node.fx = null), (node.fy = null));
      s.sim?.alphaTarget(0);
      if (!moved) onSelect?.(node ? node.id : null);
      c.style.cursor = s.hover ? "pointer" : "grab";
      drag = null;
    };
    const dbl = (e: MouseEvent) => {
      const n = hit(world(e));
      if (n) onOpen?.(n.id);
    };
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      s.userMoved = true;
      const r = c.getBoundingClientRect();
      const mx = e.clientX - r.left,
        my = e.clientY - r.top;
      const k = Math.min(4, Math.max(0.15, s.view.k * Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015))));
      s.view = { k, x: mx - ((mx - s.view.x) * k) / s.view.k, y: my - ((my - s.view.y) * k) / s.view.k };
      draw();
    };
    const leave = () => {
      if (s.hover) ((s.hover = null), draw());
    };
    c.addEventListener("pointerdown", down);
    c.addEventListener("pointermove", move);
    c.addEventListener("pointerup", up);
    c.addEventListener("pointercancel", up);
    c.addEventListener("pointerleave", leave);
    c.addEventListener("dblclick", dbl);
    c.addEventListener("wheel", wheel, { passive: false });
    return () => {
      c.removeEventListener("pointerdown", down);
      c.removeEventListener("pointermove", move);
      c.removeEventListener("pointerup", up);
      c.removeEventListener("pointercancel", up);
      c.removeEventListener("pointerleave", leave);
      c.removeEventListener("dblclick", dbl);
      c.removeEventListener("wheel", wheel);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [onSelect, onOpen, focus]);

  return (
    <div ref={wrap} className="relative h-full w-full overflow-hidden">
      <canvas ref={canvas} className="absolute inset-0 cursor-grab touch-none" />
    </div>
  );
}

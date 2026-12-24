// The chart of many generations of the Family tree: the ancestors of one
// person above, their descendants below (laid out by the server,
// familytree/chart.go), moved with a finger or the mouse, zoomed with two
// fingers, the wheel or the buttons; and its print view on A4 or A3 paper,
// "to share" (people who may be alive keep only their surname) or whole.
import { useCallback, useEffect, useMemo, useRef, useState, type PointerEvent as RPointerEvent } from "react";
import { createPortal } from "react-dom";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronUp, Crosshair, Lock, Maximize, Minus, Plus, Printer } from "lucide-react";
import { api, q } from "../../lib/api";
import { locale, tr, trn } from "../../lib/i18n";
import { fullName, lifeSpan, photoURL, type FTTree } from "../../lib/familytree";
import {
  bestPaper, BOX_H, BOX_W, centerOn, fit, givenOf, layout, MAX_GENERATIONS, pinch, sheet, zoomAt,
  type ChartResponse, type Layout, type Orientation, type Paper, type View,
} from "../../lib/familytreeChart";
import { Button, Checkbox, ErrorBox, Field, IconButton, Modal, Select, Spinner } from "../../components/ui";

const GENS_KEY = "strata-familytree-generations";
const cut = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1) + "…" : s);

function savedGenerations(): [number, number] {
  try {
    const v = JSON.parse(localStorage.getItem(GENS_KEY) ?? "");
    if (Array.isArray(v) && v.length === 2 && v.every((n) => Number.isInteger(n) && n >= 0 && n <= MAX_GENERATIONS)) return [v[0], v[1]];
  } catch { /* none saved */ }
  return [4, 2];
}

function useChart(tree: FTTree, root: string, up: number, down: number, hide: boolean, enabled = true) {
  return useQuery({
    queryKey: ["familytree-chart", tree.id, root, up, down, hide, tree.updated],
    queryFn: () => api.get<ChartResponse>(`/api/familytree/trees/${tree.id}/chart${q({ root, up: String(up), down: String(down), ...(hide ? { living: "hide" } : {}) })}`),
    enabled,
    placeholderData: (prev) => prev,
  });
}

/** Box colours: on screen they follow the theme, on paper they are fixed. */
function tones(sex: string | undefined, print: boolean) {
  if (print) return { fill: sex === "M" ? "#eef5fc" : sex === "F" ? "#fcf0f3" : "#f4f4f5", stroke: "#8a8f98", bar: sex === "M" ? "#3b82f6" : sex === "F" ? "#e11d48" : "#a1a1aa" };
  return { fill: "var(--panel)", stroke: "var(--border)", bar: sex === "M" ? "#38bdf8" : sex === "F" ? "#fb7185" : "var(--muted)" };
}

/** The boxes and lines, for the screen and for paper. */
function ChartBoxes({ lay, tree, photos, print, onOpen, onMore }: {
  lay: Layout; tree: FTTree; photos: Record<string, string>; print?: boolean; onOpen?: (id: string) => void; onMore?: (id: string) => void;
}) {
  const living = tr("Living");
  const ink = print ? "#111" : "var(--text)", muted = print ? "#555" : "var(--muted)";
  return (
    <>
      <g fill="none" stroke={print ? "#9ca3af" : "var(--border)"} strokeWidth={1.5}>
        {lay.lines.map((d, i) => <path key={i} d={d} />)}
      </g>
      {lay.boxes.map(({ node: n, left, top }) => {
        const t = tones(n.sex, !!print);
        const photo = !print && !n.living ? photos[n.id] : undefined;
        const tx = photo ? 58 : 14, room = photo ? 17 : 21;
        const name = givenOf(n, living) + (n.surname ? " " + n.surname : "");
        const life = lifeSpan(n);
        const partner = n.partners?.[0];
        const pLine = partner ? "⚭ " + cut(givenOf(partner, living) + (partner.surname ? " " + partner.surname : ""), room - 2) + (n.partners!.length > 1 ? ` +${n.partners!.length - 1}` : "") : "";
        const isRoot = n.gen === 0;
        const label = [name, life, pLine].filter(Boolean).join(", ");
        return (
          <g key={n.key} transform={`translate(${left} ${top})`} data-id={n.id} data-key={n.key}
            role={onOpen ? "button" : undefined} tabIndex={onOpen ? 0 : undefined} aria-label={onOpen ? label : undefined}
            onKeyDown={onOpen ? (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onOpen(n.id); } } : undefined}
            className={onOpen ? "cursor-pointer outline-none [&:focus-visible>rect:first-child]:stroke-[var(--accent)]" : undefined}>
            <rect width={BOX_W} height={BOX_H} rx={12} fill={t.fill} stroke={isRoot && !print ? "var(--accent)" : t.stroke} strokeWidth={isRoot ? 2.5 : 1} strokeDasharray={n.again ? "5 4" : undefined} />
            <rect x={0} y={10} width={4} height={BOX_H - 20} rx={2} fill={t.bar} />
            {photo && <>
              <clipPath id={`ftc-${n.key}`}><circle cx={32} cy={BOX_H / 2} r={20} /></clipPath>
              <image href={photoURL(tree.id, n.id, photo)} x={12} y={BOX_H / 2 - 20} width={40} height={40} preserveAspectRatio="xMidYMid slice" clipPath={`url(#ftc-${n.key})`} />
            </>}
            <text x={tx} y={pLine ? 21 : 27} fontSize={13.5} fontWeight={600} fill={ink}>{cut(name, room)}</text>
            <text x={tx} y={pLine ? 38 : 46} fontSize={12} fill={muted}>{n.again ? tr("(shown elsewhere)") : life || " "}</text>
            {pLine && <text x={tx} y={55} fontSize={11.5} fill={muted}>{pLine}</text>}
            {n.more && onMore && !n.again && (
              <g transform={`translate(${BOX_W - 22} ${n.gen <= 0 ? -10 : BOX_H - 10})`} data-more={n.id} role="button" aria-label={tr("Show the relatives of {0}", name)}>
                <circle cx={10} cy={10} r={11} fill="var(--accent)" />
                <path d={n.gen <= 0 ? "M5 12l5-5 5 5" : "M5 8l5 5 5-5"} stroke="white" strokeWidth={2} fill="none" strokeLinecap="round" />
              </g>
            )}
            {n.more && print && <text x={BOX_W - 10} y={n.gen <= 0 ? 12 : BOX_H - 5} textAnchor="end" fontSize={11} fill={muted}>{n.gen <= 0 ? "▲" : "▼"}</text>}
          </g>
        );
      })}
    </>
  );
}

/** The chart on screen: pan, zoom, tap a box. */
export function ChartView({ tree, root, onOpen, onFocus }: { tree: FTTree; root: string; onOpen: (id: string) => void; onFocus: (id: string) => void }) {
  const [[up, down], setGens] = useState(savedGenerations);
  const [printing, setPrinting] = useState(false);
  useEffect(() => { localStorage.setItem(GENS_KEY, JSON.stringify([up, down])); }, [up, down]);
  const c = useChart(tree, root, up, down, false);
  const lay = useMemo(() => (c.data ? layout(c.data.chart) : null), [c.data]);

  const box = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [view, setView] = useState<View | null>(null);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setSize({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // A new chart (another person, other generations): readable first —
  // the whole chart when it fits at a readable size, the person otherwise.
  const home = useCallback((): View | null => {
    if (!lay || !size.w) return null;
    const f = fit(lay.width, lay.height, size.w, size.h);
    if (f.k >= 0.55 || !lay.root) return f;
    return centerOn(lay.root.left + BOX_W / 2, lay.root.top + BOX_H / 2, size.w < 640 ? 0.75 : 0.9, size.w, size.h);
  }, [lay, size.w, size.h]);
  const chartKey = c.data ? `${c.data.chart.root}/${c.data.chart.up}/${c.data.chart.down}/${c.data.chart.nodes.length}` : "";
  const shown = useRef("");
  useEffect(() => {
    if (!chartKey || !size.w || shown.current === chartKey) return;
    shown.current = chartKey;
    setView(home());
  }, [chartKey, size.w, home]);

  // Gestures: one pointer moves, two zoom; a tap opens the box under it.
  const pts = useRef(new Map<number, [number, number]>());
  const g = useRef<{ start: View; at: Map<number, [number, number]>; moved: boolean; target?: Element | null } | null>(null);
  const local = (e: { clientX: number; clientY: number }): [number, number] => {
    const r = box.current!.getBoundingClientRect();
    return [e.clientX - r.left, e.clientY - r.top];
  };
  const down_ = (e: RPointerEvent) => {
    if (!view || (e.pointerType === "mouse" && e.button !== 0)) return;
    box.current!.setPointerCapture(e.pointerId);
    pts.current.set(e.pointerId, local(e));
    g.current = { start: view, at: new Map(pts.current), moved: pts.current.size > 1 || !!g.current?.moved, target: pts.current.size === 1 ? (e.target as Element) : null };
  };
  const move = (e: RPointerEvent) => {
    if (!pts.current.has(e.pointerId) || !g.current) return;
    pts.current.set(e.pointerId, local(e));
    const s = g.current;
    const ids = [...s.at.keys()].filter((id) => pts.current.has(id));
    if (ids.length >= 2) {
      const [a, b] = ids;
      setView(pinch(s.start, s.at.get(a)!, s.at.get(b)!, pts.current.get(a)!, pts.current.get(b)!));
      s.moved = true;
    } else if (ids.length === 1) {
      const p0 = s.at.get(ids[0])!, p1 = pts.current.get(ids[0])!;
      if (Math.hypot(p1[0] - p0[0], p1[1] - p0[1]) > 6) s.moved = true;
      if (s.moved) setView({ ...s.start, x: s.start.x + p1[0] - p0[0], y: s.start.y + p1[1] - p0[1] });
    }
  };
  const up_ = (e: RPointerEvent) => {
    if (!pts.current.has(e.pointerId)) return;
    pts.current.delete(e.pointerId);
    const s = g.current;
    if (pts.current.size === 0) {
      g.current = null;
      if (s && !s.moved && s.target && e.type === "pointerup") {
        const more = s.target.closest("[data-more]")?.getAttribute("data-more");
        const id = s.target.closest("[data-id]")?.getAttribute("data-id");
        if (more) onFocus(more);
        else if (id) onOpen(id);
      }
    } else if (view) {
      // One finger left: it moves on from here.
      g.current = { start: view, at: new Map(pts.current), moved: true };
    }
  };
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = el.getBoundingClientRect();
      setView((v) => (v ? zoomAt(v, Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.0015)), e.clientX - r.left, e.clientY - r.top) : v));
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, []);
  const zoom = (f: number) => setView((v) => (v ? zoomAt(v, f, size.w / 2, size.h / 2) : v));
  const keys = (e: React.KeyboardEvent) => {
    if (e.target !== box.current) return;
    const step = 60;
    const m: Record<string, () => void> = {
      ArrowLeft: () => setView((v) => v && { ...v, x: v.x + step }), ArrowRight: () => setView((v) => v && { ...v, x: v.x - step }),
      ArrowUp: () => setView((v) => v && { ...v, y: v.y + step }), ArrowDown: () => setView((v) => v && { ...v, y: v.y - step }),
      "+": () => zoom(1.25), "=": () => zoom(1.25), "-": () => zoom(0.8), "0": () => setView(home()),
    };
    if (m[e.key]) { e.preventDefault(); m[e.key](); }
  };

  const gens = (n: number) => Array.from({ length: MAX_GENERATIONS + 1 }, (_, i) => <option key={i} value={i}>{i === 0 ? tr("None") : String(i)}</option>).slice(0, n + 1);
  const ch = c.data?.chart;
  const person = tree.people.find((p) => p.id === (ch?.root ?? root));
  return (
    <div className="pb-4">
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <Field label={tr("Generations above")} className="w-36"><Select value={up} onChange={(e) => setGens([+e.target.value, down])}>{gens(MAX_GENERATIONS)}</Select></Field>
        <Field label={tr("Generations below")} className="w-36"><Select value={down} onChange={(e) => setGens([up, +e.target.value])}>{gens(MAX_GENERATIONS)}</Select></Field>
        <div className="ml-auto flex items-center gap-1">
          <IconButton title={tr("Zoom out")} onClick={() => zoom(0.8)}><Minus size={16} /></IconButton>
          <IconButton title={tr("Zoom in")} onClick={() => zoom(1.25)}><Plus size={16} /></IconButton>
          <IconButton title={tr("See the whole chart")} onClick={() => lay && size.w && setView(fit(lay.width, lay.height, size.w, size.h))}><Maximize size={16} /></IconButton>
          {lay?.root && <IconButton title={tr("Back to {0}", person ? fullName(person) : "")} onClick={() => setView(centerOn(lay.root!.left + BOX_W / 2, lay.root!.top + BOX_H / 2, Math.max(view?.k ?? 0.9, 0.75), size.w, size.h))}><Crosshair size={16} /></IconButton>}
          <Button icon={<Printer size={15} />} disabled={!ch} onClick={() => setPrinting(true)}>{tr("Print")}</Button>
        </div>
      </div>
      <ErrorBox error={c.error} />
      <div ref={box} tabIndex={0} onKeyDown={keys} onPointerDown={down_} onPointerMove={move} onPointerUp={up_} onPointerCancel={up_}
        role="application" aria-label={tr("Chart of the family of {0}. Drag to move, pinch or use + and - to zoom, Enter on a person opens their details.", person ? fullName(person) : "")}
        className="relative h-[68vh] min-h-[340px] touch-none overflow-hidden rounded-xl border border-line bg-panel-2/40 outline-none select-none focus-visible:ring-2 focus-visible:ring-accent">
        {!lay ? <div className="flex h-full items-center justify-center">{c.isLoading && <Spinner />}</div> : view && (
          <svg width="100%" height="100%" className="block" style={{ fontFamily: "inherit" }}>
            <g transform={`translate(${view.x} ${view.y}) scale(${view.k})`}>
              <ChartBoxes lay={lay} tree={tree} photos={c.data!.photos} onOpen={onOpen} onMore={onFocus} />
            </g>
          </svg>
        )}
        {c.isFetching && lay && <div className="absolute right-3 top-3"><Spinner /></div>}
      </div>
      {ch && (
        <p className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-muted">
          <span>{trn(ch.nodes.length, "1 person in the chart", "{0} people in the chart", ch.nodes.length)}</span>
          <span className="inline-flex items-center gap-1"><ChevronUp size={13} /><ChevronDown size={13} />{tr("A round button shows the relatives beyond: the chart then centres on that person.")}</span>
          {ch.cut && <span className="text-warn">{tr("The chart is too big to be shown whole: choose fewer generations.")}</span>}
        </p>
      )}
      {printing && ch && <PrintModal tree={tree} root={ch.root} up={up} down={down} onClose={() => setPrinting(false)} />}
    </div>
  );
}

/* ---------- Printing ---------- */

const HEAD_MM = 16;

function PrintModal({ tree, root, up, down, onClose }: { tree: FTTree; root: string; up: number; down: number; onClose: () => void }) {
  const [share, setShare] = useState(true);
  const c = useChart(tree, root, up, down, share);
  const lay = useMemo(() => (c.data ? layout(c.data.chart) : null), [c.data]);
  const [paper, setPaper] = useState<Paper | null>(null);
  const [orientation, setOrientation] = useState<Orientation>("landscape");
  const best = lay ? bestPaper(lay.width, lay.height).paper : "A4";
  const sz: Paper = paper ?? best;
  const [go, setGo] = useState(false);
  const person = tree.people.find((p) => p.id === root);
  const title = tr("The family of {0}", person ? fullName(person) : tree.name);

  useEffect(() => {
    if (!go) return;
    const style = document.createElement("style");
    style.textContent = `@page{size:${sz} ${orientation};margin:10mm}`;
    document.head.appendChild(style);
    document.documentElement.classList.add("familytree-printing");
    const t = setTimeout(() => {
      window.print();
      setGo(false);
    }, 300);
    return () => { clearTimeout(t); style.remove(); document.documentElement.classList.remove("familytree-printing"); };
  }, [go, sz, orientation]);

  const page = sheet(sz, orientation);
  const hidden = c.data?.chart.hidden ?? 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Printer size={16} />{tr("Print the chart")}</span>}
      footer={<>
        <Button onClick={onClose}>{tr("Close")}</Button>
        <Button variant="primary" icon={<Printer size={15} />} disabled={!lay || c.isFetching} onClick={() => setGo(true)}>{tr("Print or save as PDF")}</Button>
      </>}>
      <div className="space-y-4">
        <div className="grid grid-cols-2 gap-3">
          <Field label={tr("Paper")}>
            <Select value={sz} onChange={(e) => setPaper(e.target.value as Paper)}>
              <option value="A4">A4</option>
              <option value="A3">A3</option>
            </Select>
          </Field>
          <Field label={tr("Orientation")}>
            <Select value={orientation} onChange={(e) => setOrientation(e.target.value as Orientation)}>
              <option value="landscape">{tr("Landscape")}</option>
              <option value="portrait">{tr("Portrait")}</option>
            </Select>
          </Field>
        </div>
        {best === "A3" && sz === "A4" && <p className="text-[12.5px] text-muted">{tr("This chart is wide: on A4 the names will be small. A3 reads better.")}</p>}
        <div className="rounded-lg border border-line p-3">
          <Checkbox checked={share} onChange={setShare} label={<span className="inline-flex items-center gap-1.5 text-[13.5px] font-medium"><Lock size={14} className="text-accent" />{tr("To share (recommended)")}</span>} />
          <p className="mt-1 pl-6 text-[12.5px] text-muted">{share
            ? tr("People who may still be alive keep only their surname: no first name, dates or photo. For a chart given or shown to others.")
            : tr("Everyone with every detail: for you and your close family.")}</p>
        </div>
        {c.isLoading ? <Spinner /> : <ErrorBox error={c.error} />}
        {lay && <p className="text-[12.5px] text-muted">
          {trn(lay.boxes.length, "1 person", "{0} people", lay.boxes.length)}
          {share && hidden > 0 && <> · {trn(hidden, "1 person shown without details", "{0} people shown without details", hidden)}</>}
        </p>}
        <p className="text-[12px] text-muted">{tr("In the print window, choose your printer, or \"Save as PDF\" to keep a file.")}</p>
      </div>
      {go && lay && c.data && createPortal(
        <div className="familytree-print-root" style={{ color: "#111", background: "#fff" }}>
          <div style={{ height: `${HEAD_MM}mm`, display: "flex", alignItems: "flex-end", justifyContent: "space-between", borderBottom: "0.3mm solid #999", paddingBottom: "2mm", fontFamily: "system-ui, sans-serif" }}>
            <div>
              <div style={{ fontSize: "14pt", fontWeight: 600 }}>{title}</div>
              <div style={{ fontSize: "9pt", color: "#555" }}>{[tree.name, new Date().toLocaleDateString(locale, { day: "numeric", month: "long", year: "numeric" })].join(" · ")}</div>
            </div>
            {share && hidden > 0 && <div style={{ fontSize: "8.5pt", color: "#555", maxWidth: "45%", textAlign: "right" }}>{tr("People who may still be alive are shown with their surname only.")}</div>}
          </div>
          <PrintedChart lay={lay} tree={tree} w={page.w} h={page.h - HEAD_MM - 2} />
        </div>,
        document.body,
      )}
    </Modal>
  );
}

function PrintedChart({ lay, tree, w, h }: { lay: Layout; tree: FTTree; w: number; h: number }) {
  return (
    <svg width={`${w}mm`} height={`${h}mm`} viewBox={`0 0 ${lay.width} ${lay.height}`} preserveAspectRatio="xMidYMid meet" style={{ display: "block", marginTop: "2mm", fontFamily: "system-ui, sans-serif" }}>
      <ChartBoxes lay={lay} tree={tree} photos={{}} print />
    </svg>
  );
}


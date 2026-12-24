// The chart of many generations of the Family tree (pages/FamilyTree.tsx):
// the layout comes from the server (api/h_familytree.go, familytree/chart.go)
// in columns and generations; this turns it into boxes and lines, and holds
// the arithmetic of panning and zooming (mouse, wheel, two fingers) and of
// the printed pages.
import type { FTDate, FTEvent } from "./familytree";

export interface ChartPartner { id: string; given: string; surname: string; sex?: string; living?: boolean; married?: FTDate; divorced?: boolean }
export interface ChartNode {
  key: string; id: string; given: string; surname: string; sex?: string;
  birth?: FTEvent; death?: FTEvent; dead?: boolean; living?: boolean;
  gen: number; x: number; link?: string; partners?: ChartPartner[]; again?: boolean; more?: boolean;
}
export interface Chart { root: string; up: number; down: number; width: number; nodes: ChartNode[]; hidden: number; cut?: boolean }
export interface ChartResponse { name: string; chart: Chart; photos: Record<string, string> }

/** Size of a box and the room between boxes, in SVG units. */
export const BOX_W = 188, BOX_H = 66, GAP_X = 20, GAP_Y = 54;
export const COL = BOX_W + GAP_X, ROW = BOX_H + GAP_Y;
export const MAX_GENERATIONS = 12;

export interface Box { node: ChartNode; left: number; top: number }
export interface Layout { boxes: Box[]; lines: string[]; width: number; height: number; root?: Box }

/** Boxes (top-left corners) and the elbow lines between a box and the box it hangs from. */
export function layout(c: Chart): Layout {
  const top = -c.up;
  const boxes: Box[] = c.nodes.map((node) => ({ node, left: node.x * COL + GAP_X / 2, top: (node.gen - top) * ROW + GAP_Y / 2 }));
  const byKey = new Map(boxes.map((b) => [b.node.key, b]));
  const lines: string[] = [];
  for (const b of boxes) {
    const o = b.node.link ? byKey.get(b.node.link) : undefined;
    if (!o) continue;
    const [up, low] = b.node.gen < o.node.gen ? [b, o] : [o, b];
    const ux = up.left + BOX_W / 2, uy = up.top + BOX_H, lx = low.left + BOX_W / 2, ly = low.top;
    const m = (uy + ly) / 2;
    lines.push(`M${ux} ${uy}V${m}H${lx}V${ly}`);
  }
  return {
    boxes, lines,
    width: Math.max(1, c.width) * COL,
    height: (c.up + c.down + 1) * ROW,
    root: boxes.find((b) => b.node.gen === 0),
  };
}

/** A view of the chart: scale k, then a move of (x, y) screen pixels. */
export interface View { k: number; x: number; y: number }
export const MIN_K = 0.08, MAX_K = 2.5;
const clampK = (k: number) => Math.min(MAX_K, Math.max(MIN_K, k));

/** The whole chart in the viewport (never bigger than life). */
export function fit(w: number, h: number, vw: number, vh: number, pad = 16): View {
  const k = clampK(Math.min(1, (vw - 2 * pad) / w, (vh - 2 * pad) / h));
  return { k, x: (vw - w * k) / 2, y: (vh - h * k) / 2 };
}

/** The view centred on a point of the chart (the root box), at scale k. */
export function centerOn(cx: number, cy: number, k: number, vw: number, vh: number): View {
  k = clampK(k);
  return { k, x: vw / 2 - cx * k, y: vh / 2 - cy * k };
}

/** Zoom by f around the screen point (px, py), which stays under the finger. */
export function zoomAt(v: View, f: number, px: number, py: number): View {
  const k = clampK(v.k * f);
  const r = k / v.k;
  return { k, x: px - (px - v.x) * r, y: py - (py - v.y) * r };
}

/** Two fingers: the view that keeps the chart point first under the old
 *  middle of the fingers under the new middle, scaled by the change of distance. */
export function pinch(start: View, a0: [number, number], b0: [number, number], a1: [number, number], b1: [number, number]): View {
  const d0 = Math.hypot(a0[0] - b0[0], a0[1] - b0[1]) || 1, d1 = Math.hypot(a1[0] - b1[0], a1[1] - b1[1]) || 1;
  const m0: [number, number] = [(a0[0] + b0[0]) / 2, (a0[1] + b0[1]) / 2], m1: [number, number] = [(a1[0] + b1[0]) / 2, (a1[1] + b1[1]) / 2];
  const k = clampK(start.k * (d1 / d0));
  // The chart point under m0 before the gesture…
  const cx = (m0[0] - start.x) / start.k, cy = (m0[1] - start.y) / start.k;
  // …is under m1 after it.
  return { k, x: m1[0] - cx * k, y: m1[1] - cy * k };
}

/** Paper sizes in millimetres (portrait). */
export const PAPER = { A4: [210, 297], A3: [297, 420] } as const;
export type Paper = keyof typeof PAPER;
export type Orientation = "landscape" | "portrait";

/** The printable area of a sheet (mm), margins taken off. */
export function sheet(paper: Paper, o: Orientation, margin = 10): { w: number; h: number } {
  const [a, b] = PAPER[paper];
  const [w, h] = o === "landscape" ? [b, a] : [a, b];
  return { w: w - 2 * margin, h: h - 2 * margin };
}

/** The paper the chart reads best on: the orientation of its shape, and the
 *  smallest sheet on which a box is still about 2 cm wide (A3 otherwise). */
export function bestPaper(w: number, h: number): { paper: Paper; orientation: Orientation } {
  const orientation: Orientation = w >= h ? "landscape" : "portrait";
  const s = sheet("A4", orientation);
  const scale = Math.min(s.w / w, s.h / h); // mm per unit
  return { paper: BOX_W * scale >= 20 ? "A4" : "A3", orientation };
}

/** "Léa" / "Living" / "?" — the first name shown in a box. */
export function givenOf(p: { given: string; living?: boolean }, living: string): string {
  return p.living ? living : p.given || "?";
}

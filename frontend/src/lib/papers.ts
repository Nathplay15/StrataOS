// "My papers": the pure parts of the app (api/h_papers.go): category names,
// what a date means in plain words, and the scanner's maths — the four
// corners of a sheet straightened into a rectangle (perspective), and the
// "document" look (grey, white paper, dark ink).
import { tr, trn } from "./i18n";

export const CATEGORIES = ["bills", "taxes", "id", "insurance", "health", "bank", "house", "car", "work", "school", "other"] as const;
export type Category = (typeof CATEGORIES)[number];

export function categoryName(c: string): string {
  switch (c) {
    case "bills": return tr("Bills");
    case "taxes": return tr("Taxes");
    case "id": return tr("Identity papers");
    case "insurance": return tr("Insurance");
    case "health": return tr("Health");
    case "bank": return tr("Bank");
    case "house": return tr("Home");
    case "car": return tr("Car");
    case "work": return tr("Work and pay");
    case "school": return tr("School");
    default: return tr("Other papers");
  }
}

/** The tone of a date: overdue or close (danger), coming (warn), far (neutral). */
export function dateTone(daysLeft: number): "danger" | "warn" | "neutral" {
  if (daysLeft <= 7) return "danger";
  if (daysLeft <= 60) return "warn";
  return "neutral";
}

/** Days from today (local) to a YYYY-MM-DD date. */
export function daysUntil(date: string, now = new Date()): number {
  const [y, m, d] = date.split("-").map(Number);
  const a = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
  return Math.round((Date.UTC(y, m - 1, d) - a) / 86_400_000);
}

/** What a date of a paper means, in plain words ("Ends in 12 days"). */
export function dateText(kind: "expiry" | "due", daysLeft: number): string {
  if (kind === "due") {
    if (daysLeft < 0) return tr("Payment date passed");
    if (daysLeft === 0) return tr("To pay or answer today");
    return trn(daysLeft, "To pay or answer within {0} day", "To pay or answer within {0} days");
  }
  if (daysLeft < 0) return trn(-daysLeft, "Ended {0} day ago", "Ended {0} days ago");
  if (daysLeft === 0) return tr("Ends today");
  if (daysLeft > 60) {
    const months = Math.round(daysLeft / 30.4);
    return trn(months, "Ends in {0} month", "Ends in {0} months");
  }
  return trn(daysLeft, "Ends in {0} day", "Ends in {0} days");
}

export interface Pt { x: number; y: number }

/** The default corners of a picture: a little inside its edges. */
export function defaultQuad(w: number, h: number): Pt[] {
  const dx = w * 0.04, dy = h * 0.04;
  return [{ x: dx, y: dy }, { x: w - dx, y: dy }, { x: w - dx, y: h - dy }, { x: dx, y: h - dy }];
}

const dist = (a: Pt, b: Pt) => Math.hypot(a.x - b.x, a.y - b.y);

/** The size of the straightened sheet: its longest opposite sides, capped. */
export function quadSize(q: Pt[], maxSide = 2200): { w: number; h: number } {
  let w = Math.max(dist(q[0], q[1]), dist(q[3], q[2]));
  let h = Math.max(dist(q[0], q[3]), dist(q[1], q[2]));
  const k = Math.min(1, maxSide / Math.max(w, h, 1));
  w = Math.max(1, Math.round(w * k));
  h = Math.max(1, Math.round(h * k));
  return { w, h };
}

/** Solves a linear system (Gaussian elimination with pivoting). */
function solve(a: number[][], b: number[]): number[] {
  const n = b.length;
  const m = a.map((r, i) => [...r, b[i]]);
  for (let c = 0; c < n; c++) {
    let p = c;
    for (let r = c + 1; r < n; r++) if (Math.abs(m[r][c]) > Math.abs(m[p][c])) p = r;
    [m[c], m[p]] = [m[p], m[c]];
    const d = m[c][c] || 1e-12;
    for (let r = 0; r < n; r++) {
      if (r === c) continue;
      const f = m[r][c] / d;
      for (let k = c; k <= n; k++) m[r][k] -= f * m[c][k];
    }
  }
  return m.map((r, i) => r[n] / (r[i] || 1e-12));
}

/** The perspective (homography) sending the rectangle w×h onto the quad
 *  (corners clockwise from top left): returns a point mapper. */
export function homography(q: Pt[], w: number, h: number): (x: number, y: number) => Pt {
  const src: Pt[] = [{ x: 0, y: 0 }, { x: w, y: 0 }, { x: w, y: h }, { x: 0, y: h }];
  const A: number[][] = [];
  const B: number[] = [];
  for (let i = 0; i < 4; i++) {
    const { x, y } = src[i];
    const { x: u, y: v } = q[i];
    A.push([x, y, 1, 0, 0, 0, -u * x, -u * y]); B.push(u);
    A.push([0, 0, 0, x, y, 1, -v * x, -v * y]); B.push(v);
  }
  const [a, b, c, d, e, f, g, hh] = solve(A, B);
  return (x, y) => {
    const z = g * x + hh * y + 1;
    return { x: (a * x + b * y + c) / z, y: (d * x + e * y + f) / z };
  };
}

/** Straightens the quad of a picture (RGBA pixels) into a w×h picture. */
export function warp(src: Uint8ClampedArray, sw: number, sh: number, q: Pt[], w: number, h: number): Uint8ClampedArray {
  const map = homography(q, w, h);
  const out = new Uint8ClampedArray(w * h * 4);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const p = map(x + 0.5, y + 0.5);
      const sx = Math.min(sw - 1, Math.max(0, Math.floor(p.x)));
      const sy = Math.min(sh - 1, Math.max(0, Math.floor(p.y)));
      const i = (sy * sw + sx) * 4, o = (y * w + x) * 4;
      out[o] = src[i]; out[o + 1] = src[i + 1]; out[o + 2] = src[i + 2]; out[o + 3] = 255;
    }
  }
  return out;
}

/** The "document" look: grey, with the levels stretched so that the paper
 *  is white and the ink dark (in place, RGBA). */
export function enhance(px: Uint8ClampedArray): void {
  const n = px.length / 4;
  const hist = new Uint32Array(256);
  const grey = new Uint8ClampedArray(n);
  for (let i = 0; i < n; i++) {
    const g = (px[i * 4] * 299 + px[i * 4 + 1] * 587 + px[i * 4 + 2] * 114) / 1000;
    grey[i] = g;
    hist[grey[i]]++;
  }
  const level = (frac: number) => {
    let acc = 0;
    for (let v = 0; v < 256; v++) {
      acc += hist[v];
      if (acc >= n * frac) return v;
    }
    return 255;
  };
  const lo = level(0.02), hi = Math.max(level(0.9), lo + 1);
  for (let i = 0; i < n; i++) {
    const v = Math.max(0, Math.min(255, ((grey[i] - lo) * 255) / (hi - lo)));
    px[i * 4] = px[i * 4 + 1] = px[i * 4 + 2] = v;
    px[i * 4 + 3] = 255;
  }
}

/** Moves the item at i by step (page order). */
export function move<T>(list: T[], i: number, step: number): T[] {
  const j = i + step;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

/** The size of a picture fitting in max×max (never larger). */
export function fit(w: number, h: number, max: number): { w: number; h: number } {
  const k = Math.min(1, max / Math.max(w, h));
  return { w: Math.max(1, Math.round(w * k)), h: Math.max(1, Math.round(h * k)) };
}

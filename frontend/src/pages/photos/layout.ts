// Pure helpers of the Photos layout: day groups of the timeline, the
// year/month marks of the scrubber, the folder view and the thumbnail sizes.
// No React here, so they are unit tested (layout.test.ts).

export type Item = { path: string; date: number; mtime: number; size: number; video?: boolean };

/** A day of the timeline: its items, and where they start in the whole list
 *  (the viewer walks through the whole list). */
export type DayGroup = { key: string; label: string; start: number; items: Item[]; year: number; month: number };

/** Where the shared folders are mounted on the NAS (storage.MountRoot). */
export const MOUNT = "/srv/strata";

/** Thumbnail sizes of the zoom slider (smallest side of a cell, in px). */
export const ZOOM_SIZES = [76, 100, 128, 168, 220] as const;
export const ZOOM_DEFAULT = 2;

export const clampZoom = (z: unknown): number => {
  const n = Math.round(Number(z));
  return Number.isFinite(n) ? Math.min(ZOOM_SIZES.length - 1, Math.max(0, n)) : ZOOM_DEFAULT;
};

const pad = (n: number) => String(n).padStart(2, "0");

/** Items (newest first) grouped by local day: "Sat 12 Mar 2023". */
export function dayGroups(items: Item[], fmt: (d: Date) => string): DayGroup[] {
  const out: DayGroup[] = [];
  items.forEach((it, i) => {
    const d = new Date(it.date * 1000);
    const key = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
    const last = out[out.length - 1];
    if (last && last.key === key) last.items.push(it);
    else out.push({ key, label: fmt(d), start: i, items: [it], year: d.getFullYear(), month: d.getMonth() + 1 });
  });
  return out;
}

/** The scrubber: one entry per year, with its months in the order they come
 *  (newest first), each pointing at its first day group. */
export function monthMarks(groups: DayGroup[]): { year: number; months: { month: number; key: string }[] }[] {
  const out: { year: number; months: { month: number; key: string }[] }[] = [];
  for (const g of groups) {
    let y = out[out.length - 1];
    if (!y || y.year !== g.year) out.push((y = { year: g.year, months: [] }));
    if (y.months[y.months.length - 1]?.month !== g.month) y.months.push({ month: g.month, key: g.key });
  }
  return out;
}

/** The path the API search matches ("q" of GET /api/photos): relative to
 *  the mount root, as the server compares it. */
export const searchPath = (p: string) => (p.startsWith(MOUNT + "/") ? p.slice(MOUNT.length) : p);

export type SubFolder = { name: string; path: string; count: number; cover: Item };

/** One folder of the folder view: its subfolders (with a cover and how many
 *  items are below) and the items right inside it. */
export function folderView(items: Item[], folder: string): { folders: SubFolder[]; here: Item[] } {
  const base = folder.replace(/\/+$/, "") + "/";
  const subs = new Map<string, SubFolder>();
  const here: Item[] = [];
  for (const it of items) {
    if (!it.path.startsWith(base)) continue;
    const rest = it.path.slice(base.length);
    const cut = rest.indexOf("/");
    if (cut < 0) { here.push(it); continue; }
    const name = rest.slice(0, cut);
    const s = subs.get(name);
    if (s) s.count++;
    else subs.set(name, { name, path: base + name, count: 1, cover: it });
  }
  const folders = [...subs.values()].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" }));
  return { folders, here };
}

/** The shared folders the items are in (/srv/strata/<volume>/<share>), in
 *  the order they first come. */
export function shareRoots(items: Item[]): { path: string; name: string }[] {
  const out: { path: string; name: string }[] = [];
  for (const it of items) {
    if (!it.path.startsWith(MOUNT + "/")) continue;
    const parts = it.path.slice(MOUNT.length + 1).split("/");
    if (parts.length < 3) continue;
    const path = `${MOUNT}/${parts[0]}/${parts[1]}`;
    if (!out.some((r) => r.path === path)) out.push({ path, name: parts[1] });
  }
  return out;
}

/** The type filter of the top bar. */
export type Kind = "all" | "photo" | "video";
export const ofKind = (items: Item[], kind: Kind) => (kind === "all" ? items : items.filter((i) => (kind === "video" ? !!i.video : !i.video)));

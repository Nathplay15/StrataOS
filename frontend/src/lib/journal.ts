// The Journal app ("Journal et souvenirs", api/h_journal.go): types and the
// pure helpers of the page (timeline months, places, the map frame).

export interface JournalPlace { name?: string; geo?: boolean; lat?: number; lon?: number }
export interface JournalPhoto { path: string; date?: number; video?: boolean; lat?: number; lon?: number }
export interface JournalShare { users: string[]; groups: string[] }

export interface JournalEntry {
  id: string;
  owner: string;
  mine: boolean;
  title: string;
  text: string;
  /** Text shortened in lists. */
  cut?: boolean;
  /** YYYY-MM-DD: the day of the memory. */
  day: string;
  place: JournalPlace;
  photos: JournalPhoto[];
  photoCount: number;
  /** Photos the author cannot open any more (the author only). */
  missing?: number;
  shared: boolean;
  share?: JournalShare;
  yearsAgo?: number;
  created: string;
  updated: string;
}

export interface JournalInput {
  title: string;
  text: string;
  day: string;
  place: JournalPlace;
  photos: string[];
  share?: JournalShare;
}

/** A town of the offline list (GeoNames). */
export interface Town { id: number; city: string; region?: string; country: string; lat: number; lon: number }

export interface OnThisDay {
  today: string;
  entries: JournalEntry[];
  photos: { year: number; yearsAgo: number; day: string; count: number; items: string[] }[];
}

export const photoURL = (id: string, path: string, size: "s" | "l" = "s") => `/api/journal/entries/${encodeURIComponent(id)}/photo?${new URLSearchParams({ path, size })}`;
/** A photo of the caller's Photos (picker, "on this day"). */
export const myPhotoURL = (path: string) => `/api/photos/thumb?${new URLSearchParams({ path, size: "s" })}`;

const pad = (n: number) => String(n).padStart(2, "0");

/** The local day of a date, YYYY-MM-DD. */
export function isoDay(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** Parses YYYY-MM-DD as a calendar day (noon UTC: no time zone shift). */
export function dayDate(day: string): Date {
  const [y, m, d] = day.split("-").map(Number);
  return new Date(Date.UTC(y, (m || 1) - 1, d || 1, 12));
}

export function formatDay(day: string, locale: string, withWeekday = true): string {
  return new Intl.DateTimeFormat(locale, { timeZone: "UTC", day: "numeric", month: "long", year: "numeric", ...(withWeekday ? { weekday: "long" } : {}) }).format(dayDate(day));
}

export function formatMonth(key: string, locale: string): string {
  const s = new Intl.DateTimeFormat(locale, { timeZone: "UTC", month: "long", year: "numeric" }).format(dayDate(`${key}-01`));
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** Groups entries (already sorted, newest first) by month, in order. */
export function groupByMonth<T extends { day: string }>(entries: T[]): { key: string; entries: T[] }[] {
  const out: { key: string; entries: T[] }[] = [];
  for (const e of entries) {
    const key = e.day.slice(0, 7);
    const last = out[out.length - 1];
    if (last && last.key === key) last.entries.push(e);
    else out.push({ key, entries: [e] });
  }
  return out;
}

export interface PlaceGroup { key: string; name: string; geo: boolean; lat: number; lon: number; entries: JournalEntry[] }

/** Groups the entries that have a place by place (same name, or same
 *  position to ~1 km when unnamed), the most visited first. */
export function groupByPlace(entries: JournalEntry[]): PlaceGroup[] {
  const by = new Map<string, PlaceGroup>();
  for (const e of entries) {
    const p = e.place || {};
    const name = (p.name || "").trim();
    if (!name && !p.geo) continue;
    const key = name ? name.toLocaleLowerCase() : `${(p.lat ?? 0).toFixed(2)},${(p.lon ?? 0).toFixed(2)}`;
    let g = by.get(key);
    if (!g) {
      g = { key, name, geo: !!p.geo, lat: p.lat ?? 0, lon: p.lon ?? 0, entries: [] };
      by.set(key, g);
    } else if (!g.geo && p.geo) {
      Object.assign(g, { geo: true, lat: p.lat ?? 0, lon: p.lon ?? 0 });
    }
    g.entries.push(e);
  }
  return [...by.values()].sort((a, b) => b.entries.length - a.entries.length || a.name.localeCompare(b.name));
}

/** The map frame (SVG viewBox in the world map's units: x = lon + 180,
 *  y = 90 - lat) around the points, 2:1, with a margin; the whole world
 *  when there is none. */
export function mapFrame(points: { lat: number; lon: number }[]): [number, number, number, number] {
  if (!points.length) return [0, 0, 360, 180];
  const xs = points.map((p) => p.lon + 180), ys = points.map((p) => 90 - p.lat);
  let x0 = Math.min(...xs), x1 = Math.max(...xs), y0 = Math.min(...ys), y1 = Math.max(...ys);
  // At least ~10° wide (a single town shows its region), a margin of 20 %.
  let w = Math.max(x1 - x0, 10) * 1.4, h = Math.max(y1 - y0, 5) * 1.4;
  if (w < 2 * h) w = 2 * h;
  else h = w / 2;
  if (w > 360) { w = 360; h = 180; }
  const cx = (x0 + x1) / 2, cy = (y0 + y1) / 2;
  x0 = Math.min(Math.max(cx - w / 2, 0), 360 - w);
  y0 = Math.min(Math.max(cy - h / 2, 0), 180 - h);
  return [x0, y0, w, h];
}

/** The first photo with a GPS position. */
export function photoPosition(photos: JournalPhoto[]): { lat: number; lon: number } | null {
  const p = photos.find((x) => x.lat || x.lon);
  return p ? { lat: p.lat!, lon: p.lon! } : null;
}

/** The day the earliest photo was taken (local), or "" without dates. */
export function photosDay(photos: JournalPhoto[]): string {
  const dates = photos.map((p) => p.date ?? 0).filter((d) => d > 0);
  return dates.length ? isoDay(new Date(Math.min(...dates) * 1000)) : "";
}

/** The entry a new memory starts from. */
export function emptyInput(day: string, photos: string[] = []): JournalInput {
  return { title: "", text: "", day, place: {}, photos, share: { users: [], groups: [] } };
}

export function inputOf(e: JournalEntry): JournalInput {
  return { title: e.title, text: e.text, day: e.day, place: { ...e.place }, photos: e.photos.map((p) => p.path), share: e.share ? { users: [...e.share.users], groups: [...e.share.groups] } : { users: [], groups: [] } };
}

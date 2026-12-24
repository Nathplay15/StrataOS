// The logic of the Videos app (pages/Media.tsx, pages/media/*): the videos of
// the library (GET /api/cinema) grouped into films, series and collections,
// sorted into libraries (the shared folders), filtered and sorted.

export type CinemaItem = {
  path: string; title: string; year?: number; kind: string; season?: number; episode?: number; size: number; mod?: string;
  tmdbId?: number; poster?: string; overview?: string; rating?: number; age?: number; rated?: boolean; runtime?: number; genres?: string[]; cast?: string[];
  collection?: string; collectionId?: number;
};

/** A film, a series (its episodes) or a collection (its films). */
export type Work = {
  path?: string; title: string; year?: number; kind: string; items: CinemaItem[]; mod?: string; collection?: string; collectionId?: number;
  tmdbId?: number; poster?: string; overview?: string; rating?: number; runtime?: number; genres?: string[]; cast?: string[];
};

export type Position = { at: number; dur: number; upd: string };

export const epLabel = (i: { season?: number; episode?: number }) => `S${String(i.season ?? 0).padStart(2, "0")}E${String(i.episode ?? 0).padStart(2, "0")}`;

/** A stable key for a work (its file, or its title for a series or a collection). */
export const workKey = (w: Work) => (w.kind === "movie" ? w.path ?? w.title : `${w.kind}:${w.collectionId ?? w.title}`);

const time = (s?: string) => (s ? new Date(s).getTime() || 0 : 0);

/** The newest file of a work: when it was added. */
export const addedAt = (w: Work) => Math.max(0, ...w.items.map((i) => time(i.mod)));

/** Films one by one, series grouped by title (episodes in order). */
export function group(items: CinemaItem[]): { movies: Work[]; series: Work[] } {
  const movies: Work[] = items.filter((i) => i.kind !== "episode").map((i) => ({ ...i, items: [i] }));
  const map = new Map<string, CinemaItem[]>();
  for (const i of items) {
    if (i.kind !== "episode") continue;
    const a = map.get(i.title) ?? [];
    a.push(i);
    map.set(i.title, a);
  }
  const series: Work[] = [...map.entries()].map(([title, eps]) => {
    const sorted = [...eps].sort((a, b) => (a.season ?? 0) - (b.season ?? 0) || (a.episode ?? 0) - (b.episode ?? 0));
    const newest = sorted.reduce((m, e) => (time(e.mod) > time(m.mod) ? e : m), sorted[0]);
    return { ...sorted[0], path: undefined, title, mod: newest.mod, items: sorted };
  });
  return { movies, series };
}

/** Collections (TMDB franchises) of at least two films. */
export function collections(movies: Work[]): Work[] {
  const map = new Map<number, Work[]>();
  for (const w of movies) {
    if (!w.collectionId) continue;
    const a = map.get(w.collectionId) ?? [];
    a.push(w);
    map.set(w.collectionId, a);
  }
  return [...map.entries()].filter(([, ws]) => ws.length > 1).map(([id, ws]) => {
    const sorted = [...ws].sort((a, b) => (a.year ?? 0) - (b.year ?? 0));
    return { ...sorted[0], path: undefined, title: sorted[0].collection || sorted[0].title, kind: "collection", items: sorted.map((w) => w.items[0]), collectionId: id };
  });
}

/** The shared folder a file belongs to (the longest matching path), or "". */
export function libraryOf(path: string, shares: { name: string; path: string }[]): string {
  let best = "";
  let len = -1;
  for (const s of shares) {
    const root = s.path.replace(/\/+$/, "");
    if ((path === root || path.startsWith(root + "/")) && root.length > len) { best = s.name; len = root.length; }
  }
  return best;
}

/** The videos this account stopped before the end, newest first. */
export function continueWatching(items: CinemaItem[], positions: Record<string, Position> | undefined, max = 12): { item: CinemaItem; pos: Position }[] {
  return Object.entries(positions ?? {})
    .map(([path, pos]) => ({ item: items.find((i) => i.path === path), pos }))
    .filter((x): x is { item: CinemaItem; pos: Position } => !!x.item && x.pos.at > 0 && (!x.pos.dur || x.pos.at < x.pos.dur - 30))
    .sort((a, b) => (b.pos.upd ?? "").localeCompare(a.pos.upd ?? ""))
    .slice(0, max);
}

/** Percent watched. */
export const percent = (p: Position) => Math.min(100, Math.round((p.at / Math.max(1, p.dur)) * 100));

/** Where to go on with a series: the episode last stopped in the middle, or
 *  the one after the last finished episode, or the first one. */
export function nextEpisode(w: Work, positions: Record<string, Position> | undefined): { item: CinemaItem; start: number } {
  const pos = positions ?? {};
  const finished = (p: Position) => !!p.dur && p.at >= p.dur - 30;
  let latest: { i: number; p: Position } | null = null;
  w.items.forEach((e, i) => {
    const p = pos[e.path];
    if (p && (!latest || (p.upd ?? "") > (latest.p.upd ?? ""))) latest = { i, p };
  });
  if (!latest) return { item: w.items[0], start: 0 };
  const { i, p } = latest as { i: number; p: Position };
  if (!finished(p)) return { item: w.items[i], start: p.at };
  return i + 1 < w.items.length ? { item: w.items[i + 1], start: 0 } : { item: w.items[0], start: 0 };
}

/** Episodes by season, seasons in order. */
export function seasons(items: CinemaItem[]): { season: number; items: CinemaItem[] }[] {
  const map = new Map<number, CinemaItem[]>();
  for (const i of items) {
    const s = i.season ?? 0;
    map.set(s, [...(map.get(s) ?? []), i]);
  }
  return [...map.entries()].sort((a, b) => a[0] - b[0]).map(([season, list]) => ({ season, items: list.sort((a, b) => (a.episode ?? 0) - (b.episode ?? 0)) }));
}

export type Sort = "added" | "name" | "year" | "rating";
export type Filter = { genre?: string; decade?: number; watched?: "unwatched" | "started" | ""; sort: Sort };

/** The genres of the works, sorted. */
export function genresOf(works: Work[]): string[] {
  return [...new Set(works.flatMap((w) => w.genres ?? []))].sort((a, b) => a.localeCompare(b));
}

/** The decades of the works (1990, 2000…), newest first. */
export function decadesOf(works: Work[]): number[] {
  return [...new Set(works.filter((w) => w.year).map((w) => Math.floor(w.year! / 10) * 10))].sort((a, b) => b - a);
}

/** Works filtered (genre, decade, watched or not) and sorted. */
export function applyFilter(works: Work[], f: Filter, positions?: Record<string, Position>): Work[] {
  const pos = positions ?? {};
  const started = (w: Work) => w.items.some((i) => pos[i.path]);
  const out = works.filter((w) =>
    (!f.genre || (w.genres ?? []).includes(f.genre))
    && (!f.decade || (!!w.year && Math.floor(w.year / 10) * 10 === f.decade))
    && (!f.watched || (f.watched === "started" ? started(w) : !started(w))));
  const byName = (a: Work, b: Work) => a.title.localeCompare(b.title, undefined, { sensitivity: "base", numeric: true });
  const cmp: Record<Sort, (a: Work, b: Work) => number> = {
    added: (a, b) => addedAt(b) - addedAt(a) || byName(a, b),
    name: byName,
    year: (a, b) => (b.year ?? 0) - (a.year ?? 0) || byName(a, b),
    rating: (a, b) => (b.rating ?? 0) - (a.rating ?? 0) || byName(a, b),
  };
  return [...out].sort(cmp[f.sort]);
}

/** The films and series of the home carousel: the newest ones with a poster. */
export function featured(works: Work[], max = 5): Work[] {
  return [...works].filter((w) => w.tmdbId).sort((a, b) => addedAt(b) - addedAt(a)).slice(0, max);
}

/** Matches every word of a search in the title (case and accents ignored). */
export function matches(w: { title: string }, search: string): boolean {
  const fold = (s: string) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
  const t = fold(w.title);
  return fold(search).split(/\s+/).filter(Boolean).every((x) => t.includes(x));
}

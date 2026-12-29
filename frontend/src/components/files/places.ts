// Small state of the Files app kept in the browser: favourite folders, the
// list/grid choice, hidden files, and the back/forward history of a window.

export const ROOT = "/srv/strata";

export type Favorite = { path: string; name: string };
export type FilesView = "list" | "grid";
/** What a paste does with a name already taken: ask each time, keep both, skip or replace. */
export type PasteChoice = "ask" | "rename" | "skip" | "replace";
export type SortKey = "name" | "size" | "modified" | "type";
export type FilesPrefs = { view: FilesView; hidden: boolean; conflict: PasteChoice; sort: SortKey; desc: boolean };

const favKey = (user: string) => `strata-files-favorites:${user}`;
const PREFS_KEY = "strata-files-prefs";
const MAX_FAVORITES = 30;

function read<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : fallback;
  } catch {
    return fallback;
  }
}

/** The favourite folders of an account in this browser (only valid entries). */
export function loadFavorites(user: string): Favorite[] {
  const v = read<unknown>(favKey(user), []);
  if (!Array.isArray(v)) return [];
  return v.filter((f): f is Favorite => !!f && typeof f.path === "string" && typeof f.name === "string" && f.path.startsWith(ROOT + "/")).slice(0, MAX_FAVORITES);
}

export function saveFavorites(user: string, list: Favorite[]) {
  try { localStorage.setItem(favKey(user), JSON.stringify(list.slice(0, MAX_FAVORITES))); } catch { /* private mode */ }
}

/** Adds the folder, or removes it when it is already a favourite. */
export function toggleFavorite(list: Favorite[], f: Favorite): Favorite[] {
  return list.some((x) => x.path === f.path) ? list.filter((x) => x.path !== f.path) : [...list, f].slice(0, MAX_FAVORITES);
}

export function loadPrefs(): FilesPrefs {
  const v = read<Partial<FilesPrefs>>(PREFS_KEY, {});
  const conflict: PasteChoice = v.conflict === "rename" || v.conflict === "skip" || v.conflict === "replace" ? v.conflict : "ask";
  const sort: SortKey = v.sort === "size" || v.sort === "modified" || v.sort === "type" ? v.sort : "name";
  return { view: v.view === "grid" ? "grid" : "list", hidden: v.hidden === true, conflict, sort, desc: v.desc === true };
}

export function savePrefs(p: FilesPrefs) {
  try { localStorage.setItem(PREFS_KEY, JSON.stringify(p)); } catch { /* private mode */ }
}

/** Back/forward history: the visited folders and the current position. */
export type History = { stack: string[]; at: number };

export const startHistory = (p: string): History => ({ stack: [p], at: 0 });

/** Visiting a folder drops the forward part, as in a web browser. */
export function visit(h: History, p: string): History {
  if (h.stack[h.at] === p) return h;
  const stack = [...h.stack.slice(0, h.at + 1), p].slice(-100);
  return { stack, at: stack.length - 1 };
}

export const canBack = (h: History) => h.at > 0;
export const canForward = (h: History) => h.at < h.stack.length - 1;
export const back = (h: History): History => (canBack(h) ? { ...h, at: h.at - 1 } : h);
export const forward = (h: History): History => (canForward(h) ? { ...h, at: h.at + 1 } : h);

/** The parent folder, never above the root. */
export function parentOf(p: string): string {
  if (p === ROOT || !p.startsWith(ROOT + "/")) return ROOT;
  return p.slice(0, p.lastIndexOf("/")) || ROOT;
}

/** The sidebar entry holding a folder: the longest place path that contains it. */
export function placeOf(path: string, places: { id: string; path: string }[]): string | undefined {
  let best: { id: string; path: string } | undefined;
  for (const pl of places) {
    if ((path === pl.path || path.startsWith(pl.path + "/")) && (!best || pl.path.length > best.path.length)) best = pl;
  }
  return best?.id;
}

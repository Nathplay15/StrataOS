// Large folders: the list shows one page at a time (PAGE_SIZE entries), so
// a folder of thousands of items opens as fast as a small one; sorting is
// done once on the whole folder.
import type { FileEntry } from "../../lib/types";
import type { SortKey } from "../../components/files/places";

export const PAGE_SIZE = 200;

export type { SortKey };
export type FileSort = { key: SortKey; desc: boolean };
export const DEFAULT_SORT: FileSort = { key: "name", desc: false };

export const pageCount = (total: number, size = PAGE_SIZE) => Math.max(1, Math.ceil(total / size));

/** The page shown (clamped to the pages there are). */
export const clampPage = (page: number, total: number, size = PAGE_SIZE) => Math.min(Math.max(0, page), pageCount(total, size) - 1);

export function pageSlice<T>(list: T[], page: number, size = PAGE_SIZE): T[] {
  if (list.length <= size) return list;
  const p = clampPage(page, list.length, size);
  return list.slice(p * size, (p + 1) * size);
}

/** The page buttons: first, last, the current one and its neighbours; null is a gap ("…"). Pages count from 0. */
export function pageButtons(page: number, count: number): (number | null)[] {
  if (count <= 7) return Array.from({ length: count }, (_, i) => i);
  const keep = new Set([0, count - 1, page - 1, page, page + 1].filter((p) => p >= 0 && p < count));
  const out: (number | null)[] = [];
  let last = -1;
  for (const p of [...keep].sort((a, b) => a - b)) {
    if (p - last > 1) out.push(p - last === 2 ? p - 1 : null);
    out.push(p);
    last = p;
  }
  return out;
}

const collator = typeof Intl !== "undefined" ? new Intl.Collator(undefined, { numeric: true, sensitivity: "base" }) : null;
const byName = (a: FileEntry, b: FileEntry) => (collator ? collator.compare(a.name, b.name) : a.name.localeCompare(b.name));
const ext = (n: string) => { const i = n.lastIndexOf("."); return i > 0 ? n.slice(i + 1).toLowerCase() : ""; };

/** Folders always come first; the NAS order is kept for the default sort (name, A to Z). */
export function sortEntries(list: FileEntry[], s: FileSort): FileEntry[] {
  if (s.key === "name" && !s.desc) return list;
  const dir = s.desc ? -1 : 1;
  const cmp = (a: FileEntry, b: FileEntry): number => {
    switch (s.key) {
      case "size": return a.size - b.size;
      case "modified": return (Date.parse(a.modTime) || 0) - (Date.parse(b.modTime) || 0);
      case "type": return ext(a.name) < ext(b.name) ? -1 : ext(a.name) > ext(b.name) ? 1 : 0;
    }
    return 0;
  };
  return [...list].sort((a, b) => {
    if (a.dir !== b.dir) return a.dir ? -1 : 1;
    return dir * (cmp(a, b) || byName(a, b));
  });
}

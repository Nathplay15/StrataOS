// The widgets a person adds under the Storage overview (kept in this
// browser): which exist, the defaults, and the list (no React: tested by
// overviewWidgets.test.ts).

export const STORAGE_WIDGETS = ["volumes", "external", "temps", "backups"] as const;
export type StorageWidget = (typeof STORAGE_WIDGETS)[number];

export const DEFAULT_STORAGE_WIDGETS: StorageWidget[] = ["volumes", "external"];

export const STORAGE_WIDGETS_KEY = "strata.storage-overview-widgets";

const known = (id: unknown): id is StorageWidget => typeof id === "string" && (STORAGE_WIDGETS as readonly string[]).includes(id);

/** The saved list (null or unreadable = the defaults), without unknown or repeated ids. */
export function parseWidgets(saved: string | null): StorageWidget[] {
  if (saved === null) return [...DEFAULT_STORAGE_WIDGETS];
  let v: unknown;
  try {
    v = JSON.parse(saved);
  } catch {
    return [...DEFAULT_STORAGE_WIDGETS];
  }
  if (!Array.isArray(v)) return [...DEFAULT_STORAGE_WIDGETS];
  const out: StorageWidget[] = [];
  for (const id of v) if (known(id) && !out.includes(id)) out.push(id);
  return out;
}

/** The widgets that can still be added. */
export const availableWidgets = (list: StorageWidget[]): StorageWidget[] => STORAGE_WIDGETS.filter((id) => !list.includes(id));

export const addWidget = (list: StorageWidget[], id: StorageWidget): StorageWidget[] => (list.includes(id) ? list : [...list, id]);
export const removeWidget = (list: StorageWidget[], id: StorageWidget): StorageWidget[] => list.filter((x) => x !== id);

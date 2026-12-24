// File locking and shared labels of the file manager (api/h_filelock.go).
import { locale, tr } from "./i18n";

export interface FileLock {
  path: string;
  owner: string;
  /** Display name of the owner. */
  name: string;
  since: string;
  expires: string;
  source: "web" | "webdav" | "desktop" | string;
  deep?: boolean;
  note?: string;
  mine: boolean;
}

export interface FileLabel {
  id: string;
  name: string;
  color: LabelColor;
}

export type LabelColor = "red" | "orange" | "yellow" | "green" | "teal" | "blue" | "purple" | "pink" | "gray";

export const labelColors: LabelColor[] = ["red", "orange", "yellow", "green", "teal", "blue", "purple", "pink", "gray"];

/** Fill colours of the labels (readable with dark text in both themes). */
export const labelHex: Record<LabelColor, string> = {
  red: "#ef4444", orange: "#f97316", yellow: "#eab308", green: "#22c55e", teal: "#14b8a6",
  blue: "#3b82f6", purple: "#a855f7", pink: "#ec4899", gray: "#9ca3af",
};

export function colorName(c: LabelColor): string {
  switch (c) {
    case "red": return tr("Red");
    case "orange": return tr("Orange");
    case "yellow": return tr("Yellow");
    case "green": return tr("Green");
    case "teal": return tr("Teal");
    case "blue": return tr("Blue");
    case "purple": return tr("Purple");
    case "pink": return tr("Pink");
    case "gray": return tr("Gray");
  }
  return c;
}

/** "10:02" today, else a short date and time. */
export function lockTime(iso: string, now = new Date()): string {
  const d = new Date(iso);
  const same = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
  return same
    ? d.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" })
    : d.toLocaleString(locale, { dateStyle: "short", timeStyle: "short" });
}

/** "Locked by Alice since 10:02" (or "by you"). */
export function lockText(l: FileLock, now = new Date()): string {
  return l.mine ? tr("Locked by you since {0}", lockTime(l.since, now)) : tr("Locked by {0} since {1}", l.name || l.owner, lockTime(l.since, now));
}

/** "Unlocks by itself at 18:02". */
export function lockExpiry(l: FileLock, now = new Date()): string {
  return tr("Unlocks by itself at {0}", lockTime(l.expires, now));
}

export function lockSource(s: string): string {
  switch (s) {
    case "webdav": return tr("from a network drive (WebDAV)");
    case "desktop": return tr("from the desktop app");
    default: return tr("from the file manager");
  }
}

/** Lock durations offered, in hours. */
export const lockDurations: { hours: number; label: () => string }[] = [
  { hours: 1, label: () => tr("1 hour") },
  { hours: 8, label: () => tr("8 hours") },
  { hours: 24, label: () => tr("1 day") },
  { hours: 168, label: () => tr("1 week") },
];

/** The labels of an entry, in the order of the shared folder's list. */
export function labelsOf(ids: string[] | undefined, all: FileLabel[]): FileLabel[] {
  if (!ids?.length) return [];
  return all.filter((l) => ids.includes(l.id));
}

/** Whether every one of the items carries the label ("all"), some ("some") or none. */
export function labelState(id: string, items: { labels?: string[] }[]): "all" | "some" | "none" {
  const n = items.filter((e) => e.labels?.includes(id)).length;
  return n === 0 ? "none" : n === items.length ? "all" : "some";
}

/** A lock as GET /api/sync/locks lists it for a followed folder (the
 *  desktop app): its path relative to the folder, "" for the folder itself. */
export interface SyncLock {
  path: string;
  owner: string;
  name: string;
  since: string;
  expires: string;
  deep: boolean;
  mine: boolean;
  source?: string;
}

/** A lock of a followed folder as a FileLock with its NAS path. */
export function syncLock(folder: string, l: SyncLock): FileLock {
  const base = folder.replace(/\/+$/, "");
  return { ...l, source: l.source ?? "web", path: l.path ? `${base}/${l.path.replace(/^\/+/, "")}` : base };
}

/** The locks of a followed folder, others' first, then by path. */
export function syncLocks(folder: string, list: SyncLock[] | undefined): FileLock[] {
  return (list ?? []).map((l) => syncLock(folder, l)).sort((a, b) => (a.mine === b.mine ? a.path.localeCompare(b.path) : a.mine ? 1 : -1));
}

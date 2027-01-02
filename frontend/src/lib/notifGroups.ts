// Grouping of the NAS notifications by kind (the bell's popover and the full
// list): one group per kind, the group with the newest notification first,
// with how many there are and how many are unread. No imports: tested alone.

export interface NoteLike {
  id: number;
  time: string;
  level: string;
  kind?: string;
}

export interface NoteGroup<T extends NoteLike> {
  kind: string;
  items: T[];
  /** Notifications newer than the read mark. */
  unread: number;
  /** The most serious level in the group: error, then warning, then info. */
  level: string;
}

const RANK: Record<string, number> = { error: 2, warning: 1 };

/** Groups notifications (newest first) by kind; an unknown or missing kind goes to "system". */
export function groupNotes<T extends NoteLike>(items: T[], known: (kind: string) => boolean, readUpTo: number): NoteGroup<T>[] {
  const m = new Map<string, NoteGroup<T>>();
  for (const n of items) {
    const kind = n.kind && known(n.kind) ? n.kind : "system";
    let g = m.get(kind);
    if (!g) {
      g = { kind, items: [], unread: 0, level: "info" };
      m.set(kind, g);
    }
    g.items.push(n);
    if (n.id > readUpTo) g.unread++;
    if ((RANK[n.level] ?? 0) > (RANK[g.level] ?? 0)) g.level = n.level;
  }
  return [...m.values()];
}

/** The kinds present, for the filter chips of the full list, in group order. */
export const kindsOf = <T extends NoteLike>(groups: NoteGroup<T>[]): string[] => groups.map((g) => g.kind);

/** The kinds turned off in the settings (none by default). */
export const kindsOff = (s: { notifyKindsOff?: string[] | null }): string[] => s.notifyKindsOff ?? [];

/** Turns a kind on or off in the list of the kinds turned off. */
export const toggleKind = (off: string[], kind: string, on: boolean): string[] => (on ? off.filter((k) => k !== kind) : off.includes(kind) ? off : [...off, kind]);

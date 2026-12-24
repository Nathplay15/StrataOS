// Icon groups of the desktop: a few icons gathered under one icon, opened as
// a small grid. Kept per user on the NAS (PUT /api/me/desktop groups; null =
// the default "Family" group of the family apps). Pure functions, tested by
// groups.test.ts.

export interface IconGroup {
  id: string;
  /** "" = the default name ("Family" for the default group, else "Group"). */
  name: string;
  apps: string[];
}

export const FAMILY_GROUP = "family";

/** Id of a group in the icon layout (desktop/layout.ts). */
export const groupKey = (id: string) => "group:" + id;
export const isGroupKey = (key: string) => key.startsWith("group:");
export const groupIdOf = (key: string) => key.slice("group:".length);

/** The saved groups, or the default one: the family apps together. */
export function groupsOrDefault(saved: IconGroup[] | null | undefined, familyIds: string[]): IconGroup[] {
  if (saved) return saved;
  return familyIds.length ? [{ id: FAMILY_GROUP, name: "", apps: [...familyIds] }] : [];
}

/** The group holding an icon, if any. */
export function groupOf(groups: IconGroup[], app: string): IconGroup | undefined {
  return groups.find((g) => g.apps.includes(app));
}

/** A name not used yet: base, then "base 1", "base 2"… */
export function nextGroupName(groups: IconGroup[], base: string, shown: (g: IconGroup) => string): string {
  const used = new Set(groups.map(shown));
  if (!used.has(base)) return base;
  for (let i = 1; ; i++) if (!used.has(`${base} ${i}`)) return `${base} ${i}`;
}

function newId(groups: IconGroup[]): string {
  const used = new Set(groups.map((g) => g.id));
  for (let i = 1; ; i++) if (!used.has(`g${i}`)) return `g${i}`;
}

/** Takes the icons out of their groups; groups left empty go away. */
function without(groups: IconGroup[], apps: string[]): IconGroup[] {
  return groups.map((g) => ({ ...g, apps: g.apps.filter((a) => !apps.includes(a)) })).filter((g) => g.apps.length > 0);
}

/** Icon `dragged` dropped onto icon `target`: a new group holding both. */
export function makeGroup(groups: IconGroup[], target: string, dragged: string, name: string): { groups: IconGroup[]; id: string } {
  const id = newId(groups);
  return { groups: [...without(groups, [target, dragged]), { id, name, apps: [target, dragged] }], id };
}

/** Adds an icon at the end of a group (moved from its former group). */
export function addToGroup(groups: IconGroup[], id: string, app: string): IconGroup[] {
  if (!groups.some((g) => g.id === id)) return groups;
  const rest = groups.map((g) => (g.id === id ? g : { ...g, apps: g.apps.filter((a) => a !== app) }));
  return rest.map((g) => (g.id === id && !g.apps.includes(app) ? { ...g, apps: [...g.apps, app] } : g)).filter((g) => g.apps.length > 0);
}

/** Takes an icon out of its group (back on the desktop). */
export const removeFromGroup = (groups: IconGroup[], app: string) => without(groups, [app]);

/** Removes a group: its icons go back on the desktop. */
export const dissolveGroup = (groups: IconGroup[], id: string) => groups.filter((g) => g.id !== id);

export function renameGroup(groups: IconGroup[], id: string, name: string): IconGroup[] {
  const n = name.trim().replace(/\s+/g, " ").slice(0, 40);
  return groups.map((g) => (g.id === id ? { ...g, name: n } : g));
}

/**
 * What the desktop shows, in order: the icons not removed and not in a
 * group, and each group with at least one icon shown (at the place of its
 * first icon in the default order).
 */
export function desktopEntries(ids: string[], groups: IconGroup[], hidden: string[]): string[] {
  const out: string[] = [];
  const shown = new Set(ids);
  const placed = new Set<string>();
  for (const id of ids) {
    const g = groupOf(groups, id);
    if (g) {
      if (!placed.has(g.id) && g.apps.some((a) => shown.has(a))) {
        placed.add(g.id);
        out.push(groupKey(g.id));
      }
    } else if (!hidden.includes(id)) {
      out.push(id);
    }
  }
  return out;
}

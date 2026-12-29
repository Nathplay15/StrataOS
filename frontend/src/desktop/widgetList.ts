// Widgets of the desktop side panel: which ones exist, the defaults, and the
// list kept per user (no imports: tested by
// node --experimental-strip-types frontend/scripts/desktop-layout-test.ts).

export const WIDGET_IDS = ["start", "device", "status", "resources", "storage", "apps", "network", "docker", "vms", "ups", "backups", "temps", "notifications", "activity", "photos"] as const;
export type WidgetId = (typeof WIDGET_IDS)[number];

/** Widgets reading data only administrators may see. */
export const ADMIN_WIDGETS: ReadonlySet<string> = new Set(["start", "apps", "docker", "vms", "ups", "backups", "temps"]);

// "start" (getting-started list) only shows on a new NAS until it is hidden.
export const DEFAULT_WIDGETS: WidgetId[] = ["start", "device", "status", "storage", "activity"];

/** Size and pin of a widget (absent = medium, not pinned). */
export interface WidgetOpt {
  size?: "m" | "l";
  pinned?: boolean;
}
export type WidgetOpts = Record<string, WidgetOpt>;

/** Changes the options of one widget; a widget back to the defaults is left out. */
export function setWidgetOpt(opts: WidgetOpts | undefined, id: WidgetId, patch: WidgetOpt): WidgetOpts {
  const out: WidgetOpts = { ...(opts ?? {}) };
  const next = { ...out[id], ...patch };
  const clean: WidgetOpt = {};
  if (next.size === "l") clean.size = "l";
  if (next.pinned) clean.pinned = true;
  if (Object.keys(clean).length) out[id] = clean;
  else delete out[id];
  return out;
}

/** The StrataOS app a widget shows: the widget goes when the app is uninstalled (App Center). */
export const WIDGET_APP: Partial<Record<string, string>> = { photos: "photos" };

/** Without the widgets of the apps not installed. */
export const installedWidgets = <T extends string>(list: T[], notInstalled: string[] | undefined): T[] =>
  list.filter((id) => !WIDGET_APP[id] || !notInstalled?.includes(WIDGET_APP[id]!));

/** The widgets on screen: all of them while the panel is open, else only the pinned ones. */
export function visibleWidgets(list: WidgetId[], opts: WidgetOpts | undefined, open: boolean): WidgetId[] {
  return open ? list : list.filter((id) => opts?.[id]?.pinned);
}

const known = (id: string): id is WidgetId => (WIDGET_IDS as readonly string[]).includes(id);

/** The widgets to show: the saved list (null = defaults) without unknown, repeated or forbidden ids. */
export function shownWidgets(saved: string[] | null | undefined, admin: boolean): WidgetId[] {
  const out: WidgetId[] = [];
  for (const id of saved ?? DEFAULT_WIDGETS) {
    if (known(id) && !out.includes(id) && (admin || !ADMIN_WIDGETS.has(id))) out.push(id);
  }
  return out;
}

/** Moves a widget by delta places (clamped). */
export function moveWidget(list: WidgetId[], id: WidgetId, delta: number): WidgetId[] {
  const i = list.indexOf(id);
  if (i < 0) return list;
  const j = Math.min(list.length - 1, Math.max(0, i + delta));
  if (i === j) return list;
  const out = list.filter((x) => x !== id);
  out.splice(j, 0, id);
  return out;
}

/** Moves a widget to the place of another (drag and drop). */
export function dropWidget(list: WidgetId[], id: WidgetId, onto: WidgetId): WidgetId[] {
  const j = list.indexOf(onto);
  return j < 0 ? list : moveWidget(list, id, j - list.indexOf(id));
}

/** Shows or hides a widget; a shown widget goes to the end. */
export function toggleWidget(list: WidgetId[], id: WidgetId, on: boolean): WidgetId[] {
  const without = list.filter((x) => x !== id);
  return on ? [...without, id] : without;
}

/** Groups of the widget gallery (edit mode), in their order. */
export const WIDGET_CATEGORIES = ["system", "storage", "apps", "personal"] as const;
export type WidgetCategory = (typeof WIDGET_CATEGORIES)[number];

/** The group of each widget in the gallery. */
export const WIDGET_CATEGORY: Record<WidgetId, WidgetCategory> = {
  device: "system", status: "system", resources: "system", network: "system", temps: "system", ups: "system",
  storage: "storage", backups: "storage",
  apps: "apps", docker: "apps", vms: "apps",
  start: "personal", activity: "personal", photos: "personal", notifications: "personal",
};

/** The widgets an account may add (the gallery), by group; empty groups left out. */
export function galleryGroups(admin: boolean): { category: WidgetCategory; ids: WidgetId[] }[] {
  return WIDGET_CATEGORIES.map((category) => ({
    category,
    ids: WIDGET_IDS.filter((id) => WIDGET_CATEGORY[id] === category && (admin || !ADMIN_WIDGETS.has(id))),
  })).filter((g) => g.ids.length > 0);
}

/** How many widgets an account may have on its desktop (the "n/limit" of the edit mode). */
export function widgetLimit(admin: boolean): number {
  return WIDGET_IDS.filter((id) => admin || !ADMIN_WIDGETS.has(id)).length;
}

// Optional items of the desktop's top bar, shown or hidden in Personal ›
// Top bar. Their ids are checked by the server (desktopBarItems in
// api/h_desktop.go). The clock is off by default.

export const BAR_ITEMS = ["gauges", "storage", "widgets", "player", "clock"] as const;
export type BarItem = (typeof BAR_ITEMS)[number];

const DEFAULTS: Record<BarItem, boolean> = { gauges: true, storage: true, widgets: true, player: true, clock: false };

/** Whether an item is in the top bar: the saved choice, else its default. */
export function barShown(bar: Partial<Record<string, boolean>> | undefined, item: BarItem): boolean {
  return bar?.[item] ?? DEFAULTS[item];
}

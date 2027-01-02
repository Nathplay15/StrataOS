import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./api";
import type { Me, UIInfo } from "./types";

// Simple mode: the expert features nobody uses yet on this NAS are kept out
// of the menus, the desktop and the search (api/h_uilevel.go). A feature in
// use (a VM, a Docker container, a RAID array…) stays in sight, and a link
// to a hidden page still opens it.

/** Marks an app, a section or a menu entry as an advanced feature. */
export type Level = "advanced";

/** What an item needs to be shown: its level and the feature it belongs to. */
export interface Leveled {
  level?: Level;
  /** Feature id reported in use by the NAS (defaults to the item id). */
  feature?: string;
  /** Built-in app this item opens (hidden while the app is turned off). */
  app?: string;
  /** Not finished yet: shown only once an administrator turned on the
   *  experimental features (with an "Experimental" badge). */
  experimental?: boolean;
}

const ADVANCED: UIInfo = { level: "advanced", inUse: [], assistant: true };

/** The interface level of this NAS (from GET /api/me first, then GET /api/ui;
 *  the menus fill the cache, so a page reading it has it at once). */
export function useUILevel(me?: Me): UIInfo {
  const q = useQuery({
    queryKey: ["ui"],
    queryFn: () => api.get<UIInfo>("/api/ui"),
    initialData: me?.ui,
    staleTime: 30_000,
  });
  return q.data ?? me?.ui ?? ADVANCED;
}

/** Simple mode is on (advanced features hidden). */
export const simpleMode = (ui: UIInfo) => ui.level === "simple";

/** The experimental features are offered on this NAS (Settings → Experimental features). */
export const experimentalOn = (ui: UIInfo) => !!ui.experimental;

/** Shown at this level: not advanced, every feature shown, or already in
 *  use; an experimental item only while the experimental features are on. */
export function shown(ui: UIInfo, item: Leveled & { id?: string }): boolean {
  if (item.experimental && !ui.experimental) return false;
  if (item.level !== "advanced" || ui.level === "advanced") return true;
  const f = item.feature ?? item.id;
  return !!f && ui.inUse.includes(f);
}

/** A built-in app turned off by an administrator: out of the users' menus
 *  (administrators keep it, to turn it on again). Not installed (App
 *  Center): out of everyone's menus. */
export function appOff(ui: UIInfo, app: string | undefined, admin: boolean): boolean {
  if (!app) return false;
  if (ui.notInstalled?.includes(app)) return true;
  return !admin && !!ui.appsOff?.includes(app);
}

/** A StrataOS app is installed (true while the NAS has not said otherwise). */
export const appInstalled = (ui: UIInfo, app: string) => !ui.notInstalled?.includes(app);

/** The Assistant: shown once configured; before that only to administrators who see every feature. */
export function assistantShown(ui: UIInfo, admin: boolean): boolean {
  return ui.assistant || (admin && ui.level === "advanced");
}

/** Switches the level (administrators); every open menu follows. */
export function useSetUILevel() {
  const qc = useQueryClient();
  return async (advanced: boolean) => {
    const ui = await api.put<UIInfo>("/api/ui/level", { level: advanced ? "advanced" : "simple" });
    qc.setQueryData(["ui"], ui);
    return ui;
  };
}

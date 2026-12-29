// App Center settings kept in this browser (localStorage): hide the
// installed apps from the catalog, and the volume new apps go to.
import { useState } from "react";

const HIDE = "strata-apps-hide-installed";
const VOLUME = "strata-apps-volume";
const NO_SHORTCUT = "strata-apps-no-shortcut";

function read(k: string): string {
  try { return localStorage.getItem(k) ?? ""; } catch { return ""; }
}
function write(k: string, v: string) {
  try { if (v) localStorage.setItem(k, v); else localStorage.removeItem(k); } catch { /* private mode */ }
}

/** shortcut: a StrataOS app installed from the App Center gets its desktop icon. */
export type AppCenterSettings = { hideInstalled: boolean; volume: string; shortcut: boolean };

export function useAppCenterSettings() {
  const [s, setS] = useState<AppCenterSettings>(() => ({ hideInstalled: read(HIDE) === "1", volume: read(VOLUME), shortcut: read(NO_SHORTCUT) !== "1" }));
  const save = (n: AppCenterSettings) => {
    write(HIDE, n.hideInstalled ? "1" : "");
    write(VOLUME, n.volume);
    write(NO_SHORTCUT, n.shortcut ? "" : "1");
    setS(n);
  };
  return [s, save] as const;
}

/** A desktop icon for the StrataOS apps installed from the App Center. */
export const desktopShortcut = () => read(NO_SHORTCUT) !== "1";

/** The volume chosen for new apps ("" = automatic: the first data volume). */
export const chosenVolume = () => read(VOLUME);

/** A default folder of an app moved to the chosen volume: the part under
 *  its own volume is kept (/srv/strata/data/apps/x → /srv/strata/ssd/apps/x).
 *  Unchanged when no volume is chosen, the chosen one is unknown, or the
 *  folder is not on a known volume. */
export function onVolume(def: string, volumes: string[], chosen: string): string {
  if (!chosen || !volumes.includes(chosen)) return def;
  const from = volumes.find((v) => def === v || def.startsWith(v + "/"));
  return from ? chosen + def.slice(from.length) : def;
}

import type { StrataApp } from "../../lib/strataApps";

// The state of StrataOS's own apps in the App Center (storeParts.tsx).

/** One app of GET /api/store/builtin. */
export interface BuiltinState { id: string; installed: boolean; enabled: boolean; starter: boolean; size: number; data: string[] }

export type StoreState = "system" | "available" | "installed" | "disabled";

/** The state of a StrataOS app: its own record, its component, or the app it sets up. */
export function strataState(a: StrataApp, builtin: Map<string, BuiltinState>, comps: Record<string, boolean> | undefined, catalogInstalled: (id: string) => boolean): StoreState {
  if (a.system) return "system";
  const b = builtin.get(a.id);
  if (b) return !b.installed ? "available" : b.enabled ? "installed" : "disabled";
  if (a.component && comps?.[a.component]) return "installed";
  if (a.catalog && catalogInstalled(a.catalog)) return "installed";
  if (a.component || a.catalog) return "available";
  return "installed";
}

/** The apps the banner installs in one click. */
export const RECOMMENDED = ["photos", "media", "music", "agenda", "notes", "lists", "albums"];


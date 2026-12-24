import { placeOfCard } from "./places";

// Which tab a Control Panel module opens on: asked by a link (an older
// route, a search result) before or after the module is shown. Kept apart
// from Module.tsx so the app registry can use it without loading pages.

const pending = new Map<string, string>();

/** Opens a module on one of its tabs (now if it is shown, else when it mounts). */
export function requestTab(module: string, tab: string) {
  pending.set(module, tab);
  window.dispatchEvent(new CustomEvent("strata:cp-tab", { detail: module }));
}

/** The tab asked for this module: by requestTab, or by a card being revealed. */
export function wantedTab(module: string, revealed?: string): string | undefined {
  const t = pending.get(module);
  if (t) {
    pending.delete(module);
    return t;
  }
  const p = placeOfCard(revealed);
  return p?.module === module ? p.tab : undefined;
}

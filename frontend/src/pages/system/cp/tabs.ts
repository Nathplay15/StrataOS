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

/** The tab asked for this module: by requestTab, or by a card being revealed.
 *  The request stays until doneTab (a render can be thrown away before the
 *  module is shown). */
export function wantedTab(module: string, revealed?: string): string | undefined {
  const t = pending.get(module);
  if (t) return t;
  const p = placeOfCard(revealed);
  return p?.module === module ? p.tab : undefined;
}

/** The module is shown on the tab it was asked for. */
export const doneTab = (module: string) => pending.delete(module);

// The card named by the address the interface was opened with
// (/system/settings#settings-2fa): read once, as the address soon follows the
// windows.
let startCard = typeof location !== "undefined" && location.pathname === "/system/settings" ? location.hash.slice(1) : "";

/** The card of the opening address, the first time only. */
export function takeStartCard(): string | undefined {
  const c = startCard;
  startCard = "";
  return c || undefined;
}

import { useEffect, useRef } from "react";

// What a page should show once opened from elsewhere (the global search): a
// file in Files, a VM, a user… The intent waits until the page consumes it,
// so it works whether the page is already open or still loading.

export type Intent =
  | { page: "files"; dir: string; file?: import("./types").FileEntry }
  | { page: "vms"; kind: "vm" | "lxc"; name: string }
  | { page: "docker"; name: string }
  | { page: "users"; name: string }
  // A place of Help: "autre-nas" (names of other NAS systems) or "section-N" (a chapter of the guide).
  | { page: "help"; anchor: string }
  // Opens the disk replacement wizard (Storage → Disks) on a disk or a degraded array.
  | { page: "disks"; replace: { disk?: string; group?: string; member?: string } }
  // Opens an item of an app (a note, a recipe…) found by the global search.
  | { page: "item"; app: string; id: string };

/** The key an intent waits under: one per app for the items. */
const keyOf = (i: Intent) => (i.page === "item" ? "item:" + i.app : i.page);

const pending = new Map<string, Intent>();

export function postIntent(i: Intent) {
  pending.set(keyOf(i), i);
  window.dispatchEvent(new CustomEvent("strata:intent", { detail: keyOf(i) }));
}

/** Calls handler with the intents posted for page, now and later. */
export function useIntent<P extends Exclude<Intent["page"], "item">>(page: P, handler: (i: Extract<Intent, { page: P }>) => void) {
  useKeyed(page, handler as (i: Intent) => void);
}

/** Calls open with the id of the items of app the global search opens. */
export function useItemIntent(app: string, open: (id: string) => void) {
  useKeyed("item:" + app, (i) => i.page === "item" && open(i.id));
}

function useKeyed(key: string, handler: (i: Intent) => void) {
  const h = useRef(handler);
  h.current = handler;
  useEffect(() => {
    const take = () => {
      const i = pending.get(key);
      if (!i) return;
      pending.delete(key);
      h.current(i);
    };
    take();
    const on = (e: Event) => (e as CustomEvent).detail === key && take();
    window.addEventListener("strata:intent", on);
    return () => window.removeEventListener("strata:intent", on);
  }, [key]);
}

let revealed: { id: string; at: number } | null = null;

/** The element last asked for, a few seconds ago at most: a page with tabs
 *  opens the tab holding it (it may mount after the request). */
export function recentReveal(): string | undefined {
  return revealed && Date.now() - revealed.at < 5000 ? revealed.id : undefined;
}

/** Scrolls to an element of a page being opened (waits for it a few seconds) and highlights it. */
export function revealElement(id: string) {
  revealed = { id, at: Date.now() };
  window.dispatchEvent(new CustomEvent("strata:reveal", { detail: id }));
  let tries = 0;
  const t = setInterval(() => {
    const el = document.getElementById(id);
    if (el) {
      clearInterval(t);
      el.scrollIntoView({ behavior: "smooth", block: "start" });
      el.classList.add("search-flash");
      setTimeout(() => el.classList.remove("search-flash"), 1600);
    } else if (++tries > 50) clearInterval(t);
  }, 100);
}

/** Asks the account menu (classic or desktop) to open one of its dialogs. */
export type AccountDialog = "appearance" | "password" | "2fa" | "passkeys" | "devices" | "widgets" | "securitykeys" | "s3" | "tokens" | "apps" | "sessions" | "mail";
export function openAccountDialog(d: AccountDialog) {
  window.dispatchEvent(new CustomEvent("strata:account", { detail: d }));
}
export function useAccountDialog(handler: (d: AccountDialog) => void) {
  const h = useRef(handler);
  h.current = handler;
  useEffect(() => {
    const on = (e: Event) => h.current((e as CustomEvent).detail as AccountDialog);
    window.addEventListener("strata:account", on);
    return () => window.removeEventListener("strata:account", on);
  }, []);
}

import { useSyncExternalStore } from "react";

// Phone width (< 768 px) and the bottom tab bar of the app being shown.
// The classic interface has one bottom bar on small screens (Home, Files,
// Photos, Me). An app with its own tabs on phones (MobileTabs) takes that
// place while it is on screen, so there is never two bars.

/** The phone layout: under 768 px wide (Tailwind's md breakpoint). */
export const PHONE_QUERY = "(max-width: 767.98px)";

const mql = () => (typeof window !== "undefined" && window.matchMedia ? window.matchMedia(PHONE_QUERY) : null);

function subscribePhone(cb: () => void) {
  const m = mql();
  if (!m) return () => undefined;
  m.addEventListener("change", cb);
  return () => m.removeEventListener("change", cb);
}

/** True on a phone-sized screen; follows rotation and resizing. */
export function useIsPhone(): boolean {
  return useSyncExternalStore(subscribePhone, () => !!mql()?.matches, () => false);
}

// How many app tab bars are mounted (0 or 1 in practice).
let appTabs = 0;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((l) => l());

/** Called by MobileTabs while it shows: the main bar steps aside. */
export function holdAppTabs(): () => void {
  appTabs++;
  emit();
  return () => {
    appTabs--;
    emit();
  };
}

/** True while an app shows its own bottom tabs. */
export function useAppTabsShown(): boolean {
  return useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => appTabs > 0,
    () => false,
  );
}

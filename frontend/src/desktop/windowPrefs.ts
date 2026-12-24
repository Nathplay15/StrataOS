import { useEffect, useState } from "react";
import { reduceTransparency } from "../lib/uistyle";

// Window options of the desktop mode, kept by this browser.

const MERGE_KEY = "strata-merge-maximized";
const EVENT = "strata:window-prefs";

/** A maximised window joins the top bar: no title bar of its own, its icon,
 *  title and buttons shown at the right of the top bar. Off by default. */
export function mergeMaximized(): boolean {
  try {
    return localStorage.getItem(MERGE_KEY) === "1";
  } catch {
    return false;
  }
}

export function setMergeMaximized(on: boolean) {
  try {
    if (on) localStorage.setItem(MERGE_KEY, "1");
    else localStorage.removeItem(MERGE_KEY);
  } catch {
    /* storage unavailable */
  }
  window.dispatchEvent(new Event(EVENT));
}

export function useMergeMaximized(): boolean {
  const [on, setOn] = useState(mergeMaximized);
  useEffect(() => {
    const h = () => setOn(mergeMaximized());
    window.addEventListener(EVENT, h);
    window.addEventListener("storage", h);
    return () => {
      window.removeEventListener(EVENT, h);
      window.removeEventListener("storage", h);
    };
  }, []);
  return on;
}

/** Opaque window frames instead of frosted ones: the "Reduce transparency"
 *  choice (on by default on modest devices), the system's own setting, or a
 *  browser without backdrop blur. */
export function useSolidFrames(): boolean {
  const compute = () => {
    if (reduceTransparency()) return true;
    try {
      if (matchMedia("(prefers-reduced-transparency: reduce)").matches) return true;
      return !(CSS.supports("backdrop-filter", "blur(2px)") || CSS.supports("-webkit-backdrop-filter", "blur(2px)"));
    } catch {
      return false;
    }
  };
  const [solid, setSolid] = useState(compute);
  useEffect(() => {
    const h = () => setSolid(compute());
    window.addEventListener("strata:ui-style", h);
    let mq: MediaQueryList | null = null;
    try {
      mq = matchMedia("(prefers-reduced-transparency: reduce)");
      mq.addEventListener("change", h);
    } catch {
      /* old browser */
    }
    return () => {
      window.removeEventListener("strata:ui-style", h);
      mq?.removeEventListener("change", h);
    };
  }, []);
  return solid;
}

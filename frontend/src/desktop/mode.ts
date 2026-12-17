import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import { usePrefs, type DesktopPrefs } from "../lib/appearance";

// The style of the interface: "desktop" (windows, like Synology DSM or QNAP
// QTS) or "classic" (simple pages, like an app). Chosen at setup or in
// Appearance and kept for the account on the NAS (PUT /api/me/desktop
// uiMode), so it follows the person from one browser to another; this
// browser remembers it too, to open in the right style before the NAS answers.

export type UIMode = "auto" | "desktop" | "classic";
const KEY = "strata-ui-mode";

function read(): UIMode {
  try {
    const v = localStorage.getItem(KEY);
    return v === "desktop" || v === "classic" ? v : "auto";
  } catch {
    return "auto";
  }
}

function write(m: UIMode) {
  try {
    localStorage.setItem(KEY, m);
  } catch {
    /* storage unavailable */
  }
  window.dispatchEvent(new Event("strata:ui-mode"));
}

/** The style this browser opens in. */
export const currentUIMode = read;

/** Changes the style, here and for the account. */
export function setUIMode(m: UIMode) {
  write(m);
  api.put("/api/me/desktop", { uiMode: m === "auto" ? "" : m }).catch(() => undefined);
}

/** The style that suits this screen when none was chosen. */
export const defaultUIMode = (): "desktop" | "classic" => (window.innerWidth >= 1024 && window.innerHeight >= 600 ? "desktop" : "classic");

/** Keeps this browser in the style of the signed-in account: the account's
 *  choice wins; a choice made in this browser before the account had one
 *  (an older version) becomes the account's. */
export function useAccountUIMode(signedIn: boolean) {
  const prefs = usePrefs(signedIn);
  const qc = useQueryClient();
  const saved = prefs.data?.uiMode;
  useEffect(() => {
    if (saved === undefined) return;
    const local = read();
    if (saved === "desktop" || saved === "classic") {
      if (saved !== local) write(saved);
    } else if (local !== "auto") {
      api.put("/api/me/desktop", { uiMode: local }).catch(() => undefined);
    }
  }, [saved]);
  // A change made here updates the cached preferences, so they never bring the old style back.
  useEffect(() => {
    const h = () => qc.setQueryData<DesktopPrefs>(["desktop-prefs"], (old) => (old ? { ...old, uiMode: read() === "auto" ? "" : read() } : old));
    window.addEventListener("strata:ui-mode", h);
    return () => window.removeEventListener("strata:ui-mode", h);
  }, [qc]);
}

/** Desktop on large screens unless the user chose otherwise; windows are unusable on phones. */
export function useDesktopMode(): boolean {
  const compute = () => {
    const m = read();
    const large = window.innerWidth >= 1024 && window.innerHeight >= 600;
    return m === "desktop" ? large : m === "classic" ? false : large;
  };
  const [on, setOn] = useState(compute);
  useEffect(() => {
    const h = () => setOn(compute());
    window.addEventListener("resize", h);
    window.addEventListener("strata:ui-mode", h);
    return () => {
      window.removeEventListener("resize", h);
      window.removeEventListener("strata:ui-mode", h);
    };
  }, []);
  return on;
}

// The update check made when Control Panel › Update & restore opens. The NAS
// refreshes its package lists at most every 10 minutes (POST
// /api/system/updates/check); the page also skips asking again when it was
// opened a moment ago (a window closed and opened again, React mounting
// twice). Pure parts: unit tested in updateCheck.test.ts.

/** How long the page waits before asking the NAS again. */
export const ASK_EVERY_MS = 2 * 60_000;

let lastAsked = 0;

/** True when the page should ask the NAS for a check now (and notes it). */
export function askNow(now: number, last = lastAsked): boolean {
  if (last && now >= last && now - last < ASK_EVERY_MS) return false;
  lastAsked = now;
  return true;
}

/** Forgets the last ask (tests). */
export const resetAsk = () => { lastAsked = 0; };

export type StrataVersion = { running: string; installed: string; candidate: string; repository: boolean; lastCheck?: string | null };

/** The newer StrataOS version the NAS can install, or "" when up to date. */
export function availableVersion(v: StrataVersion | undefined): string {
  if (!v) return "";
  const c = v.candidate;
  return c && c !== "(none)" && c !== v.installed ? c : "";
}

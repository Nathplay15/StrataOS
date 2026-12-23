// Helpers of the emergency vault page (pages/Emergency.tsx).
import { trn } from "./i18n";

export type Kind = "instruction" | "contact" | "health" | "insurance" | "account" | "document";

/** The kinds of information, in the order of the page (as the server). */
export const KINDS: Kind[] = ["instruction", "contact", "health", "insurance", "account", "document"];

/** Waiting delays offered, in hours (the server accepts 12 h to 30 days). */
export const DELAYS = [12, 24, 48, 72, 7 * 24, 14 * 24, 30 * 24];

/** A delay in plain words: "12 hours", "2 days", "1 week"… */
export function delayLabel(hours: number): string {
  if (hours % (7 * 24) === 0) return trn(hours / (7 * 24), "{0} week", "{0} weeks", hours / (7 * 24));
  if (hours % 24 === 0) return trn(hours / 24, "{0} day", "{0} days", hours / 24);
  return trn(hours, "{0} hour", "{0} hours", hours);
}

export type Phase = "none" | "waiting" | "open" | "denied" | "closed";

/** Where the last request of a trusted person stands, for the buttons to show. */
export function requestPhase(r: { state: string; until?: string; readyAt?: string } | null | undefined, now = Date.now()): Phase {
  if (!r) return "none";
  switch (r.state) {
    case "waiting":
      return r.readyAt && new Date(r.readyAt).getTime() <= now ? "open" : "waiting";
    case "open":
      return r.until && new Date(r.until).getTime() <= now ? "closed" : "open";
    case "denied":
      return "denied";
    default:
      return "closed";
  }
}


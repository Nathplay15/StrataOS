// The Parcels app (api/h_parcels.go): what the page works out from a
// parcel — the words and colour of its status, the step of the delivery,
// its last news, and the groups of the list.
import { tr } from "./i18n";

export type ParcelStatus = "unknown" | "announced" | "transit" | "out" | "pickup" | "delivered" | "problem" | "returned";

export interface ParcelEvent { time: string; label: string; place?: string; status: ParcelStatus }

export interface Parcel {
  id: string;
  owner: string;
  mine: boolean;
  number: string;
  carrier: string;
  carrierName: string;
  label: string;
  link: string;
  status: ParcelStatus;
  manual: boolean;
  note: string;
  events: ParcelEvent[];
  auto: boolean;
  lastCheck?: string;
  nextCheck?: string;
  checkError?: string;
  canRefresh: boolean;
  archived: boolean;
  shared: boolean;
  share?: { users: string[]; groups: string[] };
  created: string;
  updated: string;
  delivered?: string;
}

export type Tone = "neutral" | "ok" | "warn" | "danger" | "accent";

/** Every status, in the order the owner picks them by hand. */
export const STATUSES: ParcelStatus[] = ["unknown", "announced", "transit", "out", "pickup", "delivered", "problem", "returned"];

export function statusLabel(s: ParcelStatus): string {
  switch (s) {
    case "announced": return tr("Announced");
    case "transit": return tr("On its way");
    case "out": return tr("Out for delivery");
    case "pickup": return tr("Ready to collect");
    case "delivered": return tr("Delivered");
    case "problem": return tr("Delivery problem");
    case "returned": return tr("Going back to the sender");
    default: return tr("No news yet");
  }
}

export function statusTone(s: ParcelStatus): Tone {
  switch (s) {
    case "delivered": return "ok";
    case "out": case "pickup": return "accent";
    case "problem": case "returned": return "danger";
    case "transit": case "announced": return "warn";
    default: return "neutral";
  }
}

/** The steps of the progress bar: announced, on its way, out for delivery
 *  (or at the pickup point), delivered. -1: off the track (problem, return). */
export function step(s: ParcelStatus): number {
  switch (s) {
    case "unknown": return 0;
    case "announced": return 1;
    case "transit": return 2;
    case "out": case "pickup": return 3;
    case "delivered": return 4;
    default: return -1;
  }
}

/** The newest event, if any. */
export function lastEvent(p: Pick<Parcel, "events">): ParcelEvent | undefined {
  let best: ParcelEvent | undefined;
  for (const e of p.events) if (!best || e.time > best.time) best = e;
  return best;
}

/** The events, newest first (the timeline). */
export function timeline(p: Pick<Parcel, "events">): ParcelEvent[] {
  return [...p.events].sort((a, b) => (a.time < b.time ? 1 : a.time > b.time ? -1 : 0));
}

/** Parcels on their way, and the ones delivered (or gone back). */
export function groups<T extends Pick<Parcel, "status">>(list: T[]): { active: T[]; done: T[] } {
  const done = (p: T) => p.status === "delivered" || p.status === "returned";
  return { active: list.filter((p) => !done(p)), done: list.filter(done) };
}

/** Parcels that need the user: waiting at a pickup point, or in trouble. */
export function needsYou<T extends Pick<Parcel, "status">>(list: T[]): T[] {
  return list.filter((p) => p.status === "pickup" || p.status === "problem");
}

/** What the card calls a parcel. */
export function parcelName(p: Pick<Parcel, "label" | "number">): string {
  return p.label || p.number;
}

/** The number as people read it: groups of 4 characters. */
export function spaced(n: string): string {
  return n.replace(/(.{4})(?=.)/g, "$1 ");
}

/** A tracking number as the server keeps it (the same rule as parcels.Normalize). */
export function normalize(s: string): string {
  return s.trim().replace(/[\s\-.]+/g, "").toUpperCase();
}

export const validNumber = (s: string) => /^[A-Z0-9]{6,40}$/.test(normalize(s));

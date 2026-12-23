// Helpers of the Health record app (pages/Health.tsx): ages, reminder
// dates, what is coming up. Pure functions, unit tested.

export type EntryKind = "vaccine" | "appointment" | "prescription" | "allergy" | "checkup";

export const KINDS: EntryKind[] = ["vaccine", "appointment", "prescription", "checkup", "allergy"];

export interface HEntry {
  id: string;
  kind: EntryKind;
  title: string;
  date?: string;
  time?: string;
  due?: string;
  who?: string;
  place?: string;
  dose?: string;
  lot?: string;
  severity?: "" | "mild" | "moderate" | "severe";
  notes?: string;
  paper?: string;
  remindDays?: number;
  done?: boolean;
  rev: number;
  updated: string;
  updatedBy: string;
}

/** The day an entry reminds of ("" none): the appointment, the next
 *  booster or check-up, the renewal of a prescription. */
export function reminderDate(e: Pick<HEntry, "kind" | "date" | "due">): string {
  if (e.kind === "appointment") return e.date ?? "";
  if (e.kind === "allergy") return "";
  return e.due ?? "";
}

const DAY = 86400000;

function parseDay(d: string): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(d);
  if (!m) return null;
  return Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
}

/** Days from today to a day (0 today, negative once past), null without one. */
export function daysTo(day: string | undefined, today: Date): number | null {
  const d = parseDay(day ?? "");
  if (d === null) return null;
  const t = Date.UTC(today.getFullYear(), today.getMonth(), today.getDate());
  return Math.round((d - t) / DAY);
}

export type DueState = "none" | "done" | "late" | "soon" | "planned";

/** Where an entry stands: late (the day passed and it is not done), soon
 *  (within `soonDays`), planned (later), done or none. */
export function dueState(e: HEntry, today: Date, soonDays = 30): DueState {
  const d = daysTo(reminderDate(e), today);
  if (d === null) return "none";
  if (e.done) return "done";
  if (d < 0) return e.kind === "appointment" ? "done" : "late";
  return d <= soonDays ? "soon" : "planned";
}

/** Age of a person born on `birth`: years, or months below two years. */
export function age(birth: string | undefined, today: Date): { years: number; months: number } | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(birth ?? "");
  if (!m) return null;
  const y = Number(m[1]), mo = Number(m[2]), d = Number(m[3]);
  let months = (today.getFullYear() - y) * 12 + (today.getMonth() + 1 - mo);
  if (today.getDate() < d) months--;
  if (months < 0) return null;
  return { years: Math.floor(months / 12), months };
}

export interface Upcoming<R> { record: R; entry: HEntry; days: number; state: DueState }

/** The entries of every record that are late or due within `horizon`
 *  days, soonest first. */
export function upcoming<R extends { entries: HEntry[] }>(records: R[], today: Date, horizon = 30): Upcoming<R>[] {
  const out: Upcoming<R>[] = [];
  for (const record of records) {
    for (const entry of record.entries) {
      const state = dueState(entry, today, horizon);
      if (state !== "late" && state !== "soon") continue;
      out.push({ record, entry, days: daysTo(reminderDate(entry), today)!, state });
    }
  }
  return out.sort((a, b) => a.days - b.days || a.entry.title.localeCompare(b.entry.title));
}

/** Entries of one kind, newest first (appointments to come first, soonest first). */
export function entriesOf(entries: HEntry[], kind: EntryKind, today: Date): HEntry[] {
  const list = entries.filter((e) => e.kind === kind);
  const key = (e: HEntry) => e.date || e.due || "";
  if (kind === "appointment") {
    const t = localDay(today);
    const next = list.filter((e) => (e.date ?? "") >= t && !e.done).sort((a, b) => (key(a) + (a.time ?? "")).localeCompare(key(b) + (b.time ?? "")));
    const past = list.filter((e) => !next.includes(e)).sort((a, b) => key(b).localeCompare(key(a)));
    return [...next, ...past];
  }
  return list.sort((a, b) => key(b).localeCompare(key(a)) || a.title.localeCompare(b.title));
}

/** A local day as YYYY-MM-DD. */
export function localDay(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

/** Adds years to a day (the next booster), "" on a bad day. */
export function addYears(day: string, years: number): string {
  const d = parseDay(day);
  if (d === null) return "";
  const x = new Date(d);
  const y = x.getUTCFullYear() + years, m = x.getUTCMonth(), dd = x.getUTCDate();
  const last = new Date(Date.UTC(y, m + 1, 0)).getUTCDate();
  return new Date(Date.UTC(y, m, Math.min(dd, last))).toISOString().slice(0, 10);
}

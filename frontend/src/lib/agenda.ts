// Agenda & Contacts: types of the API (api/h_agenda*.go) and the date
// arithmetic of the views (pure, tested in agenda.test.ts). Days are local
// calendar days of the browser, written YYYY-MM-DD.

export interface AgendaCalendar {
  id: string;
  name: string;
  color: string;
  /** personal (the account's own), family, shared (by someone else), mine. */
  kind: "personal" | "family" | "shared" | "mine";
  owner?: string;
  everyone?: boolean;
  users?: string[];
  groups?: string[];
  manage: boolean;
  muted?: boolean;
}

export interface AgendaInfo {
  enabled: boolean;
  calDAV: boolean;
  timezone?: string;
  calendars: AgendaCalendar[];
}

export interface Repeat {
  freq: "DAILY" | "WEEKLY" | "MONTHLY" | "YEARLY";
  interval?: number;
  count?: number;
  until?: string;
  byDay?: string[];
  rule?: string;
  custom?: boolean;
}

export interface AgendaEvent {
  uid?: string;
  title: string;
  location?: string;
  notes?: string;
  allDay?: boolean;
  /** RFC 3339, or a day for an all-day event. */
  start: string;
  /** All day: the last day (included). */
  end: string;
  repeat?: Repeat | null;
  reminders?: number[];
}

export interface Occurrence {
  calendar: string;
  id: string;
  title: string;
  location?: string;
  start: string;
  end: string;
  allDay?: boolean;
  recurring?: boolean;
  birthday?: boolean;
  age?: number;
}

export interface ContactValue { type?: string; value: string }

export interface Contact {
  uid?: string;
  name: string;
  first?: string;
  last?: string;
  phones?: ContactValue[];
  emails?: ContactValue[];
  /** YYYY-MM-DD, or --MM-DD without the year. */
  birthday?: string;
  address?: string;
  org?: string;
  notes?: string;
}

export interface ContactItem { id: string; etag: string; contact: Contact }

export const pad = (n: number) => String(n).padStart(2, "0");

/** The local day of a date. */
export const dayKey = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

/** A local day (YYYY-MM-DD) at midnight. */
export function parseDay(s: string): Date {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, (m || 1) - 1, d || 1);
}

export function addDays(d: Date, n: number): Date {
  const x = new Date(d);
  x.setDate(x.getDate() + n);
  return x;
}

export function addMonths(d: Date, n: number): Date {
  const x = new Date(d.getFullYear(), d.getMonth() + n, 1);
  // Keep the day when the month has it (31 → 30…).
  const last = new Date(x.getFullYear(), x.getMonth() + 1, 0).getDate();
  x.setDate(Math.min(d.getDate(), last));
  return x;
}

export const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate());

/** Monday-first week start (weekStart 1) or Sunday-first (0). */
export function startOfWeek(d: Date, weekStart = 1): Date {
  const x = startOfDay(d);
  const diff = (x.getDay() - weekStart + 7) % 7;
  return addDays(x, -diff);
}

/** The weeks shown for a month: 6 rows of 7 days around it. */
export function monthGrid(d: Date, weekStart = 1): Date[][] {
  const first = new Date(d.getFullYear(), d.getMonth(), 1);
  let cur = startOfWeek(first, weekStart);
  const rows: Date[][] = [];
  for (let w = 0; w < 6; w++) {
    const row: Date[] = [];
    for (let i = 0; i < 7; i++) {
      row.push(cur);
      cur = addDays(cur, 1);
    }
    rows.push(row);
  }
  return rows;
}

/** Start and end (exclusive) of an occurrence as local dates. */
export function occRange(o: Occurrence): [Date, Date] {
  if (o.allDay) return [parseDay(o.start), addDays(parseDay(o.end), 1)];
  const a = new Date(o.start);
  const b = new Date(o.end);
  return [a, b.getTime() > a.getTime() ? b : a];
}

/** The days (YYYY-MM-DD) an occurrence covers. */
export function occDays(o: Occurrence): string[] {
  const [a, b] = occRange(o);
  const out: string[] = [];
  let d = startOfDay(a);
  // An event ending at midnight does not cover the next day.
  const last = b.getTime() > a.getTime() ? new Date(b.getTime() - 1) : b;
  while (d.getTime() <= last.getTime() && out.length < 400) {
    out.push(dayKey(d));
    d = addDays(d, 1);
  }
  return out.length ? out : [dayKey(a)];
}

/** Occurrences by day. */
export function byDay(occ: Occurrence[]): Map<string, Occurrence[]> {
  const m = new Map<string, Occurrence[]>();
  for (const o of occ) {
    for (const k of occDays(o)) {
      const l = m.get(k);
      if (l) l.push(o);
      else m.set(k, [o]);
    }
  }
  return m;
}

export interface Placed { occ: Occurrence; top: number; height: number; col: number; cols: number }

/** Lays the timed occurrences of one day out in minutes from midnight:
 * overlapping ones side by side. */
export function layoutDay(occ: Occurrence[], day: Date): Placed[] {
  const d0 = startOfDay(day).getTime();
  const d1 = addDays(startOfDay(day), 1).getTime();
  const items = occ
    .filter((o) => !o.allDay)
    .map((o) => {
      const [a, b] = occRange(o);
      const s = Math.max(a.getTime(), d0);
      const e = Math.min(Math.max(b.getTime(), a.getTime() + 15 * 60000), d1);
      return { occ: o, s, e };
    })
    .filter((x) => x.e > d0 && x.s < d1)
    .sort((x, y) => x.s - y.s || y.e - x.e);
  const out: Placed[] = [];
  let group: { item: (typeof items)[number]; col: number }[] = [];
  let groupEnd = -Infinity;
  const flush = () => {
    const cols = Math.max(1, ...group.map((g) => g.col + 1));
    for (const g of group) out.push({ occ: g.item.occ, top: (g.item.s - d0) / 60000, height: Math.max(15, (g.item.e - g.item.s) / 60000), col: g.col, cols });
    group = [];
  };
  for (const it of items) {
    if (it.s >= groupEnd && group.length) flush();
    const used = new Set(group.filter((g) => g.item.e > it.s).map((g) => g.col));
    let col = 0;
    while (used.has(col)) col++;
    group.push({ item: it, col });
    groupEnd = Math.max(groupEnd, it.e);
  }
  if (group.length) flush();
  return out;
}

/** The value of a datetime-local input for a date. */
export const toLocalInput = (d: Date) => `${dayKey(d)}T${pad(d.getHours())}:${pad(d.getMinutes())}`;

/** An RFC 3339 time with the browser's offset, from a datetime-local value. */
export function fromLocalInput(v: string): string {
  const d = new Date(v);
  if (isNaN(d.getTime())) return "";
  const off = -d.getTimezoneOffset();
  const sign = off >= 0 ? "+" : "-";
  return `${dayKey(d)}T${pad(d.getHours())}:${pad(d.getMinutes())}:00${sign}${pad(Math.floor(Math.abs(off) / 60))}:${pad(Math.abs(off) % 60)}`;
}

export const WEEKDAYS = ["SU", "MO", "TU", "WE", "TH", "FR", "SA"] as const;

/** Parses a birthday (YYYY-MM-DD or --MM-DD). */
export function parseBirthday(b?: string): { year?: number; month: number; day: number } | null {
  if (!b) return null;
  const m = /^(?:(\d{4})|-)-(\d{2})-(\d{2})$/.exec(b);
  if (!m) return null;
  return { year: m[1] ? Number(m[1]) : undefined, month: Number(m[2]), day: Number(m[3]) };
}

/** Days until the next birthday (0: today). */
export function daysToBirthday(b: string | undefined, today: Date): number | null {
  const p = parseBirthday(b);
  if (!p) return null;
  const t = startOfDay(today);
  let next = new Date(t.getFullYear(), p.month - 1, p.day);
  if (next.getMonth() !== p.month - 1) next = new Date(t.getFullYear(), p.month, 0); // 29 Feb
  if (next.getTime() < t.getTime()) {
    next = new Date(t.getFullYear() + 1, p.month - 1, p.day);
    if (next.getMonth() !== p.month - 1) next = new Date(t.getFullYear() + 1, p.month, 0);
  }
  return Math.round((next.getTime() - t.getTime()) / 86400000);
}

/** Initials of a name, for the contact avatar. */
export function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return "?";
  const f = [...parts[0]][0] ?? "";
  const l = parts.length > 1 ? [...parts[parts.length - 1]][0] ?? "" : "";
  return (f + l).toUpperCase();
}

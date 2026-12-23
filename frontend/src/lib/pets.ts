import { locale, tr, trn } from "./i18n";

// Pets (api/h_pets.go): types, labels of ages, repetitions and due days,
// and the scale of the weight curve.

export type ShareMode = "private" | "people" | "group" | "all";
export interface PetShare { mode: ShareMode; users?: string[]; group?: string }
export interface Repeat { every: number; unit: "" | "day" | "week" | "month" }
export interface Contact { name?: string; phone?: string; address?: string }
export interface Food { what?: string; amount?: string; times: string[]; notes?: string }
export interface Weight { date: string; kg: number }
export interface Due { kind: "vaccine" | "treatment" | "reminder"; id: string; text: string; detail?: string; date: string }

export interface Vaccine { id: string; name: string; date: string; next?: string; vet?: string; note?: string }
export interface Visit { id: string; date: string; purpose: string; vet?: string; notes?: string; cost?: string }
export interface Treatment { id: string; name: string; dose?: string; repeat: Repeat; next?: string; until?: string; note?: string; last?: string; lastBy?: string }
export interface Reminder { id: string; text: string; due: string; repeat: Repeat; done?: boolean }

export const SPECIES = ["dog", "cat", "rabbit", "rodent", "bird", "fish", "reptile", "horse", "other"] as const;
export type Species = (typeof SPECIES)[number];

export interface PetSummary {
  id: string;
  name: string;
  species: Species;
  breed?: string;
  sex?: "male" | "female" | "";
  birth?: string;
  owner: string;
  mine: boolean;
  share: PetShare;
  photo: boolean;
  updated: string;
  weight?: Weight;
  next: Due[];
  late: number;
}

export interface Pet {
  id: string;
  owner: string;
  share: PetShare;
  name: string;
  species: Species;
  breed?: string;
  sex?: "male" | "female" | "";
  birth?: string;
  color?: string;
  chip?: string;
  neutered?: boolean;
  allergies?: string;
  notes?: string;
  vet: Contact;
  food: Food;
  vaccines: Vaccine[];
  visits: Visit[];
  treatments: Treatment[];
  weights: Weight[];
  reminders: Reminder[];
  sitter: { instructions?: string; contacts?: string };
  created: string;
  updated: string;
  mine: boolean;
  hasPhoto: boolean;
  due: Due[];
  currentVaccines: string[];
  members: string[];
  link?: { token?: string; expires: string; views: number; expired: boolean };
}

export interface Upcoming { pet: string; petName: string; due: Due; late: boolean }

export interface Sheet {
  name: string;
  species: Species;
  breed?: string;
  sex?: string;
  birth?: string;
  color?: string;
  chip?: string;
  neutered: boolean;
  allergies?: string;
  photo: boolean;
  food: Food;
  treatments: { name: string; dose?: string; repeat: Repeat; next?: string; until?: string; last?: string; note?: string }[];
  vaccines: { name: string; date: string; next?: string }[];
  weight?: Weight;
  vet: Contact;
  instructions?: string;
  contacts?: string;
  owner: string;
  expires?: string;
  reminders: { text: string; due: string }[];
}

export function speciesLabel(s: string): string {
  switch (s) {
    case "dog": return tr("Dog");
    case "cat": return tr("Cat");
    case "rabbit": return tr("Rabbit");
    case "rodent": return tr("Rodent");
    case "bird": return tr("Bird");
    case "fish": return tr("Fish");
    case "reptile": return tr("Reptile");
    case "horse": return tr("Horse");
  }
  return tr("Other animal");
}

/** A day as the API writes it (2006-01-02), in local time. */
export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

export function parseDay(s: string): Date {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, m - 1, d);
}

/** Whole days from today to day (negative: past). */
export function daysFrom(day: string, today = new Date()): number {
  const a = parseDay(isoDay(today)).getTime();
  return Math.round((parseDay(day).getTime() - a) / 86_400_000);
}

export function dayLabel(day: string): string {
  return parseDay(day).toLocaleDateString(locale, { day: "numeric", month: "short", year: "numeric" });
}

/** "today", "tomorrow", "in 5 days", "3 days late", or the date when far. */
export function dueLabel(day: string, today = new Date()): string {
  const n = daysFrom(day, today);
  if (n === 0) return tr("Today");
  if (n === 1) return tr("Tomorrow");
  if (n < 0) return trn(-n, "{0} day late", "{0} days late", -n);
  if (n <= 30) return trn(n, "In {0} day", "In {0} days", n);
  return dayLabel(day);
}

/** The age from a birth date: "3 months", "2 years", "2 years and 4 months". */
export function ageLabel(birth: string, today = new Date()): string {
  const b = parseDay(birth);
  let months = (today.getFullYear() - b.getFullYear()) * 12 + today.getMonth() - b.getMonth();
  if (today.getDate() < b.getDate()) months--;
  if (months < 0) return "";
  if (months < 1) {
    const w = Math.max(0, Math.floor(daysFrom(isoDay(today), b) / 7));
    return trn(w, "{0} week", "{0} weeks", w);
  }
  if (months < 24) return trn(months, "{0} month", "{0} months", months);
  const y = Math.floor(months / 12);
  return trn(y, "{0} year", "{0} years", y);
}

export function repeatLabel(r: Repeat): string {
  if (!r.every) return tr("Once");
  switch (r.unit) {
    case "day": return r.every === 1 ? tr("Every day") : tr("Every {0} days", r.every);
    case "week": return r.every === 1 ? tr("Every week") : tr("Every {0} weeks", r.every);
    case "month": return r.every === 1 ? tr("Every month") : tr("Every {0} months", r.every);
  }
  return "";
}

export function shareLabel(s: PetShare): string {
  switch (s.mode) {
    case "people": return trn(s.users?.length ?? 0, "Shared with {0} person", "Shared with {0} people", s.users?.length ?? 0);
    case "group": return tr("Shared with the group {0}", s.group ?? "");
    case "all": return tr("Shared with everyone on the NAS");
  }
  return tr("Only me");
}

export function kg(v: number): string {
  return `${v.toLocaleString(locale, { maximumFractionDigits: v < 10 ? 2 : 1 })} kg`;
}

/** Parses a weight typed by hand ("4,2", "4.25 kg", "800 g"). */
export function parseKg(s: string): number | null {
  const m = /^\s*(\d+(?:[.,]\d+)?)\s*(kg|g)?\s*$/i.exec(s);
  if (!m) return null;
  let v = Number(m[1].replace(",", "."));
  if (m[2]?.toLowerCase() === "g") v /= 1000;
  return v > 0 && v <= 2000 ? v : null;
}

/** Points of the weight curve in a w×h box: x by date, y between a rounded
 * minimum and maximum (with some room), and the labels of the y axis. */
export function weightScale(ws: Weight[], w: number, h: number): { points: { x: number; y: number; w: Weight }[]; min: number; max: number } {
  if (!ws.length) return { points: [], min: 0, max: 0 };
  const lo = Math.min(...ws.map((x) => x.kg));
  const hi = Math.max(...ws.map((x) => x.kg));
  const pad = Math.max((hi - lo) * 0.15, hi * 0.05, 0.1);
  const min = Math.max(0, lo - pad);
  const max = hi + pad;
  const t0 = parseDay(ws[0].date).getTime();
  const t1 = parseDay(ws[ws.length - 1].date).getTime();
  const points = ws.map((x) => ({
    x: t1 === t0 ? w / 2 : ((parseDay(x.date).getTime() - t0) / (t1 - t0)) * w,
    y: h - ((x.kg - min) / (max - min)) * h,
    w: x,
  }));
  return { points, min, max };
}

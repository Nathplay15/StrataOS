// Pure helpers of the Loans app (pages/Loans.tsx): dates and states of a
// loan. Dates are YYYY-MM-DD strings, as the server keeps them.

export type LoanState = "returned" | "late" | "soon" | "ok" | "open";

/** Days left before which a loan is shown as "soon". */
export const SOON_DAYS = 3;

const parse = (d: string) => {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(d);
  return m ? Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])) : NaN;
};

/** Days from a to b (negative when b is before a); 0 when a date is invalid. */
export function daysBetween(a: string, b: string): number {
  const x = parse(a), y = parse(b);
  return Number.isNaN(x) || Number.isNaN(y) ? 0 : Math.round((y - x) / 86_400_000);
}

/** The date n days after d. */
export function addDays(d: string, n: number): string {
  const x = parse(d);
  if (Number.isNaN(x)) return d;
  return new Date(x + n * 86_400_000).toISOString().slice(0, 10);
}

/** The date n months after d (the last day of a shorter month). */
export function addMonths(d: string, n: number): string {
  const x = parse(d);
  if (Number.isNaN(x)) return d;
  const t = new Date(x);
  const day = t.getUTCDate();
  t.setUTCDate(1);
  t.setUTCMonth(t.getUTCMonth() + n);
  const last = new Date(Date.UTC(t.getUTCFullYear(), t.getUTCMonth() + 1, 0)).getUTCDate();
  t.setUTCDate(Math.min(day, last));
  return t.toISOString().slice(0, 10);
}

/** Today in the browser's time zone. */
export function today(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}`;
}

/** The state of a loan: back home, late, due soon, with a date, or open-ended. */
export function loanState(l: { returned: string; due: string }, day: string): LoanState {
  if (l.returned) return "returned";
  if (!l.due) return "open";
  const left = daysBetween(day, l.due);
  if (left < 0) return "late";
  if (left <= SOON_DAYS) return "soon";
  return "ok";
}

/** How long a thing has been out, in a unit that reads well. */
export function elapsed(days: number): { n: number; unit: "day" | "week" | "month" | "year" } {
  if (days < 14) return { n: Math.max(days, 0), unit: "day" };
  if (days < 61) return { n: Math.floor(days / 7), unit: "week" };
  if (days < 730) return { n: Math.floor(days / 30.44), unit: "month" };
  return { n: Math.floor(days / 365.25), unit: "year" };
}

/** Presets of the "back by" field: days or months from the start. */
export const DUE_PRESETS: { id: string; days?: number; months?: number }[] = [
  { id: "1w", days: 7 }, { id: "2w", days: 14 }, { id: "1m", months: 1 }, { id: "3m", months: 3 },
];

/** The date a preset gives from the start of the loan. */
export function dueFrom(since: string, preset: string): string {
  const p = DUE_PRESETS.find((x) => x.id === preset);
  if (!p) return "";
  return p.days ? addDays(since, p.days) : addMonths(since, p.months!);
}

/** The preset a date matches ("date" when none does, "none" without a date). */
export function presetOf(since: string, due: string): string {
  if (!due) return "none";
  return DUE_PRESETS.find((p) => dueFrom(since, p.id) === due)?.id ?? "date";
}

/** Folds a text for searching: lower case, no accents. */
export const fold = (s: string) => s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "");

/** Every word of q is in one of the texts. */
export function matches(q: string, ...texts: string[]): boolean {
  const hay = fold(texts.join(" "));
  return fold(q).split(/\s+/).filter(Boolean).every((w) => hay.includes(w));
}

// Pure helpers of the School app (pages/School.tsx): dates, the timetable
// of a day, homework grouped by when it is due, the next lesson of a
// subject. Dates are YYYY-MM-DD strings, as the server keeps them.

export interface Slot { id: string; day: number; start: string; end: string; subject: string; room?: string; teacher?: string }
export interface Homework { id: string; subject?: string; text: string; due: string; done?: boolean; doneBy?: string; doneAt?: string }
export interface SchoolEvent {
  id: string; kind: string; title: string; day: string; until?: string; start?: string; end?: string;
  place?: string; notes?: string; bring?: string; slip?: boolean; signed?: boolean; remind?: boolean;
}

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

/** Today in the browser's time zone. */
export function today(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}`;
}

/** The day of the week of d: 1 Monday … 7 Sunday (0 if invalid). */
export function weekday(d: string): number {
  const x = parse(d);
  if (Number.isNaN(x)) return 0;
  const w = new Date(x).getUTCDay();
  return w === 0 ? 7 : w;
}

/** The Monday of the week of d. */
export function monday(d: string): string {
  const w = weekday(d);
  return w ? addDays(d, 1 - w) : d;
}

/** The lessons of a day of the week, in order. */
export function lessonsOf(slots: Slot[], day: number): Slot[] {
  return slots.filter((s) => s.day === day).sort((a, b) => a.start.localeCompare(b.start) || a.subject.localeCompare(b.subject));
}

/** The days of the week the timetable shows: Monday to Friday, plus Saturday or Sunday when they have lessons. */
export function shownDays(slots: Slot[]): number[] {
  const days = [1, 2, 3, 4, 5];
  if (slots.some((s) => s.day === 6)) days.push(6);
  if (slots.some((s) => s.day === 7)) days.push(7);
  return days;
}

/** The subjects of the timetable, once each, sorted. */
export function subjects(slots: Slot[]): string[] {
  const seen = new Map<string, string>();
  for (const s of slots) {
    const k = s.subject.trim().toLocaleLowerCase();
    if (k && !seen.has(k)) seen.set(k, s.subject.trim());
  }
  return [...seen.values()].sort((a, b) => a.localeCompare(b));
}

/**
 * The day of the next lesson of a subject after from (from excluded), within
 * three weeks; "" when the subject is not in the timetable.
 */
export function nextLesson(slots: Slot[], subject: string, from: string): string {
  const k = subject.trim().toLocaleLowerCase();
  if (!k) return "";
  const days = new Set(slots.filter((s) => s.subject.trim().toLocaleLowerCase() === k).map((s) => s.day));
  if (!days.size) return "";
  for (let i = 1; i <= 21; i++) {
    const d = addDays(from, i);
    if (days.has(weekday(d))) return d;
  }
  return "";
}

/** The next school day after from (Monday to Friday, or a day with lessons). */
export function nextSchoolDay(slots: Slot[], from: string): string {
  const days = new Set(slots.length ? slots.map((s) => s.day) : [1, 2, 3, 4, 5]);
  for (let i = 1; i <= 7; i++) {
    const d = addDays(from, i);
    if (days.has(weekday(d))) return d;
  }
  return addDays(from, 1);
}

export type HomeworkGroup = "late" | "today" | "tomorrow" | "week" | "later" | "done";

/** When homework is due, seen from day (done homework apart). */
export function homeworkGroup(h: Homework, day: string): HomeworkGroup {
  if (h.done) return "done";
  const n = daysBetween(day, h.due);
  if (n < 0) return "late";
  if (n === 0) return "today";
  if (n === 1) return "tomorrow";
  if (n <= 7) return "week";
  return "later";
}

export const GROUP_ORDER: HomeworkGroup[] = ["late", "today", "tomorrow", "week", "later", "done"];

/** Homework by group, each group by due date (done: the latest first). */
export function groupHomework(hs: Homework[], day: string): { group: HomeworkGroup; items: Homework[] }[] {
  const by = new Map<HomeworkGroup, Homework[]>();
  for (const h of hs) {
    const g = homeworkGroup(h, day);
    by.set(g, [...(by.get(g) ?? []), h]);
  }
  return GROUP_ORDER.filter((g) => by.has(g)).map((g) => ({
    group: g,
    items: by.get(g)!.sort((a, b) => (g === "done" ? b.due.localeCompare(a.due) : a.due.localeCompare(b.due))),
  }));
}

/** Homework still to do by the given day (late included). */
export function toDoBy(hs: Homework[], day: string): Homework[] {
  return hs.filter((h) => !h.done && h.due <= day).sort((a, b) => a.due.localeCompare(b.due));
}

/** The last day of an event. */
export const lastDay = (e: SchoolEvent) => e.until || e.day;

/** Events not over on day, the soonest first; at most n (0: all). */
export function upcoming(es: SchoolEvent[], day: string, n = 0): SchoolEvent[] {
  const out = es.filter((e) => lastDay(e) >= day).sort((a, b) => a.day.localeCompare(b.day) || (a.start ?? "").localeCompare(b.start ?? ""));
  return n ? out.slice(0, n) : out;
}

/** Events over before day, the latest first. */
export function past(es: SchoolEvent[], day: string): SchoolEvent[] {
  return es.filter((e) => lastDay(e) < day).sort((a, b) => b.day.localeCompare(a.day));
}

/** Slips still to sign for events not over. */
export function slipsToSign(es: SchoolEvent[], day: string): SchoolEvent[] {
  return upcoming(es, day).filter((e) => e.slip && !e.signed);
}

/** The lesson going on at a time (HH:MM) of a day, if any. */
export function lessonAt(slots: Slot[], day: number, time: string): Slot | undefined {
  return slots.find((s) => s.day === day && s.start <= time && time < s.end);
}

/** A soft colour per subject, the same everywhere (an index into a palette). */
export function subjectHue(subject: string, n: number): number {
  let h = 0;
  for (const ch of subject.trim().toLocaleLowerCase()) h = (h * 31 + ch.codePointAt(0)!) >>> 0;
  return n > 0 ? h % n : 0;
}

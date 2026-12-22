import { locale, tr, trn } from "./i18n";

// Lists & home tasks (api/h_lists.go): types and the labels of due days and
// repetitions.

export type ShareMode = "private" | "people" | "group" | "all";
export interface ListShare { mode: ShareMode; users?: string[]; group?: string }
export interface Repeat { unit: "day" | "week" | "month"; every: number; days?: number[]; monthDay?: number }

export interface ListItem {
  id: string;
  text: string;
  qty?: string;
  note?: string;
  done: boolean;
  doneBy?: string;
  doneAt?: string;
  addedBy?: string;
  added: string;
  due?: string;
  time?: string;
  repeat?: Repeat;
  assignee?: string;
  remind?: boolean;
  lastDone?: string;
  lastDoneBy?: string;
}

export interface ListSummary {
  id: string;
  name: string;
  kind: "shopping" | "tasks";
  owner: string;
  mine: boolean;
  share: ListShare;
  tv: boolean;
  open: number;
  total: number;
  late: number;
  updated: string;
  rev: number;
  items?: ListItem[];
  recent?: string[];
}

export interface TodayTask { list: string; listName: string; item: ListItem; late: boolean }

/** A day as the API writes it (2006-01-02), in local time. */
export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

function addDays(d: Date, n: number): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
}

function parseDay(s: string): Date {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, m - 1, d);
}

/** The due day in words: today, tomorrow, yesterday, or the date. */
export function dueLabel(due: string, now = new Date()): string {
  const t = isoDay(now);
  if (due === t) return tr("Today");
  if (due === isoDay(addDays(now, 1))) return tr("Tomorrow");
  if (due === isoDay(addDays(now, -1))) return tr("Yesterday");
  const d = parseDay(due);
  const opts: Intl.DateTimeFormatOptions = { weekday: "short", day: "numeric", month: "short" };
  if (d.getFullYear() !== now.getFullYear()) opts.year = "numeric";
  return d.toLocaleDateString(locale, opts);
}

/** Names of the days of the week (0 = Sunday) in the interface language. */
export function weekdayName(n: number, style: "long" | "short" = "long"): string {
  // 2023-01-01 was a Sunday.
  return new Date(2023, 0, 1 + n).toLocaleDateString(locale, { weekday: style });
}

/** The repetition in words ("Every Tuesday", "Every 2 weeks on Monday, Thursday"). */
export function repeatLabel(r: Repeat): string {
  const n = Math.max(1, r.every || 1);
  switch (r.unit) {
    case "day":
      return trn(n, "Every day", "Every {0} days", n);
    case "week": {
      const days = (r.days ?? []).slice().sort((a, b) => ((a + 6) % 7) - ((b + 6) % 7)).map((d) => weekdayName(d)).join(", ");
      if (!days) return trn(n, "Every week", "Every {0} weeks", n);
      return n === 1 ? tr("Every {0}", days) : tr("Every {0} weeks on {1}", n, days);
    }
    case "month":
      return n === 1 ? tr("Every month on day {0}", r.monthDay ?? "") : tr("Every {0} months on day {1}", n, r.monthDay ?? "");
  }
}

/** Who sees a list, in words. */
export function shareLabel(s: ListShare): string {
  switch (s.mode) {
    case "people":
      return tr("Shared with {0}", (s.users ?? []).join(", "));
    case "group":
      return tr("Shared with the group {0}", s.group ?? "");
    case "all":
      return tr("Shared with everyone");
    default:
      return tr("Private");
  }
}

/** Open items first (tasks by day, then time; products in the order added), then the checked ones. */
export function sortItems(items: ListItem[], kind: ListSummary["kind"]): { open: ListItem[]; done: ListItem[] } {
  const open = items.filter((i) => !i.done);
  const done = items.filter((i) => i.done).sort((a, b) => (b.doneAt ?? "").localeCompare(a.doneAt ?? ""));
  if (kind === "tasks") {
    open.sort((a, b) => {
      if (!!a.due !== !!b.due) return a.due ? -1 : 1;
      return ((a.due ?? "") + (a.time ?? "")).localeCompare((b.due ?? "") + (b.time ?? ""));
    });
  }
  return { open, done };
}

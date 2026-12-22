// Shared expenses (the Kitty app, api/h_kitty.go): amounts are whole
// hundredths of their currency ("cents"), as on the server.
import { locale } from "./i18n";

export interface KittyMember { id: string; name: string; user?: string }
export interface KittyPart { member: string; value?: number }
export type SplitMode = "equal" | "shares" | "amounts";

export interface KittyExpense {
  id: string;
  kind: "expense" | "transfer";
  title: string;
  date: string;
  paidBy: string;
  amount: number;
  currency: string;
  split: SplitMode;
  for: KittyPart[];
  note?: string;
  created: string;
  by: string;
  updated: string;
  updatedBy: string;
  /** Amount in the group's currency. */
  base: number;
  /** What each one owes of it, in the group's currency. */
  shares: KittyPart[];
}

export interface KittyBalance { member: string; paid: number; owed: number; balance: number; spent: number }
export interface KittyTransfer { from: string; to: string; amount: number }

export interface KittySummary {
  id: string;
  name: string;
  currency: string;
  owner: string;
  mine: boolean;
  canEdit: boolean;
  closed: boolean;
  shared: boolean;
  names: string[];
  count: number;
  total: number;
  me: string;
  myBalance: number;
  updated: string;
}

export interface KittyGroup extends KittySummary {
  rates: Record<string, number>;
  members: KittyMember[];
  expenses: KittyExpense[];
  share: { users: string[]; groups: string[]; edit?: boolean };
  balances: KittyBalance[];
  settle: KittyTransfer[];
}

/** Common currencies offered first (any ISO code can be typed). */
export const CURRENCIES = ["EUR", "USD", "GBP", "CHF", "CAD", "JPY", "CNY", "AUD", "SEK", "NOK", "DKK", "PLN", "CZK", "MAD", "XOF", "BRL", "MXN", "TRY", "THB", "INR"];

/** "12,50" / "12.5" / "1 234,56" / "1,234.56" → cents; null when not an amount above 0. */
export function parseAmount(s: string): number | null {
  let t = s.replace(/[\s  ']/g, "").replace(/[^\d.,-]/g, "");
  if (!t || t.startsWith("-")) return null;
  const lastSep = Math.max(t.lastIndexOf(","), t.lastIndexOf("."));
  if (lastSep >= 0) {
    // Thousands groups are 3 digits ("1.234,56", not "1,2,3,4").
    if (t.slice(0, lastSep).split(/[.,]/).slice(1).some((x) => x.length !== 3)) return null;
    // …and use the other separator than the decimals ("12.345.6" is not an amount).
    if (t.slice(0, lastSep).includes(t[lastSep]) && t.length - lastSep - 1 !== 3) return null;
    const int = t.slice(0, lastSep).replace(/[.,]/g, "");
    const dec = t.slice(lastSep + 1);
    // "1,234" or "1.234" alone: a thousands separator when 3 digits follow
    // and there is no other separator.
    if (dec.length === 3 && !/[.,]/.test(t.slice(0, lastSep)) && int.length <= 3 && int !== "0") t = int + dec;
    else if (dec.length > 2) return null;
    else t = `${int}.${dec}`;
  }
  if (!/^\d+(\.\d{0,2})?$/.test(t)) return null;
  const cents = Math.round(parseFloat(t) * 100);
  return cents > 0 && cents <= 100_000_000_000 ? cents : null;
}

/** Cents as an amount to edit ("12.50" → "12,50" in French). */
export function amountInput(cents: number): string {
  const v = (cents / 100).toFixed(2);
  return new Intl.NumberFormat(locale).format(1.5).includes(",") ? v.replace(".", ",") : v;
}

const moneyFmts = new Map<string, Intl.NumberFormat>();
/** Cents of a currency, in the interface language: "12,50 €". */
export function money(cents: number, currency: string): string {
  let f = moneyFmts.get(currency);
  if (!f) {
    try {
      f = new Intl.NumberFormat(locale, { style: "currency", currency });
    } catch {
      f = new Intl.NumberFormat(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
    }
    moneyFmts.set(currency, f);
  }
  const s = f.format(cents / 100);
  return f.resolvedOptions().style === "currency" ? s : `${s} ${currency}`;
}

/** A rate typed by hand ("0,92") → number; null when not above 0. */
export function parseRate(s: string): number | null {
  const t = s.trim().replace(/\s/g, "").replace(",", ".");
  if (!/^\d+(\.\d+)?$/.test(t)) return null;
  const v = parseFloat(t);
  return v > 0 && v <= 1_000_000 ? v : null;
}

/**
 * Splits total in proportion to weights, to the cent, like the server:
 * each gets the floor of its part and the cents left go to the largest
 * remainders (the first ones on a tie).
 */
export function allocate(total: number, weights: number[]): number[] {
  const sum = weights.reduce((a, w) => a + (w > 0 ? w : 0), 0);
  const out = weights.map(() => 0);
  if (!sum || !total) return out;
  const rems: { i: number; r: bigint }[] = [];
  let left = total;
  const bt = BigInt(total), bs = BigInt(sum);
  weights.forEach((w, i) => {
    if (w <= 0) return;
    const p = bt * BigInt(w);
    out[i] = Number(p / bs);
    left -= out[i];
    rems.push({ i, r: p % bs });
  });
  rems.sort((a, b) => (a.r === b.r ? a.i - b.i : a.r > b.r ? -1 : 1));
  for (let k = 0; left > 0 && rems.length; k = (k + 1) % rems.length) {
    out[rems[k].i]++;
    left--;
  }
  return out;
}

/** What each one owes of an expense being written (in its own currency). */
export function preview(amount: number, split: SplitMode, parts: KittyPart[]): number[] {
  return allocate(amount, parts.map((p) => (split === "equal" ? 1 : p.value ?? 0)));
}

/** Amount of an expense converted to the group's currency with its rate. */
export function toBase(amount: number, currency: string, g: Pick<KittyGroup, "currency" | "rates">): number {
  if (currency === g.currency) return amount;
  return Math.round(amount * (g.rates[currency] ?? 0));
}

// A cell that a spreadsheet would run as a formula is kept as text
// (numbers, negative ones included, stay numbers).
function cell(v: string, sep: string): string {
  let s = v;
  if (/^[=+\-@\t\r]/.test(s) && !/^-?\d+([.,]\d+)?$/.test(s)) s = "'" + s;
  return s.includes(sep) || /["\n\r]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}

export interface CsvLabels {
  date: string; description: string; kind: string; expense: string; repayment: string; paidBy: string; amount: string;
  currency: string; rate: string; inMain: string; note: string; balance: string; paid: string; share: string;
}

/**
 * The group as a CSV file for a spreadsheet: one line per expense (with
 * each one's share in the main currency), then what each one paid, spent
 * and their balance. French-style languages get ";" and decimal commas.
 */
export function toCSV(g: KittyGroup, L: CsvLabels, loc = locale): string {
  const comma = new Intl.NumberFormat(loc).format(1.5).includes(",");
  const sep = comma ? ";" : ",";
  const n = (cents: number) => {
    const s = (cents / 100).toFixed(2);
    return comma ? s.replace(".", ",") : s;
  };
  const r = (v: number) => (comma ? String(v).replace(".", ",") : String(v));
  const name = (id: string) => g.members.find((m) => m.id === id)?.name ?? id;
  const rows: string[][] = [];
  rows.push([L.date, L.description, L.kind, L.paidBy, L.amount, L.currency, L.rate, `${L.inMain} (${g.currency})`, ...g.members.map((m) => m.name), L.note]);
  const list = [...g.expenses].sort((a, b) => a.date.localeCompare(b.date) || a.created.localeCompare(b.created));
  for (const e of list) {
    const share = new Map(e.shares.map((p) => [p.member, p.value ?? 0]));
    const title = e.kind === "transfer" ? `${name(e.paidBy)} → ${name(e.for[0]?.member ?? "")}` : e.title;
    rows.push([
      e.date, title, e.kind === "transfer" ? L.repayment : L.expense, name(e.paidBy), n(e.amount), e.currency,
      e.currency === g.currency ? "1" : r(g.rates[e.currency] ?? 0), n(e.base),
      ...g.members.map((m) => (share.has(m.id) ? n(share.get(m.id)!) : "")), e.note ?? "",
    ]);
  }
  rows.push([]);
  const by = new Map(g.balances.map((b) => [b.member, b]));
  const line = (label: string, f: (b: KittyBalance) => number) => ["", label, "", "", "", "", "", "", ...g.members.map((m) => n(by.get(m.id) ? f(by.get(m.id)!) : 0)), ""];
  rows.push(line(L.paid, (b) => b.paid));
  rows.push(line(L.share, (b) => b.owed));
  rows.push(line(L.balance, (b) => b.balance));
  return "\ufeff" + rows.map((row) => row.map((c) => cell(c, sep)).join(sep)).join("\r\n") + "\r\n";
}

// The Budget app (api/h_budget.go): types and helpers. Amounts are in
// cents, negative for money going out.
import { locale, tr } from "./i18n";

export interface BudgetSummary {
  id: string; name: string; currency: string; owner: string; mine: boolean; shared: boolean; canEdit: boolean;
  accounts: number; tx: number; updated: string; updatedBy: string;
}
export interface Account { id: string; name: string; kind: "current" | "savings" | "cash"; opening: number; balance: number; tx: number }
export interface Category { id: string; name: string; color: string; income?: boolean; limit?: number; key?: string }
export interface Rule { id: string; match: string; category: string; sign?: number; default?: boolean }
export interface Recurring { id: string; label: string; amount: number; category?: string; account?: string; every: Every; start: string; match?: string }
export type Every = "week" | "month" | "quarter" | "year";
export interface Import { id: string; account: string; name: string; format: string; at: string; by: string; added: number; skipped: number }
export interface Share { users: string[]; groups: string[]; edit?: boolean }
export interface Budget extends BudgetSummary {
  accountList: Account[]; categories: Category[]; rules: Rule[]; recurring: Recurring[]; imports: Import[]; share: Share; first: string;
}
export interface Tx { id: string; account: string; date: string; amount: number; label: string; note?: string; category?: string; auto?: boolean; import?: string }
export interface CatTotal { id: string; name: string; color: string; income: boolean; total: number; limit: number; count: number }
export interface Due { id: string; label: string; amount: number; date: string; category?: string; paid: boolean; tx?: string }
export interface MonthView { month: string; income: number; expense: number; categories: CatTotal[]; toClassify: number; tx: Tx[]; due: Due[] }
export interface MonthTotal { month: string; income: number; expense: number }
export interface MonthAnswer { view: MonthView; history: MonthTotal[] }
export interface Mapping { header: number; date: number; label: number; amount: number; debit: number; credit: number; dayFirst: boolean }
export interface Preview {
  format: string; columns: string[]; mapping?: Mapping; ignored: number; lines: string[][]; count: number; new: number; duplicates: number;
  sample: { date: string; amount: number; label: string; category: string }[]; from: string; to: string; problem: string;
}

const moneyFmts = new Map<string, Intl.NumberFormat>();

/** An amount in cents, in the budget's currency ("-12,50 €"). */
export function money(cents: number, currency = "EUR", signed = false): string {
  const k = currency + signed;
  let f = moneyFmts.get(k);
  if (!f) {
    try {
      f = new Intl.NumberFormat(locale, { style: "currency", currency, signDisplay: signed ? "exceptZero" : "auto" });
    } catch {
      f = new Intl.NumberFormat(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
    }
    moneyFmts.set(k, f);
  }
  return f.format(cents / 100);
}

/** Reads an amount typed by someone ("12,50", "-1 200.5", "12 €") into
 *  cents; null when it is not one. */
export function parseMoney(s: string): number | null {
  let t = s.replace(/[\s  €$£]/g, "").replace(/−/g, "-");
  if (!t) return null;
  let neg = false;
  if (t.startsWith("-")) { neg = true; t = t.slice(1); } else if (t.startsWith("+")) t = t.slice(1);
  if (!/^\d[\d.,']*$|^[.,]\d+$/.test(t)) return null;
  t = t.replace(/'/g, "");
  const dec = Math.max(t.lastIndexOf(","), t.lastIndexOf("."));
  let int = t, frac = "";
  // A separator followed by one or two digits is the decimal one.
  if (dec >= 0 && t.length - dec - 1 <= 2) { int = t.slice(0, dec); frac = t.slice(dec + 1); }
  int = int.replace(/[.,]/g, "") || "0";
  if (int.length > 12) return null;
  const v = Number(int) * 100 + Number((frac + "00").slice(0, 2));
  return neg ? -v : v;
}

/** Cents as typed in a field ("12.50" → "12,50" in French). */
export function moneyInput(cents: number): string {
  return new Intl.NumberFormat(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2, useGrouping: false }).format(cents / 100);
}

/** YYYY-MM moved by n months. */
export function addMonths(m: string, n: number): string {
  const [y, mo] = m.split("-").map(Number);
  const d = new Date(Date.UTC(y, mo - 1 + n, 1));
  return `${d.getUTCFullYear()}-${String(d.getUTCMonth() + 1).padStart(2, "0")}`;
}

export function thisMonth(now = new Date()): string {
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}`;
}

export function today(now = new Date()): string {
  return `${thisMonth(now)}-${String(now.getDate()).padStart(2, "0")}`;
}

/** "décembre 2026"; short: "déc." */
export function monthName(m: string, short = false): string {
  const [y, mo] = m.split("-").map(Number);
  const d = new Date(Date.UTC(y, mo - 1, 1));
  return short ? d.toLocaleDateString(locale, { month: "short", timeZone: "UTC" }) : d.toLocaleDateString(locale, { month: "long", year: "numeric", timeZone: "UTC" });
}

/** "12 déc." */
export function dayName(d: string): string {
  const [y, mo, da] = d.split("-").map(Number);
  return new Date(Date.UTC(y, mo - 1, da)).toLocaleDateString(locale, { day: "numeric", month: "short", timeZone: "UTC" });
}

/** The words of a bank label worth remembering in a rule: without numbers,
 *  card or transfer words ("CB CARREFOUR 12/12 4521" → "CARREFOUR"). */
export function ruleText(label: string): string {
  const skip = new Set(["cb", "carte", "prlv", "prelevement", "prélèvement", "sepa", "vir", "virement", "paiement", "par", "de", "du", "la", "le", "des", "fac", "ech", "inst", "recu", "emis"]);
  const words = label.split(/[\s/*:;,.-]+/).filter((w) => w.length > 1 && !/\d/.test(w) && !skip.has(w.toLowerCase()));
  return words.slice(0, 2).join(" ");
}

/** The usual categories made with a new budget, by key, in this language
 *  (the server keeps them as written). */
export function defaultNames(): Record<string, string> {
  return {
    groceries: tr("Groceries"), housing: tr("Housing"), energy: tr("Energy and water"), telecom: tr("Phone and internet"),
    transport: tr("Transport and car"), health: tr("Health"), restaurants: tr("Restaurants and takeaway"), leisure: tr("Leisure and subscriptions"),
    shopping: tr("Shopping and home"), insurance: tr("Insurance and bank fees"), children: tr("Children and school"), taxes: tr("Taxes"),
    cash: tr("Cash withdrawals"), savings: tr("Savings"), income: tr("Salary and income"), other: tr("Other"), account: tr("Current account"),
  };
}

/** A round top for a chart axis (1 234 → 1 500). */
export function niceMax(v: number): number {
  if (v <= 0) return 1;
  const p = 10 ** Math.floor(Math.log10(v));
  for (const m of [1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

/** The bytes of a file as base64 (sent as is: the server reads the bank's encoding). */
export async function fileBase64(f: File): Promise<string> {
  const buf = new Uint8Array(await f.arrayBuffer());
  let s = "";
  for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode(...buf.subarray(i, i + 0x8000));
  return btoa(s);
}

export const MAX_FILE = 2 << 20;

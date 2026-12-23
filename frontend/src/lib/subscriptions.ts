// Pure helpers of the Subscriptions app (pages/Subscriptions.tsx): amounts
// typed by people, the cost per month and per year, the state shown on a
// card.

export type Period = "week" | "month" | "quarter" | "half" | "year";

export const PERIODS: Period[] = ["month", "year", "quarter", "half", "week"];

export const CATEGORIES = ["video", "music", "phone", "internet", "energy", "insurance", "bank", "news", "software", "games", "sport", "transport", "other"] as const;
export type Category = (typeof CATEGORIES)[number];

/** Payments in a year for each period. */
export const PER_YEAR: Record<Period, number> = { week: 52, month: 12, quarter: 4, half: 2, year: 1 };

/** What a price paid every period costs in a year and on average in a month (cents). */
export function costs(price: number, period: Period): { monthly: number; yearly: number } {
  const yearly = price * (PER_YEAR[period] ?? 12);
  return { yearly, monthly: Math.floor((yearly + 6) / 12) };
}

/** The reminder before a renewal when the person did not choose (days, 0 none): as the server does. */
export function defaultRemind(period: Period): number {
  return period === "year" || period === "half" ? 30 : period === "quarter" ? 7 : 0;
}

/** Days before a renewal the card says "renews soon". */
export const SOON_DAYS = 7;
/** Days before the end of a commitment the page warns. */
export const COMMIT_SOON_DAYS = 30;

export type SubState = "running" | "soon" | "ending" | "ended";

/** The state of a subscription for its badge. */
export function subState(s: { active: boolean; ends: string; daysToRenewal: number | null }): SubState {
  if (!s.active) return "ended";
  if (s.ends) return "ending";
  if (s.daysToRenewal != null && s.daysToRenewal <= SOON_DAYS) return "soon";
  return "running";
}

/** Sums the costs of the running subscriptions by currency, the most expensive first. */
export function sumCosts(list: { active: boolean; currency: string; monthly: number; yearly: number }[]): { currency: string; monthly: number; yearly: number; count: number }[] {
  const m = new Map<string, { currency: string; monthly: number; yearly: number; count: number }>();
  for (const s of list) {
    if (!s.active) continue;
    const c = s.currency || "EUR";
    const t = m.get(c) ?? { currency: c, monthly: 0, yearly: 0, count: 0 };
    t.yearly += s.yearly;
    t.count++;
    m.set(c, t);
  }
  const out = [...m.values()].map((t) => ({ ...t, monthly: Math.floor((t.yearly + 6) / 12) }));
  return out.sort((a, b) => b.yearly - a.yearly || a.currency.localeCompare(b.currency));
}

/** Reads an amount typed by a person ("1 234,56", "1,234.56", "9.99") as
 *  cents; null when it is not an amount. */
export function parsePrice(text: string): number | null {
  let s = text.replace(/[\s  €$£¥]/g, "").replace(/[A-Za-z]/g, "");
  if (!s) return 0;
  if (!/^\d[\d.,']*$/.test(s)) return null;
  s = s.replace(/'/g, "");
  const lastSep = Math.max(s.lastIndexOf(","), s.lastIndexOf("."));
  let units = s, frac = "";
  // A final separator followed by one or two digits is the decimal one.
  if (lastSep >= 0 && s.length - lastSep - 1 <= 2) {
    units = s.slice(0, lastSep);
    frac = s.slice(lastSep + 1);
  }
  units = units.replace(/[.,]/g, "");
  if (!/^\d*$/.test(units) || !/^\d{0,2}$/.test(frac)) return null;
  const cents = Number(units || "0") * 100 + Number((frac + "00").slice(0, 2));
  return Number.isSafeInteger(cents) ? cents : null;
}

/** The amount for an input field (no currency sign, the locale's decimal mark). */
export function priceInput(cents: number, locale: string): string {
  if (!cents) return "";
  return new Intl.NumberFormat(locale, { minimumFractionDigits: cents % 100 ? 2 : 0, maximumFractionDigits: 2, useGrouping: false }).format(cents / 100);
}

/** An amount with its currency, the way the locale writes it. */
export function formatPrice(cents: number, currency: string, locale: string): string {
  try {
    return new Intl.NumberFormat(locale, { style: "currency", currency: currency || "EUR" }).format(cents / 100);
  } catch {
    return `${(cents / 100).toFixed(2)} ${currency}`;
  }
}

/** A web address safe to open: http(s) only. */
export function safeURL(u: string): string | null {
  try {
    const x = new URL(u);
    return x.protocol === "https:" || x.protocol === "http:" ? x.href : null;
  } catch {
    return null;
  }
}

/** The common currencies offered when typing a price. */
export const CURRENCIES = ["EUR", "USD", "GBP", "CHF", "CAD", "JPY", "CNY", "SEK", "NOK", "DKK", "PLN", "BRL"];

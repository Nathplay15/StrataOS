// Pure helpers of the Warranties and invoices app (pages/Warranty.tsx):
// dates of the warranty, amounts typed by people, the state shown on a card.

/** Days before the end of a warranty the card says "ends soon". */
export const SOON_DAYS = 60;

export type WarrantyState = "none" | "ok" | "soon" | "over";

/** The state of a warranty from the days left (null: no end date). */
export function warrantyState(daysLeft: number | null | undefined): WarrantyState {
  if (daysLeft == null) return "none";
  if (daysLeft < 0) return "over";
  return daysLeft <= SOON_DAYS ? "soon" : "ok";
}

/** A YYYY-MM-DD day plus some months (the same day of the month, or the
 *  last day of a shorter month). "" when the day is not valid. */
export function addMonths(day: string, months: number): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  if (!m) return "";
  const y = +m[1], mo = +m[2] - 1 + months, d = +m[3];
  const ty = y + Math.floor(mo / 12), tm = ((mo % 12) + 12) % 12;
  const last = new Date(Date.UTC(ty, tm + 1, 0)).getUTCDate();
  const out = new Date(Date.UTC(ty, tm, Math.min(d, last)));
  return out.toISOString().slice(0, 10);
}

/** The number of whole months between two days when the second is exactly
 *  that many months after the first (to show "2 years"), else null. */
export function monthsBetween(from: string, to: string): number | null {
  if (!from || !to) return null;
  for (let n = 1; n <= 240; n++) {
    const d = addMonths(from, n);
    if (d === to) return n;
    if (d > to) return null;
  }
  return null;
}

/** Reads an amount typed by a person ("1 234,56", "1,234.56", "899") as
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

/** Sums prices by currency (items without a price are left out). */
export function totals(items: { price: number; currency: string }[]): Record<string, number> {
  const out: Record<string, number> = {};
  for (const it of items) {
    if (it.price > 0) out[it.currency || "EUR"] = (out[it.currency || "EUR"] ?? 0) + it.price;
  }
  return out;
}

/** The common currencies offered when typing a price. */
export const CURRENCIES = ["EUR", "USD", "GBP", "CHF", "CAD", "JPY", "CNY", "SEK", "NOK", "DKK", "PLN", "BRL"];

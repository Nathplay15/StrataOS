// Pure helpers of the Home library app (pages/Library.tsx): barcodes and
// ISBNs, filtering, sorting by shelf and the CSV export.
import { fold, matches } from "./loans";

export { fold, matches };

const eanCheck = (d: string) => {
  let sum = 0;
  for (let i = 0; i < d.length; i++) sum += Number(d[d.length - 1 - i]) * (i % 2 === 0 ? 3 : 1);
  return (10 - (sum % 10)) % 10;
};

const isbn10Valid = (c: string) => {
  let sum = 0;
  for (let i = 0; i < 10; i++) {
    const n = c[i] === "X" && i === 9 ? 10 : Number(c[i]);
    if (Number.isNaN(n)) return false;
    sum += (10 - i) * n;
  }
  return sum % 11 === 0;
};

/** A barcode or an ISBN as typed or scanned, as the NAS keeps it (digits;
 *  an ISBN-10 as its ISBN-13, a UPC-A as its EAN-13), or "" when invalid. */
export function normalizeCode(s: string): string {
  if (/[^0-9Xx\-. ]/.test(s)) return "";
  const c = s.replace(/[-. ]/g, "").toUpperCase();
  if (c.includes("X") && !(c.length === 10 && c.indexOf("X") === 9)) return "";
  if (c.length === 10) {
    if (!isbn10Valid(c)) return "";
    const d = "978" + c.slice(0, 9);
    return d + eanCheck(d);
  }
  const e = c.length === 12 ? "0" + c : c;
  if (e.length !== 13 && e.length !== 8) return "";
  return eanCheck(e.slice(0, -1)) === Number(e[e.length - 1]) ? e : "";
}

/** A book's code (EAN-13 starting with 978 or 979). */
export const isISBN = (code: string) => code.length === 13 && (code.startsWith("978") || code.startsWith("979"));

/** Writes an ISBN-13 the usual way (978-2070612758): easier to read. */
export function showCode(code: string): string {
  return isISBN(code) ? `${code.slice(0, 3)}-${code.slice(3)}` : code;
}

export interface Filterable {
  kind: string;
  title: string;
  creators: string;
  series: string;
  publisher: string;
  shelf: string;
  notes: string;
  code: string;
  loan: { person?: string } | null;
}

export interface Filter { q: string; kind: string; shelf: string; out: boolean }

/** The items a filter keeps (kind "" all, shelf "" all; out: lent only). */
export function filterItems<T extends Filterable>(items: T[], f: Filter): T[] {
  const q = f.q.trim();
  const digits = q.replace(/[-. ]/g, "");
  return items.filter((it) => {
    if (f.kind && it.kind !== f.kind) return false;
    if (f.shelf && fold(it.shelf) !== fold(f.shelf)) return false;
    if (f.out && !it.loan) return false;
    if (!q) return true;
    // A scanned or typed code finds its item.
    if (/^\d{8,13}$/.test(digits) && (it.code === digits || it.code === normalizeCode(digits))) return true;
    return matches(q, it.title, it.creators, it.series, it.publisher, it.shelf, it.notes, it.loan?.person ?? "");
  });
}

/** The item with this code already in the library (to warn before adding it twice). */
export function findByCode<T extends { code: string }>(items: T[], code: string): T | undefined {
  return code ? items.find((it) => it.code === code) : undefined;
}

/** A cell of a CSV file: quoted, and never read as a formula by a spreadsheet. */
export function csvCell(v: string | number): string {
  let s = String(v ?? "");
  if (/^[=+\-@\t\r]/.test(s)) s = "'" + s;
  return /[",\n\r;]/.test(s) || s !== s.trim() ? `"${s.replace(/"/g, '""')}"` : s;
}

/** The CSV file of a list (header first; lines end with CRLF). */
export function toCSV(header: string[], rows: (string | number)[][]): string {
  return [header, ...rows].map((r) => r.map(csvCell).join(",")).join("\r\n") + "\r\n";
}

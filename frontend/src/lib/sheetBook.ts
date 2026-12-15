// Spreadsheets read in the browser with SheetJS (the "xlsx" package,
// pinned from the vendor's CDN: see scripts/xlsx-check.mjs). Read only,
// and read defensively: the file is untrusted, so no formula, HTML,
// style or VBA content is materialized, and only a bounded window of
// rows is parsed — what the viewer shows.
import * as XLSX from "xlsx";

export const sheetMaxRows = 5000;
export const sheetMaxCols = 200;

export type SheetBook = XLSX.WorkBook;

/** Parses a spreadsheet (xlsx, xls, ods, csv…) into a workbook whose
 *  sheets hold at most sheetMaxRows + 1 rows, so the viewer can tell a
 *  truncated sheet from a complete one. */
export function readSheetBook(data: ArrayBuffer | Uint8Array): SheetBook {
  return XLSX.read(data, {
    type: "array",
    sheetRows: sheetMaxRows + 1,
    cellDates: true,
    cellFormula: false,
    cellHTML: false,
    cellStyles: false,
    bookVBA: false,
    WTF: false,
  });
}

export type SheetGrid = {
  /** Display rows (formatted values, empty string for a blank cell). */
  rows: string[][];
  /** Columns shown: the widest row, capped at sheetMaxCols. */
  cols: number;
  /** True when rows or columns beyond the window were left out. */
  cut: boolean;
};

/** One sheet as a display grid, bounded to the viewer's window. */
export function sheetGrid(book: SheetBook, index: number): SheetGrid {
  const name = book.SheetNames[Math.min(Math.max(index, 0), Math.max(0, book.SheetNames.length - 1))];
  const ws = name ? book.Sheets[name] : undefined;
  if (!ws) return { rows: [], cols: 0, cut: false };
  const rows = XLSX.utils.sheet_to_json<string[]>(ws, { header: 1, raw: false, defval: "", blankrows: true });
  const cols = Math.min(sheetMaxCols, rows.reduce((m, r) => Math.max(m, r.length), 0));
  const cut = rows.length > sheetMaxRows || rows.some((r) => r.length > sheetMaxCols);
  return { rows: rows.slice(0, sheetMaxRows), cols, cut };
}

export const sheetColumnName = (index: number) => XLSX.utils.encode_col(index);

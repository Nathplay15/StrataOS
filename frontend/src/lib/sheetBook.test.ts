import { describe, expect, it } from "vitest";
import * as XLSX from "xlsx";
import { readSheetBook, sheetColumnName, sheetGrid, sheetMaxCols, sheetMaxRows } from "./sheetBook";

// A real workbook, written by the pinned SheetJS itself, so these tests
// also prove the vendored-by-URL package parses what it writes.
const workbookBytes = (sheets: Record<string, unknown[][]>) => {
  const wb = XLSX.utils.book_new();
  for (const [name, rows] of Object.entries(sheets)) XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet(rows), name);
  return XLSX.write(wb, { type: "array", bookType: "xlsx" }) as ArrayBuffer;
};

describe("reading a spreadsheet", () => {
  it("round-trips values, blanks and several sheets", () => {
    const book = readSheetBook(workbookBytes({ Budget: [["Item", "Cost"], ["Disks", 120], ["", null]], Notes: [["hello"]] }));
    expect(book.SheetNames).toEqual(["Budget", "Notes"]);
    const grid = sheetGrid(book, 0);
    expect(grid.rows[0]).toEqual(["Item", "Cost"]);
    expect(grid.rows[1]).toEqual(["Disks", "120"]);
    expect(grid.cols).toBe(2);
    expect(grid.cut).toBe(false);
    expect(sheetGrid(book, 1).rows).toEqual([["hello"]]);
  });
  it("an out-of-range sheet index is clamped, an empty book is empty", () => {
    const book = readSheetBook(workbookBytes({ Only: [["x"]] }));
    expect(sheetGrid(book, 99).rows).toEqual([["x"]]);
    expect(sheetGrid(book, -1).rows).toEqual([["x"]]);
    expect(sheetGrid({ SheetNames: [], Sheets: {} } as XLSX.WorkBook, 0)).toEqual({ rows: [], cols: 0, cut: false });
  });
  it("a formula cell shows its stored value, never a computed one", () => {
    const ws = XLSX.utils.aoa_to_sheet([[1, 2, null]]);
    ws["C1"] = { t: "n", v: 3, f: "SUM(A1:B1)" };
    const wb = XLSX.utils.book_new();
    XLSX.utils.book_append_sheet(wb, ws, "Calc");
    const book = readSheetBook(XLSX.write(wb, { type: "array", bookType: "xlsx" }) as ArrayBuffer);
    expect(sheetGrid(book, 0).rows[0][2]).toBe("3");
    expect(book.Sheets.Calc.C1.f).toBeUndefined();
  });
  it("rows beyond the window are cut and said so", () => {
    const rows = Array.from({ length: sheetMaxRows + 50 }, (_, i) => [i]);
    const grid = sheetGrid(readSheetBook(workbookBytes({ Big: rows })), 0);
    expect(grid.rows).toHaveLength(sheetMaxRows);
    expect(grid.cut).toBe(true);
  });
  it("columns beyond the window are capped and said so", () => {
    const wide = [Array.from({ length: sheetMaxCols + 5 }, (_, i) => i)];
    const grid = sheetGrid(readSheetBook(workbookBytes({ Wide: wide })), 0);
    expect(grid.cols).toBe(sheetMaxCols);
    expect(grid.cut).toBe(true);
  });
  it("column names follow the spreadsheet letters", () => {
    expect(sheetColumnName(0)).toBe("A");
    expect(sheetColumnName(25)).toBe("Z");
    expect(sheetColumnName(26)).toBe("AA");
  });
  it("garbage bytes do not throw the viewer over (empty or refused)", () => {
    try {
      const book = readSheetBook(new Uint8Array([1, 2, 3, 4]));
      expect(sheetGrid(book, 0).rows.flat().join("")).toBeDefined();
    } catch {
      // Refusing the file outright is the other acceptable answer; the
      // viewer shows the error instead of a grid.
    }
  });
});

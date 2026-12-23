import { describe, expect, it } from "vitest";
import { csvCell, filterItems, findByCode, isISBN, normalizeCode, showCode, toCSV } from "./library";

const item = (o: Partial<Parameters<typeof filterItems>[0][number]>) => ({
  kind: "book", title: "", creators: "", series: "", publisher: "", shelf: "", notes: "", code: "", loan: null, ...o,
});

describe("library", () => {
  it("reads barcodes and ISBNs like the NAS", () => {
    expect(normalizeCode("978-2-07-061275-8")).toBe("9782070612758");
    expect(normalizeCode("2-07-061275-9")).toBe("9782070612758");
    expect(normalizeCode("080442957x")).toBe("9780804429573");
    expect(normalizeCode("036000291452")).toBe("0036000291452");
    expect(normalizeCode("96385074")).toBe("96385074");
    expect(normalizeCode("9782070612759")).toBe("");
    expect(normalizeCode("97820706127")).toBe("");
    expect(normalizeCode("<b>")).toBe("");
    expect(isISBN("9782070612758")).toBe(true);
    expect(isISBN("0036000291452")).toBe(false);
    expect(showCode("9782070612758")).toBe("978-2070612758");
  });
  it("filters by kind, shelf, loans and words", () => {
    const list = [
      item({ title: "Astérix le Gaulois", kind: "comic", series: "Astérix", shelf: "Salon" }),
      item({ title: "Le Petit Prince", creators: "Saint-Exupéry", shelf: "salon", code: "9782070612758", loan: { person: "Paul" } }),
      item({ title: "Catan", kind: "boardgame", shelf: "Grenier" }),
    ];
    expect(filterItems(list, { q: "", kind: "", shelf: "Salon", out: false })).toHaveLength(2);
    expect(filterItems(list, { q: "", kind: "comic", shelf: "", out: false })[0].title).toBe("Astérix le Gaulois");
    expect(filterItems(list, { q: "", kind: "", shelf: "", out: true })[0].title).toBe("Le Petit Prince");
    expect(filterItems(list, { q: "asterix", kind: "", shelf: "", out: false })).toHaveLength(1);
    expect(filterItems(list, { q: "paul", kind: "", shelf: "", out: false })).toHaveLength(1);
    expect(filterItems(list, { q: "2-07-061275-9", kind: "", shelf: "", out: false })[0].title).toBe("Le Petit Prince");
    expect(findByCode(list, "9782070612758")?.title).toBe("Le Petit Prince");
    expect(findByCode(list, "")).toBeUndefined();
  });
  it("writes a CSV that a spreadsheet does not run", () => {
    expect(csvCell("=HYPERLINK(\"x\")")).toBe("\"'=HYPERLINK(\"\"x\"\")\"");
    expect(csvCell("-1")).toBe("'-1");
    expect(csvCell("a, b")).toBe("\"a, b\"");
    expect(csvCell(1972)).toBe("1972");
    expect(toCSV(["Title", "Year"], [["L'Étranger", 1942]])).toBe("Title,Year\r\nL'Étranger,1942\r\n");
  });
});

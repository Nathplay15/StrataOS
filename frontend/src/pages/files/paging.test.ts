import { describe, expect, it } from "vitest";
import type { FileEntry } from "../../lib/types";
import { DEFAULT_SORT, PAGE_SIZE, clampPage, pageButtons, pageCount, pageSlice, sortEntries } from "./paging";

const f = (name: string, o: Partial<FileEntry> = {}): FileEntry => ({ name, path: "/srv/strata/v/" + name, dir: false, size: 0, mode: "", modTime: "", link: false, ...o });

describe("Files paging", () => {
  it("counts and clamps pages", () => {
    expect(pageCount(0)).toBe(1);
    expect(pageCount(PAGE_SIZE)).toBe(1);
    expect(pageCount(PAGE_SIZE + 1)).toBe(2);
    expect(pageCount(5000)).toBe(25);
    expect(clampPage(99, 5000)).toBe(24);
    expect(clampPage(-1, 5000)).toBe(0);
    expect(clampPage(3, 10)).toBe(0);
  });
  it("cuts one page of a large folder, the whole of a small one", () => {
    const small = [1, 2, 3];
    expect(pageSlice(small, 5)).toBe(small);
    const big = Array.from({ length: 5000 }, (_, i) => i);
    expect(pageSlice(big, 0)).toHaveLength(PAGE_SIZE);
    expect(pageSlice(big, 1)[0]).toBe(PAGE_SIZE);
    expect(pageSlice(big, 24)).toHaveLength(5000 - 24 * PAGE_SIZE);
    expect(pageSlice(big, 100)[0]).toBe(24 * PAGE_SIZE); // past the end: the last page
  });
  it("shows the first, last and nearby page buttons", () => {
    expect(pageButtons(0, 3)).toEqual([0, 1, 2]);
    expect(pageButtons(0, 25)).toEqual([0, 1, null, 24]);
    expect(pageButtons(12, 25)).toEqual([0, null, 11, 12, 13, null, 24]);
    expect(pageButtons(24, 25)).toEqual([0, null, 23, 24]);
    expect(pageButtons(2, 25)).toEqual([0, 1, 2, 3, null, 24]); // a gap of one page shows the page
  });
  it("sorts with folders first, and keeps the NAS order by default", () => {
    const list = [f("b", { dir: true }), f("a.txt", { size: 5, modTime: "2026-01-02T00:00:00Z" }), f("c.jpg", { size: 1, modTime: "2026-01-03T00:00:00Z" }), f("File 10.txt", { size: 3 }), f("File 9.txt", { size: 3 })];
    expect(sortEntries(list, DEFAULT_SORT)).toBe(list);
    expect(sortEntries(list, { key: "name", desc: true }).map((e) => e.name)).toEqual(["b", "File 10.txt", "File 9.txt", "c.jpg", "a.txt"]);
    expect(sortEntries(list, { key: "size", desc: false }).map((e) => e.name)).toEqual(["b", "c.jpg", "File 9.txt", "File 10.txt", "a.txt"]);
    expect(sortEntries(list, { key: "modified", desc: true }).map((e) => e.name)[1]).toBe("c.jpg");
    expect(sortEntries(list, { key: "type", desc: false }).map((e) => e.name)).toEqual(["b", "c.jpg", "a.txt", "File 9.txt", "File 10.txt"]);
  });
  it("sorts 5,000 entries quickly", () => {
    const list = Array.from({ length: 5000 }, (_, i) => f(`file-${(i * 7919) % 5000}.txt`, { size: (i * 31) % 997 }));
    const t = performance.now();
    const out = sortEntries(list, { key: "size", desc: true });
    expect(performance.now() - t).toBeLessThan(1000);
    expect(out).toHaveLength(5000);
    expect(out[0].size).toBe(996);
  });
});

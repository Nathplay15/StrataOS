import { describe, expect, it, vi } from "vitest";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { FileEntry } from "../../lib/types";
import type { FileListProps } from "./FileList";
import { PAGE_SIZE } from "./paging";

// The translations read the browser at load: English, without a browser.
vi.mock("../../lib/i18n", () => {
  const fill = (s: string, a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)]));
  return {
    tr: (s: string, ...a: unknown[]) => fill(s, a),
    trn: (n: number, one: string, many: string, ...a: unknown[]) => fill(n === 1 ? one : many, [n, ...a]),
    srv: (s: string) => s, locale: "en-US", lang: "en",
  };
});
const { FileList } = await import("./FileList");

const big: FileEntry[] = Array.from({ length: 5000 }, (_, i) => ({
  name: `photo-${String(i).padStart(4, "0")}.jpg`, path: `/srv/strata/v/Big/photo-${i}.jpg`, dir: false, size: 1000 + i, mode: "-rw-r--r--", modTime: "2026-12-01T10:00:00Z", link: false,
}));

const props = (o: Partial<FileListProps> = {}): FileListProps => ({
  entries: big, page: 0, onPage: () => {}, view: "list", sel: [], onSelect: () => {}, labels: [], favorites: new Set(),
  shownName: (e) => e.name, onOpen: () => {}, onContext: () => {}, onLock: () => {}, ...o,
});
const rows = (html: string) => html.match(/data-file="/g)?.length ?? 0;

// A folder of 5,000 entries: only one page is drawn, in list and icon views,
// and drawing it stays far below what a person notices.
describe("FileList with a large folder", () => {
  it("draws one page of rows and the page buttons", () => {
    const t = performance.now();
    const html = renderToStaticMarkup(createElement(FileList, props()));
    const took = performance.now() - t;
    expect(rows(html)).toBe(PAGE_SIZE);
    expect(html).toContain("data-files-pager");
    expect(html).toContain("photo-0000.jpg");
    expect(html).not.toContain("photo-0200.jpg");
    expect(took).toBeLessThan(2000); // a few tens of ms on a laptop; generous for CI
  });
  it("draws the page asked for, and the last one when past the end", () => {
    expect(renderToStaticMarkup(createElement(FileList, props({ page: 3 })))).toContain("photo-0600.jpg");
    const last = renderToStaticMarkup(createElement(FileList, props({ page: 99, view: "grid" })));
    expect(rows(last)).toBe(5000 - 24 * PAGE_SIZE);
    expect(last).toContain("photo-4999.jpg");
  });
  it("has no page buttons for a small folder", () => {
    const html = renderToStaticMarkup(createElement(FileList, props({ entries: big.slice(0, 12) })));
    expect(rows(html)).toBe(12);
    expect(html).not.toContain("data-files-pager");
  });
});

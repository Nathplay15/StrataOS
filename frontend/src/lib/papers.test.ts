import { describe, expect, it, vi } from "vitest";

// i18n reads the page at import time: English texts, English plurals.
vi.mock("./i18n", () => {
  const tr = (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)]));
  return { tr, trn: (n: number, one: string, other: string) => tr(n === 1 ? one : other, n) };
});

const { CATEGORIES, categoryName, dateText, dateTone, daysUntil, defaultQuad, enhance, fit, homography, move, quadSize, warp } = await import("./papers");

describe("papers", () => {
  it("names every category", () => {
    expect(new Set(CATEGORIES.map(categoryName)).size).toBe(CATEGORIES.length);
  });

  it("counts days and says what a date means", () => {
    const now = new Date(2026, 11, 22, 18, 0);
    expect(daysUntil("2026-12-22", now)).toBe(0);
    expect(daysUntil("2027-01-01", now)).toBe(10);
    expect(daysUntil("2026-12-01", now)).toBe(-21);
    expect(dateText("expiry", 0)).toBe("Ends today");
    expect(dateText("expiry", 12)).toBe("Ends in 12 days");
    expect(dateText("expiry", 1)).toBe("Ends in 1 day");
    expect(dateText("expiry", 91)).toBe("Ends in 3 months");
    expect(dateText("expiry", -3)).toBe("Ended 3 days ago");
    expect(dateText("due", 5)).toBe("To pay or answer within 5 days");
    expect(dateTone(3)).toBe("danger");
    expect(dateTone(30)).toBe("warn");
    expect(dateTone(200)).toBe("neutral");
  });

  it("maps the rectangle onto the quad", () => {
    const q = [{ x: 10, y: 20 }, { x: 110, y: 30 }, { x: 120, y: 230 }, { x: 5, y: 210 }];
    const m = homography(q, 100, 200);
    for (const [i, [x, y]] of [[0, 0], [100, 0], [100, 200], [0, 200]].entries()) {
      const p = m(x, y);
      expect(p.x).toBeCloseTo(q[i].x, 6);
      expect(p.y).toBeCloseTo(q[i].y, 6);
    }
    expect(quadSize([{ x: 0, y: 0 }, { x: 4000, y: 0 }, { x: 4000, y: 2000 }, { x: 0, y: 2000 }])).toEqual({ w: 2200, h: 1100 });
    expect(defaultQuad(100, 200)[2]).toEqual({ x: 96, y: 192 });
  });

  it("straightens a picture", () => {
    // 2×2 picture: red, green / blue, white; the whole picture kept.
    const src = new Uint8ClampedArray([255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255]);
    const out = warp(src, 2, 2, [{ x: 0, y: 0 }, { x: 2, y: 0 }, { x: 2, y: 2 }, { x: 0, y: 2 }], 2, 2);
    expect(Array.from(out)).toEqual(Array.from(src));
  });

  it("makes paper white and ink dark", () => {
    const px = new Uint8ClampedArray(400);
    for (let i = 0; i < 100; i++) {
      const v = i < 10 ? 60 : 180; // a little ink on greyish paper
      px.set([v, v, v, 255], i * 4);
    }
    enhance(px);
    expect(px[0]).toBe(0);
    expect(px[50 * 4]).toBe(255);
  });

  it("orders pages and fits pictures", () => {
    expect(move([1, 2, 3], 0, 1)).toEqual([2, 1, 3]);
    expect(move([1, 2, 3], 0, -1)).toEqual([1, 2, 3]);
    expect(fit(4000, 3000, 2000)).toEqual({ w: 2000, h: 1500 });
    expect(fit(100, 50, 2000)).toEqual({ w: 100, h: 50 });
  });
});

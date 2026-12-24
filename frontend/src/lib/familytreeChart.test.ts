import { describe, expect, it } from "vitest";
import { bestPaper, BOX_H, BOX_W, centerOn, COL, fit, givenOf, layout, MAX_K, MIN_K, pinch, ROW, sheet, zoomAt, type Chart } from "./familytreeChart";

const chart: Chart = {
  root: "a", up: 1, down: 1, width: 2, hidden: 0,
  nodes: [
    { key: "n1", id: "a", given: "Léa", surname: "Martin", gen: 0, x: 0.5 },
    { key: "n2", id: "f", given: "Paul", surname: "Martin", gen: -1, x: 0, link: "n1" },
    { key: "n3", id: "m", given: "Anne", surname: "Durand", gen: -1, x: 1, link: "n1" },
    { key: "n4", id: "c", given: "Zoé", surname: "Martin", gen: 1, x: 0.5, link: "n1" },
  ],
};

describe("family tree chart", () => {
  it("lays out boxes and lines", () => {
    const l = layout(chart);
    expect(l.width).toBe(2 * COL);
    expect(l.height).toBe(3 * ROW);
    expect(l.root?.node.id).toBe("a");
    const top = (id: string) => l.boxes.find((b) => b.node.id === id)!.top;
    expect(top("f")).toBeLessThan(top("a"));
    expect(top("a")).toBeLessThan(top("c"));
    expect(top("a") - top("f")).toBe(ROW);
    // Three links; a parent's line starts at the bottom of the parent's box
    // and ends on the top of the child's.
    expect(l.lines).toHaveLength(3);
    const f = l.boxes.find((b) => b.node.id === "f")!, a = l.root!;
    expect(l.lines[0]).toBe(`M${f.left + BOX_W / 2} ${f.top + BOX_H}V${(f.top + BOX_H + a.top) / 2}H${a.left + BOX_W / 2}V${a.top}`);
    // Boxes stay inside the chart.
    for (const b of l.boxes) {
      expect(b.left).toBeGreaterThanOrEqual(0);
      expect(b.left + BOX_W).toBeLessThanOrEqual(l.width);
      expect(b.top + BOX_H).toBeLessThanOrEqual(l.height);
    }
  });

  it("fits, centres and zooms", () => {
    const v = fit(1000, 500, 500, 500, 0);
    expect(v.k).toBe(0.5);
    expect(v).toEqual({ k: 0.5, x: 0, y: 125 });
    // A small chart is not blown up.
    expect(fit(100, 100, 1000, 1000).k).toBe(1);
    // A huge one is not shrunk to nothing.
    expect(fit(1e6, 1e6, 300, 300).k).toBe(MIN_K);
    expect(centerOn(100, 50, 1, 400, 300)).toEqual({ k: 1, x: 100, y: 100 });
    // The point under the cursor stays there.
    const z = zoomAt({ k: 1, x: 10, y: 20 }, 2, 110, 120);
    expect(z.k).toBe(2);
    expect(((110 - z.x) / z.k)).toBeCloseTo(100);
    expect(((120 - z.y) / z.k)).toBeCloseTo(100);
    expect(zoomAt({ k: 2, x: 0, y: 0 }, 10, 0, 0).k).toBe(MAX_K);
  });

  it("follows two fingers", () => {
    const start = { k: 1, x: 0, y: 0 };
    // Fingers apart twice as far, around the same middle.
    const v = pinch(start, [90, 100], [110, 100], [80, 100], [120, 100]);
    expect(v.k).toBe(2);
    expect((100 - v.x) / v.k).toBeCloseTo(100);
    // Both fingers move by (30, 40): the chart follows.
    const m = pinch(start, [90, 100], [110, 100], [120, 140], [140, 140]);
    expect(m).toEqual({ k: 1, x: 30, y: 40 });
  });

  it("chooses the paper", () => {
    expect(sheet("A4", "landscape")).toEqual({ w: 277, h: 190 });
    expect(sheet("A3", "portrait")).toEqual({ w: 277, h: 400 });
    expect(bestPaper(4 * COL, 3 * ROW)).toEqual({ paper: "A4", orientation: "landscape" });
    expect(bestPaper(40 * COL, 5 * ROW)).toEqual({ paper: "A3", orientation: "landscape" });
    expect(bestPaper(2 * COL, 9 * ROW).orientation).toBe("portrait");
  });

  it("names the living", () => {
    expect(givenOf({ given: "Léa" }, "Vivant")).toBe("Léa");
    expect(givenOf({ given: "", living: true }, "Vivant")).toBe("Vivant");
    expect(givenOf({ given: "" }, "Vivant")).toBe("?");
  });
});

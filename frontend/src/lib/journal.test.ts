import { describe, expect, it } from "vitest";
import { formatDay, groupByMonth, groupByPlace, isoDay, mapFrame, photosDay, photoURL, type JournalEntry } from "./journal";

const entry = (id: string, day: string, place: JournalEntry["place"] = {}): JournalEntry => ({
  id, owner: "alice", mine: true, title: id, text: "", day, place, photos: [], photoCount: 0, shared: false, created: "", updated: "",
});

describe("journal helpers", () => {
  it("groups the timeline by month, in order", () => {
    const g = groupByMonth([entry("a", "2026-12-20"), entry("b", "2026-12-01"), entry("c", "2026-11-30"), entry("d", "2025-12-25")]);
    expect(g.map((x) => x.key)).toEqual(["2026-12", "2026-11", "2025-12"]);
    expect(g[0].entries.map((e) => e.id)).toEqual(["a", "b"]);
  });

  it("groups places by name, then by position", () => {
    const g = groupByPlace([
      entry("a", "2026-01-01", { name: "Biarritz" }),
      entry("b", "2026-01-02", { name: "biarritz", geo: true, lat: 43.48, lon: -1.56 }),
      entry("c", "2026-01-03", { geo: true, lat: 45.75, lon: 4.85 }),
      entry("d", "2026-01-04"),
    ]);
    expect(g.length).toBe(2);
    expect(g[0].name).toBe("Biarritz");
    expect(g[0].entries.length).toBe(2);
    expect(g[0].geo).toBe(true); // took the position of the second entry
    expect(g[1].name).toBe("");
  });

  it("frames the map around the points", () => {
    expect(mapFrame([])).toEqual([0, 0, 360, 180]);
    const [x, y, w, h] = mapFrame([{ lat: 48.85, lon: 2.35 }]);
    expect(w).toBeCloseTo(2 * h);
    expect(x).toBeLessThan(182.35);
    expect(x + w).toBeGreaterThan(182.35);
    expect(y).toBeLessThan(41.15);
    expect(y + h).toBeGreaterThan(41.15);
    const world = mapFrame([{ lat: 60, lon: -170 }, { lat: -50, lon: 170 }]);
    expect(world[2]).toBeLessThanOrEqual(360);
    expect(world[0]).toBeGreaterThanOrEqual(0);
  });

  it("dates", () => {
    expect(isoDay(new Date(2026, 0, 5, 23, 59))).toBe("2026-01-05");
    expect(formatDay("2026-07-14", "fr-FR", false)).toBe("14 juillet 2026");
    const local = new Date(2025, 6, 14, 10).getTime() / 1000;
    expect(photosDay([{ path: "/a", date: local + 86400 }, { path: "/b", date: local }, { path: "/c" }])).toBe("2025-07-14");
    expect(photosDay([{ path: "/c" }])).toBe("");
  });

  it("escapes the photo address", () => {
    expect(photoURL("abc", "/srv/a b&c.jpg")).toBe("/api/journal/entries/abc/photo?path=%2Fsrv%2Fa+b%26c.jpg&size=s");
  });
});

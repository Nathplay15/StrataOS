import { describe, expect, it } from "vitest";
import { clampZoom, dayGroups, folderView, monthMarks, ofKind, searchPath, shareRoots, ZOOM_DEFAULT, type Item } from "./layout";

const at = (y: number, m: number, d: number, h = 12) => new Date(y, m - 1, d, h).getTime() / 1000;
const item = (path: string, date: number, video?: boolean): Item => ({ path, date, mtime: date, size: 1, video });
const fmt = (d: Date) => d.toDateString();

describe("photos timeline", () => {
  const items = [
    item("/a/1.jpg", at(2024, 5, 3, 20)),
    item("/a/2.jpg", at(2024, 5, 3, 8)),
    item("/a/3.jpg", at(2024, 5, 1)),
    item("/a/4.mp4", at(2024, 3, 9), true),
    item("/a/5.jpg", at(2023, 12, 31)),
  ];
  it("groups by local day and keeps the index in the whole list", () => {
    const g = dayGroups(items, fmt);
    expect(g.map((x) => [x.key, x.start, x.items.length])).toEqual([["2024-05-03", 0, 2], ["2024-05-01", 2, 1], ["2024-03-09", 3, 1], ["2023-12-31", 4, 1]]);
    expect(g[0].label).toBe(new Date(2024, 4, 3).toDateString());
  });
  it("lists years and months for the scrubber, pointing at the first day", () => {
    expect(monthMarks(dayGroups(items, fmt))).toEqual([
      { year: 2024, months: [{ month: 5, key: "2024-05-03" }, { month: 3, key: "2024-03-09" }] },
      { year: 2023, months: [{ month: 12, key: "2023-12-31" }] },
    ]);
    expect(monthMarks([])).toEqual([]);
  });
  it("filters by type", () => {
    expect(ofKind(items, "video").map((i) => i.path)).toEqual(["/a/4.mp4"]);
    expect(ofKind(items, "photo")).toHaveLength(4);
    expect(ofKind(items, "all")).toBe(items);
  });
  it("keeps the zoom in range", () => {
    expect(clampZoom(9)).toBe(4);
    expect(clampZoom(-1)).toBe(0);
    expect(clampZoom("x")).toBe(ZOOM_DEFAULT);
    expect(clampZoom(null)).toBe(0);
  });
});

describe("photos folder view", () => {
  const items = [
    item("/srv/strata/vol/Photos/top.jpg", 5),
    item("/srv/strata/vol/Photos/2023/b.jpg", 4),
    item("/srv/strata/vol/Photos/2023/a.jpg", 3),
    item("/srv/strata/vol/Photos/2023/Trip/c.jpg", 2),
    item("/srv/strata/vol/Photos/10/d.jpg", 2),
    item("/srv/strata/vol/Photos/9/e.jpg", 2),
    item("/srv/strata/vol/Photos-old/x.jpg", 1),
  ];
  it("splits subfolders and the items right inside", () => {
    const v = folderView(items, "/srv/strata/vol/Photos/");
    expect(v.here.map((i) => i.path)).toEqual(["/srv/strata/vol/Photos/top.jpg"]);
    expect(v.folders.map((f) => [f.name, f.count, f.cover.path])).toEqual([
      ["9", 1, "/srv/strata/vol/Photos/9/e.jpg"],
      ["10", 1, "/srv/strata/vol/Photos/10/d.jpg"],
      ["2023", 3, "/srv/strata/vol/Photos/2023/b.jpg"],
    ]);
    expect(v.folders[2].path).toBe("/srv/strata/vol/Photos/2023");
  });
  it("goes one level down and ignores look-alike folders", () => {
    const v = folderView(items, "/srv/strata/vol/Photos/2023");
    expect(v.here.map((i) => i.path)).toEqual(["/srv/strata/vol/Photos/2023/b.jpg", "/srv/strata/vol/Photos/2023/a.jpg"]);
    expect(v.folders.map((f) => f.name)).toEqual(["Trip"]);
  });
  it("finds the shared folders of the items", () => {
    expect(shareRoots([...items, item("/srv/strata/vol2/Family/a.jpg", 1), item("/srv/strata/vol/top.jpg", 1), item("/other/x/y/z.jpg", 1)])).toEqual([
      { path: "/srv/strata/vol/Photos", name: "Photos" },
      { path: "/srv/strata/vol/Photos-old", name: "Photos-old" },
      { path: "/srv/strata/vol2/Family", name: "Family" },
    ]);
  });
  it("searches by the path the server compares", () => {
    expect(searchPath("/srv/strata/vol/Photos")).toBe("/vol/Photos");
    expect(searchPath("/elsewhere")).toBe("/elsewhere");
  });
});

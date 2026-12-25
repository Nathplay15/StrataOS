import { describe, expect, it } from "vitest";
import { batches, favAction, isFavWork, selectionFav } from "./favorites";

describe("favourites", () => {
  const favs = new Set(["/a.jpg", "/b.jpg"]);
  it("tells how much of a selection is in the favourites", () => {
    expect(selectionFav([], favs)).toBe("none");
    expect(selectionFav(["/a.jpg", "/b.jpg"], favs)).toBe("all");
    expect(selectionFav(["/a.jpg", "/c.jpg"], favs)).toBe("some");
    expect(selectionFav(["/c.jpg"], favs)).toBe("none");
  });
  it("adds unless everything is already a favourite", () => {
    expect(favAction(["/a.jpg"], favs)).toBe(false);
    expect(favAction(["/a.jpg", "/c.jpg"], favs)).toBe(true);
    expect(favAction([], favs)).toBe(true);
  });
  it("marks a work when one of its files is a favourite", () => {
    expect(isFavWork({ items: [{ path: "/c.mkv" }, { path: "/b.jpg" }] }, favs)).toBe(true);
    expect(isFavWork({ items: [{ path: "/c.mkv" }] }, favs)).toBe(false);
  });
  it("splits big selections and drops repeats", () => {
    const many = Array.from({ length: 2500 }, (_, i) => `/p${i}.jpg`);
    const b = batches([...many, "/p0.jpg"]);
    expect(b.map((x) => x.length)).toEqual([1000, 1000, 500]);
    expect(batches([])).toEqual([]);
  });
});

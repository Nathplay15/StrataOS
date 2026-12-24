import { describe, expect, it } from "vitest";
import { applyFilter, collections, continueWatching, decadesOf, featured, genresOf, group, libraryOf, matches, nextEpisode, seasons, type CinemaItem } from "./videos";

const film = (title: string, extra: Partial<CinemaItem> = {}): CinemaItem => ({ path: `/s/Films/${title}.mkv`, title, kind: "movie", size: 1, ...extra });
const ep = (s: number, e: number, mod = "2026-01-01T00:00:00Z"): CinemaItem => ({ path: `/s/Series/Farm/S${s}E${e}.mkv`, title: "Farm", kind: "episode", season: s, episode: e, size: 1, mod });

describe("videos", () => {
  const items = [
    film("B", { year: 2001, genres: ["Drama"], rating: 7, mod: "2026-01-03T00:00:00Z", collectionId: 9, collection: "Saga", tmdbId: 1 }),
    film("a", { year: 1995, genres: ["Comedy", "Drama"], rating: 8, mod: "2026-01-01T00:00:00Z", collectionId: 9, collection: "Saga" }),
    film("C", { year: 2012, mod: "2026-01-02T00:00:00Z", tmdbId: 3 }),
    ep(2, 1, "2026-01-05T00:00:00Z"), ep(1, 2), ep(1, 1),
  ];
  const { movies, series } = group(items);

  it("groups films and series", () => {
    expect(movies.map((m) => m.title)).toEqual(["B", "a", "C"]);
    expect(series).toHaveLength(1);
    expect(series[0].items.map((e) => `${e.season}-${e.episode}`)).toEqual(["1-1", "1-2", "2-1"]);
    expect(series[0].mod).toBe("2026-01-05T00:00:00Z");
  });

  it("makes collections of two films or more, oldest first", () => {
    const c = collections(movies);
    expect(c).toHaveLength(1);
    expect(c[0].title).toBe("Saga");
    expect(c[0].items.map((i) => i.title)).toEqual(["a", "B"]);
  });

  it("finds the shared folder of a file", () => {
    const shares = [{ name: "Media", path: "/s" }, { name: "Films", path: "/s/Films/" }, { name: "Other", path: "/s/Fil" }];
    expect(libraryOf("/s/Films/x.mkv", shares)).toBe("Films");
    expect(libraryOf("/s/Series/x.mkv", shares)).toBe("Media");
    expect(libraryOf("/t/x.mkv", shares)).toBe("");
  });

  it("filters and sorts", () => {
    expect(applyFilter(movies, { sort: "name" }).map((w) => w.title)).toEqual(["a", "B", "C"]);
    expect(applyFilter(movies, { sort: "added" }).map((w) => w.title)).toEqual(["B", "C", "a"]);
    expect(applyFilter(movies, { sort: "rating", genre: "Drama" }).map((w) => w.title)).toEqual(["a", "B"]);
    expect(applyFilter(movies, { sort: "year", decade: 2010 }).map((w) => w.title)).toEqual(["C"]);
    const pos = { [items[2].path]: { at: 10, dur: 100, upd: "" } };
    expect(applyFilter(movies, { sort: "name", watched: "started" }, pos).map((w) => w.title)).toEqual(["C"]);
    expect(applyFilter(movies, { sort: "name", watched: "unwatched" }, pos).map((w) => w.title)).toEqual(["a", "B"]);
    expect(genresOf(movies)).toEqual(["Comedy", "Drama"]);
    expect(decadesOf(movies)).toEqual([2010, 2000, 1990]);
  });

  it("keeps the videos stopped before the end, newest first", () => {
    const pos = {
      [items[0].path]: { at: 50, dur: 100, upd: "2026-01-02" },
      [items[1].path]: { at: 95, dur: 100, upd: "2026-01-03" }, // finished (last 30 s)
      [items[2].path]: { at: 10, dur: 1000, upd: "2026-01-04" },
      "/gone.mkv": { at: 10, dur: 100, upd: "2026-01-05" },
    };
    expect(continueWatching(items, pos).map((x) => x.item.title)).toEqual(["C", "B"]);
  });

  it("resumes a series at the first episode not finished", () => {
    const s = series[0];
    expect(nextEpisode(s, {}).item.episode).toBe(1);
    const pos = { [s.items[0].path]: { at: 1000, dur: 1000, upd: "1" }, [s.items[1].path]: { at: 300, dur: 1000, upd: "2" } };
    expect(nextEpisode(s, pos)).toMatchObject({ item: { season: 1, episode: 2 }, start: 300 });
    // Only the second one was started: it goes on there.
    expect(nextEpisode(s, { [s.items[1].path]: { at: 300, dur: 1000, upd: "2" } })).toMatchObject({ item: { episode: 2 }, start: 300 });
    // The first one finished last: the next one, from the start.
    expect(nextEpisode(s, { [s.items[0].path]: { at: 1000, dur: 1000, upd: "3" }, [s.items[1].path]: { at: 300, dur: 1000, upd: "2" } })).toMatchObject({ item: { episode: 2 }, start: 0 });
    // The last one finished: back to the first.
    expect(nextEpisode(s, { [s.items[2].path]: { at: 1000, dur: 1000, upd: "3" } }).item.episode).toBe(1);
    expect(seasons(s.items).map((x) => x.season)).toEqual([1, 2]);
  });

  it("features the newest works with a poster, and searches without accents", () => {
    expect(featured(movies).map((w) => w.title)).toEqual(["B", "C"]);
    expect(matches({ title: "L'Été meurtrier" }, "ete meu")).toBe(true);
    expect(matches({ title: "Paper Boats" }, "boat x")).toBe(false);
  });
});

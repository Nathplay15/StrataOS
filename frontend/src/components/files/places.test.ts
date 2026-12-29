import { beforeEach, describe, expect, it } from "vitest";
import { back, canBack, canForward, forward, loadFavorites, loadPrefs, parentOf, placeOf, saveFavorites, savePrefs, startHistory, toggleFavorite, visit } from "./places";

// A tiny localStorage for the node test environment.
const store = new Map<string, string>();
beforeEach(() => {
  store.clear();
  (globalThis as { localStorage?: unknown }).localStorage = {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => void store.set(k, v),
    removeItem: (k: string) => void store.delete(k),
  };
});

describe("history", () => {
  it("goes back and forward, and a new visit drops the forward part", () => {
    let h = startHistory("/srv/strata");
    h = visit(h, "/srv/strata/v/a");
    h = visit(h, "/srv/strata/v/a/b");
    expect(canBack(h)).toBe(true);
    h = back(h);
    expect(h.stack[h.at]).toBe("/srv/strata/v/a");
    expect(canForward(h)).toBe(true);
    h = visit(h, "/srv/strata/v/c");
    expect(canForward(h)).toBe(false);
    expect(h.stack).toEqual(["/srv/strata", "/srv/strata/v/a", "/srv/strata/v/c"]);
    expect(forward(h)).toBe(h);
  });
  it("does not repeat the current folder", () => {
    const h = visit(startHistory("/srv/strata"), "/srv/strata");
    expect(h.stack).toHaveLength(1);
  });
});

describe("places", () => {
  it("finds the parent, never above the root", () => {
    expect(parentOf("/srv/strata/v/a/b")).toBe("/srv/strata/v/a");
    expect(parentOf("/srv/strata/v")).toBe("/srv/strata");
    expect(parentOf("/srv/strata")).toBe("/srv/strata");
    expect(parentOf("/etc")).toBe("/srv/strata");
  });
  it("picks the deepest place holding a folder", () => {
    const places = [{ id: "root", path: "/srv/strata" }, { id: "docs", path: "/srv/strata/v/docs" }, { id: "doc", path: "/srv/strata/v/doc" }];
    expect(placeOf("/srv/strata/v/docs/x", places)).toBe("docs");
    expect(placeOf("/srv/strata/v/documents", places)).toBe("root");
    expect(placeOf("/tmp", places)).toBeUndefined();
  });
});

describe("favourites and preferences", () => {
  it("toggles and keeps favourites per account", () => {
    let f = toggleFavorite([], { path: "/srv/strata/v/docs", name: "docs" });
    expect(f).toHaveLength(1);
    saveFavorites("alice", f);
    expect(loadFavorites("alice")).toEqual(f);
    expect(loadFavorites("bob")).toEqual([]);
    f = toggleFavorite(f, { path: "/srv/strata/v/docs", name: "docs" });
    expect(f).toEqual([]);
  });
  it("ignores broken or foreign entries", () => {
    store.set("strata-files-favorites:alice", JSON.stringify([{ path: "/etc", name: "etc" }, { name: 3 }, { path: "/srv/strata/v/a", name: "a" }]));
    expect(loadFavorites("alice")).toEqual([{ path: "/srv/strata/v/a", name: "a" }]);
    store.set("strata-files-favorites:alice", "{not json");
    expect(loadFavorites("alice")).toEqual([]);
  });
  it("reads the view and hidden-files choice with safe defaults", () => {
    const defaults = { view: "list", hidden: false, conflict: "ask", sort: "name", desc: false };
    expect(loadPrefs()).toEqual(defaults);
    savePrefs({ view: "grid", hidden: true, conflict: "skip", sort: "size", desc: true });
    expect(loadPrefs()).toEqual({ view: "grid", hidden: true, conflict: "skip", sort: "size", desc: true });
    // Prefs saved by an older version, or broken values: the defaults.
    store.set("strata-files-prefs", JSON.stringify({ view: "grid", hidden: true }));
    expect(loadPrefs()).toEqual({ ...defaults, view: "grid", hidden: true });
    store.set("strata-files-prefs", JSON.stringify({ conflict: "overwrite", sort: "colour", desc: "yes" }));
    expect(loadPrefs()).toEqual(defaults);
  });
});

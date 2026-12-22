import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser at import time: pin English.
vi.mock("./i18n", () => {
  const tr = (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)]));
  return { tr, trn: (n: number, one: string, other: string, ...a: unknown[]) => tr(n === 1 ? one : other, n, ...a) };
});

const { eventText, recentFamilyAlbums } = await import("./familyAlbums");
type Album = import("./familyAlbums").Album;

const album = (id: string, count = 3): Album => ({ id, name: id.toUpperCase(), count, created: "", shared: true });
const ev = (id: number, a: string, kind: "add" | "like" = "add", count = 2) => ({ id, time: "", album: a, albumName: a.toUpperCase(), user: "alice", userName: "Alice", kind, count });

describe("family albums on the TV", () => {
  it("lists each album once, newest activity first, without empty or unknown albums", () => {
    const row = recentFamilyAlbums([album("a"), album("b"), album("empty", 0)], [ev(5, "b", "like"), ev(4, "a"), ev(3, "b"), ev(2, "empty"), ev(1, "gone")]);
    expect(row.map((x) => x.album.id)).toEqual(["b", "a"]);
    expect(row[0].last.id).toBe(5);
  });
  it("says what happened in plain words", () => {
    expect(eventText(ev(1, "vacances", "add", 12))).toBe("Alice added 12 photos to VACANCES");
    expect(eventText(ev(1, "vacances", "add", 1))).toBe("Alice added a photo to VACANCES");
    expect(eventText({ ...ev(1, "vacances", "like"), user: "~deleted", userName: "~deleted" })).toBe("Deleted account liked a photo of VACANCES");
  });
});

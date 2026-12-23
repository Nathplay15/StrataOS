import { describe, expect, it } from "vitest";
import { attrAllowed, feedAddress, groupFeeds, itemsQuery, neighbour, safeLink, tagAllowed, totalUnread, type NewsFeed } from "./news";

const feed = (id: string, over: Partial<NewsFeed> = {}): NewsFeed => ({
  id, source: "s" + id, url: "https://x/" + id, site: "", title: id, folder: "", owner: "alice", mine: true, shared: false,
  share: { users: [], groups: [] }, unread: 1, total: 3, ok: "", checked: "", error: "", created: "", ...over,
});

describe("news helpers", () => {
  it("groups the feeds", () => {
    const g = groupFeeds([feed("a"), feed("b", { folder: "Tech", unread: 2 }), feed("c", { folder: "actu" }), feed("d", { folder: "Tech" }), feed("e", { mine: false, owner: "bob", folder: "Tech" })]);
    expect(g.loose.map((f) => f.id)).toEqual(["a"]);
    expect(g.folders.map((f) => [f.folder, f.unread])).toEqual([["actu", 1], ["Tech", 3]]);
    expect(g.shared.map((f) => f.id)).toEqual(["e"]);
  });

  it("counts a source followed twice once", () => {
    expect(totalUnread([feed("a"), feed("b", { source: "sa", mine: false }), feed("c", { unread: 4 })])).toBe(5);
  });

  it("builds the list query", () => {
    expect(itemsQuery({ kind: "all" }, true, "")).toBe("unread=1");
    expect(itemsQuery({ kind: "starred" }, true, " pain ")).toBe("starred=1&q=pain");
    expect(itemsQuery({ kind: "folder", folder: "A & B" }, false, "", 50)).toBe("folder=A+%26+B&offset=50");
    expect(itemsQuery({ kind: "feed", feed: "f1" }, false, "")).toBe("feed=f1");
  });

  it("moves between articles", () => {
    const l = [{ id: "1", source: "a" }, { id: "2", source: "a" }, { id: "1", source: "b" }];
    expect(neighbour(l, null, 1)).toBe(0);
    expect(neighbour(l, { id: "2", source: "a" }, 1)).toBe(2);
    expect(neighbour(l, { id: "2", source: "a" }, -1)).toBe(0);
    expect(neighbour(l, { id: "1", source: "b" }, 1)).toBe(-1);
    expect(neighbour([], null, 1)).toBe(-1);
  });

  it("completes and checks addresses", () => {
    expect(feedAddress(" lemonde.fr/rss ")).toBe("https://lemonde.fr/rss");
    expect(feedAddress("http://a.example/feed")).toBe("http://a.example/feed");
    expect(safeLink("javascript:alert(1)")).toBe("");
    expect(safeLink("https://a.example/")).toBe("https://a.example/");
  });

  it("keeps only safe tags and attributes", () => {
    expect(tagAllowed("p")).toBe(true);
    expect(tagAllowed("script")).toBe(false);
    expect(tagAllowed("iframe")).toBe(false);
    expect(attrAllowed("A", "href", "https://a.example/")).toBe(true);
    expect(attrAllowed("A", "href", "javascript:alert(1)")).toBe(false);
    expect(attrAllowed("IMG", "src", "https://tracker.example/p.gif")).toBe(false);
    expect(attrAllowed("IMG", "src", "/api/news/img?u=x&s=y")).toBe(true);
    expect(attrAllowed("P", "onclick", "x")).toBe(false);
    expect(attrAllowed("P", "style", "x")).toBe(false);
  });
});

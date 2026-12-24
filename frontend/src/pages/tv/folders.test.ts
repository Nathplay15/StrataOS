import { describe, expect, it } from "vitest";
import { folderAction } from "./TvFolders";

const e = (name: string, kind: "folder" | "video" | "audio" | "image") => ({ name, path: `/srv/strata/main/x/${name}`, kind });

describe("folderAction", () => {
  const list = [e("Holidays", "folder"), e("a.mp3", "audio"), e("film.mkv", "video"), e("p1.jpg", "image"), e("b.flac", "audio"), e("p2.png", "image")];
  it("opens a folder", () => expect(folderAction(list, 0).kind).toBe("open"));
  it("plays one video", () => expect(folderAction(list, 2)).toEqual({ kind: "video", index: 0, list: [list[2]] }));
  it("plays the songs of the folder from the chosen one", () => {
    const a = folderAction(list, 4);
    expect(a.kind).toBe("music");
    expect(a.list.map((x) => x.name)).toEqual(["a.mp3", "b.flac"]);
    expect(a.index).toBe(1);
  });
  it("shows the pictures of the folder", () => {
    const a = folderAction(list, 5);
    expect(a.kind).toBe("pictures");
    expect(a.index).toBe(1);
  });
  it("ignores a missing entry", () => expect(folderAction(list, 99).kind).toBe("open"));
});

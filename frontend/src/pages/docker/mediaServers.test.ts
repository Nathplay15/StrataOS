import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser at import time: English here.
vi.mock("../../lib/i18n", () => ({ tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])), lang: "en", locale: "en-GB" }));

const { adviceText, folderChanges, libraryKindLabel } = await import("./mediaServers");
const { STRATA_APPS } = await import("../../lib/strataApps");

describe("media servers", () => {
  it("says why a way of installing is advised", () => {
    expect(adviceText({ mode: "native", reason: "native" })).toContain("package");
    expect(adviceText({ mode: "container", reason: "unsupported" })).toContain("container");
    expect(adviceText({ mode: "native", reason: "installed" })).toBe("");
  });
  it("names the library kinds", () => {
    expect(libraryKindLabel("tvshows")).toBe("Series");
    expect(libraryKindLabel("mixed")).toBe("Films and series");
  });
  it("lists Jellyfin and Plex as StrataOS apps set up on their page, Plex as proprietary", () => {
    const jf = STRATA_APPS.find((a) => a.id === "jellyfin")!;
    const px = STRATA_APPS.find((a) => a.id === "plex")!;
    for (const a of [jf, px]) {
      expect(a.kind).toBe("package");
      expect(a.setup).toBe(true);
      expect(a.catalog).toBe(a.id);
      expect(a.component).toBe(a.id);
      expect(a.open).toBe("/apps/media-servers");
    }
    expect(px.license).toBe("proprietary");
    expect(jf.license).toBe("GPL-2.0-only");
  });
  it("sees when the folders change", () => {
    const binds = [{ src: "/srv/strata/v1/Media", dst: "/media" }, { src: "/srv/strata/v1/Musique", dst: "/srv/strata/v1/Musique", rw: true }];
    expect(folderChanges(binds, new Map([["/srv/strata/v1/Media", false], ["/srv/strata/v1/Musique", true]]))).toBe(false);
    expect(folderChanges(binds, new Map([["/srv/strata/v1/Media", true], ["/srv/strata/v1/Musique", true]]))).toBe(true);
    expect(folderChanges(binds, new Map([["/srv/strata/v1/Media", false]]))).toBe(true);
    expect(folderChanges([], new Map())).toBe(false);
    const moved = [{ src: "/srv/strata/v1/Media", dst: "/media" }, { src: "/srv/strata/v1/Media", dst: "/srv/strata/v1/Media" }];
    expect(folderChanges(moved, new Map([["/srv/strata/v1/Media", false]]))).toBe(false);
  });
});

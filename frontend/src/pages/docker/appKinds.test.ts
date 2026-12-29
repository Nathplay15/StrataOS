import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the browser at import time: English here.
vi.mock("../../lib/i18n", () => ({ tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])), srv: (s: string) => s, lang: "en", locale: "en-GB", english: (s: string) => s, trn: (_n: number, a: string) => a }));

const { ESSENTIALS, SHELVES, kindLabel, kindMatches, proprietary, shelfOf } = await import("./appKinds");
const { STRATA_APPS } = await import("../../lib/strataApps");

// The categories of the built-in catalog (backend/internal/docker/apps*.go).
const CATEGORIES = ["AI", "Backup", "Cloud", "Development", "Downloads", "Files", "Home automation", "Media", "Monitoring", "Network", "Photos", "Productivity", "Security", "Surveillance", "Sync"];

describe("App Center kinds and shelves", () => {
  it("puts the 15 catalog categories on at most 6 shelves", () => {
    expect(SHELVES.filter((s) => s.categories.length > 0).length).toBeLessThanOrEqual(6);
    for (const c of CATEGORIES) expect(shelfOf(c), c).not.toBe("other");
    expect(shelfOf("Something new")).toBe("other");
  });
  it("keeps the expert tools apart", () => {
    expect(shelfOf("Development")).toBe("expert");
    expect(shelfOf("Monitoring")).toBe("expert");
  });
  it("never says Docker or package in simple mode", () => {
    for (const k of ["builtin", "package", "container"] as const) expect(kindLabel(k, true)).not.toMatch(/docker|package/i);
    expect(kindLabel("container", false)).toBe("Docker");
    expect(kindLabel("package", false)).toBe("Package");
  });
  it("filters by kind", () => {
    expect(kindMatches("", "builtin")).toBe(true);
    expect(kindMatches("app", "package")).toBe(true);
    expect(kindMatches("app", "container")).toBe(true);
    expect(kindMatches("app", "builtin")).toBe(false);
    expect(kindMatches("container", "package")).toBe(false);
  });
  it("marks proprietary apps", () => {
    expect(proprietary("proprietary")).toBe(true);
    expect(proprietary("GPL-2.0-only")).toBe(false);
    expect(proprietary(undefined)).toBe(false);
  });
  it("lists the essentials and StrataOS apps once each", () => {
    expect(ESSENTIALS).toEqual(expect.arrayContaining(["jellyfin", "immich", "homeassistant", "nextcloud", "adguard"]));
    const ids = STRATA_APPS.map((a) => a.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const a of STRATA_APPS) expect(a.open || a.component, a.id).toBeTruthy();
  });
});

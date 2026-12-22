import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({ tr: (s: string) => s }));
const { STRATA_APPS } = await import("./strataApps");

describe("StrataOS apps registry", () => {
  it("has unique ids, a name, and pages and switches that are paths", () => {
    const ids = STRATA_APPS.map((a) => a.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const a of STRATA_APPS) {
      expect(a.name).not.toBe("");
      if (a.open) expect(a.open.startsWith("/")).toBe(true);
      if (a.toggle) expect(a.toggle.url.startsWith("/api/")).toBe(true);
    }
  });
  it("replaces a catalog app at most once", () => {
    const cats = STRATA_APPS.flatMap((a) => (a.catalog ? [a.catalog] : []));
    expect(new Set(cats).size).toBe(cats.length);
  });
});

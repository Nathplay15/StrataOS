import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({ tr: (s: string) => s }));
const { builtinApps } = await import("./builtinApps");

describe("built-in apps", () => {
  it("have unique ids and a page", () => {
    const ids = builtinApps.map((a) => a.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const a of builtinApps) {
      expect(a.path.startsWith("/")).toBe(true);
      expect(a.name()).not.toBe("");
    }
  });
});

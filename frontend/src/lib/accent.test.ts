import { describe, expect, it } from "vitest";
import { accentVars, contrast, luminance, parseHex, toHex, PANELS } from "./accent";

describe("accent colours", () => {
  it("parseHex and toHex round-trip", () => {
    expect(parseHex("#4f6bff")).toEqual([79, 107, 255]);
    expect(parseHex(" #FFFFFF ")).toEqual([255, 255, 255]);
    expect(parseHex("#fff")).toBeNull();
    expect(parseHex("blue")).toBeNull();
    expect(toHex([79, 107, 255])).toBe("#4f6bff");
    expect(toHex([300, -1, 0])).toBe("#ff0000");
  });
  it("luminance and contrast extremes", () => {
    expect(luminance([0, 0, 0])).toBe(0);
    expect(luminance([255, 255, 255])).toBeCloseTo(1);
    expect(contrast([0, 0, 0], [255, 255, 255])).toBeCloseTo(21);
    expect(contrast([10, 20, 30], [10, 20, 30])).toBeCloseTo(1);
  });
  it("accentVars stays readable on both panels", () => {
    for (const theme of ["light", "dark"] as const) {
      const v = accentVars("#4f6bff", theme);
      const panel = parseHex(PANELS[theme])!;
      expect(contrast(parseHex(v.accent)!, panel)).toBeGreaterThan(3);
      expect(v.soft).toMatch(/^rgba\(/);
    }
    // Invalid input falls back instead of throwing.
    expect(accentVars("nope", "light").accent).toMatch(/^#[0-9a-f]{6}$/);
  });
});

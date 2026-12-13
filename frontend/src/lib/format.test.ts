import { describe, expect, it, vi } from "vitest";

// format.ts reads the interface language at import time; pin English so
// the expectations do not depend on the test machine's locale.
vi.mock("./i18n", () => ({
  lang: "en",
  locale: "en-GB",
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
}));

const { bytes, cx, duration, parseSize, pct, rate } = await import("./format");

describe("bytes", () => {
  it("formats each unit", () => {
    expect(bytes(0)).toBe("0 B");
    expect(bytes(512)).toBe("512 B");
    expect(bytes(1024)).toBe("1.0 KB");
    expect(bytes(1536)).toBe("1.5 KB");
    expect(bytes(1024 ** 3)).toBe("1.0 GB");
    expect(bytes(250 * 1024 ** 2)).toBe("250 MB");
  });
  it("handles missing values", () => {
    expect(bytes(undefined)).toBe("—");
    expect(bytes(NaN)).toBe("—");
  });
  it("rate appends /s", () => {
    expect(rate(2048)).toBe("2.0 KB/s");
  });
});

describe("parseSize", () => {
  it("parses suffixes", () => {
    expect(parseSize("10G")).toBe(10 * 1024 ** 3);
    expect(parseSize("500 MB")).toBe(500 * 1024 ** 2);
    expect(parseSize("2T")).toBe(2 * 1024 ** 4);
    expect(parseSize("42")).toBe(42);
    expect(parseSize("1.5k")).toBe(1536);
  });
  it("rejects garbage", () => {
    expect(parseSize("")).toBeNaN();
    expect(parseSize("ten GB")).toBeNaN();
    expect(parseSize("10 XB")).toBeNaN();
  });
  it("round-trips with bytes", () => {
    expect(bytes(parseSize("3G"))).toBe("3.0 GB");
  });
});

describe("pct and duration and cx", () => {
  it("pct clamps", () => {
    expect(pct(1, 4)).toBe(25);
    expect(pct(5, 4)).toBe(100);
    expect(pct(1, 0)).toBe(0);
  });
  it("duration picks the largest unit", () => {
    expect(duration(90)).toBe("1 min");
    expect(duration(3700)).toBe("1 h 1 min");
    expect(duration(90000)).toBe("1 d 1 h");
  });
  it("cx joins truthy classes", () => {
    expect(cx("a", false, "b", null, undefined, "")).toBe("a b");
  });
});

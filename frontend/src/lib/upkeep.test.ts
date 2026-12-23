import { describe, expect, it, vi } from "vitest";

// upkeep.ts reads the interface language at import time: English here.
vi.mock("./i18n", () => {
  const fill = (s: string, a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)]));
  return {
    lang: "en",
    locale: "en-GB",
    tr: (s: string, ...a: unknown[]) => fill(s, a),
    trn: (n: number, one: string, other: string, ...a: unknown[]) => fill(n === 1 ? one : other, a),
  };
});
import { costInput, dueText, every, parseCost, presets } from "./upkeep";

describe("parseCost", () => {
  it("reads the usual ways of writing an amount", () => {
    expect(parseCost("12,50")).toBe(1250);
    expect(parseCost("12.5")).toBe(1250);
    expect(parseCost("80")).toBe(8000);
    expect(parseCost("€ 80")).toBe(8000);
    expect(parseCost("1 234,56")).toBe(123456);
    expect(parseCost("1.234,56")).toBe(123456);
    expect(parseCost("1,234.56")).toBe(123456);
    expect(parseCost("")).toBe(0);
  });
  it("refuses what is not an amount", () => {
    expect(parseCost("abc")).toBeNull();
    expect(parseCost("-5")).toBeNull();
    expect(parseCost("1.2.3")).toBeNull();
  });
  it("writes cents back for a field", () => {
    expect(costInput(1250)).toBe("12.50");
    expect(costInput(8000)).toBe("80");
    expect(costInput(0)).toBe("");
  });
});

describe("due wording", () => {
  it("says when", () => {
    expect(dueText({ task: "t", title: "x", status: "soon", days: 12 })).toBe("In 12 days");
    expect(dueText({ task: "t", title: "x", status: "overdue", days: -3 })).toBe("3 days late");
    expect(dueText({ task: "t", title: "x", status: "soon", days: 0 })).toBe("Today");
    expect(dueText({ task: "t", title: "x", status: "ok", days: 200 })).toBe("In 7 months");
    expect(dueText({ task: "t", title: "x", status: "unknown" })).toBe("Say when it was last done");
    expect(dueText({ task: "t", title: "x", status: "unknown", km: 65000 })).toMatch(/^At 65,000 km$/);
  });
  it("prefers the mileage when it comes first", () => {
    expect(dueText({ task: "t", title: "x", status: "soon", date: "2027-01-01", days: 200, km: 65000, kmLeft: 800 })).toMatch(/^In 800 km$/);
    expect(dueText({ task: "t", title: "x", status: "overdue", km: 65000, kmLeft: -100 })).toMatch(/^Late: 100 km passed$/);
  });
  it("says how often", () => {
    expect(every({ months: 12, km: 15000 })).toMatch(/^every year or every 15,000 km$/);
    expect(every({ months: 24 })).toBe("every 2 years");
    expect(every({ months: 3 })).toBe("every 3 months");
  });
  it("suggests tasks by kind", () => {
    expect(presets("boiler").length).toBe(1);
    expect(presets("car").some((p) => p.km)).toBe(true);
    expect(presets("other")).toEqual([]);
  });
});

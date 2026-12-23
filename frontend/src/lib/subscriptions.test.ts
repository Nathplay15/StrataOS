import { describe, expect, it } from "vitest";
import { costs, defaultRemind, parsePrice, safeURL, subState, sumCosts } from "./subscriptions";

describe("subscriptions helpers", () => {
  it("computes the costs", () => {
    expect(costs(1399, "month")).toEqual({ yearly: 16788, monthly: 1399 });
    expect(costs(500, "week")).toEqual({ yearly: 26000, monthly: 2167 });
    expect(costs(36000, "year")).toEqual({ yearly: 36000, monthly: 3000 });
    expect(costs(3000, "quarter").monthly).toBe(1000);
  });
  it("sums the running subscriptions by currency", () => {
    const tot = sumCosts([
      { active: true, currency: "EUR", monthly: 1399, yearly: 16788 },
      { active: true, currency: "", monthly: 3000, yearly: 36000 },
      { active: false, currency: "EUR", monthly: 9999, yearly: 119988 },
      { active: true, currency: "USD", monthly: 1000, yearly: 12000 },
    ]);
    expect(tot).toEqual([
      { currency: "EUR", monthly: 4399, yearly: 52788, count: 2 },
      { currency: "USD", monthly: 1000, yearly: 12000, count: 1 },
    ]);
  });
  it("says the state of a card", () => {
    expect(subState({ active: false, ends: "2026-01-01", daysToRenewal: null })).toBe("ended");
    expect(subState({ active: true, ends: "2026-09-01", daysToRenewal: 3 })).toBe("ending");
    expect(subState({ active: true, ends: "", daysToRenewal: 3 })).toBe("soon");
    expect(subState({ active: true, ends: "", daysToRenewal: 20 })).toBe("running");
    expect(subState({ active: true, ends: "", daysToRenewal: null })).toBe("running");
  });
  it("reads typed amounts and keeps safe links", () => {
    expect(parsePrice("13,99 €")).toBe(1399);
    expect(parsePrice("1 234.5")).toBe(123450);
    expect(parsePrice("")).toBe(0);
    expect(parsePrice("-3")).toBeNull();
    expect(defaultRemind("year")).toBe(30);
    expect(defaultRemind("month")).toBe(0);
    expect(safeURL("https://www.example.com/a")).toBe("https://www.example.com/a");
    expect(safeURL("javascript:alert(1)")).toBeNull();
  });
});

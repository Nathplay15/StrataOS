import { describe, expect, it } from "vitest";
import { addMonths, formatPrice, monthsBetween, parsePrice, priceInput, totals, warrantyState } from "./warranty";

describe("warranty helpers", () => {
  it("adds months to a day", () => {
    expect(addMonths("2025-03-10", 24)).toBe("2027-03-10");
    expect(addMonths("2024-01-31", 1)).toBe("2024-02-29");
    expect(addMonths("2025-11-15", 3)).toBe("2026-02-15");
    expect(addMonths("bad", 12)).toBe("");
    expect(monthsBetween("2025-03-10", "2027-03-10")).toBe(24);
    expect(monthsBetween("2025-03-10", "2027-03-11")).toBeNull();
  });
  it("reads typed amounts", () => {
    expect(parsePrice("899")).toBe(89900);
    expect(parsePrice("1 234,56 €")).toBe(123456);
    expect(parsePrice("1,234.5")).toBe(123450);
    expect(parsePrice("1.234")).toBe(123400);
    expect(parsePrice("12,5")).toBe(1250);
    expect(parsePrice("")).toBe(0);
    expect(parsePrice("abc-1")).toBeNull();
    expect(parsePrice("1.234,56")).toBe(123456);
  });
  it("writes amounts", () => {
    expect(formatPrice(123456, "EUR", "en-US")).toBe("€1,234.56");
    expect(priceInput(123456, "fr-FR")).toBe("1234,56");
    expect(priceInput(89900, "en-US")).toBe("899");
    expect(totals([{ price: 100, currency: "EUR" }, { price: 50, currency: "" }, { price: 0, currency: "USD" }])).toEqual({ EUR: 150 });
  });
  it("says the state of a warranty", () => {
    expect(warrantyState(null)).toBe("none");
    expect(warrantyState(-1)).toBe("over");
    expect(warrantyState(0)).toBe("soon");
    expect(warrantyState(400)).toBe("ok");
  });
});

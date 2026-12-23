import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({
  lang: "fr",
  locale: "fr-FR",
  tr: (s: string) => s,
}));

const { addMonths, money, moneyInput, niceMax, parseMoney, ruleText, thisMonth, today } = await import("./budget");

describe("budget helpers", () => {
  it("reads typed amounts into cents", () => {
    expect(parseMoney("12,50")).toBe(1250);
    expect(parseMoney("-1 200.5")).toBe(-120050);
    expect(parseMoney("1.234")).toBe(123400);
    expect(parseMoney("1.234,56 €")).toBe(123456);
    expect(parseMoney("−7")).toBe(-700);
    expect(parseMoney(",5")).toBe(50);
    for (const bad of ["", "abc", "1e5", "12,50,1x", "--3"]) expect(parseMoney(bad)).toBeNull();
  });
  it("formats amounts", () => {
    expect(money(-1250, "EUR").replace(/\s/g, " ")).toBe("-12,50 €");
    expect(money(1250, "EUR", true).replace(/\s/g, " ")).toBe("+12,50 €");
    expect(moneyInput(-123456)).toBe("-1234,56");
    expect(money(100, "XXX!")).toBe("1,00");
  });
  it("moves months", () => {
    expect(addMonths("2026-12", 1)).toBe("2027-01");
    expect(addMonths("2026-01", -1)).toBe("2025-12");
    expect(addMonths("2026-03", -14)).toBe("2025-01");
    expect(thisMonth(new Date(2026, 11, 22))).toBe("2026-12");
    expect(today(new Date(2026, 0, 5))).toBe("2026-01-05");
  });
  it("keeps the words of a label worth a rule", () => {
    expect(ruleText("CB CARREFOUR 12/12 4521")).toBe("CARREFOUR");
    expect(ruleText("PRLV SEPA EDF CLIENTS PARTICULIERS")).toBe("EDF CLIENTS");
    expect(ruleText("12/12")).toBe("");
  });
  it("rounds chart tops", () => {
    expect(niceMax(1234)).toBe(1500);
    expect(niceMax(0)).toBe(1);
    expect(niceMax(99)).toBe(100);
  });
});

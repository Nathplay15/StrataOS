import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({
  lang: "en",
  locale: "en-GB",
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  trn: (n: number, one: string, other: string, ...a: unknown[]) => (n === 1 ? one : other).replace(/\{(\d+)\}/g, (_, i) => String([n, ...a][Number(i)])),
}));

const { daysBetween, dueState, dueText, everyText, inMonth, span, todayISO, VEGGIES, veggieById } = await import("./garden");

describe("garden calendar", () => {
  it("spans months, over the new year too", () => {
    expect(span(3, 5)).toEqual([3, 4, 5]);
    expect(span(10, 2)).toEqual([10, 11, 12, 1, 2]);
    expect(span(7, 7)).toEqual([7]);
  });
  it("has sound built-in data", () => {
    const ids = new Set<string>();
    for (const v of VEGGIES) {
      expect(ids.has(v.id)).toBe(false);
      ids.add(v.id);
      expect(v.id).toMatch(/^[a-z][a-z0-9-]{0,39}$/);
      expect(v.harvest.length).toBeGreaterThan(0);
      expect(v.sowIndoors.length + v.sow.length + v.plant.length).toBeGreaterThan(0);
      for (const m of [...v.sowIndoors, ...v.sow, ...v.plant, ...v.harvest]) expect(m >= 1 && m <= 12).toBe(true);
    }
    expect(VEGGIES.length).toBeGreaterThanOrEqual(30);
  });
  it("lists the tasks of a month", () => {
    expect(inMonth(5, "plant").map((v) => v.id)).toContain("tomato");
    expect(inMonth(1, "plant").map((v) => v.id)).not.toContain("tomato");
    expect(inMonth(1, "harvest").map((v) => v.id)).toContain("leek");
    expect(veggieById("garlic")?.plant).toEqual([2, 3, 10, 11, 12]);
  });
});

describe("care dates", () => {
  it("counts days", () => {
    expect(daysBetween("2026-03-28", "2026-04-02")).toBe(5);
    expect(daysBetween("2026-12-31", "2027-01-01")).toBe(1);
    expect(daysBetween("2026-06-10", "2026-06-08")).toBe(-2);
    expect(todayISO(new Date(2026, 0, 5, 23, 59))).toBe("2026-01-05");
  });
  it("says when a care is due", () => {
    expect(dueText("", "2026-06-10")).toBe("");
    expect(dueText("2026-06-10", "2026-06-10")).toBe("Today");
    expect(dueText("2026-06-11", "2026-06-10")).toBe("Tomorrow");
    expect(dueText("2026-06-09", "2026-06-10")).toBe("1 day late");
    expect(dueText("2026-06-05", "2026-06-10")).toBe("5 days late");
    expect(dueText("2025-06-10", "2026-06-10")).toBe("12 months late");
    expect(dueText("2026-06-15", "2026-06-10")).toBe("In 5 days");
    expect(dueText("2026-07-01", "2026-06-10")).toBe("In 3 weeks");
    expect(dueText("2027-06-10", "2026-06-10")).toBe("In 12 months");
    expect(dueState("2026-06-09", "2026-06-10")).toBe("late");
    expect(dueState("2026-06-10", "2026-06-10")).toBe("today");
    expect(dueState("2026-06-12", "2026-06-10")).toBe("soon");
    expect(dueState("2026-06-20", "2026-06-10")).toBe("later");
    expect(dueState("", "2026-06-10")).toBe("none");
  });
  it("names the intervals", () => {
    expect(everyText("water", 0)).toBe("Not planned");
    expect(everyText("water", 1)).toBe("Every day");
    expect(everyText("water", 3)).toBe("Every 3 days");
    expect(everyText("water", 7)).toBe("Every week");
    expect(everyText("feed", 14)).toBe("Every 2 weeks");
    expect(everyText("repot", 12)).toBe("Every year");
    expect(everyText("repot", 24)).toBe("Every 2 years");
    expect(everyText("repot", 18)).toBe("Every 18 months");
  });
});

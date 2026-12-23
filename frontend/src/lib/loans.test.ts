import { describe, expect, it } from "vitest";
import { addDays, addMonths, daysBetween, dueFrom, elapsed, loanState, matches, presetOf, today } from "./loans";

describe("loans", () => {
  it("counts days across daylight saving and years", () => {
    expect(daysBetween("2026-03-28", "2026-03-30")).toBe(2);
    expect(daysBetween("2026-12-30", "2027-01-02")).toBe(3);
    expect(daysBetween("2026-12-22", "2026-12-20")).toBe(-2);
    expect(daysBetween("bad", "2026-12-20")).toBe(0);
  });
  it("adds days and months", () => {
    expect(addDays("2026-12-28", 7)).toBe("2027-01-04");
    expect(addMonths("2026-01-31", 1)).toBe("2026-02-28");
    expect(addMonths("2026-11-15", 3)).toBe("2027-02-15");
  });
  it("tells the state of a loan", () => {
    const d = "2026-12-22";
    expect(loanState({ returned: "2026-12-01", due: "2026-11-01" }, d)).toBe("returned");
    expect(loanState({ returned: "", due: "" }, d)).toBe("open");
    expect(loanState({ returned: "", due: "2026-12-21" }, d)).toBe("late");
    expect(loanState({ returned: "", due: "2026-12-22" }, d)).toBe("soon");
    expect(loanState({ returned: "", due: "2026-12-25" }, d)).toBe("soon");
    expect(loanState({ returned: "", due: "2026-12-26" }, d)).toBe("ok");
  });
  it("says how long", () => {
    expect(elapsed(0)).toEqual({ n: 0, unit: "day" });
    expect(elapsed(13)).toEqual({ n: 13, unit: "day" });
    expect(elapsed(21)).toEqual({ n: 3, unit: "week" });
    expect(elapsed(100)).toEqual({ n: 3, unit: "month" });
    expect(elapsed(800)).toEqual({ n: 2, unit: "year" });
  });
  it("maps presets to dates and back", () => {
    expect(dueFrom("2026-12-22", "2w")).toBe("2027-01-05");
    expect(presetOf("2026-12-22", "2027-01-22")).toBe("1m");
    expect(presetOf("2026-12-22", "2027-01-23")).toBe("date");
    expect(presetOf("2026-12-22", "")).toBe("none");
  });
  it("searches without accents", () => {
    expect(matches("elise perc", "Perceuse", "Élise")).toBe(true);
    expect(matches("marc", "Perceuse", "Élise")).toBe(false);
    expect(today(new Date(2026, 0, 5))).toBe("2026-01-05");
  });
});

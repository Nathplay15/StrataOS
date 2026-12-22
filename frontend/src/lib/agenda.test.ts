import { describe, expect, it } from "vitest";
import { addMonths, byDay, dayKey, daysToBirthday, fromLocalInput, initials, layoutDay, monthGrid, occDays, startOfWeek, type Occurrence } from "./agenda";

const occ = (start: string, end: string, extra: Partial<Occurrence> = {}): Occurrence => ({ calendar: "personal", id: "a.ics", title: "x", start, end, ...extra });

describe("agenda dates", () => {
  it("builds a Monday-first month grid", () => {
    const g = monthGrid(new Date(2027, 1, 10));
    expect(g).toHaveLength(6);
    expect(dayKey(g[0][0])).toBe("2027-02-01");
    expect(g[0][0].getDay()).toBe(1);
    expect(dayKey(monthGrid(new Date(2027, 2, 1), 0)[0][0])).toBe("2027-02-28");
  });

  it("finds the week start", () => {
    expect(dayKey(startOfWeek(new Date(2027, 0, 3)))).toBe("2026-12-28");
  });

  it("keeps the day when adding months", () => {
    expect(dayKey(addMonths(new Date(2027, 0, 31), 1))).toBe("2027-02-28");
  });

  it("spreads all-day and overnight events over their days", () => {
    expect(occDays(occ("2027-01-01", "2027-01-03", { allDay: true }))).toEqual(["2027-01-01", "2027-01-02", "2027-01-03"]);
    const s = new Date(2027, 0, 1, 22, 0).toISOString();
    const e = new Date(2027, 0, 2, 0, 0).toISOString();
    expect(occDays(occ(s, e))).toEqual(["2027-01-01"]);
    const m = byDay([occ("2027-01-01", "2027-01-02", { allDay: true })]);
    expect(m.get("2027-01-02")).toHaveLength(1);
  });

  it("puts overlapping events side by side", () => {
    const day = new Date(2027, 0, 1);
    const t = (h: number, m = 0) => new Date(2027, 0, 1, h, m).toISOString();
    const p = layoutDay([occ(t(9), t(10)), occ(t(9, 30), t(11)), occ(t(12), t(13)), occ("2027-01-01", "2027-01-01", { allDay: true })], day);
    expect(p).toHaveLength(3);
    expect(p[0].cols).toBe(2);
    expect(p[1].col).toBe(1);
    expect(p[2].cols).toBe(1);
    expect(p[2].top).toBe(12 * 60);
  });

  it("writes the browser offset", () => {
    expect(fromLocalInput("2027-01-01T10:30")).toMatch(/^2027-01-01T10:30:00[+-]\d\d:\d\d$/);
    expect(fromLocalInput("nonsense")).toBe("");
  });

  it("counts the days to a birthday", () => {
    expect(daysToBirthday("1990-01-02", new Date(2027, 0, 1))).toBe(1);
    expect(daysToBirthday("--01-01", new Date(2027, 0, 1))).toBe(0);
    expect(daysToBirthday("--12-31", new Date(2027, 0, 1))).toBe(364);
    expect(daysToBirthday("bad", new Date())).toBeNull();
  });

  it("makes initials", () => {
    expect(initials("Léa Martin")).toBe("LM");
    expect(initials("  ")).toBe("?");
  });
});

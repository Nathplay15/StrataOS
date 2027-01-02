import { describe, expect, it } from "vitest";
import { fromCron, PRESETS, toCron } from "./cronPlan";

describe("schedules and cron", () => {
  it("round-trips every form, custom ones untouched", () => {
    for (const c of ["5 * * * *", "0 */6 * * *", "0 1 * * *", "30 2 * * 1-5", "0 2 * * 0,6", "15 3 * * 4", "0 4 12 * *", "0 2 1-7 * 6", "*/15 * * * *", "0 2 * * 1,3"]) expect(toCron(fromCron(c))).toBe(c);
    expect(fromCron("0 2 * * 1,3").freq).toBe("custom");
  });
  it("knows weekdays and weekends", () => {
    expect(fromCron("30 2 * * 1-5")).toMatchObject({ freq: "weekdays", hour: 2, minute: 30 });
    expect(fromCron("0 5 * * 6,0").freq).toBe("weekends");
  });
  it("offers the presets at two in the morning", () => {
    expect(PRESETS.map((p) => p.cron)).toEqual(["0 2 * * *", "0 2 * * 1-5", "0 2 * * 0,6"]);
  });
});

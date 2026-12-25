import { describe, expect, it } from "vitest";
import { cronOf, freqOf } from "./testPlan";

describe("test plan schedule", () => {
  it("reads the plans of the maintenance plan", () => {
    expect(freqOf("0 4 * * 0")).toEqual({ kind: "weekly", days: [0], hour: 4, minute: 0 });
    expect(freqOf("0 5 22 * *")).toEqual({ kind: "monthly", day: 22, hour: 5, minute: 0 });
  });
  it("reads several days, ranges and Sunday as 7", () => {
    expect(freqOf("30 2 * * 1-3,7")).toEqual({ kind: "weekly", days: [0, 1, 2, 3], hour: 2, minute: 30 });
    expect(freqOf("15 3 * * *")).toEqual({ kind: "weekly", days: [0, 1, 2, 3, 4, 5, 6], hour: 3, minute: 15 });
  });
  it("keeps other expressions as they are", () => {
    for (const c of ["*/15 * * * *", "0 4 1-7 * 6", "@daily", "0 4 * 2 *", "0 25 * * *"]) expect(freqOf(c)).toEqual({ kind: "custom", cron: c });
  });
  it("writes cron back", () => {
    expect(cronOf({ kind: "weekly", days: [3, 0], hour: 4, minute: 5 })).toBe("5 4 * * 0,3");
    expect(cronOf({ kind: "weekly", days: [0, 1, 2, 3, 4, 5, 6], hour: 4, minute: 0 })).toBe("0 4 * * *");
    expect(cronOf({ kind: "weekly", days: [], hour: 4, minute: 0 })).toBe("");
    expect(cronOf({ kind: "monthly", day: 22, hour: 5, minute: 0 })).toBe("0 5 22 * *");
    for (const c of ["0 4 * * 0", "0 5 22 * *", "30 2 * * 1,2,3"]) expect(cronOf(freqOf(c))).toBe(c);
  });
});

import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({
  lang: "en",
  locale: "en-GB",
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  trn: (n: number, one: string, other: string, ...a: unknown[]) => (n === 1 ? one : other).replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
}));

const { ageLabel, daysFrom, dueLabel, parseKg, repeatLabel, weightScale } = await import("./pets");

describe("pets", () => {
  const today = new Date(2026, 11, 22);

  it("counts days and labels due dates", () => {
    expect(daysFrom("2026-12-25", today)).toBe(3);
    expect(daysFrom("2026-12-20", today)).toBe(-2);
    expect(dueLabel("2026-12-22", today)).toBe("Today");
    expect(dueLabel("2026-12-23", today)).toBe("Tomorrow");
    expect(dueLabel("2026-12-19", today)).toBe("3 days late");
    expect(dueLabel("2027-01-01", today)).toBe("In 10 days");
  });

  it("says the age", () => {
    expect(ageLabel("2026-12-01", today)).toBe("3 weeks");
    expect(ageLabel("2026-03-22", today)).toBe("9 months");
    expect(ageLabel("2020-12-23", today)).toBe("5 years");
    expect(ageLabel("2027-01-01", today)).toBe("");
  });

  it("reads weights typed by hand", () => {
    expect(parseKg("4,2")).toBe(4.2);
    expect(parseKg("4.25 kg")).toBe(4.25);
    expect(parseKg("800 g")).toBe(0.8);
    expect(parseKg("abc")).toBeNull();
    expect(parseKg("0")).toBeNull();
  });

  it("labels repetitions", () => {
    expect(repeatLabel({ every: 0, unit: "" })).toBe("Once");
    expect(repeatLabel({ every: 3, unit: "month" })).toBe("Every 3 months");
    expect(repeatLabel({ every: 1, unit: "day" })).toBe("Every day");
  });

  it("scales the weight curve by date", () => {
    const s = weightScale([{ date: "2026-01-01", kg: 10 }, { date: "2026-01-11", kg: 12 }, { date: "2026-01-31", kg: 11 }], 300, 100);
    expect(s.points[0].x).toBe(0);
    expect(s.points[1].x).toBeCloseTo(100);
    expect(s.points[2].x).toBe(300);
    expect(s.min).toBeLessThan(10);
    expect(s.max).toBeGreaterThan(12);
    expect(s.points[1].y).toBeLessThan(s.points[0].y); // heavier is higher
    expect(weightScale([{ date: "2026-01-01", kg: 5 }], 300, 100).points[0].x).toBe(150);
  });
});

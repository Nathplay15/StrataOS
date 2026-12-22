import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({
  lang: "en",
  locale: "en-GB",
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  trn: (n: number, one: string, other: string, ...a: unknown[]) => (n === 1 ? one : other).replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
}));

const { dueLabel, isoDay, repeatLabel, shareLabel, sortItems } = await import("./lists");

describe("lists labels", () => {
  const now = new Date(2026, 11, 22, 10, 0); // Tuesday 22 December 2026
  it("names due days", () => {
    expect(isoDay(now)).toBe("2026-12-22");
    expect(dueLabel("2026-12-22", now)).toBe("Today");
    expect(dueLabel("2026-12-23", now)).toBe("Tomorrow");
    expect(dueLabel("2026-12-21", now)).toBe("Yesterday");
    expect(dueLabel("2026-12-25", now)).toContain("25");
    expect(dueLabel("2027-01-05", now)).toContain("2027");
  });
  it("names repetitions", () => {
    expect(repeatLabel({ unit: "day", every: 1 })).toBe("Every day");
    expect(repeatLabel({ unit: "day", every: 3 })).toBe("Every 3 days");
    expect(repeatLabel({ unit: "week", every: 1, days: [2] })).toBe("Every Tuesday");
    // Monday first, Sunday last.
    expect(repeatLabel({ unit: "week", every: 2, days: [0, 1] })).toBe("Every 2 weeks on Monday, Sunday");
    expect(repeatLabel({ unit: "week", every: 1 })).toBe("Every week");
    expect(repeatLabel({ unit: "month", every: 1, monthDay: 5 })).toBe("Every month on day 5");
  });
  it("names sharing", () => {
    expect(shareLabel({ mode: "private" })).toBe("Private");
    expect(shareLabel({ mode: "people", users: ["marie", "paul"] })).toBe("Shared with marie, paul");
    expect(shareLabel({ mode: "group", group: "famille" })).toBe("Shared with the group famille");
  });
  it("sorts tasks by day, undated last, checked apart", () => {
    const base = { added: "", done: false };
    const { open, done } = sortItems([
      { ...base, id: "a", text: "a" },
      { ...base, id: "b", text: "b", due: "2026-12-24" },
      { ...base, id: "c", text: "c", due: "2026-12-22", time: "18:00" },
      { ...base, id: "d", text: "d", done: true, doneAt: "2026-12-20T10:00:00Z" },
    ], "tasks");
    expect(open.map((i) => i.id)).toEqual(["c", "b", "a"]);
    expect(done.map((i) => i.id)).toEqual(["d"]);
  });
});

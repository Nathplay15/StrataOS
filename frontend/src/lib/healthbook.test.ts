import { describe, expect, it } from "vitest";
import { addYears, age, daysTo, dueState, entriesOf, reminderDate, upcoming, type HEntry } from "./healthbook";

const today = new Date(2026, 2, 1, 10, 0); // 1 March 2026
const e = (x: Partial<HEntry>): HEntry => ({ id: x.title ?? "x", kind: "vaccine", title: "x", rev: 1, updated: "", updatedBy: "", ...x });

describe("health record helpers", () => {
  it("counts days and ages", () => {
    expect(daysTo("2026-03-11", today)).toBe(10);
    expect(daysTo("2026-02-28", today)).toBe(-1);
    expect(daysTo("", today)).toBeNull();
    expect(age("2024-03-02", today)).toEqual({ years: 1, months: 23 });
    expect(age("2018-03-01", today)).toEqual({ years: 8, months: 96 });
    expect(age("2030-01-01", today)).toBeNull();
    expect(age("", today)).toBeNull();
    expect(addYears("2024-02-29", 1)).toBe("2025-02-28");
    expect(addYears("bad", 1)).toBe("");
  });
  it("tells where an entry stands", () => {
    expect(reminderDate(e({ kind: "appointment", date: "2026-03-02", due: "2027-01-01" }))).toBe("2026-03-02");
    expect(reminderDate(e({ kind: "allergy", due: "2027-01-01" }))).toBe("");
    expect(dueState(e({ due: "2026-03-05" }), today)).toBe("soon");
    expect(dueState(e({ due: "2027-03-05" }), today)).toBe("planned");
    expect(dueState(e({ due: "2026-01-05" }), today)).toBe("late");
    expect(dueState(e({ due: "2026-01-05", done: true }), today)).toBe("done");
    expect(dueState(e({ kind: "appointment", date: "2026-01-05" }), today)).toBe("done");
    expect(dueState(e({}), today)).toBe("none");
  });
  it("lists what is coming up and sorts entries", () => {
    const recs = [
      { name: "Léa", entries: [e({ title: "DTP", due: "2026-03-20" }), e({ title: "far", due: "2027-01-01" }), e({ title: "late", kind: "checkup", due: "2026-02-01" })] },
      { name: "Tom", entries: [e({ title: "GP", kind: "appointment", date: "2026-03-02" })] },
    ];
    expect(upcoming(recs, today).map((u) => u.entry.title)).toEqual(["late", "GP", "DTP"]);
    const appts = [
      e({ title: "past", kind: "appointment", date: "2026-01-01" }),
      e({ title: "later", kind: "appointment", date: "2026-04-01" }),
      e({ title: "next", kind: "appointment", date: "2026-03-03", time: "09:00" }),
    ];
    expect(entriesOf(appts, "appointment", today).map((x) => x.title)).toEqual(["next", "later", "past"]);
    expect(entriesOf([e({ title: "a", date: "2020-01-01" }), e({ title: "b", date: "2024-01-01" })], "vaccine", today).map((x) => x.title)).toEqual(["b", "a"]);
  });
});

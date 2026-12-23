import { describe, expect, it } from "vitest";
import {
  addDays, daysBetween, groupHomework, homeworkGroup, lessonAt, lessonsOf, monday, nextLesson, nextSchoolDay, past, shownDays, slipsToSign, subjectHue, subjects, toDoBy, upcoming, weekday,
  type Homework, type SchoolEvent, type Slot,
} from "./school";

const slots: Slot[] = [
  { id: "a", day: 1, start: "10:00", end: "11:00", subject: "Anglais" },
  { id: "b", day: 1, start: "08:30", end: "09:30", subject: "Maths" },
  { id: "c", day: 4, start: "14:00", end: "15:00", subject: "maths " },
];

describe("school", () => {
  it("knows the days of the week", () => {
    expect(weekday("2026-12-21")).toBe(1); // Monday
    expect(weekday("2026-12-27")).toBe(7); // Sunday
    expect(weekday("bad")).toBe(0);
    expect(monday("2026-12-24")).toBe("2026-12-21");
    expect(addDays("2026-12-31", 1)).toBe("2027-01-01");
    expect(daysBetween("2026-12-30", "2027-01-02")).toBe(3);
  });
  it("orders the lessons of a day and lists the subjects", () => {
    expect(lessonsOf(slots, 1).map((s) => s.id)).toEqual(["b", "a"]);
    expect(subjects(slots)).toEqual(["Anglais", "Maths"]);
    expect(shownDays(slots)).toEqual([1, 2, 3, 4, 5]);
    expect(shownDays([...slots, { id: "d", day: 6, start: "09:00", end: "10:00", subject: "Sport" }])).toEqual([1, 2, 3, 4, 5, 6]);
    expect(lessonAt(slots, 1, "08:45")?.id).toBe("b");
    expect(lessonAt(slots, 1, "09:30")).toBeUndefined();
  });
  it("finds the next lesson of a subject", () => {
    // Tuesday 22 Dec: next maths on Thursday 24; from Thursday: Monday 28.
    expect(nextLesson(slots, "Maths", "2026-12-22")).toBe("2026-12-24");
    expect(nextLesson(slots, "MATHS", "2026-12-24")).toBe("2026-12-28");
    expect(nextLesson(slots, "Histoire", "2026-12-22")).toBe("");
    expect(nextSchoolDay(slots, "2026-12-22")).toBe("2026-12-24");
    expect(nextSchoolDay([], "2026-12-25")).toBe("2026-12-28"); // Friday → Monday
  });
  it("groups homework by when it is due", () => {
    const day = "2026-12-22";
    const hs: Homework[] = [
      { id: "1", text: "a", due: "2026-12-21" },
      { id: "2", text: "b", due: "2026-12-23" },
      { id: "3", text: "c", due: "2026-12-22" },
      { id: "4", text: "d", due: "2027-01-10" },
      { id: "5", text: "e", due: "2026-12-28" },
      { id: "6", text: "f", due: "2026-12-20", done: true },
    ];
    expect(homeworkGroup(hs[0], day)).toBe("late");
    expect(groupHomework(hs, day).map((g) => g.group)).toEqual(["late", "today", "tomorrow", "week", "later", "done"]);
    expect(toDoBy(hs, "2026-12-23").map((h) => h.id)).toEqual(["1", "3", "2"]);
  });
  it("sorts events and finds the slips to sign", () => {
    const es: SchoolEvent[] = [
      { id: "x", kind: "trip", title: "Musée", day: "2027-01-15", slip: true },
      { id: "y", kind: "holiday", title: "Vacances", day: "2026-12-19", until: "2027-01-04" },
      { id: "z", kind: "event", title: "Spectacle", day: "2026-12-10" },
      { id: "w", kind: "trip", title: "Piscine", day: "2027-01-08", slip: true, signed: true },
    ];
    expect(upcoming(es, "2026-12-22").map((e) => e.id)).toEqual(["y", "w", "x"]);
    expect(upcoming(es, "2026-12-22", 1).map((e) => e.id)).toEqual(["y"]);
    expect(past(es, "2026-12-22").map((e) => e.id)).toEqual(["z"]);
    expect(slipsToSign(es, "2026-12-22").map((e) => e.id)).toEqual(["x"]);
  });
  it("gives a subject the same colour", () => {
    expect(subjectHue("Maths", 8)).toBe(subjectHue(" maths", 8));
    expect(subjectHue("x", 0)).toBe(0);
  });
});

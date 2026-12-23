import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({
  lang: "en",
  locale: "en-GB",
  tr: (s: string, ...a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  trn: (n: number, one: string, other: string, ...a: unknown[]) => (n === 1 ? one : other).replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
}));

const { byDay, dashPhotoURL, dayLabel, eventTime, eventTitle, greeting, isoDay, itemText, nextIndex, statusLook, wallTokenFrom, wallURL } = await import("./dashboard");

describe("family dashboard", () => {
  const now = new Date(2026, 11, 23, 9, 30); // Wednesday 23 December 2026

  it("greets by the time of day", () => {
    expect(greeting(new Date(2026, 11, 23, 7))).toBe("Good morning");
    expect(greeting(new Date(2026, 11, 23, 14))).toBe("Good afternoon");
    expect(greeting(new Date(2026, 11, 23, 22))).toBe("Good evening");
    expect(greeting(new Date(2026, 11, 23, 2))).toBe("Good evening");
  });

  it("names the days", () => {
    expect(isoDay(now)).toBe("2026-12-23");
    expect(dayLabel("2026-12-23", now, "en-GB")).toBe("Today");
    expect(dayLabel("2026-12-24", now, "en-GB")).toBe("Tomorrow");
    expect(dayLabel("2026-12-25", now, "en-GB")).toContain("25");
    expect(dayLabel("2026-12-31", new Date(2026, 11, 30), "en-GB")).toBe("Tomorrow");
    expect(dayLabel("bad", now, "en-GB")).toBe("bad");
  });

  it("groups the agenda by day", () => {
    const ev = (title: string, day: string) => ({ title, day, start: "", end: "" });
    const g = byDay([ev("a", "2026-12-23"), ev("b", "2026-12-23"), ev("c", "2026-12-25")]);
    expect(g.map((x) => [x.day, x.events.length])).toEqual([["2026-12-23", 2], ["2026-12-25", 1]]);
    expect(byDay([])).toEqual([]);
  });

  it("words events and birthdays", () => {
    expect(eventTime({ title: "x", day: "", start: "2026-12-23", end: "", allDay: true }, "en-GB")).toBe("All day");
    expect(eventTime({ title: "Mamie", day: "", start: "", end: "", birthday: true, age: 80 }, "en-GB")).toBe("80 years old");
    expect(eventTime({ title: "x", day: "", start: "2026-12-23T14:05:00+01:00", end: "" }, "en-GB")).toMatch(/\d\d:05/);
    expect(eventTitle({ title: "Mamie", day: "", start: "", end: "", birthday: true })).toBe("Birthday: Mamie");
    expect(eventTitle({ title: "Dentist", day: "", start: "", end: "" })).toBe("Dentist");
  });

  it("says how the NAS is in plain words", () => {
    expect(statusLook("ok").tone).toBe("ok");
    expect(statusLook(undefined).tone).toBe("ok");
    expect(statusLook("warning").tone).toBe("warn");
    expect(statusLook("error").tone).toBe("danger");
  });

  it("reads only a well-formed wall token", () => {
    const tok = "stwall_" + "ab".repeat(32);
    expect(wallTokenFrom("#" + tok)).toBe(tok);
    expect(wallTokenFrom(tok)).toBe(tok);
    expect(wallTokenFrom("#stwall_xyz")).toBe("");
    expect(wallTokenFrom("#hdmi:" + "a".repeat(64))).toBe("");
    expect(wallTokenFrom("#" + tok + "<script>")).toBe("");
    expect(wallURL("https://nas.local:7443/", tok)).toBe("https://nas.local:7443/wall#" + tok);
  });

  it("builds photo addresses and steps through the slideshow", () => {
    expect(dashPhotoURL({ album: "a b", albumName: "", path: "/x/é.jpg", date: 0 })).toBe("/api/tv/dashboard/photo?album=a+b&path=%2Fx%2F%C3%A9.jpg");
    expect(nextIndex(0, 3)).toBe(1);
    expect(nextIndex(2, 3)).toBe(0);
    expect(nextIndex(0, 3, -1)).toBe(2);
    expect(nextIndex(5, 0)).toBe(0);
    expect(itemText({ text: "Milk", qty: "2" })).toBe("2 × Milk");
    expect(itemText({ text: "Bread" })).toBe("Bread");
  });
});

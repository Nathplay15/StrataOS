import { describe, expect, it } from "vitest";
import { byChild, daysText, minutesUntil, normMac, overnight, randomMac, sameRule, RULE_PRESETS } from "./parental";

const names = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const day = (d: number) => names[d];

describe("parental", () => {
  it("normalizes MAC addresses", () => {
    expect(normMac("AA-BB-CC-DD-EE-F0")).toBe("aa:bb:cc:dd:ee:f0");
    expect(normMac(" aabb.ccdd.eef0 ")).toBe("aa:bb:cc:dd:ee:f0");
    expect(normMac("ff:ff:ff:ff:ff:ff")).toBe("");
    expect(normMac("01:00:5e:00:00:01")).toBe("");
    expect(normMac("00:00:00:00:00:00")).toBe("");
    expect(normMac("aa:bb:cc:dd:ee")).toBe("");
    expect(normMac("gg:bb:cc:dd:ee:ff")).toBe("");
  });
  it("spots private addresses", () => {
    expect(randomMac("da:a1:19:00:00:01")).toBe(true);
    expect(randomMac("a8:5e:45:00:00:01")).toBe(false);
  });
  it("counts the minutes until a time", () => {
    expect(minutesUntil("07:00", new Date(2026, 11, 21, 21, 0))).toBe(600);
    expect(minutesUntil("22:00", new Date(2026, 11, 21, 21, 30))).toBe(30);
    expect(minutesUntil("21:00", new Date(2026, 11, 21, 21, 0))).toBe(24 * 60);
  });
  it("writes the days of a slot", () => {
    expect(daysText([0, 1, 2, 3, 4], day, "every day")).toBe("Sun–Thu");
    expect(daysText([0, 1, 2, 3, 4, 5, 6], day, "every day")).toBe("every day");
    expect(daysText([5, 6], day, "every day")).toBe("Fri, Sat");
    expect(daysText([1, 2, 4, 5], day, "every day")).toBe("Mon, Tue, Thu, Fri");
    expect(daysText([1, 2, 3, 4, 5], day, "every day")).toBe("Mon–Fri");
    expect(daysText([6, 0, 1], day, "every day")).toBe("Sat–Mon");
  });
  it("groups the devices by child", () => {
    const g = byChild([
      { mac: "1", name: "PC", rules: [] },
      { mac: "2", name: "Tablette", child: "Léa", rules: [] },
      { mac: "3", name: "Console", child: "Tom", rules: [] },
      { mac: "4", name: "Phone", child: "léa ", rules: [] },
    ]);
    expect(g.map((x) => [x.child, x.devices.length])).toEqual([["Léa", 2], ["Tom", 1], ["", 1]]);
  });
  it("knows overnight slots and presets", () => {
    expect(overnight(RULE_PRESETS[0].rule)).toBe(true);
    expect(overnight({ days: [1], from: "08:30", to: "16:30" })).toBe(false);
    expect(sameRule({ days: [4, 3, 2, 1, 0], from: "21:00", to: "07:00" }, RULE_PRESETS[0].rule)).toBe(true);
  });
});

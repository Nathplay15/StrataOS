import { describe, expect, it } from "vitest";
import { localInput, passEnd, passToken, passURL, telLink, timeLeft } from "./guests";

describe("passEnd", () => {
  const now = new Date(2026, 11, 22, 18, 30);
  it("adds the chosen duration", () => {
    expect(passEnd("3h", now)!.getTime() - now.getTime()).toBe(3 * 3600_000);
    expect(passEnd("1w", now)!.getTime() - now.getTime()).toBe(7 * 24 * 3600_000);
  });
  it("ends a babysitter's evening the next morning", () => {
    const e = passEnd("tonight", now)!;
    expect([e.getDate(), e.getHours(), e.getMinutes()]).toEqual([23, 9, 0]);
  });
  it("reads a typed date", () => {
    expect(passEnd("custom", now, "2026-12-24T20:00")!.getHours()).toBe(20);
    expect(passEnd("custom", now, "")).toBeNull();
    expect(passEnd("custom", now, "garbage")).toBeNull();
  });
  it("round-trips a datetime-local value", () => {
    expect(localInput(new Date(2026, 0, 5, 7, 3))).toBe("2026-01-05T07:03");
  });
});

describe("pass addresses", () => {
  const tok = "abcdefghijklmnopqrstuvwxyzAB-_12";
  it("builds and reads /g/<token>", () => {
    expect(passURL("https://nas.local:7443/", tok)).toBe(`https://nas.local:7443/g/${tok}`);
    expect(passToken(`/g/${tok}`)).toBe(tok);
    expect(passToken(`/g/${tok}/`)).toBe(tok);
    expect(passToken(`/g/${tok}x`)).toBe("");
    expect(passToken("/g/../api")).toBe("");
    expect(passToken(`/s/${tok}`)).toBe("");
  });
});

describe("telLink", () => {
  it("keeps only digits and +", () => {
    expect(telLink("+33 6 12.34-56 (78)")).toBe("tel:+33612345678");
    expect(telLink("01 23 45 67 89")).toBe("tel:0123456789");
  });
  it("refuses what is not a phone number", () => {
    expect(telLink("javascript:alert(1)")).toBe("");
    expect(telLink("")).toBe("");
    expect(telLink("call me")).toBe("");
  });
});

describe("timeLeft", () => {
  const now = new Date(2026, 11, 22, 18, 0);
  it("says minutes, hours or days", () => {
    expect(timeLeft(new Date(now.getTime() + 30 * 60_000), now)).toEqual({ unit: "minutes", n: 30 });
    expect(timeLeft(new Date(now.getTime() + 5 * 3600_000), now)).toEqual({ unit: "hours", n: 5 });
    expect(timeLeft(new Date(now.getTime() + 3 * 24 * 3600_000), now)).toEqual({ unit: "days", n: 3 });
    expect(timeLeft(new Date(now.getTime() - 1), now)).toBeNull();
  });
});

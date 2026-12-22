import { describe, expect, it, vi } from "vitest";

// i18n.ts reads the page language at import time: plain English here.
vi.mock("./i18n", () => {
  const fill = (s: string, a: unknown[]) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)]));
  return {
    tr: (s: string, ...a: unknown[]) => fill(s, a),
    trn: (n: number, one: string, other: string, ...a: unknown[]) => fill(n === 1 ? one : other, a),
  };
});

const { DELAYS, delayLabel, requestPhase } = await import("./emergency");

describe("emergency vault helpers", () => {
  it("says delays in plain words", () => {
    expect(delayLabel(12)).toBe("12 hours");
    expect(delayLabel(24)).toBe("1 day");
    expect(delayLabel(48)).toBe("2 days");
    expect(delayLabel(168)).toBe("1 week");
    expect(delayLabel(720)).toBe("30 days");
    expect(DELAYS[0]).toBe(12);
    expect(DELAYS[DELAYS.length - 1]).toBe(720);
  });
  it("tells where a request stands", () => {
    const now = Date.parse("2026-12-22T10:00:00Z");
    expect(requestPhase(null, now)).toBe("none");
    expect(requestPhase({ state: "waiting", readyAt: "2026-12-23T10:00:00Z" }, now)).toBe("waiting");
    expect(requestPhase({ state: "waiting", readyAt: "2026-12-21T10:00:00Z" }, now)).toBe("open");
    expect(requestPhase({ state: "open", until: "2027-01-20T10:00:00Z" }, now)).toBe("open");
    expect(requestPhase({ state: "open", until: "2026-12-01T10:00:00Z" }, now)).toBe("closed");
    expect(requestPhase({ state: "denied" }, now)).toBe("denied");
    expect(requestPhase({ state: "withdrawn" }, now)).toBe("closed");
    expect(requestPhase({ state: "removed" }, now)).toBe("closed");
  });
});

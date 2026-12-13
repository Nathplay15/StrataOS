import { describe, expect, it } from "vitest";
import { seekKey, seekPlan } from "./seek";

describe("seeking", () => {
  it("seekKey maps keys", () => {
    expect(seekKey({ key: "ArrowLeft" })).toBe(-10);
    expect(seekKey({ key: "ArrowRight", shiftKey: true })).toBe(60);
    expect(seekKey({ key: "PageDown" })).toBe(-60);
    expect(seekKey({ key: "a" })).toBe(0);
  });
  it("seekPlan moves inside the buffered window", () => {
    expect(seekPlan(120, 100, 60, 600)).toEqual({ restart: false, at: 20 });
    expect(seekPlan(100, 100, 60, 600)).toEqual({ restart: false, at: 0 });
  });
  it("seekPlan restarts outside it and clamps", () => {
    expect(seekPlan(300, 100, 60, 600)).toEqual({ restart: true, at: 300 });
    expect(seekPlan(-5, 100, 60, 600)).toEqual({ restart: true, at: 0 });
    expect(seekPlan(9999, 100, 60, 600)).toEqual({ restart: true, at: 599 });
  });
});

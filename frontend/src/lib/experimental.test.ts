import { describe, expect, it, vi } from "vitest";
import type { UIInfo } from "./types";

vi.mock("./i18n", () => ({ tr: (s: string) => s }));
const { experimentalOn, shown } = await import("./uilevel");
const { STRATA_APPS } = await import("./strataApps");

const base: UIInfo = { level: "advanced", inUse: [], assistant: true };

describe("experimental features", () => {
  it("are hidden by default, whatever the level", () => {
    const item = { id: "android", experimental: true };
    expect(experimentalOn(base)).toBe(false);
    expect(shown(base, item)).toBe(false);
    expect(shown({ ...base, level: "simple", inUse: ["android"] }, item)).toBe(false);
    expect(shown({ ...base, experimental: false }, item)).toBe(false);
  });

  it("are shown once turned on, still under simple mode's own rule", () => {
    const on: UIInfo = { ...base, experimental: true };
    expect(experimentalOn(on)).toBe(true);
    expect(shown(on, { id: "android", experimental: true })).toBe(true);
    expect(shown({ ...on, level: "simple" }, { id: "x", experimental: true, level: "advanced" })).toBe(false);
    expect(shown({ ...on, level: "simple", inUse: ["x"] }, { id: "x", experimental: true, level: "advanced" })).toBe(true);
  });

  it("leave the other items as they were", () => {
    expect(shown(base, { id: "photos" })).toBe(true);
    expect(shown({ ...base, level: "simple" }, { id: "vms", level: "advanced" })).toBe(false);
  });

  it("mark the Android apps of the App Center, without (experimental) in the name", () => {
    const android = STRATA_APPS.find((a) => a.id === "android")!;
    expect(android.experimental).toBe(true);
    expect(android.name).not.toMatch(/experimental/i);
    expect(STRATA_APPS.filter((a) => a.experimental).map((a) => a.id)).toEqual(["android"]);
    expect(STRATA_APPS.filter((a) => shown(base, a)).some((a) => a.id === "android")).toBe(false);
  });
});

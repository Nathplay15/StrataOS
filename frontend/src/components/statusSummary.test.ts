import { describe, expect, it, vi } from "vitest";

// The real i18n and format modules read the page (document): English, {0} filled in.
const fill = (t: string, args: unknown[]) => t.replace(/\{(\d+)\}/g, (_, i) => String(args[+i]));
vi.mock("../lib/i18n", () => ({
  tr: (t: string, ...a: unknown[]) => fill(t, a),
  trn: (n: number, one: string, many: string, ...a: unknown[]) => fill(n === 1 ? one : many, [n, ...a]),
  srv: (t: string) => t,
  srvKey: (t: string, args: string[]) => fill(t, args),
}));
vi.mock("../lib/format", () => ({ cx: (...c: unknown[]) => c.filter(Boolean).join(" ") }));
import { summary } from "./StatusBanner";
import type { HomeStatus } from "../lib/types";

const base: HomeStatus = { level: "ok", items: [], space: { free: 1, total: 2 } };
const note = { level: "info", key: "Preparing the RAID {0} ({1} %): you can already use it", args: ["volume1", "12"], area: "storage" } as unknown as HomeStatus["items"][number];

// A new RAID array synchronising for the first time is progress, not a thing to look at.
describe("summary with notes", () => {
  it("stays green and tells the progress", () => {
    const s = summary({ ...base, notes: [note] });
    expect(s?.tone).toBe("ok");
    expect(s?.title).toBe("Everything is fine");
    expect(s?.cause).toContain("volume1");
    expect(s?.cause).toContain("12");
  });
  it("is not counted next to a real problem", () => {
    const warn = { level: "warning", key: "RAID array {0} is rebuilding ({1}%)", args: ["volume2", "40"], area: "storage" } as unknown as HomeStatus["items"][number];
    const s = summary({ ...base, level: "warning", items: [warn], notes: [note] });
    expect(s?.title).toBe("1 thing to look at");
  });
});

import { describe, expect, it } from "vitest";
import { sumStats } from "./overviewStats";

describe("sumStats", () => {
  it("adds up the containers", () => {
    const s = { cpuPercent: 10, memUsage: 100, memLimit: 0, netRx: 5, netTx: 7, blockRead: 0, blockWrite: 0, pids: 1 };
    expect(sumStats({ a: s, b: { ...s, cpuPercent: 2.5 } })).toEqual({ cpu: 12.5, mem: 200, rx: 10, tx: 14 });
    expect(sumStats({})).toEqual({ cpu: 0, mem: 0, rx: 0, tx: 0 });
  });
});

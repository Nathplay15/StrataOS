import type { ContainerStats } from "../../lib/types";

export type StatPoint = { cpu: number; mem: number; rx: number; tx: number };

/** Totals of the running containers (network: bytes since each one started). */
export function sumStats(all: Record<string, ContainerStats>) {
  let cpu = 0, mem = 0, rx = 0, tx = 0;
  for (const s of Object.values(all)) {
    cpu += s.cpuPercent || 0;
    mem += s.memUsage || 0;
    rx += s.netRx || 0;
    tx += s.netTx || 0;
  }
  return { cpu, mem, rx, tx };
}

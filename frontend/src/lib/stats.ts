import { api } from "./api";
import type { Sample } from "./types";

// The monitor history (/api/system/stats), shared by the dashboard, the
// desktop widgets and the Resource Monitor (query key ["stats"]). After the
// first call only the samples newer than the last one held are asked for
// (?since=), and merged here: a poll is a few hundred bytes instead of the
// whole six minutes. A daemon older than 0.15.5 ignores since and sends the
// whole history, which then replaces what is held.
export interface Stats {
  history: Sample[];
  cores: number[];
}

const keepMs = 6 * 60 * 1000; // the daemon keeps 180 samples, 2 s apart
let held: Stats | undefined;

export function mergeStats(prev: Stats | undefined, d: Stats & { since?: number }): Stats {
  if (d.since === undefined || !prev) return { history: d.history ?? [], cores: d.cores ?? [] };
  const merged = prev.history.concat((d.history ?? []).filter((s) => s.t > d.since!));
  const newest = merged.at(-1)?.t ?? 0;
  return { history: merged.filter((s) => s.t >= newest - keepMs).slice(-180), cores: d.cores ?? prev.cores };
}

export async function fetchStats(): Promise<Stats> {
  const last = held?.history.at(-1)?.t;
  const d = await api.get<Stats & { since?: number }>(last ? `/api/system/stats?since=${last}` : "/api/system/stats");
  held = mergeStats(last ? held : undefined, d);
  return held;
}

// A schedule as people say it (every day, weekdays, on Mondays…) and its
// cron expression. Pure: unit tested in cronPlan.test.ts.

export type Freq = "hourly" | "daily" | "weekdays" | "weekends" | "weekly" | "monthly" | "custom";
export interface Plan { freq: Freq; minute: number; hour: number; weekday: number; monthday: number; every: number; cron: string }

export function toCron(p: Plan): string {
  switch (p.freq) {
    case "hourly": return p.every > 1 ? `${p.minute} */${p.every} * * *` : `${p.minute} * * * *`;
    case "daily": return `${p.minute} ${p.hour} * * *`;
    case "weekdays": return `${p.minute} ${p.hour} * * 1-5`;
    case "weekends": return `${p.minute} ${p.hour} * * 0,6`;
    case "weekly": return `${p.minute} ${p.hour} * * ${p.weekday}`;
    case "monthly": return `${p.minute} ${p.hour} ${p.monthday} * *`;
    default: return p.cron;
  }
}

export function fromCron(cron: string): Plan {
  const base: Plan = { freq: "custom", minute: 0, hour: 2, weekday: 0, monthday: 1, every: 1, cron };
  const f = cron.trim().split(/\s+/);
  if (f.length !== 5) return base;
  const [mi, h, dom, mon, dow] = f;
  const n = (s: string) => /^\d+$/.test(s);
  if (!n(mi) || mon !== "*") return base;
  const m = +mi;
  if (h === "*" && dom === "*" && dow === "*") return { ...base, freq: "hourly", minute: m };
  const ev = h.match(/^\*\/(\d+)$/);
  if (ev && dom === "*" && dow === "*") return { ...base, freq: "hourly", minute: m, every: +ev[1] };
  if (!n(h)) return base;
  if (dom === "*" && dow === "*") return { ...base, freq: "daily", minute: m, hour: +h };
  if (dom === "*" && dow === "1-5") return { ...base, freq: "weekdays", minute: m, hour: +h };
  if (dom === "*" && (dow === "0,6" || dow === "6,0")) return { ...base, freq: "weekends", minute: m, hour: +h };
  if (dom === "*" && n(dow)) return { ...base, freq: "weekly", minute: m, hour: +h, weekday: +dow % 7 };
  if (n(dom) && dow === "*") return { ...base, freq: "monthly", minute: m, hour: +h, monthday: +dom };
  return base;
}

/** The ready-made schedules of a backup, all at 02:00. */
export const PRESETS = (["daily", "weekdays", "weekends"] as const).map((freq) => ({ freq, cron: toCron({ ...fromCron("0 2 * * *"), freq }) }));

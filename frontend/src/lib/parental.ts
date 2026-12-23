// Network parental control: types of /api/parental and the small logic of
// the page (presets, grouping, minutes until a time).

export type Filter = "" | "family" | "strict";
export interface Rule { days: number[]; from: string; to: string }
export interface Device {
  mac: string;
  name: string;
  child?: string;
  filter?: Filter;
  rules: Rule[];
  paused?: boolean;
  pausedUntil?: string;
  bonusUntil?: string;
}
export interface Config { enabled: boolean; devices: Device[] }
export interface Status { mac: string; blocked: boolean; reason?: "paused" | "schedule"; until?: string; nextOff?: string; bonus?: string }
export interface Client { mac: string; ips: string[]; hostname?: string; iface?: string; online: boolean; viaNas: boolean; random?: boolean; gateway?: boolean }
export interface View {
  config: Config;
  status: Status[];
  clients: Client[];
  hotspot: boolean;
  myMac?: string;
  applied: boolean;
  error?: string;
  resolvers: Record<string, string>;
  protected: Record<string, string>;
  now: string;
  seen: Record<string, Client>;
}

/** Ready-made time slots without Internet. */
export const RULE_PRESETS: { id: string; rule: Rule }[] = [
  { id: "school", rule: { days: [0, 1, 2, 3, 4], from: "21:00", to: "07:00" } },
  { id: "night", rule: { days: [0, 1, 2, 3, 4, 5, 6], from: "22:00", to: "07:00" } },
  { id: "weekend", rule: { days: [5, 6], from: "23:00", to: "08:00" } },
  { id: "school-day", rule: { days: [1, 2, 4, 5], from: "08:30", to: "16:30" } },
];

/** Normalizes a MAC address (aa:bb:cc:dd:ee:ff), or "" when it is not one. */
export function normMac(s: string): string {
  const hex = s.trim().toLowerCase().replace(/[^0-9a-f]/g, "");
  if (hex.length !== 12 || !/^[0-9a-f:\-. ]+$/i.test(s.trim())) return "";
  const mac = hex.match(/../g)!.join(":");
  // Group (multicast/broadcast) addresses are not devices.
  if (parseInt(hex.slice(0, 2), 16) & 1) return "";
  if (/^0+$/.test(hex)) return "";
  return mac;
}

/** A "private" MAC address made up by the device (locally administered bit). */
export function randomMac(mac: string): boolean {
  const n = parseInt(mac.slice(0, 2), 16);
  return !Number.isNaN(n) && (n & 2) === 2;
}

/** Minutes from now until the next hh:mm (tomorrow when already past). */
export function minutesUntil(hhmm: string, now: Date): number {
  const [h, m] = hhmm.split(":").map(Number);
  const t = new Date(now);
  t.setHours(h, m, 0, 0);
  if (t.getTime() <= now.getTime()) t.setDate(t.getDate() + 1);
  return Math.max(1, Math.round((t.getTime() - now.getTime()) / 60000));
}

/** Devices grouped by child (devices without a child last, one group each). */
export function byChild(devices: Device[]): { child: string; devices: Device[] }[] {
  const groups: { child: string; devices: Device[] }[] = [];
  for (const d of devices) {
    const c = (d.child ?? "").trim();
    const g = c ? groups.find((x) => x.child.toLowerCase() === c.toLowerCase()) : undefined;
    if (g) g.devices.push(d);
    else groups.push({ child: c, devices: [d] });
  }
  return groups.sort((a, b) => (a.child === "") === (b.child === "") ? a.child.localeCompare(b.child) : a.child === "" ? 1 : -1);
}

/** Days of a slot as a compact text: "Sun–Thu", "every day", "Mon, Wed". */
export function daysText(days: number[], dayName: (d: number) => string, everyDay: string): string {
  const s = [...days].sort((a, b) => a - b);
  if (s.length === 7) return everyDay;
  // Runs of consecutive days (Sunday = 0 follows Saturday = 6 for Sun–Thu).
  const order = [1, 2, 3, 4, 5, 6, 0];
  const pos = s.map((d) => order.indexOf(d)).sort((a, b) => a - b);
  const runs: number[][] = [];
  for (const p of pos) {
    const r = runs[runs.length - 1];
    if (r && p === r[r.length - 1] + 1) r.push(p);
    else runs.push([p]);
  }
  // A run ending on Sunday continues with one starting on Monday (Sun–Thu).
  if (runs.length > 1 && runs[runs.length - 1].includes(6) && runs[0][0] === 0) {
    const last = runs.pop()!;
    runs[0] = [...last, ...runs[0]];
  }
  return runs.map((r) => (r.length >= 3 ? `${dayName(order[r[0]])}–${dayName(order[r[r.length - 1]])}` : r.map((p) => dayName(order[p])).join(", "))).join(", ");
}

/** A slot ending the next day ("21:00 → 07:00"). */
export function overnight(r: Rule): boolean {
  return r.to <= r.from;
}

/** Same day and time slot set (to show a preset as chosen). */
export function sameRule(a: Rule, b: Rule): boolean {
  return a.from === b.from && a.to === b.to && a.days.length === b.days.length && [...a.days].sort().join() === [...b.days].sort().join();
}

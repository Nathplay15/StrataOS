// The Upkeep app (pages/Upkeep.tsx, api/h_upkeep.go): types of the API,
// the kinds of assets with the tasks suggested for each, and the money,
// mileage and due-date wording.
import { locale, tr, trn } from "./i18n";

export type Kind = "car" | "motorbike" | "home" | "boiler" | "heating" | "chimney" | "appliance" | "garden" | "pool" | "other";
export type Status = "overdue" | "soon" | "ok" | "unknown";

export interface Due {
  task: string;
  title: string;
  date?: string;
  km?: number;
  kmLeft?: number;
  kmDate?: string;
  days?: number;
  status: Status;
  lastDate?: string;
  lastKm?: number;
}

export interface Costs { total: number; thisYear: number; byYear: Record<string, number> }

export interface AssetSummary {
  id: string;
  kind: Kind;
  name: string;
  model: string;
  year: number;
  plate: string;
  owner: string;
  mine: boolean;
  shared: boolean;
  canEdit: boolean;
  mileage: { km: number; date: string } | null;
  next: Due | null;
  late: number;
  soon: number;
  costs: Costs;
  entries: number;
  updated: string;
  lastDone: string;
}

export interface UpkeepEvent { id: string; date: string; title: string; task?: string; cost?: number; km?: number; provider?: string; notes?: string; by: string; added: string }
export interface UpkeepTask { id: string; title: string; months?: number; km?: number; lastDate?: string; lastKm?: number; dueDate?: string; remindDays?: number; notes?: string; due: Due }
export interface UpkeepFile { id: string; name: string; type: string; size: number; event?: string; added: string; by: string }

export interface Asset extends AssetSummary {
  since: string;
  notes: string;
  share: { users: string[]; groups: string[]; edit?: boolean };
  events: UpkeepEvent[];
  tasks: UpkeepTask[];
  readings: { date: string; km: number }[];
  files: UpkeepFile[];
  kmPerYear: number;
  created: string;
  updatedBy: string;
}

export interface DueItem extends Due { asset: string; name: string; kind: Kind }

export interface UpkeepList {
  assets: AssetSummary[];
  due: DueItem[];
  currency: string;
  spentThisYear: number;
  space: { used: number; limit: number };
}

export interface UpkeepSettings { off: boolean; quotaMb: number; fileMb: number; currency: string; count: number }

export const isVehicle = (k: Kind) => k === "car" || k === "motorbike";

export const KINDS: Kind[] = ["car", "motorbike", "home", "boiler", "heating", "chimney", "appliance", "garden", "pool", "other"];

export function kindLabel(k: Kind): string {
  switch (k) {
    case "car": return tr("Car");
    case "motorbike": return tr("Motorbike");
    case "home": return tr("House");
    case "boiler": return tr("Boiler");
    case "heating": return tr("Heating or heat pump");
    case "chimney": return tr("Chimney or stove");
    case "appliance": return tr("Appliance");
    case "garden": return tr("Garden");
    case "pool": return tr("Swimming pool");
    default: return tr("Other");
  }
}

/** A task suggested for a kind of asset (the owner can change it). */
export interface Preset { title: string; months?: number; km?: number }

export function presets(k: Kind): Preset[] {
  switch (k) {
    case "car": return [
      { title: tr("MOT (roadworthiness test)"), months: 24 },
      { title: tr("Service"), months: 12, km: 15000 },
      { title: tr("Oil change"), months: 12, km: 10000 },
      { title: tr("Timing belt"), months: 72, km: 120000 },
      { title: tr("Tyres check"), months: 12 },
      { title: tr("Insurance renewal"), months: 12 },
    ];
    case "motorbike": return [
      { title: tr("MOT (roadworthiness test)"), months: 36 },
      { title: tr("Service"), months: 12, km: 6000 },
      { title: tr("Chain and tyres check"), months: 6 },
    ];
    case "boiler": return [{ title: tr("Yearly boiler service"), months: 12 }];
    case "heating": return [{ title: tr("Heat pump service"), months: 24 }, { title: tr("Bleed the radiators"), months: 12 }];
    case "chimney": return [{ title: tr("Chimney sweeping"), months: 12 }];
    case "appliance": return [{ title: tr("Clean the filter"), months: 3 }, { title: tr("Descale"), months: 6 }];
    case "home": return [
      { title: tr("Smoke alarm test and battery"), months: 12 },
      { title: tr("Clean the gutters"), months: 12 },
      { title: tr("Water heater check"), months: 24 },
    ];
    case "garden": return [{ title: tr("Mower service"), months: 12 }];
    case "pool": return [{ title: tr("Pool opening"), months: 12 }, { title: tr("Pool winterizing"), months: 12 }];
    default: return [];
  }
}

/** Parses a cost typed by someone ("12,50", "1 234.5", "€ 80") into cents; null when it is not a number. */
export function parseCost(s: string): number | null {
  const t = s.replace(/[\s  €$£¥]|CHF|EUR|USD|GBP/gi, "");
  if (t === "") return 0;
  // The last , or . is the decimal separator when followed by 1 or 2 digits.
  const m = t.match(/^(\d{1,3}(?:[.,']\d{3})*|\d+)(?:[.,](\d{1,2}))?$/);
  if (!m) return null;
  const units = Number(m[1].replace(/[.,']/g, ""));
  const cents = m[2] ? Number(m[2].padEnd(2, "0")) : 0;
  return units * 100 + cents;
}

/** A cost in cents written for the reader. */
export function money(cents: number, currency: string): string {
  try {
    return new Intl.NumberFormat(locale, { style: "currency", currency, maximumFractionDigits: cents % 100 ? 2 : 0, minimumFractionDigits: cents % 100 ? 2 : 0 }).format(cents / 100);
  } catch {
    return `${(cents / 100).toFixed(2)} ${currency}`;
  }
}

/** A cost in cents for an input field (no currency sign). */
export const costInput = (cents?: number) => (cents ? (cents / 100).toFixed(cents % 100 ? 2 : 0) : "");

export const km = (n: number) => `${new Intl.NumberFormat(locale).format(n)} km`;

/** A YYYY-MM-DD date written for the reader. */
export function day(d: string | undefined): string {
  if (!d) return "";
  const [y, m, dd] = d.split("-").map(Number);
  if (!y || !m || !dd) return d;
  return new Date(y, m - 1, dd).toLocaleDateString(locale, { day: "numeric", month: "short", year: "numeric" });
}

/** Today as YYYY-MM-DD (local time). */
export function today(): string {
  const n = new Date();
  return `${n.getFullYear()}-${String(n.getMonth() + 1).padStart(2, "0")}-${String(n.getDate()).padStart(2, "0")}`;
}

/** How often a task comes back, in words. */
export function every(t: { months?: number; km?: number }): string {
  const parts: string[] = [];
  if (t.months) parts.push(t.months % 12 === 0 ? trn(t.months / 12, "every year", "every {0} years", t.months / 12) : trn(t.months, "every month", "every {0} months", t.months));
  if (t.km) parts.push(tr("every {0}", km(t.km)));
  return parts.join(tr(" or "));
}

/** When a task is due, in words ("in 12 days", "3 days late", "in 800 km"). */
export function dueText(d: Due): string {
  if (d.status === "unknown") return d.km ? tr("At {0}", km(d.km)) : tr("Say when it was last done");
  const byKm = d.kmLeft !== undefined && (d.date === undefined || d.kmLeft <= 1000 || (d.kmDate !== undefined && d.kmDate < d.date));
  if (byKm && d.kmLeft! <= 0) return tr("Late: {0} passed", km(-d.kmLeft!));
  if (byKm && d.kmLeft! <= 1000) return tr("In {0}", km(d.kmLeft!));
  const n = d.days;
  if (n === undefined) return d.km ? tr("At {0}", km(d.km)) : "";
  if (n < 0) return trn(-n, "{0} day late", "{0} days late", -n);
  if (n === 0) return tr("Today");
  if (n === 1) return tr("Tomorrow");
  if (n < 60) return trn(n, "In {0} day", "In {0} days", n);
  if (n < 730) return trn(Math.round(n / 30.4), "In {0} month", "In {0} months", Math.round(n / 30.4));
  return trn(Math.round(n / 365), "In {0} year", "In {0} years", Math.round(n / 365));
}

/** The tone of a due status. */
export const statusTone = (s: Status): "danger" | "warn" | "ok" | "neutral" => (s === "overdue" ? "danger" : s === "soon" ? "warn" : s === "ok" ? "ok" : "neutral");

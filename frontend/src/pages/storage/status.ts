import type { Disk, RaidArray, Volume } from "../../lib/types";
import { tr } from "../../lib/i18n";

// The overall state of the storage, for the Storage overview: one of four
// levels, and the issues behind it, each with the page that fixes it.

export type StorageLevel = "normal" | "warning" | "critical" | "serious";

export interface StorageIssue {
  level: Exclude<StorageLevel, "normal">;
  text: string;
  /** Route of the page where it is fixed (a window section in desktop mode). */
  to: string;
}

const rank: Record<StorageLevel, number> = { normal: 0, warning: 1, critical: 2, serious: 3 };

/** A volume is nearly full from this share of its space. */
export const FULL_AT = 0.9;
/** … or from its own low-space warning, when it has one. */
export const fullAt = (v: Volume) => (v.fullPct ? v.fullPct / 100 : FULL_AT);

/** The colour of a volume's space bar: red from its warning level, orange
 *  from ten points below. */
export function fillTone(usedPct: number, fullPct = FULL_AT * 100): "danger" | "warn" | undefined {
  return usedPct >= fullPct ? "danger" : usedPct >= fullPct - 10 ? "warn" : undefined;
}

/** External disks (USB or removable, not the system's). */
export const isExternal = (d: Disk) => !d.system && (d.transport === "usb" || d.removable);

export function storageStatus(volumes: Volume[], disks: Disk[], raids: RaidArray[]): { level: StorageLevel; issues: StorageIssue[] } {
  const issues: StorageIssue[] = [];
  for (const v of volumes) {
    if (v.missing) {
      const safe = v.missing.mounted || v.missing.canMount;
      issues.push({ level: safe ? "critical" : "serious", to: "/storage/volumes", text: safe ? tr("Volume {0}: a disk is missing, the data has no second copy", v.name) : tr("Volume {0}: a disk is missing and the data cannot be read", v.name) });
    } else if (v.health === "failed") {
      issues.push({ level: "serious", to: "/storage/volumes", text: tr("Volume {0} has failed", v.name) });
    } else if (v.health === "degraded" || v.health === "rebuilding") {
      issues.push({ level: v.health === "degraded" ? "critical" : "warning", to: "/storage/volumes", text: v.health === "degraded" ? tr("Volume {0} is degraded: replace the failed disk", v.name) : tr("Volume {0} is rebuilding its protection", v.name) });
    } else if (!v.mounted && !v.usb) {
      issues.push({ level: "warning", to: "/storage/volumes", text: tr("Volume {0} is not mounted", v.name) });
    }
    if (v.mounted && v.usage.total > 0 && v.usage.used / v.usage.total >= fullAt(v)) {
      issues.push({ level: "warning", to: "/storage/analyzer", text: tr("Volume {0} is almost full", v.name) });
    }
  }
  for (const a of raids) {
    // Arrays under a volume are already counted by its health.
    if (volumes.some((v) => v.devices.some((d) => d === a.device || d === `/dev/md/${a.label}` || d === `/dev/md/${a.name}`))) continue;
    if (a.health === "failed") issues.push({ level: "serious", to: "/storage/raid", text: tr("RAID array {0} has failed", a.label || a.name) });
    else if (a.health === "degraded") issues.push({ level: "critical", to: "/storage/raid", text: tr("RAID array {0} is degraded", a.label || a.name) });
  }
  for (const d of disks) {
    if (d.dataOf || isExternal(d)) continue;
    const name = d.model || d.name;
    if (d.healthy === false || d.health?.level === "now") issues.push({ level: "critical", to: "/storage/disks", text: tr("Disk {0} is failing: replace it", name) });
    else if (d.health?.level === "soon" || (d.healthy === true && d.warnings?.length)) issues.push({ level: "warning", to: "/storage/disks", text: tr("Disk {0} shows signs of wear", name) });
  }
  issues.sort((a, b) => rank[b.level] - rank[a.level]);
  const level = issues.reduce<StorageLevel>((l, i) => (rank[i.level] > rank[l] ? i.level : l), "normal");
  return { level, issues };
}

/** The three plain words of the status block: normal, warning or danger
 *  (protection lost and data at risk are both "danger"). */
export type PlainLevel = "normal" | "warning" | "danger";
export const plainLevel = (l: StorageLevel): PlainLevel => (l === "normal" ? "normal" : l === "warning" ? "warning" : "danger");

/** A disk runs this hot from here (°C): worth a look. */
export const HOT_AT = 55;

/** The state of one internal disk, in the same three words. */
export function diskLevel(d: Disk): PlainLevel {
  if (d.healthy === false || d.health?.level === "now") return "danger";
  if (d.health?.level === "soon" || (d.healthy === true && !!d.warnings?.length) || (!d.standby && d.temperature >= HOT_AT)) return "warning";
  return "normal";
}

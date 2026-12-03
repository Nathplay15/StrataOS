import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import { tr } from "./i18n";
import type { BlockDevice, Disk } from "./types";

// Disks are named by what is written on them (model and the end of the
// serial number), not by /dev/sdX, which can change from one start to the
// next; "Disk n" when the disk gives neither.

const byName = (a: Disk, b: Disk) => a.name.localeCompare(b.name, undefined, { numeric: true });

export function diskLabel(d: Disk, all: Disk[]): string {
  const serial = d.serial ? d.serial.slice(-6) : "";
  if (d.model || serial) return [d.model, serial && `${tr("S/N")} …${serial}`].filter(Boolean).join(" · ");
  return tr("Disk {0}", [...all].sort(byName).findIndex((x) => x.path === d.path) + 1);
}

const holds = (b: BlockDevice, dev: string): boolean => b.path === dev || !!b.children?.some((c) => holds(c, dev));

/** The disks behind a device of a volume: a disk or one of its
 * partitions, or the members of a RAID array or LVM group (by its name). */
export function deviceLabels(dev: string, all: Disk[]): string[] {
  const direct = all.find((d) => holds(d, dev));
  if (direct) return [diskLabel(direct, all)];
  const name = dev.split("/").pop() ?? dev;
  const members = all.filter((d) => d.usedBy && (d.usedBy === name || dev.endsWith("/" + d.usedBy) || dev.includes("/" + d.usedBy + "/"))).sort(byName);
  return members.length ? members.map((d) => diskLabel(d, all)) : [name];
}

/** The disks of the NAS, for the labels (shared with the Disks page). */
export function useDisks() {
  return useQuery({ queryKey: ["disks"], queryFn: () => api.get<Disk[]>("/api/storage/disks"), staleTime: 60000 }).data ?? [];
}
